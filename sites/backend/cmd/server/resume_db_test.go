package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/resume"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// dbRoutes is the resume routes on the real service and the real session lookup,
// over a fresh database.
type dbRoutes struct {
	pool   *pgxpool.Pool
	routes http.Handler
}

func newDBRoutes(t *testing.T) dbRoutes {
	t.Helper()
	// The cookie of a local server: no site URL, not on Vercel.
	t.Setenv("SITE_URL", "")
	t.Setenv("VERCEL_PROJECT_PRODUCTION_URL", "")
	pool, _ := testdb.New(t)
	engine := newEngine(build{}, nil)
	mountResume(engine, resume.NewWithLimiter(pool, rpctest.Limiter(pool)), auth.NewSessions(pool).FromRequest)
	return dbRoutes{pool, engine}
}

// session makes the member id with role, and returns their session token.
func (d dbRoutes) session(t *testing.T, id, role string, ttl time.Duration) string {
	t.Helper()
	rpctest.User(t, d.pool, id, role)
	return d.token(t, id, ttl)
}

func (d dbRoutes) token(t *testing.T, id string, ttl time.Duration) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(b)
	_, err := d.pool.Exec(t.Context(),
		`INSERT INTO buzz_session ("sessionToken", "userId", expires) VALUES ($1, $2, now() + $3 * interval '1 second')`,
		token, id, ttl.Seconds())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (d dbRoutes) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := d.pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// as sends req with the session cookie token, as a browser on this site does.
func (d dbRoutes) as(t *testing.T, token string, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	req.AddCookie(&http.Cookie{Name: "authjs.session-token", Value: token}) //nolint:gosec // G124: a request cookie of a test.
	return serve(d.routes, req)
}

func (d dbRoutes) upload(t *testing.T, token, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	body, ctype := encodeForm(t, file(name, "application/pdf", data))
	return d.as(t, token, uploadRequest(t, body, ctype, ""))
}

func (d dbRoutes) get(t *testing.T, token, path string) *httptest.ResponseRecorder {
	t.Helper()
	return d.as(t, token, routeRequest(t, http.MethodGet, path, ""))
}

// A member uploads, reads back their own file and no one else's, and an officer
// reads it with an audit row. Nothing here is faked: the cookie is looked up in
// buzz_session, the service writes buzz_resume, and the audit row is Go's.
func TestResumeRoutesEndToEnd(t *testing.T) {
	d := newDBRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	grace := d.session(t, "grace", "MEMBER", time.Hour)
	boss := d.session(t, "boss", "ADMIN", time.Hour)
	adas := append([]byte("%PDF-1.4 ada "), bytes.Repeat([]byte{0, 1, 2, 255}, 100)...)

	rec := d.upload(t, ada, "Ada Lovelace.pdf", adas)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var stored string
	var size int
	if err := d.pool.QueryRow(t.Context(), `SELECT "byteSize", "fileBytes" FROM buzz_resume WHERE "userId" = 'ada'`).Scan(&size, &stored); err != nil ||
		size != len(adas) || stored != base64.StdEncoding.EncodeToString(adas) {
		t.Fatalf("row: %d bytes, err %v", size, err)
	}

	got := d.get(t, ada, resumePath)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), adas) {
		t.Fatalf("download: %d, %d bytes", got.Code, got.Body.Len())
	}
	for key, want := range map[string]string{
		"Content-Type":        "application/pdf",
		"Content-Disposition": `attachment; filename="Ada Lovelace.pdf"; filename*=UTF-8''Ada%20Lovelace.pdf`,
		"Cache-Control":       "private, no-store",
		"Content-Length":      strconv.Itoa(len(adas)),
	} {
		if got.Header().Get(key) != want {
			t.Errorf("%s = %q, want %q", key, got.Header().Get(key), want)
		}
	}

	wantError(t, "another member's own download", d.get(t, grace, resumePath), http.StatusNotFound, "Resume not found.")

	// The officer's read writes its audit row, and the member's does not.
	wantError(t, "a member asking for another's", d.get(t, grace, "/api/portal/admin/members/ada/resume"), http.StatusForbidden, "Officer access required.")
	if n := d.count(t, `SELECT count(*) FROM buzz_audit_log WHERE action = 'resume.download'`); n != 0 {
		t.Fatalf("%d audit rows after a refused request, want 0", n)
	}
	served := d.get(t, boss, "/api/portal/admin/members/ada/resume")
	if served.Code != http.StatusOK || !bytes.Equal(served.Body.Bytes(), adas) {
		t.Fatalf("officer download: %d, %d bytes", served.Code, served.Body.Len())
	}
	var actor, targetID, label string
	var n int
	if err := d.pool.QueryRow(t.Context(), `SELECT count(*) OVER (), "actorId", "targetId", "targetLabel" FROM buzz_audit_log WHERE action = 'resume.download'`).
		Scan(&n, &actor, &targetID, &label); err != nil || n != 1 || actor != "boss" || targetID != "ada" || label != "ada@gatech.edu" {
		t.Errorf("audit row = %d %q %q %q, err %v", n, actor, targetID, label, err)
	}
	wantError(t, "an officer asking for a member with no file", d.get(t, boss, "/api/portal/admin/members/grace/resume"), http.StatusNotFound, "Resume not found.")
	wantError(t, "an officer asking for nobody", d.get(t, boss, "/api/portal/admin/members/nobody/resume"), http.StatusNotFound, "Resume not found.")
	if n := d.count(t, `SELECT count(*) FROM buzz_audit_log WHERE action = 'resume.download'`); n != 1 {
		t.Errorf("%d audit rows after two misses, want still 1", n)
	}
}

