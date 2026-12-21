package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/imageproc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/headshot"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/page"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// The image upload routes on the real services and the real session lookup, over a
// fresh database. These are the cases of the web's tests/web/upload-routes.test.ts
// that were about the routes, and the checks sharp's tests made of what was stored.

func newUploadRoutes(t *testing.T) dbRoutes {
	t.Helper()
	t.Setenv("SITE_URL", "")
	t.Setenv("VERCEL_PROJECT_PRODUCTION_URL", "")
	pool, _ := testdb.New(t)
	limiter := rpctest.Limiter(pool)
	engine := newEngine(build{}, nil)
	mountUploads(engine, headshot.NewWithLimiter(pool, limiter), page.NewWithLimiter(pool, limiter), auth.NewSessions(pool).FromRequest)
	return dbRoutes{pool, engine}
}

// seat gives member (who must exist) a seat on the current board and no photo.
func seat(t *testing.T, d dbRoutes, member string) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO buzz_election (id, year, title, phase) VALUES ('e-up', '2999-3000', 'board', 'published')`,
		`INSERT INTO buzz_election_position (id, "electionId", title, "sortOrder") VALUES ('p-up', 'e-up', 'Chair', 0)`,
	} {
		if _, err := d.pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.pool.Exec(t.Context(), `INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status) VALUES ('c-up', 'p-up', $1, 'me', 'approved')`, member); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(t.Context(), `INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ('p-up', 'c-up')`); err != nil {
		t.Fatal(err)
	}
}

// send posts a form with one file to path, as the member with token.
func (d dbRoutes) send(t *testing.T, token, path, name, declared string, data []byte, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	body, ctype := encodeForm(t, file(name, declared, data))
	return d.as(t, token, formRequest(t, http.MethodPost, path, body, ctype, headers...))
}

// formRequest is what a browser posts for a form: its type and its length.
func formRequest(t *testing.T, method, path string, body []byte, contentType string, headers ...string) *http.Request {
	t.Helper()
	req := routeRequest(t, method, path, "", append([]string{"Content-Type", contentType, "Content-Length", strconv.Itoa(len(body))}, headers...)...)
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	return req
}

func testImage(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../internal/imageproc/testdata/" + name) //nolint:gosec // G304: a fixed name of a test.
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// halfTransparentPNG is a 64 by 48 PNG whose right half has no colour at all.
func halfTransparentPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 32 {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type storedPhoto struct {
	contentType, etag, bytes string
	byteSize                 int
}

func (d dbRoutes) photo(t *testing.T, member string) (storedPhoto, bool) {
	t.Helper()
	var s storedPhoto
	var b64 string
	err := d.pool.QueryRow(t.Context(), `SELECT "contentType", etag, "byteSize", bytes FROM buzz_board_photo WHERE "userId" = $1`, member).
		Scan(&s.contentType, &s.etag, &s.byteSize, &b64)
	if err != nil {
		return s, false
	}
	return withBytes(t, s, b64), true
}

func withBytes(t *testing.T, s storedPhoto, b64 string) storedPhoto {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	s.bytes = string(raw)
	return s
}

func sha32(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:32]
}

func TestHeadshotRouteStoresAnUprightJPEGOfTheMemberWhoHoldsASeat(t *testing.T) {
	d := newUploadRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	seat(t, d, "ada")

	// A phone's JPEG with EXIF orientation 6, a camera and a GPS directory.
	phone := testImage(t, "phone_orientation6.jpg")
	rec := d.send(t, ada, headshotPath, "me.jpg", "image/jpeg", phone)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	got, ok := d.photo(t, "ada")
	if !ok {
		t.Fatal("no photo stored")
	}
	if got.contentType != "image/jpeg" {
		t.Errorf("stored type %q, want image/jpeg", got.contentType)
	}
	if want := `{"version":"` + got.etag + `"}`; rec.Body.String() != want {
		t.Errorf("answer %s, want %s", rec.Body.String(), want)
	}
	if got.etag != sha32([]byte(got.bytes)) || got.byteSize != len(got.bytes) || got.byteSize > imageproc.HeadshotMaxBytes {
		t.Errorf("etag %q, size %d for %d bytes", got.etag, got.byteSize, len(got.bytes))
	}
	if img, err := jpeg.Decode(bytes.NewReader([]byte(got.bytes))); err != nil {
		t.Errorf("stored image: %v", err)
	} else if img.Bounds().Dx() != 400 || img.Bounds().Dy() != 400 {
		t.Errorf("stored image is %v, want 400 by 400", img.Bounds())
	}
	for _, marker := range []string{"Exif", "Canon", "GPS"} {
		if bytes.Contains([]byte(got.bytes), []byte(marker)) {
			t.Errorf("the stored file still holds %q", marker)
		}
	}
	// A second upload replaces the first: one row per member.
	if rec := d.send(t, ada, headshotPath, "again.jpg", "image/jpeg", phone); rec.Code != http.StatusOK {
		t.Fatalf("second upload: %d %s", rec.Code, rec.Body.String())
	}
	if n := d.count(t, `SELECT count(*) FROM buzz_board_photo`); n != 1 {
		t.Errorf("%d photos, want 1", n)
	}
	// There is no audit row for a board photo upload, as there was none.
	if n := d.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Errorf("%d audit rows, want 0", n)
	}
}

func TestHeadshotRouteChecksInTheOrderOfTheWebsRoute(t *testing.T) {
	d := newUploadRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	graceToken := d.session(t, "grace", "MEMBER", time.Hour)
	seat(t, d, "ada")
	tokens := func() int {
		return d.count(t, `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = 'headshot-upload:ada'`)
	}
	phone := testImage(t, "phone_orientation6.jpg")

	// Signed out, then from another site, then no seat: none of them is counted.
	wantError(t, "signed out", d.as(t, "", formRequestFor(t, headshotPath, phone)), http.StatusUnauthorized, "Sign in to add a photo.")
	cross := formRequestFor(t, headshotPath, phone, "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.test")
	wantError(t, "another site", d.as(t, ada, cross), http.StatusForbidden, "Forbidden origin")
	wantError(t, "no seat", d.send(t, graceToken, headshotPath, "me.jpg", "image/jpeg", phone), http.StatusForbidden, "Only members on the current board can add a board photo.")
	if n := d.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
		t.Fatalf("refusals before the token spent %d", n)
	}

	// The token comes before the form: a form with no file counts, and so does a
	// file imageproc refuses.
	noFile, noFileType := encodeForm(t, text("note", "hi"))
	wantError(t, "no file", d.as(t, ada, formRequest(t, http.MethodPost, headshotPath, noFile, noFileType)), http.StatusBadRequest, "Choose an image to upload.")
	if n := tokens(); n != 1 {
		t.Fatalf("a form with no file spent %d tokens, want 1", n)
	}
	// The type is read from the bytes, not from what the file says it is.
	wantError(t, "a GIF said to be a JPEG", d.send(t, ada, headshotPath, "me.jpg", "image/jpeg", []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")), http.StatusBadRequest, "Upload a JPEG, PNG or WebP image.")
	wantError(t, "text", d.send(t, ada, headshotPath, "me.png", "image/png", []byte("not an image")), http.StatusBadRequest, "Upload a JPEG, PNG or WebP image.")
	wantError(t, "a broken JPEG", d.send(t, ada, headshotPath, "me.jpg", "image/jpeg", []byte("\xff\xd8\xff\xe0 not really")), http.StatusBadRequest, "That image could not be read.")
	wantError(t, "an empty file", d.send(t, ada, headshotPath, "me.jpg", "image/jpeg", nil), http.StatusBadRequest, "The file is empty.")
	if n := tokens(); n != 5 {
		t.Fatalf("five refused forms spent %d tokens, want 5", n)
	}
	if _, ok := d.photo(t, "ada"); ok {
		t.Error("a refused image was stored")
	}

	// A PNG is accepted whatever the form calls it, and the sixth upload of a minute
	// is the last: the seventh is 429.
	logo := halfTransparentPNG(t)
	if rec := d.send(t, ada, headshotPath, "x.txt", "text/plain", logo); rec.Code != http.StatusOK {
		t.Fatalf("a PNG called text: %d %s", rec.Code, rec.Body.String())
	}
	wantError(t, "past the limit", d.send(t, ada, headshotPath, "me.jpg", "image/jpeg", phone), http.StatusTooManyRequests, "Too many requests. Try again shortly.")
	if got, _ := d.photo(t, "ada"); got.contentType != "image/jpeg" {
		t.Errorf("a PNG headshot stored as %q, want image/jpeg", got.contentType)
	}
}

// formRequestFor is a form with the file under the name "file".
func formRequestFor(t *testing.T, path string, data []byte, headers ...string) *http.Request {
	t.Helper()
	body, ctype := encodeForm(t, file("f.bin", "application/octet-stream", data))
	return formRequest(t, http.MethodPost, path, body, ctype, headers...)
}

func TestHeadshotRouteBodyTooLarge(t *testing.T) {
	d := newUploadRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	seat(t, d, "ada")
	tokens := func() int {
		return d.count(t, `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = 'headshot-upload:ada'`)
	}

	// A length well over the limit is refused before the body is read, and costs nothing.
	rec := d.as(t, ada, withLength(formRequestFor(t, headshotPath, []byte("x")), imageproc.MaxUploadBytes+uploadFormSlack+1))
	wantError(t, "a declared length over the limit", rec, http.StatusRequestEntityTooLarge, imageTooLarge)
	if n := tokens(); n != 0 {
		t.Errorf("a 413 spent %d tokens", n)
	}
	// A body of no known length is cut at the same limit.
	big := bytes.Repeat([]byte{0xff}, imageproc.MaxUploadBytes+uploadFormSlack+1)
	chunkedRec := d.as(t, ada, chunked(formRequestFor(t, headshotPath, big)))
	wantError(t, "a chunked body over the limit", chunkedRec, http.StatusRequestEntityTooLarge, imageTooLarge)
	// A file just over 5 MB in a form that fits its envelope is refused with the
	// picker's sentence, once the token is taken, and never reaches imageproc.
	over := d.send(t, ada, headshotPath, "big.jpg", "image/jpeg", big[:imageproc.MaxUploadBytes+1])
	wantError(t, "a file over 5 MB", over, http.StatusBadRequest, imageTooLarge)
	if _, ok := d.photo(t, "ada"); ok {
		t.Error("a file over the limit was stored")
	}
}

func TestHeadshotDeleteRemovesTheMembersOwnPhotoOnly(t *testing.T) {
	d := newUploadRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	grace := d.session(t, "grace", "MEMBER", time.Hour)
	if rec := d.send(t, ada, headshotPath, "me.jpg", "image/jpeg", testImage(t, "phone_orientation6.jpg")); rec.Code != http.StatusForbidden {
		t.Fatalf("before a seat: %d, want 403", rec.Code)
	}
	seat(t, d, "ada")
	if rec := d.send(t, ada, headshotPath, "me.jpg", "image/jpeg", testImage(t, "phone_orientation6.jpg")); rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	// Someone else's photo, which a seat-less member can neither read nor remove.
	if _, err := d.pool.Exec(t.Context(), `INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ('grace', 'image/webp', 3, 'AAEC', 'g')`); err != nil {
		t.Fatal(err)
	}
	del := func(token string, headers ...string) *httptest.ResponseRecorder {
		return d.as(t, token, routeRequest(t, http.MethodDelete, headshotPath, "", headers...))
	}

	wantError(t, "signed out", del(""), http.StatusUnauthorized, "Sign in to add a photo.")
	wantError(t, "another site", del(ada, "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.test"), http.StatusForbidden, "Forbidden origin")
	wantError(t, "no seat", del(grace), http.StatusForbidden, "Only members on the current board can add a board photo.")
	if n := d.count(t, `SELECT count(*) FROM buzz_board_photo`); n != 2 {
		t.Fatalf("%d photos after refusals, want 2", n)
	}
	rec := del(ada)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"removed":true}` {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := d.photo(t, "ada"); ok {
		t.Error("the photo is still stored")
	}
	if _, ok := d.photo(t, "grace"); !ok {
		t.Error("another member's photo was removed")
	}
	// Removing a photo that is not there still succeeds, and writes no audit row.
	if rec := del(ada); rec.Code != http.StatusOK {
		t.Errorf("delete again: %d", rec.Code)
	}
	if n := d.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Errorf("%d audit rows, want 0", n)
	}
}

