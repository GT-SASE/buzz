// ports: tests/web/upload-routes.test.ts (the resume cases), tests/web/resume-headers.test.ts
// (the headers are internal/rpc/resume/headers_test.go)
package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/gin-gonic/gin"
	"google.golang.org/protobuf/types/known/timestamppb"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/resume"
)

// fakeResume answers what a test sets, and records what it was asked and for whom.
type fakeResume struct {
	upload         func(*buzzv1.ResumeServiceUploadRequest) (*buzzv1.ResumeServiceUploadResponse, error)
	download       func() (*buzzv1.ResumeServiceDownloadResponse, error)
	downloadMember func(id string) (*buzzv1.ResumeServiceDownloadMemberResponse, error)

	calls   []string // "Upload", "Download", "DownloadMember <id>"
	callers []string // the caller each call's context carried
}

func (f *fakeResume) record(ctx context.Context, call string) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		caller.ID = "no caller"
	}
	f.calls, f.callers = append(f.calls, call), append(f.callers, caller.ID)
}

func (f *fakeResume) Upload(ctx context.Context, req *connect.Request[buzzv1.ResumeServiceUploadRequest]) (*connect.Response[buzzv1.ResumeServiceUploadResponse], error) {
	f.record(ctx, "Upload")
	res, err := f.upload(req.Msg)
	return connect.NewResponse(res), err
}

func (f *fakeResume) Download(ctx context.Context, _ *connect.Request[buzzv1.ResumeServiceDownloadRequest]) (*connect.Response[buzzv1.ResumeServiceDownloadResponse], error) {
	f.record(ctx, "Download")
	res, err := f.download()
	return connect.NewResponse(res), err
}

func (f *fakeResume) DownloadMember(ctx context.Context, req *connect.Request[buzzv1.ResumeServiceDownloadMemberRequest]) (*connect.Response[buzzv1.ResumeServiceDownloadMemberResponse], error) {
	f.record(ctx, "DownloadMember "+req.Msg.MemberId)
	res, err := f.downloadMember(req.Msg.MemberId)
	return connect.NewResponse(res), err
}

func resumeRoutes(svc resumeService) *gin.Engine {
	engine := newEngine(build{}, nil)
	mountResume(engine, svc, cookieCallers)
	return engine
}

// savedAt is the answer of an upload that worked.
func saved(name string, size int32) func(*buzzv1.ResumeServiceUploadRequest) (*buzzv1.ResumeServiceUploadResponse, error) {
	return func(*buzzv1.ResumeServiceUploadRequest) (*buzzv1.ResumeServiceUploadResponse, error) {
		return &buzzv1.ResumeServiceUploadResponse{FileName: name, ByteSize: size, UploadedAt: timestamppb.New(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))}, nil
	}
}

// entry is one part of a form: a text field, or a file when filename is set.
type entry struct {
	name     string
	filename *string
	ctype    string
	data     []byte
}

func file(filename, ctype string, data []byte) entry {
	return entry{name: "file", filename: &filename, ctype: ctype, data: data}
}

func text(name, value string) entry { return entry{name: name, data: []byte(value)} }

func encodeForm(t *testing.T, entries ...entry) (body []byte, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	for _, e := range entries {
		params := map[string]string{"name": e.name}
		if e.filename != nil {
			params["filename"] = *e.filename
		}
		h := textproto.MIMEHeader{"Content-Disposition": {mime.FormatMediaType("form-data", params)}}
		if e.ctype != "" {
			h.Set("Content-Type", e.ctype)
		}
		part, err := form.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), form.FormDataContentType()
}

// pdf is a file of size bytes that starts like one.
func pdf(size int) []byte { return append([]byte("%PDF-"), make([]byte, size-5)...) }

// uploadRequest is what a browser posts for a form: its type and its length.
func uploadRequest(t *testing.T, body []byte, contentType, cookie string, headers ...string) *http.Request {
	t.Helper()
	req := routeRequest(t, http.MethodPost, resumePath, cookie, append([]string{"Content-Type", contentType, "Content-Length", strconv.Itoa(len(body))}, headers...)...)
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	return req
}

// withLength is req as a server that read "Content-Length: n" hands it over.
func withLength(req *http.Request, n int64) *http.Request {
	req.Header.Set("Content-Length", strconv.FormatInt(n, 10))
	req.ContentLength = n
	return req
}

