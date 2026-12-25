// Package resume is buzz.v1.ResumeService, a port of
// packages/api/src/routers/resume.ts and of what the two resume route handlers
// do with the database. The rules about the file and its download headers live
// here; the routes that take and serve the file are cmd/server's (resume.go).
package resume

import (
	"context"
	"encoding/base64"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Service stores one row of buzz_resume per member.
type Service struct {
	q     *buzz.Queries
	limit *ratelimit.Limiter
}

// New serves from pool. A nil pool is for tests of the Mux, which refuse every
// call before a handler runs.
func New(pool *pgxpool.Pool) *Service {
	return NewWithLimiter(pool, ratelimit.New(pool))
}

// NewWithLimiter is New counting hits with limit, for a test that moves the clock.
func NewWithLimiter(pool *pgxpool.Pool, limit *ratelimit.Limiter) *Service {
	return &Service{q: buzz.New(pool), limit: limit}
}

// notFound is built per call: a connect error allocates its headers on first
// use, so one shared value would race between requests.
func notFound() error { return rpc.Refuse(connect.CodeNotFound, "Resume not found.") }

// uploadKey is the limiter key Upload and Remove share, and the TypeScript
// route and router use too.
func uploadKey(userID string) string { return "resume-upload:" + userID }

func info(fileName, mimeType string, byteSize int32, uploadedAt time.Time) *buzzv1.ResumeInfo {
	return &buzzv1.ResumeInfo{
		FileName:   fileName,
		MimeType:   mimeType,
		ByteSize:   byteSize,
		UploadedAt: timestamppb.New(uploadedAt),
	}
}

// missing is whether err means there is no resume to read: no row, or no table
// in a deployment whose migration has not run.
func missing(err error) bool {
	return errors.Is(err, pgx.ErrNoRows) || db.IsUndefinedTable(err)
}

// Mine is the caller's resume without its bytes, or nothing.
func (s *Service) Mine(ctx context.Context, _ *connect.Request[buzzv1.ResumeServiceMineRequest]) (*connect.Response[buzzv1.ResumeServiceMineResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.q.ResumeInfo(ctx, c.ID)
	switch {
	case missing(err):
		return connect.NewResponse(&buzzv1.ResumeServiceMineResponse{}), nil
	case err != nil:
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ResumeServiceMineResponse{
		Resume: info(row.FileName, row.MimeType, row.ByteSize, row.UploadedAt),
	}), nil
}

// Remove deletes the caller's resume. It counts against the upload limit.
func (s *Service) Remove(ctx context.Context, _ *connect.Request[buzzv1.ResumeServiceRemoveRequest]) (*connect.Response[buzzv1.ResumeServiceRemoveResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, uploadKey(c.ID), ratelimit.ResumeUpload); err != nil {
		return nil, err
	}
	row, err := s.q.DeleteResume(ctx, c.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ResumeServiceRemoveResponse{
		Resume: info(row.FileName, row.MimeType, row.ByteSize, row.UploadedAt),
	}), nil
}

// Upload counts against the limit first, as the route does, then checks the
// file and replaces the caller's resume with it.
func (s *Service) Upload(ctx context.Context, req *connect.Request[buzzv1.ResumeServiceUploadRequest]) (*connect.Response[buzzv1.ResumeServiceUploadResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, uploadKey(c.ID), ratelimit.ResumeUpload); err != nil {
		return nil, err
	}
	file, err := parseUpload(req.Msg.FileName, req.Msg.ContentType, req.Msg.Data)
	if err != nil {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, err.Error())
	}
	at, err := s.q.SaveResume(ctx, buzz.SaveResumeParams{
		ID:        c.ID,
		FileName:  file.fileName,
		MimeType:  mimePDF,
		ByteSize:  file.byteSize,
		FileBytes: file.fileBytes,
	})
	if db.IsUndefinedTable(err) {
		return nil, rpc.Refuse(connect.CodeUnavailable, NotReady)
	}
	// The account was removed while the file was arriving.
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeUnauthenticated, "Sign in to upload a resume.")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ResumeServiceUploadResponse{
		FileName:   file.fileName,
		ByteSize:   file.byteSize,
		UploadedAt: timestamppb.New(at),
	}), nil
}

// Download is the caller's own file.
func (s *Service) Download(ctx context.Context, _ *connect.Request[buzzv1.ResumeServiceDownloadRequest]) (*connect.Response[buzzv1.ResumeServiceDownloadResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.q.ResumeFile(ctx, c.ID)
	if missing(err) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(row.FileBytes)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ResumeServiceDownloadResponse{FileName: row.FileName, Data: data}), nil
}

// DownloadMember is an officer reading another member's file. The audit row is
// written before the bytes are returned, so a download that cannot be logged
// is not served, and a missing resume logs nothing.
func (s *Service) DownloadMember(ctx context.Context, req *connect.Request[buzzv1.ResumeServiceDownloadMemberRequest]) (*connect.Response[buzzv1.ResumeServiceDownloadMemberResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.MemberId == "" {
		return nil, notFound()
	}
	row, err := s.q.MemberResumeFile(ctx, req.Msg.MemberId)
	if missing(err) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(row.FileBytes)
	if err != nil {
		return nil, err
	}
	err = audit.Record(ctx, s.q, audit.Entry{
		ActorID:     c.ID,
		Action:      "resume.download",
		TargetType:  "member",
		TargetID:    row.UserId,
		TargetLabel: row.Email,
		After:       map[string]any{"fileName": row.FileName, "bytes": row.ByteSize},
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.ResumeServiceDownloadMemberResponse{FileName: row.FileName, Data: data}), nil
}