// The session is the cookie and the cookie alone: an unknown, expired or revoked
// token, the header the Next app copies a session into, and a demotion all
// answer as the web's routes did.
func TestResumeRoutesKnowTheSessionByItsCookie(t *testing.T) {
	d := newDBRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	expired := d.token(t, "ada", -time.Second)
	boss := d.session(t, "boss", "ADMIN", time.Hour)
	d.upload(t, ada, "cv.pdf", []byte("%PDF-1"))
	const signIn = "Sign in to download your resume."

	wantError(t, "an unknown token", d.get(t, "not-a-session", resumePath), http.StatusUnauthorized, signIn)
	wantError(t, "an expired session", d.get(t, expired, resumePath), http.StatusUnauthorized, signIn)
	header := routeRequest(t, http.MethodGet, resumePath, "", "x-buzz-session", ada)
	wantError(t, "the session header and no cookie", serve(d.routes, header), http.StatusUnauthorized, signIn)
	// The other deployment's cookie name is not this one's.
	other := routeRequest(t, http.MethodGet, resumePath, "")
	other.AddCookie(&http.Cookie{Name: "__Secure-authjs.session-token", Value: ada}) //nolint:gosec // G124: a request cookie of a test.
	wantError(t, "a cookie of the other name", serve(d.routes, other), http.StatusUnauthorized, signIn)

	if rec := d.get(t, boss, "/api/portal/admin/members/ada/resume"); rec.Code != http.StatusOK {
		t.Fatalf("officer: %d", rec.Code)
	}
	if _, err := d.pool.Exec(t.Context(), `UPDATE buzz_user SET role = 'MEMBER' WHERE id = 'boss'`); err != nil {
		t.Fatal(err)
	}
	wantError(t, "a demoted officer", d.get(t, boss, "/api/portal/admin/members/ada/resume"), http.StatusForbidden, "Officer access required.")

	if _, err := d.pool.Exec(t.Context(), `DELETE FROM buzz_session WHERE "userId" = 'ada'`); err != nil {
		t.Fatal(err)
	}
	wantError(t, "a revoked session", d.get(t, ada, resumePath), http.StatusUnauthorized, signIn)
	if n := d.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 1 {
		t.Errorf("%d audit rows, want the one of the officer's read", n)
	}
}

// What is refused in the route spends no token, what the service refuses does,
// and the ninth of a minute is a 429: the limit Upload and Remove share.
func TestResumeUploadsAreLimitedPerMemberAndOnlyWhatReachesTheServiceCounts(t *testing.T) {
	d := newDBRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	grace := d.session(t, "grace", "MEMBER", time.Hour)
	tokens := func() int {
		return d.count(t, `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = 'resume-upload:ada'`)
	}

	// Refused in the route: no file, a file over the limit, a form cut short.
	noFile, noFileType := encodeForm(t, text("note", "hi"))
	d.as(t, ada, uploadRequest(t, noFile, noFileType, ""))
	big, bigType := encodeForm(t, file("cv.pdf", "application/pdf", pdf(resume.MaxBytes+1)))
	wantError(t, "over the limit", d.as(t, ada, uploadRequest(t, big, bigType, "")), http.StatusBadRequest, resume.TooLarge)
	if n := tokens(); n != 0 {
		t.Fatalf("a refusal of the route spent %d tokens", n)
	}

	// Refused by the service: it counted first, as it did behind the web's route.
	wantError(t, "not a pdf", d.upload(t, ada, "cv.png", []byte("\x89PNG\r\n")), http.StatusBadRequest, "Upload a PDF.")
	empty := d.upload(t, ada, "cv.pdf", nil)
	wantError(t, "an empty file", empty, http.StatusBadRequest, "The file is empty.")
	if n := tokens(); n != 2 {
		t.Fatalf("two refusals of the service spent %d tokens, want 2", n)
	}
	for range 6 {
		if rec := d.upload(t, ada, "cv.pdf", []byte("%PDF-1")); rec.Code != http.StatusOK {
			t.Fatalf("within the limit: %d %s", rec.Code, rec.Body.String())
		}
	}
	over := d.upload(t, ada, "cv.pdf", []byte("%PDF-1"))
	wantError(t, "the ninth in a minute", over, http.StatusTooManyRequests, "Too many requests. Try again shortly.")
	if rec := d.upload(t, grace, "cv.pdf", []byte("%PDF-1")); rec.Code != http.StatusOK {
		t.Errorf("another member was limited: %d %s", rec.Code, rec.Body.String())
	}
}

// Until the migration has run there is no table, and the member is told so
// (upload), or that there is nothing (download).
func TestResumeRoutesBeforeTheTableExists(t *testing.T) {
	d := newDBRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	if _, err := d.pool.Exec(t.Context(), `DROP TABLE buzz_resume`); err != nil {
		t.Fatal(err)
	}
	wantError(t, "upload", d.upload(t, ada, "cv.pdf", []byte("%PDF-1")), http.StatusServiceUnavailable, resume.NotReady)
	wantError(t, "download", d.get(t, ada, resumePath), http.StatusNotFound, "Resume not found.")
}

// A database that is gone is a fault that says so and no more, never a member
// who is signed out.
func TestResumeRoutesWhenTheDatabaseIsGone(t *testing.T) {
	d := newDBRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	d.pool.Close()
	rec := d.get(t, ada, resumePath)
	wantError(t, "a closed pool", rec, http.StatusInternalServerError, "Something went wrong.")
}