// chunked is req as a server hands over a body that has no length: net/http drops
// the header and sets ContentLength to -1.
func chunked(req *http.Request) *http.Request {
	req.Header.Del("Content-Length")
	req.ContentLength = -1
	return req
}

func TestUploadSendsTheFileToTheServiceAsTheMember(t *testing.T) {
	svc := &fakeResume{upload: saved("cv.pdf", 25)}
	body, ctype := encodeForm(t, text("note", "hi"), file("cv.pdf", "application/pdf", pdf(25)))

	rec := serve(resumeRoutes(svc), uploadRequest(t, body, ctype, "member"))

	if rec.Code != http.StatusOK || rec.Body.String() != `{"fileName":"cv.pdf","byteSize":25,"uploadedAt":"2026-12-01T10:00:00.000Z"}` {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content-type = %q", ct)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("cache-control = %q", rec.Header().Get("Cache-Control"))
	}
	if len(svc.calls) != 1 || svc.callers[0] != "ada" {
		t.Errorf("the service was called %v for %v, want one call for ada", svc.calls, svc.callers)
	}
}

// The service sees what the browser sent: the name, the type the file part
// carried, and the bytes; and JavaScript's toISOString cuts to the millisecond.
func TestUploadPassesTheFilePartAsItWasSent(t *testing.T) {
	var got *buzzv1.ResumeServiceUploadRequest
	svc := &fakeResume{upload: func(req *buzzv1.ResumeServiceUploadRequest) (*buzzv1.ResumeServiceUploadResponse, error) {
		got = req
		return &buzzv1.ResumeServiceUploadResponse{FileName: "a.pdf", ByteSize: 7, UploadedAt: timestamppb.New(time.Date(2026, 1, 2, 3, 4, 5, 987_999_999, time.UTC))}, nil
	}}
	data := append([]byte("%PDF-1"), '\r', '\n', 0)
	for name, tc := range map[string]struct {
		entries            []entry
		wantName, wantType string
		wantData           []byte
	}{
		"a plain file":                 {[]entry{file("a.pdf", "application/pdf", data)}, "a.pdf", "application/pdf", data},
		"a part with no type":          {[]entry{file("a.pdf", "", data)}, "a.pdf", "", data},
		"a file after other fields":    {[]entry{text("a", "1"), text("b", "2"), file("a.pdf", "application/pdf", data)}, "a.pdf", "application/pdf", data},
		"the first of two files":       {[]entry{file("first.pdf", "", data), file("second.pdf", "", []byte("x"))}, "first.pdf", "", data},
		"a file with no name":          {[]entry{file("", "application/pdf", data)}, "", "application/pdf", data},
		"a path in the name":           {[]entry{file(`C:\Users\ada\cv.pdf`, "application/pdf", data)}, `C:\Users\ada\cv.pdf`, "application/pdf", data},
		"a name that is not UTF-8":     {[]entry{file("cv\xff.pdf", "application/pdf", data)}, "cv\uFFFD.pdf", "application/pdf", data},
		"a type that is not UTF-8":     {[]entry{file("a.pdf", "x/\xff", data)}, "a.pdf", "x/\uFFFD", data},
		"a file part holding no bytes": {[]entry{file("a.pdf", "application/pdf", nil)}, "a.pdf", "application/pdf", nil},
	} {
		got = nil
		body, ctype := encodeForm(t, tc.entries...)
		rec := serve(resumeRoutes(svc), uploadRequest(t, body, ctype, "member"))
		if rec.Code != http.StatusOK || got == nil {
			t.Errorf("%s: got %d %s, want the service called", name, rec.Code, rec.Body.String())
			continue
		}
		if got.FileName != tc.wantName || got.ContentType != tc.wantType || !bytes.Equal(got.Data, tc.wantData) {
			t.Errorf("%s: the service got %q %q %q, want %q %q %q", name, got.FileName, got.ContentType, got.Data, tc.wantName, tc.wantType, tc.wantData)
		}
		if !strings.Contains(rec.Body.String(), `"uploadedAt":"2026-01-02T03:04:05.987Z"`) {
			t.Errorf("%s: %s, want the time cut to the millisecond", name, rec.Body.String())
		}
	}
}

