// ports: tests/api/resume-router.test.ts (resume.mine, resume.remove)
// ports: tests/integration/audit-log.integration.test.ts (describe "resume downloads")
package resume

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
}

func newRig(t *testing.T) rig {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewResumeServiceHandler(NewWithLimiter(pool, rpctest.Limiter(pool)), opts...)
	})
	return rig{pool, srv}
}

// as is a client for user id, created with role.
func (r rig) as(t *testing.T, id, role string) buzzv1connect.ResumeServiceClient {
	t.Helper()
	rpctest.User(t, r.pool, id, role)
	return buzzv1connect.NewResumeServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id, role))
}

func (r rig) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (r rig) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// insert gives userID a resume of data, stored as the TypeScript route stores it.
func (r rig) insert(t *testing.T, userID, fileName string, data []byte) {
	t.Helper()
	r.exec(t, `INSERT INTO buzz_resume ("userId", "fileName", "mimeType", "byteSize", "fileBytes", "uploadedAt")
		VALUES ($1, $2, 'application/pdf', $3, $4, '2026-09-06T12:00:00Z')`,
		userID, fileName, len(data), base64.StdEncoding.EncodeToString(data))
}

func upload(name, mime string, data []byte) *connect.Request[buzzv1.ResumeServiceUploadRequest] {
	return connect.NewRequest(&buzzv1.ResumeServiceUploadRequest{FileName: name, ContentType: mime, Data: data})
}

func TestResumeMine(t *testing.T) {
	t.Run("returns metadata without file bytes", func(t *testing.T) {
		r := newRig(t)
		r.as(t, "ada", "MEMBER")
		r.insert(t, "ada", "resume.pdf", bytes.Repeat([]byte("%"), 1200))

		got := r.srv.Post(t, buzzv1connect.ResumeServiceMineProcedure, "ada", "MEMBER", `{}`)
		resume, _ := got.Body["resume"].(map[string]any)
		if got.Status != http.StatusOK || resume["fileName"] != "resume.pdf" || resume["byteSize"] != float64(1200) ||
			resume["mimeType"] != "application/pdf" || resume["uploadedAt"] != "2026-09-06T12:00:00Z" {
			t.Errorf("got %d %v", got.Status, got.Body)
		}
		for key := range resume {
			if strings.Contains(strings.ToLower(key), "bytes") && key != "byteSize" {
				t.Errorf("the reply has %q", key)
			}
		}
	})

	t.Run("returns null when the resume table has not been created yet", func(t *testing.T) {
		r := newRig(t)
		client := r.as(t, "ada", "MEMBER")
		r.exec(t, `DROP TABLE buzz_resume`)
		res, err := client.Mine(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceMineRequest{}))
		if err != nil || res.Msg.Resume != nil {
			t.Errorf("got %v, %v, want no resume", res, err)
		}
	})

	// Go only: the other member's row, and no row.
	t.Run("returns nothing for a member without one, and never another member's", func(t *testing.T) {
		r := newRig(t)
		grace := r.as(t, "grace", "MEMBER")
		r.as(t, "ada", "MEMBER")
		r.insert(t, "ada", "ada.pdf", []byte("%PDF-1.4"))
		res, err := grace.Mine(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceMineRequest{}))
		if err != nil || res.Msg.Resume != nil {
			t.Errorf("got %v, %v, want no resume", res, err)
		}
	})
}

func TestResumeRemove(t *testing.T) {
	t.Run("deletes the caller's row", func(t *testing.T) {
		r := newRig(t)
		ada := r.as(t, "ada", "MEMBER")
		r.as(t, "grace", "MEMBER")
		r.insert(t, "ada", "resume.pdf", bytes.Repeat([]byte("%"), 1200))
		r.insert(t, "grace", "grace.pdf", []byte("%PDF-1.4"))

		res, err := ada.Remove(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceRemoveRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Msg.Resume; got.FileName != "resume.pdf" || got.ByteSize != 1200 || got.MimeType != "application/pdf" {
			t.Errorf("returned %v, want the deleted metadata", got)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_resume WHERE "userId" = 'ada'`); n != 0 {
			t.Errorf("ada still has %d rows", n)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_resume WHERE "userId" = 'grace'`); n != 1 {
			t.Errorf("grace has %d rows, want 1", n)
		}
	})

	t.Run("answers an empty delete with NOT_FOUND", func(t *testing.T) {
		r := newRig(t)
		_, err := r.as(t, "ada", "MEMBER").Remove(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceRemoveRequest{}))
		rpctest.Refused(t, "remove", err, connect.CodeNotFound, "Resume not found.")
	})
}

