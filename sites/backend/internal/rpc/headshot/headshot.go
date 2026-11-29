// Package headshot is buzz.v1.HeadshotService, a port of
// packages/api/src/routers/headshot.ts and of what /api/portal/headshot stores.
// The Next app still decodes and resizes the image with sharp, and still drops
// the public board's cache; this service keeps the rows.
package headshot

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Service holds the board photos.
type Service struct {
	pool  *pgxpool.Pool
	q     *buzz.Queries
	limit *ratelimit.Limiter
}

// New serves from pool. A nil pool is for tests of the Mux, which refuse a call
// before a handler runs.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, q: buzz.New(pool), limit: ratelimit.New(pool)}
}

// currentSeats is the board, or nothing before the election tables exist.
func (s *Service) currentSeats(ctx context.Context) ([]seat, error) {
	seats, err := boardFromResults(ctx, s.q)
	if db.IsUndefinedTable(err) {
		return nil, nil
	}
	return seats, err
}

// Mine is the caller's seat, if they hold one, and whether they have a photo.
func (s *Service) Mine(ctx context.Context, _ *connect.Request[buzzv1.HeadshotServiceMineRequest]) (*connect.Response[buzzv1.HeadshotServiceMineResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	seats, err := s.currentSeats(ctx)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.HeadshotServiceMineResponse{}
	for _, st := range seats {
		if st.userID != c.ID {
			continue
		}
		res.Roles = append(res.Roles, st.role)
		// The first seat decides, as in the TypeScript.
		if len(res.Roles) == 1 && st.photoVersion != "" {
			url := photoURL(c.ID, st.photoVersion)
			res.Photo = &url
		}
	}
	return connect.NewResponse(res), nil
}

// Seats is everyone on the current board, for the officer's takedown list.
func (s *Service) Seats(ctx context.Context, _ *connect.Request[buzzv1.HeadshotServiceSeatsRequest]) (*connect.Response[buzzv1.HeadshotServiceSeatsResponse], error) {
	seats, err := s.currentSeats(ctx)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.HeadshotServiceSeatsResponse{}
	for _, st := range seats {
		if st.userID == "" {
			continue
		}
		res.Seats = append(res.Seats, &buzzv1.HeadshotServiceSeatsResponse_Seat{
			UserId:   st.userID,
			Name:     st.name,
			Role:     st.role,
			HasPhoto: st.photoVersion != "",
		})
	}
	return connect.NewResponse(res), nil
}

// Remove takes a member's photo down. The audit row commits with the delete.
func (s *Service) Remove(ctx context.Context, req *connect.Request[buzzv1.HeadshotServiceRemoveRequest]) (*connect.Response[buzzv1.HeadshotServiceRemoveResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	userID := req.Msg.UserId
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		email, err := q.BoardPhotoOwnerEmail(ctx, userID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		removed, err := q.DeleteBoardPhoto(ctx, userID)
		if err != nil {
			return err
		}
		if removed == 0 {
			return rpc.Refuse(connect.CodeNotFound, "Headshot not found.")
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "board.remove_photo",
			TargetType:  "member",
			TargetID:    userID,
			TargetLabel: email,
			Before:      map[string]any{"photo": true},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.HeadshotServiceRemoveResponse{UserId: userID}), nil
}

// seatHolder refuses a caller who holds no seat on the current board: the
// check at the top of both verbs of /api/portal/headshot.
func (s *Service) seatHolder(ctx context.Context, userID string) error {
	seats, err := boardFromResults(ctx, s.q)
	if db.IsUndefinedTable(err) {
		return rpc.Refuse(connect.CodeUnavailable, "Board photos are not ready yet.")
	}
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(seats, func(st seat) bool { return st.userID == userID }) {
		return rpc.Refuse(connect.CodePermissionDenied, "Only members on the current board can add a board photo.")
	}
	return nil
}

// ReserveUpload counts one upload against the caller's limit and refuses a
// member with no seat first, the order of the route. Next calls it before sharp
// runs, so a file sharp refuses still counts, as it did.
func (s *Service) ReserveUpload(ctx context.Context, _ *connect.Request[buzzv1.HeadshotServiceReserveUploadRequest]) (*connect.Response[buzzv1.HeadshotServiceReserveUploadResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.seatHolder(ctx, c.ID); err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "headshot-upload:"+c.ID, ratelimit.HeadshotUpload); err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.HeadshotServiceReserveUploadResponse{}), nil
}

// Upload stores or replaces the caller's photo. The bytes are the WebP the Next
// app made; the etag is a hash of them, the first 32 hex digits of SHA-256, and
// versions the public URL. It takes no token: ReserveUpload did, so an upload
// costs one.
func (s *Service) Upload(ctx context.Context, req *connect.Request[buzzv1.HeadshotServiceUploadRequest]) (*connect.Response[buzzv1.HeadshotServiceUploadResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.seatHolder(ctx, c.ID); err != nil {
		return nil, err
	}
	photo := req.Msg.Photo
	if !isWebP(photo) {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "Upload a WebP image.")
	}
	sum := sha256.Sum256(photo)
	etag := hex.EncodeToString(sum[:])[:32]
	err = s.q.SaveBoardPhoto(ctx, buzz.SaveBoardPhotoParams{
		UserId:   c.ID,
		ByteSize: int32(len(photo)), //nolint:gosec // G115: protovalidate caps the photo at 204800 bytes.
		Bytes:    base64.StdEncoding.EncodeToString(photo),
		Etag:     etag,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.HeadshotServiceUploadResponse{Version: etag}), nil
}

// isWebP is the RIFF header of a WebP file. The Next app re-encodes every
// upload to WebP, so this only stops a caller that skipped that step from
// storing other bytes under image/webp, which the public route would serve.
func isWebP(b []byte) bool {
	return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
}

// RemoveMine deletes the caller's photo. There is no audit row and no rate
// limit, as in the route's DELETE, and it succeeds when there was no photo.
func (s *Service) RemoveMine(ctx context.Context, _ *connect.Request[buzzv1.HeadshotServiceRemoveMineRequest]) (*connect.Response[buzzv1.HeadshotServiceRemoveMineResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.seatHolder(ctx, c.ID); err != nil {
		return nil, err
	}
	if _, err := s.q.DeleteBoardPhoto(ctx, c.ID); err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.HeadshotServiceRemoveMineResponse{}), nil
}