func TestUploadRefusesBeforeTheServiceIsAsked(t *testing.T) {
	svc := &fakeResume{}
	routes := resumeRoutes(svc)
	form, ctype := encodeForm(t, file("cv.pdf", "application/pdf", pdf(20)))
	tooBig := resume.MaxBytes + uploadFormSlack + 1

	t.Run("from another site, and signed out", func(t *testing.T) {
		cross := uploadRequest(t, form, ctype, "member", "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.test")
		wantError(t, "cross-site", serve(routes, cross), http.StatusForbidden, "Forbidden origin")
		wantError(t, "signed out", serve(routes, uploadRequest(t, form, ctype, "")), http.StatusUnauthorized, "Sign in to upload a resume.")
	})

	t.Run("a length well over the limit, before the body is read", func(t *testing.T) {
		req := withLength(uploadRequest(t, form, ctype, "member"), int64(tooBig))
		req.Body = io.NopCloser(readFails{t})
		wantError(t, "over", serve(routes, req), http.StatusRequestEntityTooLarge, resume.TooLarge)

		// The most it lets through is a file of the limit and the form around it.
		allowed := resumeRoutes(&fakeResume{upload: saved("cv.pdf", 25)})
		req = withLength(uploadRequest(t, form, ctype, "member"), int64(tooBig-1))
		if rec := serve(allowed, req); rec.Code != http.StatusOK {
			t.Errorf("a length of limit and slack: got %d %s, want it read", rec.Code, rec.Body.String())
		}
	})

	t.Run("a form with no file", func(t *testing.T) {
		const choose = "Choose a PDF to upload."
		empty, emptyType := encodeForm(t)
		onlyText, textType := encodeForm(t, text("note", "hi"))
		stringFirst, stringType := encodeForm(t, text("file", "not a file"), file("cv.pdf", "application/pdf", pdf(20)))
		otherName, otherType := encodeForm(t, entry{name: "resume", filename: ptr("cv.pdf"), data: pdf(20)})
		noTerminator := form[:len(form)-len("--\r\n")]
		cutInTheBoundary := form[:len(form)-len("--\r\n")-1]
		for name, tc := range map[string]struct {
			body  []byte
			ctype string
		}{
			"an empty form":                    {empty, emptyType},
			"only text":                        {onlyText, textType},
			"the file entry is a string first": {stringFirst, stringType},
			"a file under another name":        {otherName, otherType},
			"no body at all":                   {nil, ctype},
			"not a form":                       {[]byte(`{"file":"x"}`), "application/json"},
			"no type":                          {form, ""},
			"a form with no boundary":          {form, "multipart/form-data"},
			"a form with another subtype":      {form, strings.Replace(ctype, "form-data", "mixed", 1)},
			"a form with no closing --":        {noTerminator, ctype},
			"a form cut inside its boundary":   {cutInTheBoundary, ctype},
			"garbage under the boundary":       {[]byte("hello"), ctype},
		} {
			wantError(t, name, serve(routes, uploadRequest(t, tc.body, tc.ctype, "member")), http.StatusBadRequest, choose)
		}
	})

	t.Run("a file over the limit", func(t *testing.T) {
		big, bigType := encodeForm(t, file("cv.pdf", "application/pdf", pdf(resume.MaxBytes+1)))
		wantError(t, "one byte over", serve(routes, uploadRequest(t, big, bigType, "member")), http.StatusBadRequest, resume.TooLarge)
	})

	if len(svc.calls) != 0 {
		t.Errorf("the service was called %v: a refused request spends no token", svc.calls)
	}
}

func ptr[T any](v T) *T { return &v }

// readFails is a body the test fails on if the route reads it.
type readFails struct{ t *testing.T }

func (r readFails) Read([]byte) (int, error) {
	r.t.Error("the route read the body")
	return 0, io.ErrUnexpectedEOF
}