// Go only: what the two route handlers did with the database.
func TestResumeUpload(t *testing.T) {
	t.Run("stores the file as the TypeScript route does, and a second upload replaces it", func(t *testing.T) {
		r := newRig(t)
		ada := r.as(t, "ada", "MEMBER")
		data := append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0, 255, 10}, 100)...)

		res, err := ada.Upload(t.Context(), upload("C:\\cv\\Ada Lovelace.PDF", "application/pdf", data))
		if err != nil {
			t.Fatal(err)
		}
		if res.Msg.FileName != "Ada Lovelace.pdf" || int(res.Msg.ByteSize) != len(data) || res.Msg.UploadedAt.AsTime().IsZero() {
			t.Errorf("got %v", res.Msg)
		}
		var name, mime, stored string
		var size int
		err = r.pool.QueryRow(t.Context(), `SELECT "fileName", "mimeType", "byteSize", "fileBytes" FROM buzz_resume WHERE "userId" = 'ada'`).
			Scan(&name, &mime, &size, &stored)
		if err != nil || name != "Ada Lovelace.pdf" || mime != "application/pdf" || size != len(data) || stored != base64.StdEncoding.EncodeToString(data) {
			t.Errorf("row = %q %q %d, err %v", name, mime, size, err)
		}

		second := []byte("%PDF-1.4 second")
		if _, err := ada.Upload(t.Context(), upload("", "", second)); err != nil {
			t.Fatal(err)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_resume`); n != 1 {
			t.Errorf("%d rows after a second upload, want 1", n)
		}
		dl, err := ada.Download(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceDownloadRequest{}))
		if err != nil || dl.Msg.FileName != "resume.pdf" || !bytes.Equal(dl.Msg.Data, second) {
			t.Errorf("download = %v, %v, want the second file as resume.pdf", dl, err)
		}
	})

	t.Run("refuses a bad file with the member's message, and still counts the attempt", func(t *testing.T) {
		r := newRig(t)
		ada := r.as(t, "ada", "MEMBER")
		for name, tc := range map[string]struct {
			file, mime string
			data       []byte
			want       string
		}{
			"empty":     {"cv.pdf", "application/pdf", nil, "The file is empty."},
			"not a pdf": {"cv.png", "image/png", []byte{137, 80}, "Upload a PDF."},
			"too large": {"cv.pdf", "application/pdf", pdfBytes(MaxBytes), "Resumes must be a PDF of 2 MB or less."},
		} {
			_, err := ada.Upload(t.Context(), upload(tc.file, tc.mime, tc.data))
			rpctest.Refused(t, name, err, connect.CodeInvalidArgument, tc.want)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_resume`); n != 0 {
			t.Errorf("a refused upload left %d rows", n)
		}
		// The route takes its token before it reads the form. The row is per key
		// and minute, so a minute boundary inside the test splits the three hits
		// over two rows: they are summed, as the event tests sum theirs.
		if n := r.count(t, `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = 'resume-upload:ada'`); n != 3 {
			t.Errorf("resume-upload:ada = %d, want 3", n)
		}
	})

	t.Run("Upload and Remove share one limit of 8 a minute, per member", func(t *testing.T) {
		r := newRig(t)
		ada, grace := r.as(t, "ada", "MEMBER"), r.as(t, "grace", "MEMBER")
		if _, err := ada.Upload(t.Context(), upload("cv.pdf", "", pdfBytes(0))); err != nil {
			t.Fatal(err)
		}
		// The limit is 8 a minute: put the window at it instead of spending 7 calls.
		r.exec(t, `UPDATE buzz_rate_limit SET count = 8 WHERE key = 'resume-upload:ada'`)

		_, err := ada.Upload(t.Context(), upload("cv.pdf", "", pdfBytes(0)))
		rpctest.Refused(t, "upload", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		_, err = ada.Remove(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceRemoveRequest{}))
		rpctest.Refused(t, "remove", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		if n := r.count(t, `SELECT count(*) FROM buzz_resume WHERE "userId" = 'ada'`); n != 1 {
			t.Errorf("a refused call changed ada's resume: %d rows", n)
		}
		if _, err := grace.Upload(t.Context(), upload("cv.pdf", "", pdfBytes(0))); err != nil {
			t.Errorf("another member was limited: %v", err)
		}
	})

	t.Run("answers 503 while the resume table does not exist yet", func(t *testing.T) {
		r := newRig(t)
		ada := r.as(t, "ada", "MEMBER")
		r.exec(t, `DROP TABLE buzz_resume`)
		_, err := ada.Upload(t.Context(), upload("cv.pdf", "", pdfBytes(0)))
		rpctest.Refused(t, "upload", err, connect.CodeUnavailable, "Resume storage is not ready yet.")
	})
}