func TestPageImageRouteStoresWhatImageprocMadeAndAnswersItsSize(t *testing.T) {
	d := newUploadRoutes(t)
	boss := d.session(t, "boss", "ADMIN", time.Hour)

	// A phone's JPEG (160 by 96, orientation 6) is turned upright: 96 by 160.
	rec := d.send(t, boss, pageImagePath, "Team photo.jpg", "image/jpeg", testImage(t, "phone_orientation6.jpg"))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var id, ctype, etag, b64 string
	var width, height, size int
	if err := d.pool.QueryRow(t.Context(), `SELECT id, "contentType", etag, width, height, "byteSize", bytes FROM buzz_page_image`).
		Scan(&id, &ctype, &etag, &width, &height, &size, &b64); err != nil {
		t.Fatal(err)
	}
	stored := withBytes(t, storedPhoto{}, b64).bytes
	if ctype != "image/jpeg" || width != 96 || height != 160 || etag != sha32([]byte(stored)) || size != len(stored) {
		t.Errorf("row: %s %dx%d etag %s size %d", ctype, width, height, etag, size)
	}
	want, _ := json.Marshal(map[string]any{"id": id, "url": "/page-image/" + id, "width": 96, "height": 160})
	var gotAnswer, wantAnswer map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &gotAnswer); err != nil || json.Unmarshal(want, &wantAnswer) != nil {
		t.Fatal(err)
	}
	if len(gotAnswer) != 4 || gotAnswer["id"] != wantAnswer["id"] || gotAnswer["url"] != wantAnswer["url"] || gotAnswer["width"] != wantAnswer["width"] || gotAnswer["height"] != wantAnswer["height"] {
		t.Errorf("answer %s, want %s", rec.Body.String(), want)
	}
	if bytes.Contains([]byte(stored), []byte("Exif")) {
		t.Error("the stored file still holds its metadata")
	}

	// A PNG with real transparency stays a PNG, and keeps it.
	rec = d.send(t, boss, pageImagePath, "logo.png", "image/png", halfTransparentPNG(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("png upload: %d %s", rec.Code, rec.Body.String())
	}
	if err := d.pool.QueryRow(t.Context(), `SELECT "contentType", width, height, bytes FROM buzz_page_image WHERE id <> $1`, id).
		Scan(&ctype, &width, &height, &b64); err != nil {
		t.Fatal(err)
	}
	pngBytes := withBytes(t, storedPhoto{}, b64).bytes
	if ctype != "image/png" || width != 64 || height != 48 {
		t.Errorf("png row: %s %dx%d", ctype, width, height)
	}
	decoded, err := png.Decode(bytes.NewReader([]byte(pngBytes)))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := decoded.At(60, 10).RGBA(); a != 0 {
		t.Errorf("the transparent half has alpha %d", a)
	}

	// Each upload has its audit row, with the file name the officer chose.
	var actor, label, targetType string
	if err := d.pool.QueryRow(t.Context(), `SELECT "actorId", "targetLabel", "targetType" FROM buzz_audit_log WHERE action = 'page.upload_image' AND "targetId" = $1`, id).
		Scan(&actor, &label, &targetType); err != nil || actor != "boss" || label != "Team photo.jpg" || targetType != "page" {
		t.Errorf("audit row = %q %q %q, err %v", actor, label, targetType, err)
	}
	if n := d.count(t, `SELECT count(*) FROM buzz_audit_log WHERE action = 'page.upload_image'`); n != 2 {
		t.Errorf("%d audit rows, want 2", n)
	}
}