// A file of exactly the limit goes through, a body of no known length is read
// like any other, and one that does not end is cut off at the limit with a 413,
// however much it sends. (The web answered 411 to a body with no length; that
// would refuse every upload if a proxy sent the form chunked.)
func TestUploadBodyIsBoundedWhateverItClaims(t *testing.T) {
	svc := &fakeResume{upload: saved("cv.pdf", resume.MaxBytes)}
	routes := resumeRoutes(svc)
	exact, exactType := encodeForm(t, file("cv.pdf", "application/pdf", pdf(resume.MaxBytes)))
	if rec := serve(routes, uploadRequest(t, exact, exactType, "member")); rec.Code != http.StatusOK {
		t.Errorf("a file of the limit: got %d %s", rec.Code, rec.Body.String())
	}
	if rec := serve(routes, chunked(uploadRequest(t, exact, exactType, "member"))); rec.Code != http.StatusOK {
		t.Errorf("a file of the limit, no length: got %d %s, want it read", rec.Code, rec.Body.String())
	}
	small, smallType := encodeForm(t, file("cv.pdf", "application/pdf", pdf(20)))
	if rec := serve(routes, chunked(uploadRequest(t, small, smallType, "member"))); rec.Code != http.StatusOK {
		t.Errorf("a small file, no length: got %d %s, want it read", rec.Code, rec.Body.String())
	}
	if len(svc.calls) != 3 {
		t.Errorf("the service was called %v, want three uploads", svc.calls)
	}

	const boundary = "XBOUNDARYX"
	const opening = "--" + boundary + "\r\nContent-Disposition: form-data; name=\"file\"; filename=\"cv.pdf\"\r\nContent-Type: application/pdf\r\n\r\n"
	const textOpening = "--" + boundary + "\r\nContent-Disposition: form-data; name=\"note\"\r\n\r\n"
	for name, start := range map[string]string{
		"a file that never ends":       opening,
		"a text field that never ends": textOpening,
		"no form at all, only bytes":   "",
	} {
		svc.calls = nil
		req := chunked(uploadRequest(t, nil, "multipart/form-data; boundary="+boundary, "member"))
		counted := &countingReader{r: io.MultiReader(strings.NewReader(start), io.LimitReader(zeros{}, 50<<20))}
		req.Body = io.NopCloser(counted)
		rec := serve(routes, req)
		if start == "" {
			// Bytes that are no part at all are not a form, and are refused
			// without reading to the limit.
			wantError(t, name, rec, http.StatusBadRequest, "Choose a PDF to upload.")
		} else {
			wantError(t, name, rec, http.StatusRequestEntityTooLarge, resume.TooLarge)
		}
		if counted.n > resume.MaxBytes+uploadFormSlack+1 {
			t.Errorf("%s: the route read %d bytes, more than limit and slack", name, counted.n)
		}
		if len(svc.calls) != 0 {
			t.Errorf("%s: the service was called %v", name, svc.calls)
		}
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// The service's refusals reach the member as the web's goFailure gave them.
func TestUploadPassesOnWhatTheServiceSays(t *testing.T) {
	form, ctype := encodeForm(t, file("cv.pdf", "application/pdf", pdf(20)))
	for name, tc := range map[string]struct {
		err     error
		status  int
		message string
	}{
		"the limit":                 {rpc.Refuse(connect.CodeResourceExhausted, "Too many requests. Try again shortly."), 429, "Too many requests. Try again shortly."},
		"a refused file":            {rpc.Refuse(connect.CodeInvalidArgument, "Upload a PDF."), 400, "Upload a PDF."},
		"storage that is not ready": {rpc.Refuse(connect.CodeUnavailable, resume.NotReady), 503, resume.NotReady},
		"a database that is down":   {errors.New("dial tcp 10.0.0.9:5432: connect: connection refused"), 500, "Something went wrong."},
		"a call that took too long": {context.DeadlineExceeded, 503, "The service is unavailable. Try again shortly."},
	} {
		svc := &fakeResume{upload: func(*buzzv1.ResumeServiceUploadRequest) (*buzzv1.ResumeServiceUploadResponse, error) {
			return nil, tc.err
		}}
		rec := serve(resumeRoutes(svc), uploadRequest(t, form, ctype, "member"))
		wantError(t, name, rec, tc.status, tc.message)
		if strings.Contains(rec.Body.String(), "10.0.0.9") {
			t.Errorf("%s: the body names the database host", name)
		}
	}
}

func TestDownloadServesTheFileAsAnAttachmentThatIsNeverCached(t *testing.T) {
	data := []byte("%PDF-1.4 ada")
	svc := &fakeResume{download: func() (*buzzv1.ResumeServiceDownloadResponse, error) {
		return &buzzv1.ResumeServiceDownloadResponse{FileName: "履歴書.pdf", Data: data}, nil
	}}
	routes := resumeRoutes(svc)

	rec := serve(routes, routeRequest(t, http.MethodGet, resumePath, "member"))

	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	want := resume.DownloadHeaders("履歴書.pdf")
	want.Set("Content-Length", strconv.Itoa(len(data)))
	want.Set("X-Frame-Options", "DENY")
	for key, values := range want {
		if got := rec.Header().Values(key); len(got) != 1 || got[0] != values[0] {
			t.Errorf("%s = %q, want %q", key, got, values)
		}
	}
	if svc.callers[0] != "ada" {
		t.Errorf("the service was called for %q, want ada", svc.callers[0])
	}

	// Reading one's own file is not a write: a page of another site may link to it
	// (the browser sends no cookie in the cases that matter), as the web allowed.
	cross := serve(routes, routeRequest(t, http.MethodGet, resumePath, "member", "Sec-Fetch-Site", "cross-site"))
	if cross.Code != http.StatusOK {
		t.Errorf("a cross-site GET: got %d, want the web's behaviour of serving it", cross.Code)
	}

	wantError(t, "signed out", serve(routes, routeRequest(t, http.MethodGet, resumePath, "")), http.StatusUnauthorized, "Sign in to download your resume.")
	for _, method := range []string{http.MethodHead, http.MethodPut, http.MethodDelete} {
		if rec := serve(routes, routeRequest(t, method, resumePath, "member")); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: got %d, want 405", method, rec.Code)
		}
	}
}

func TestDownloadAnswersNotFoundWithTheServicesSentence(t *testing.T) {
	svc := &fakeResume{download: func() (*buzzv1.ResumeServiceDownloadResponse, error) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Resume not found.")
	}}
	rec := serve(resumeRoutes(svc), routeRequest(t, http.MethodGet, resumePath, "member"))
	wantError(t, "no resume", rec, http.StatusNotFound, "Resume not found.")
	if rec.Header().Get("Content-Disposition") != "" {
		t.Errorf("an answer with no file carries download headers: %v", rec.Header())
	}
}

