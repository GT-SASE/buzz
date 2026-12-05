package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A form that arrives in two halves with a pause between them: what a slow link
// does to a file.
type slowBody struct {
	ctx    context.Context //nolint:containedctx // the test's own context, to end a pause when the test ends
	first  []byte
	rest   []byte
	pause  time.Duration
	paused bool
}

func (b *slowBody) Read(p []byte) (int, error) {
	if len(b.first) > 0 {
		n := copy(p, b.first)
		b.first = b.first[n:]
		return n, nil
	}
	if !b.paused {
		b.paused = true
		select {
		case <-time.After(b.pause):
		case <-b.ctx.Done():
			return 0, b.ctx.Err()
		}
	}
	if len(b.rest) == 0 {
		return 0, io.EOF
	}
	n := copy(p, b.rest)
	b.rest = b.rest[n:]
	return n, nil
}

// slowUpload posts a form to a real server, whose ReadTimeout and WriteTimeout are
// shorter than the form takes, and whose upload deadline is the one set here.
func slowUpload(t *testing.T, pause time.Duration) (int, string, *fakeResume) {
	t.Helper()
	const serverTimeout = 300 * time.Millisecond
	old := uploadReadTimeout
	uploadReadTimeout = 1500 * time.Millisecond
	t.Cleanup(func() { uploadReadTimeout = old })

	svc := &fakeResume{upload: saved("cv.pdf", 20)}
	srv := httptest.NewUnstartedServer(resumeRoutes(svc))
	srv.Config.ReadTimeout = serverTimeout
	srv.Config.WriteTimeout = serverTimeout
	srv.Start()
	t.Cleanup(srv.Close)

	form, ctype := encodeForm(t, file("cv.pdf", "application/pdf", pdf(20)))
	half := len(form) / 2
	body := &slowBody{ctx: t.Context(), first: form[:half], rest: form[half:], pause: pause}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+resumePath, body)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = int64(len(form))
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: testSessionCookie, Value: "member"}) //nolint:gosec // G124: a request cookie of a test.
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("no answer: %v", err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(answer), svc
}

// The server's ReadTimeout is for a whole request and would cut a file sent over a
// slow link. A signed-in member's upload moves it out (and the WriteTimeout, which
// runs from the headers too, so the answer can still be written).
func TestASlowUploadIsReadPastTheServersTimeout(t *testing.T) {
	status, answer, svc := slowUpload(t, 800*time.Millisecond)
	if status != http.StatusOK || !strings.Contains(answer, `"fileName":"cv.pdf"`) {
		t.Fatalf("got %d %s, want the upload saved", status, answer)
	}
	if len(svc.calls) != 1 {
		t.Errorf("the service was called %v, want once", svc.calls)
	}
}

// A body that stalls past the upload's own deadline is a timeout, not a form with
// no file, and spends no token.
func TestAStalledUploadIsATimeoutNotABadFile(t *testing.T) {
	status, answer, svc := slowUpload(t, 10*time.Second)
	want := `{"error":"The upload did not finish. Check your connection and try again."}`
	if status != http.StatusRequestTimeout || answer != want {
		t.Fatalf("got %d %s, want 408 %s", status, answer, want)
	}
	if len(svc.calls) != 0 {
		t.Errorf("the service was called %v: a body that did not arrive spends no token", svc.calls)
	}
}

// failingBody is a body that gives some bytes, then fails.
type failingBody struct {
	data []byte
	err  error
}

func (b *failingBody) Read(p []byte) (int, error) {
	if len(b.data) == 0 {
		return 0, b.err
	}
	n := copy(p, b.data)
	b.data = b.data[n:]
	return n, nil
}

func (*failingBody) Close() error { return nil }

// Any failure of the connection while the body is read is the member's connection
// and not their file: the same answer for a timeout, a reset and a body that ended
// before the length it declared.
func TestABodyThatFailsIsATimeoutNotABadFile(t *testing.T) {
	form, ctype := encodeForm(t, file("cv.pdf", "application/pdf", pdf(2000)))
	for name, failure := range map[string]error{
		"a deadline":              context.DeadlineExceeded,
		"a read timeout":          timeoutError{},
		"a reset":                 errors.New("read tcp 10.0.0.1:8080: connection reset by peer"),
		"a body cut short":        io.ErrUnexpectedEOF,
		"a wrapped failure":       errors.Join(errors.New("http: read on closed body"), io.ErrClosedPipe),
		"a failure before a byte": errors.New("broken pipe"),
	} {
		svc := &fakeResume{}
		req := uploadRequest(t, nil, ctype, "member")
		cut := len(form) / 2
		if name == "a failure before a byte" {
			cut = 0
		}
		req.Body = &failingBody{data: bytes.Clone(form[:cut]), err: failure}
		req.ContentLength = int64(len(form))
		req.Header.Set("Content-Length", strconv.Itoa(len(form)))
		rec := serve(resumeRoutes(svc), req)
		wantError(t, name, rec, http.StatusRequestTimeout, "The upload did not finish. Check your connection and try again.")
		if len(svc.calls) != 0 {
			t.Errorf("%s: the service was called %v", name, svc.calls)
		}
	}

	// The same bytes of a form that is cut by its author, and that the connection
	// delivered whole, are still a form with no file.
	svc := &fakeResume{}
	cut := form[:len(form)/2]
	wantError(t, "a form that is cut", serve(resumeRoutes(svc), uploadRequest(t, cut, ctype, "member")), http.StatusBadRequest, "Choose a PDF to upload.")
}

// timeoutError is a net.Error that says it timed out, as a read past a deadline does.
type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

// The time to read the form and the service's call together fit in the least a
// maxDuration of the backend may be (tests/repo/deploy.test.ts keeps it at 60 s or
// more).
func TestUploadFitsTheLeastMaxDuration(t *testing.T) {
	if got := uploadReadTimeout + callTimeout; got > 60*time.Second {
		t.Errorf("uploadReadTimeout + callTimeout = %v, over the 60 s a maxDuration may be", got)
	}
}