// A NUL in the file name (a filename* of %00) is dropped: Postgres refuses it in the audit
// row's label, which would fail the upload after its token is spent.
func TestPageImageRouteDropsANULFromTheFileName(t *testing.T) {
	d := newUploadRoutes(t)
	boss := d.session(t, "boss", "ADMIN", time.Hour)
	rec := d.send(t, boss, pageImagePath, "a\x00b.jpg", "image/jpeg", testImage(t, "phone_orientation6.jpg"))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var label string
	if err := d.pool.QueryRow(t.Context(), `SELECT "targetLabel" FROM buzz_audit_log WHERE action = 'page.upload_image'`).Scan(&label); err != nil || label != "ab.jpg" {
		t.Errorf("audit label = %q, err %v, want ab.jpg", label, err)
	}
}

func TestPageImageRouteIsForOfficersOnThisSiteAndCountsBeforeTheForm(t *testing.T) {
	d := newUploadRoutes(t)
	ada := d.session(t, "ada", "MEMBER", time.Hour)
	boss := d.session(t, "boss", "ADMIN", time.Hour)
	photo := testImage(t, "phone_orientation6.jpg")
	tokens := func() int {
		return d.count(t, `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = 'page-image:boss'`)
	}

	wantError(t, "signed out", d.send(t, "", pageImagePath, "a.jpg", "image/jpeg", photo), http.StatusUnauthorized, "Sign in to upload an image.")
	wantError(t, "a member", d.send(t, ada, pageImagePath, "a.jpg", "image/jpeg", photo), http.StatusForbidden, "Only officers can upload page images.")
	wantError(t, "another site", d.send(t, boss, pageImagePath, "a.jpg", "image/jpeg", photo, "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.test"), http.StatusForbidden, "Forbidden origin")
	if n := d.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
		t.Fatalf("refusals before the token spent %d", n)
	}

	noFile, noFileType := encodeForm(t, text("note", "hi"))
	wantError(t, "no file", d.as(t, boss, formRequest(t, http.MethodPost, pageImagePath, noFile, noFileType)), http.StatusBadRequest, "Choose an image to upload.")
	wantError(t, "a GIF said to be a JPEG", d.send(t, boss, pageImagePath, "a.jpg", "image/jpeg", []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")), http.StatusBadRequest, "Upload a JPEG, PNG or WebP image.")
	big := bytes.Repeat([]byte{0xff}, imageproc.MaxUploadBytes+uploadFormSlack+1)
	wantError(t, "declared too long", d.as(t, boss, withLength(formRequestFor(t, pageImagePath, []byte("x")), int64(len(big)))), http.StatusRequestEntityTooLarge, imageTooLarge)
	wantError(t, "a file over 5 MB", d.send(t, boss, pageImagePath, "big.jpg", "image/jpeg", big[:imageproc.MaxUploadBytes+1]), http.StatusBadRequest, imageTooLarge)
	if n := tokens(); n != 3 {
		t.Fatalf("three refused forms spent %d tokens, want 3", n)
	}
	if n := d.count(t, `SELECT count(*) FROM buzz_page_image`); n != 0 {
		t.Fatalf("%d images stored from refusals", n)
	}

	// Twelve a minute, and the sentence is the route's own.
	for i := range 9 {
		if rec := d.send(t, boss, pageImagePath, "a.jpg", "image/jpeg", photo); rec.Code != http.StatusOK {
			t.Fatalf("upload %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	wantError(t, "past the limit", d.send(t, boss, pageImagePath, "a.jpg", "image/jpeg", photo), http.StatusTooManyRequests, "Too many uploads. Try again shortly.")
}