func TestOfficerDownloadIsForOfficersFromThisSite(t *testing.T) {
	svc := &fakeResume{downloadMember: func(string) (*buzzv1.ResumeServiceDownloadMemberResponse, error) {
		return &buzzv1.ResumeServiceDownloadMemberResponse{FileName: "grace.pdf", Data: []byte("%PDF-1.4")}, nil
	}}
	routes := resumeRoutes(svc)
	path := "/api/portal/admin/members/m2/resume"

	wantError(t, "a member", serve(routes, routeRequest(t, http.MethodGet, path, "member")), http.StatusForbidden, "Officer access required.")
	wantError(t, "signed out", serve(routes, routeRequest(t, http.MethodGet, path, "")), http.StatusUnauthorized, "Sign in required.")
	cross := routeRequest(t, http.MethodGet, path, "officer", "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.test")
	wantError(t, "an officer following a link from another site", serve(routes, cross), http.StatusForbidden, "Forbidden origin")
	wantError(t, "a cross-site link, signed out", serve(routes, routeRequest(t, http.MethodGet, path, "", "Sec-Fetch-Site", "cross-site")), http.StatusForbidden, "Origin required")
	if len(svc.calls) != 0 {
		t.Fatalf("the service was called %v for a request that was refused: that would write an audit row", svc.calls)
	}

	for _, c := range [][2]string{{"an admin", "officer"}, {"a super admin", "super"}} {
		who, cookie := c[0], c[1]
		rec := serve(routes, routeRequest(t, http.MethodGet, path, cookie))
		if rec.Code != http.StatusOK || rec.Body.String() != "%PDF-1.4" || !strings.Contains(rec.Header().Get("Content-Disposition"), `filename="grace.pdf"`) {
			t.Errorf("%s: got %d %q %v", who, rec.Code, rec.Body.String(), rec.Header())
		}
	}
	if got, want := strings.Join(svc.calls, "|"), "DownloadMember m2|DownloadMember m2"; got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}
	if got := strings.Join(svc.callers, "|"); got != "boss|root" {
		t.Errorf("callers = %s, want boss|root", got)
	}
}

// Go refuses to serve what it cannot log, and says nothing of why.
func TestOfficerDownloadServesNothingWhenTheServiceFails(t *testing.T) {
	svc := &fakeResume{downloadMember: func(string) (*buzzv1.ResumeServiceDownloadMemberResponse, error) {
		return nil, errors.New("audit: insert failed: dial tcp 10.0.0.9:5432")
	}}
	rec := serve(resumeRoutes(svc), routeRequest(t, http.MethodGet, "/api/portal/admin/members/m2/resume", "officer"))
	wantError(t, "audit failed", rec, http.StatusInternalServerError, "Something went wrong.")
	if rec.Header().Get("Content-Disposition") != "" || strings.Contains(rec.Body.String(), "10.0.0.9") {
		t.Errorf("got %v %s", rec.Header(), rec.Body.String())
	}
}