func TestResumeDownload(t *testing.T) {
	t.Run("a member gets their own file, and only that", func(t *testing.T) {
		r := newRig(t)
		ada, grace := r.as(t, "ada", "MEMBER"), r.as(t, "grace", "MEMBER")
		adas, graces := []byte("%PDF-1.4 ada"), []byte("%PDF-1.4 grace")
		r.insert(t, "ada", "ada.pdf", adas)
		r.insert(t, "grace", "grace.pdf", graces)

		for who, tc := range map[string]struct {
			client buzzv1connect.ResumeServiceClient
			name   string
			data   []byte
		}{"ada": {ada, "ada.pdf", adas}, "grace": {grace, "grace.pdf", graces}} {
			res, err := tc.client.Download(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceDownloadRequest{}))
			if err != nil || res.Msg.FileName != tc.name || !bytes.Equal(res.Msg.Data, tc.data) {
				t.Errorf("%s: got %v, %v", who, res, err)
			}
		}
	})

	t.Run("a member without a resume, or without the table, gets Resume not found.", func(t *testing.T) {
		r := newRig(t)
		ada := r.as(t, "ada", "MEMBER")
		_, err := ada.Download(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceDownloadRequest{}))
		rpctest.Refused(t, "no row", err, connect.CodeNotFound, "Resume not found.")
		r.exec(t, `DROP TABLE buzz_resume`)
		_, err = ada.Download(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceDownloadRequest{}))
		rpctest.Refused(t, "no table", err, connect.CodeNotFound, "Resume not found.")
	})
}

