// ports: tests/integration/page.integration.test.ts (describe "image upload": "is for officers
// only", "limits how fast one officer can upload" as ReserveImageUpload, and the rows and the audit
// row of "scales a wide image to 1600 px, never enlarges, stores a WebP and audits it"). The
// processing with sharp, the 5 MB form limit and GET /page-image/{id} stay in the Next routes and
// their tests.
package page

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

// webp is n bytes that start like a WebP file, which is all the service reads.
func webp(n int) []byte {
	b := make([]byte, n)
	copy(b, "RIFF")
	copy(b[8:], "WEBP")
	return b
}

func upload(name string, data []byte, width, height int32) *buzzv1.PageServiceUploadImageRequest {
	return &buzzv1.PageServiceUploadImageRequest{FileName: name, Data: data, Width: width, Height: height}
}

// hits is how many uploads the limiter has counted under key.
func (r rig) hits(t *testing.T, key string) int64 {
	t.Helper()
	var n int64
	if err := r.pool.QueryRow(t.Context(), `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = $1`, key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPageUploadImage(t *testing.T) {
	t.Run("is for officers only", func(t *testing.T) {
		r := newRig(t)
		err := fail(t, r.member.UploadImage, upload("a.webp", webp(100), 1, 1))
		rpctest.Refused(t, "uploadImage", err, connect.CodePermissionDenied, "Officer access required.")
		var n int
		if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_page_image`).Scan(&n); err != nil || n != 0 {
			t.Errorf("a member stored %d images (%v)", n, err)
		}
	})

	t.Run("stores the bytes, their etag and who sent them, and audits it", func(t *testing.T) {
		r := newRig(t)
		data := append(webp(300), []byte("pixels")...)
		name := strings.Repeat("é", 130) + ".png"
		id := do(t, r.officer.UploadImage, upload(name, data, 1600, 600)).Id

		var contentType, bytes, etag, createdBy string
		var size, width, height int
		err := r.pool.QueryRow(t.Context(),
			`SELECT "contentType", "byteSize", width, height, bytes, etag, "createdById" FROM buzz_page_image WHERE id = $1`, id).
			Scan(&contentType, &size, &width, &height, &bytes, &etag, &createdBy)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		if contentType != "image/webp" || size != len(data) || width != 1600 || height != 600 || createdBy != "officer" ||
			etag != hex.EncodeToString(sum[:])[:32] || bytes != base64.StdEncoding.EncodeToString(data) {
			t.Errorf("row %s %d %dx%d %s %s", contentType, size, width, height, etag, createdBy)
		}

		rows := r.audit(t, id)
		if len(rows) != 1 {
			t.Fatalf("%d audit rows, want 1", len(rows))
		}
		a := rows[0]
		if a.Action != "page.upload_image" || a.ActorID != "officer" || a.TargetType != "page" ||
			!sameJSON(t, a.After, `{"width":1600,"height":600,"bytes":`+strconv.Itoa(len(data))+`}`) {
			t.Errorf("audit row %+v", a)
		}
		// file.name.slice(0, 120), in UTF-16 units.
		if got := strings.Count(a.Label, "é"); got != 120 {
			t.Errorf("the label keeps %d characters, want 120", got)
		}
	})

	t.Run("refuses a file the table would not hold", func(t *testing.T) {
		r := newRig(t)
		gif := append([]byte("GIF89a"), make([]byte, 20)...)
		for name, tc := range map[string]struct {
			req     *buzzv1.PageServiceUploadImageRequest
			message string
		}{
			"no file":           {upload("a.webp", nil, 1, 1), "Choose an image to upload."},
			"a GIF":             {upload("a.webp", gif, 1, 1), "That image could not be read."},
			"too short to be":   {upload("a.webp", []byte("RIFF"), 1, 1), "That image could not be read."},
			"over 1 MiB":        {upload("a.webp", webp(1<<20+1), 1, 1), "That image is too detailed to store. Try another."},
			"too tall":          {upload("a.webp", webp(100), 20, 10_001), "That image is too tall. Crop it and try again."},
			"wider than 1600":   {upload("a.webp", webp(100), 1601, 10), "That image's size is not allowed."},
			"zero wide":         {upload("a.webp", webp(100), 0, 10), "That image's size is not allowed."},
			"zero high":         {upload("a.webp", webp(100), 10, 0), "That image's size is not allowed."},
			"a negative height": {upload("a.webp", webp(100), 10, -5), "That image's size is not allowed."},
		} {
			err := fail(t, r.officer.UploadImage, tc.req)
			rpctest.Refused(t, name, err, connect.CodeInvalidArgument, tc.message)
		}
		// The limits themselves are fine.
		do(t, r.officer.UploadImage, upload("a.webp", webp(1<<20), 1600, 10_000))
		var n int
		if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_page_image`).Scan(&n); err != nil || n != 1 {
			t.Errorf("%d images stored, want only the one that fit (%v)", n, err)
		}
	})

	t.Run("limits how fast one officer can reserve an upload", func(t *testing.T) {
		r := newRig(t)
		rpctest.FreshMinute(t)
		var codes []connect.Code
		for range 14 {
			_, err := r.officer.ReserveImageUpload(t.Context(), connect.NewRequest(&buzzv1.PageServiceReserveImageUploadRequest{}))
			codes = append(codes, connect.CodeOf(err))
		}
		allowed := 0
		for _, c := range codes {
			if c == 0 {
				allowed++
			}
		}
		if last := codes[len(codes)-1]; last != connect.CodeResourceExhausted || allowed > 12 {
			t.Errorf("codes %v: allowed %d, last %v; want at most 12 and then resource_exhausted", codes, allowed, last)
		}
		// Every call counts, the refused ones too, under the key the route used.
		if hits := r.hits(t, "page-image:officer"); hits != 14 {
			t.Errorf("%d hits under the route's key, want 14", hits)
		}
		err := fail(t, r.officer.ReserveImageUpload, &buzzv1.PageServiceReserveImageUploadRequest{})
		rpctest.Refused(t, "reserve", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	})

	t.Run("takes no token, so a reserved upload costs one", func(t *testing.T) {
		r := newRig(t)
		do(t, r.officer.ReserveImageUpload, &buzzv1.PageServiceReserveImageUploadRequest{})
		for range 3 {
			do(t, r.officer.UploadImage, upload("a.webp", webp(100), 1, 1))
		}
		if hits := r.hits(t, "page-image:officer"); hits != 1 {
			t.Errorf("%d hits after a reserve and three uploads, want 1", hits)
		}
	})
	t.Run("says so when the table is not there yet", func(t *testing.T) {
		r := newRig(t)
		r.exec(t, `DROP TABLE buzz_page_image`)
		err := fail(t, r.officer.UploadImage, upload("a.webp", webp(100), 1, 1))
		rpctest.Refused(t, "uploadImage", err, connect.CodeUnavailable, "Image uploads are not ready yet.")
	})
}