// An id is sent to the database only when it can be one, and as the browser sent
// it decoded once: the route is matched on the escaped path and the engine hands
// the segment over as it was sent, so a percent sign that was itself encoded
// stays a percent sign (%252F is the three characters %2F, never a slash).
func TestOfficerDownloadReadsTheMemberIDStrictly(t *testing.T) {
	svc := &fakeResume{downloadMember: func(string) (*buzzv1.ResumeServiceDownloadMemberResponse, error) {
		return &buzzv1.ResumeServiceDownloadMemberResponse{FileName: "a.pdf", Data: []byte("%PDF-1")}, nil
	}}
	routes := resumeRoutes(svc)
	id := "f4a1c2e0-7b1d-4c55-9a61-0d3a5e8b9c10"
	for path, want := range map[string]string{
		"/api/portal/admin/members/" + id + "/resume":                       id,
		"/api/portal/admin/members/a%20b/resume":                            "a b",
		"/api/portal/admin/members/%E5%B1%A5/resume":                        "履",
		"/api/portal/admin/members/a+b/resume":                              "a+b",
		"/api/portal/admin/members/%252F/resume":                            "%2F",
		"/api/portal/admin/members/%252e%252e/resume":                       "%2e%2e",
		"/api/portal/admin/members/%2541/resume":                            "%41",
		"/api/portal/admin/members/" + strings.Repeat("x", 255) + "/resume": strings.Repeat("x", 255),
	} {
		svc.calls = nil
		if rec := serve(routes, routeRequest(t, http.MethodGet, path, "officer")); rec.Code != http.StatusOK || len(svc.calls) != 1 || svc.calls[0] != "DownloadMember "+want {
			t.Errorf("%s: got %d, calls %v, want id %q", path, rec.Code, svc.calls, want)
		}
	}

	svc.calls = nil
	for _, bad := range []string{"%00", "a%00b", "%0a", "a%0Db", "%7F", "%FF", "%C3", "%E5%B1", strings.Repeat("x", 256), strings.Repeat("%41", 256)} {
		rec := serve(routes, routeRequest(t, http.MethodGet, "/api/portal/admin/members/"+bad+"/resume", "officer"))
		if rec.Code == http.StatusOK {
			t.Errorf("id %q: served", bad)
		}
		if rec.Code != http.StatusNotFound {
			t.Errorf("id %q: got %d %s, want 404", bad, rec.Code, rec.Body.String())
		}
	}
	// A slash cannot be in an id: the engine does not route one that is encoded.
	for _, bad := range []string{"a%2Fb", "..", "%2e%2e", "."} {
		if rec := serve(routes, routeRequest(t, http.MethodGet, "/api/portal/admin/members/"+bad+"/resume", "officer")); rec.Code != http.StatusNotFound {
			t.Errorf("id %q: got %d, want 404", bad, rec.Code)
		}
	}
	if len(svc.calls) != 0 {
		t.Errorf("the service was asked for %v: a bad id never reaches the database", svc.calls)
	}
}

func TestRoutesAreOnlyTheOnesThatWereMounted(t *testing.T) {
	routes := resumeRoutes(&fakeResume{})
	for path, allow := range map[string]string{
		resumePath:                            "GET, POST",
		"/api/portal/admin/members/m2/resume": "GET",
	} {
		rec := serve(routes, routeRequest(t, http.MethodDelete, path, "member"))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != allow {
			t.Errorf("DELETE %s: got %d (Allow %q), want 405 (Allow %q)", path, rec.Code, rec.Header().Get("Allow"), allow)
		}
	}
	if rec := serve(routes, routeRequest(t, http.MethodGet, "/api/portal/admin/members/m2/resume/", "officer")); rec.Code != http.StatusNotFound {
		t.Errorf("a trailing slash: got %d, want 404", rec.Code)
	}
	if rec := serve(routes, routeRequest(t, http.MethodGet, "/api/portal/admin/members/a/b/resume", "officer")); rec.Code != http.StatusNotFound {
		t.Errorf("two segments for an id: got %d, want 404", rec.Code)
	}
}