func TestResumeDownloads(t *testing.T) {
	t.Run("an officer's download is logged with the file, and the file still arrives", func(t *testing.T) {
		r := newRig(t)
		r.as(t, "resume-owner", "MEMBER")
		reader := r.as(t, "resume-reader", "ADMIN")
		data := []byte("%PDF-1.4 test")
		r.insert(t, "resume-owner", "ada.pdf", data)

		res, err := reader.DownloadMember(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceDownloadMemberRequest{MemberId: "resume-owner"}))
		if err != nil || res.Msg.FileName != "ada.pdf" || !bytes.Equal(res.Msg.Data, data) {
			t.Fatalf("got %v, %v, want the file", res, err)
		}
		var action, targetType, targetID, label, after string
		var n int
		err = r.pool.QueryRow(t.Context(), `
			SELECT count(*) OVER (), action, "targetType", "targetId", "targetLabel", after::text
			FROM buzz_audit_log WHERE "actorId" = 'resume-reader'`).Scan(&n, &action, &targetType, &targetID, &label, &after)
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 || action != "resume.download" || targetType != "member" || targetID != "resume-owner" || label != "resume-owner@gatech.edu" {
			t.Errorf("audit row = %d %q %q %q %q", n, action, targetType, targetID, label)
		}
		if after != `{"bytes": 13, "fileName": "ada.pdf"}` {
			t.Errorf("after = %s", after)
		}
		var before *string
		var id string
		if err := r.pool.QueryRow(t.Context(), `SELECT before::text, id FROM buzz_audit_log WHERE "actorId" = 'resume-reader'`).Scan(&before, &id); err != nil || before != nil || id == "" {
			t.Errorf("before = %v, id = %q, err %v, want NULL and a generated id", before, id, err)
		}
	})

	t.Run("a refused or missing download logs nothing", func(t *testing.T) {
		r := newRig(t)
		r.as(t, "resume-none", "MEMBER")
		outsider := r.as(t, "resume-outsider", "MEMBER")
		officer := r.as(t, "officer", "ADMIN")
		anonymous := buzzv1connect.NewResumeServiceClient(http.DefaultClient, r.srv.URL)
		r.insert(t, "resume-outsider", "own.pdf", []byte("%PDF-1.4"))
		ask := func(c buzzv1connect.ResumeServiceClient, id string) error {
			_, err := c.DownloadMember(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceDownloadMemberRequest{MemberId: id}))
			return err
		}

		rpctest.Refused(t, "a member", ask(outsider, "resume-none"), connect.CodePermissionDenied, "Officer access required.")
		// Not even for their own file: that is Download.
		rpctest.Refused(t, "a member's own", ask(outsider, "resume-outsider"), connect.CodePermissionDenied, "Officer access required.")
		rpctest.Refused(t, "signed out", ask(anonymous, "resume-none"), connect.CodeUnauthenticated, "UNAUTHORIZED")
		rpctest.Refused(t, "no resume", ask(officer, "resume-none"), connect.CodeNotFound, "Resume not found.")
		rpctest.Refused(t, "no such member", ask(officer, "nobody"), connect.CodeNotFound, "Resume not found.")
		rpctest.Refused(t, "an empty id", ask(officer, ""), connect.CodeNotFound, "Resume not found.")

		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 0 {
			t.Errorf("%d audit rows, want none", n)
		}
	})

	t.Run("a download that cannot be logged is not served", func(t *testing.T) {
		r := newRig(t)
		r.as(t, "owner", "MEMBER")
		officer := r.as(t, "officer", "ADMIN")
		r.insert(t, "owner", "ada.pdf", []byte("%PDF-1.4 test"))
		r.exec(t, `DROP TABLE buzz_audit_log`)

		res, err := officer.DownloadMember(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceDownloadMemberRequest{MemberId: "owner"}))
		rpctest.Refused(t, "download", err, connect.CodeInternal, "Internal server error.")
		if res != nil {
			t.Errorf("the bytes left: %v", res.Msg)
		}
	})

	t.Run("a super admin is an officer", func(t *testing.T) {
		r := newRig(t)
		r.as(t, "owner", "MEMBER")
		boss := r.as(t, "boss", "SUPER_ADMIN")
		r.insert(t, "owner", "ada.pdf", []byte("%PDF-1.4 test"))
		if _, err := boss.DownloadMember(t.Context(), connect.NewRequest(&buzzv1.ResumeServiceDownloadMemberRequest{MemberId: "owner"})); err != nil {
			t.Error(err)
		}
	})
}

// An upload that was past its sign-in check when the account was removed stores
// nothing: the row stays for the history, so the foreign key alone would take it.
func TestResumeUploadToARemovedAccountStoresNothing(t *testing.T) {
	r := newRig(t)
	ada := r.as(t, "ada", "MEMBER")
	r.exec(t, `UPDATE buzz_user SET email = 'removed-1@removed.invalid' WHERE id = 'ada'`)
	_, err := ada.Upload(t.Context(), upload("resume.pdf", "application/pdf", pdfBytes(10)))
	rpctest.Refused(t, "an upload to a removed account", err, connect.CodeUnauthenticated, "Sign in to upload a resume.")
	if n := r.count(t, `SELECT count(*) FROM buzz_resume`); n != 0 {
		t.Errorf("%d resumes stored", n)
	}
}

// One that arrives while the removal is still open waits for it, and then sees it.
func TestResumeUploadWaitsForARemovalUnderWay(t *testing.T) {
	r := newRig(t)
	ada := r.as(t, "ada", "MEMBER")
	tx, err := r.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM buzz_user WHERE id = 'ada' FOR NO KEY UPDATE`); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	req := upload("resume.pdf", "application/pdf", pdfBytes(10))
	go func() {
		_, err := ada.Upload(context.WithoutCancel(t.Context()), req)
		done <- err
	}()
	for r.count(t, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == 0 {
		select {
		case err := <-done:
			t.Fatalf("the upload did not wait for the removal: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	if _, err := tx.Exec(t.Context(), `UPDATE buzz_user SET email = 'removed-1@removed.invalid' WHERE id = 'ada'`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	rpctest.Refused(t, "an upload that waited", <-done, connect.CodeUnauthenticated, "Sign in to upload a resume.")
	if n := r.count(t, `SELECT count(*) FROM buzz_resume`); n != 0 {
		t.Errorf("%d resumes stored", n)
	}
}
