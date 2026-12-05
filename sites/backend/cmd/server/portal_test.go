// ports: tests/web/upload-routes.test.ts (sameOriginRejection, the session and officer
// checks of the routes, and goFailure)
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/gin-gonic/gin"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/resume"
)

const testSessionCookie = "authjs.session-token"

// cookieCallers names the caller by the value of the session cookie: a stand-in
// for (*auth.Sessions).FromRequest, so the middleware is tested without a database.
func cookieCallers(r *http.Request) (*rpc.Caller, error) {
	c, err := r.Cookie(testSessionCookie)
	if err != nil {
		return nil, nil //nolint:nilerr // no cookie is an anonymous request
	}
	switch c.Value {
	case "member":
		return &rpc.Caller{ID: "ada", Email: "ada@gatech.edu", Role: "MEMBER"}, nil
	case "officer":
		return &rpc.Caller{ID: "boss", Email: "boss@gatech.edu", Role: "ADMIN"}, nil
	case "super":
		return &rpc.Caller{ID: "root", Email: "root@gatech.edu", Role: "SUPER_ADMIN"}, nil
	case "odd":
		return &rpc.Caller{ID: "odd", Email: "odd@gatech.edu", Role: "GUEST"}, nil
	case "broken":
		return nil, errors.New("auth: session lookup: dial tcp 10.0.0.9:5432: connection refused")
	case "slow":
		return nil, fmt.Errorf("auth: session lookup: %w", context.DeadlineExceeded)
	}
	return nil, nil
}

// serve runs req through engine.
func serve(engine http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

// routeRequest is a request a browser would send: from this site, with the
// cookie value cookie (none when empty). A header is a key, value pair.
func routeRequest(t *testing.T, method, path, cookie string, headers ...string) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, http.NoBody)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: testSessionCookie, Value: cookie}) //nolint:gosec // G124: a request cookie of a test.
	}
	if len(headers)%2 != 0 {
		t.Fatalf("headers are key, value pairs, got %d strings", len(headers))
	}
	for i := 0; i < len(headers); i += 2 {
		key, value := headers[i], headers[i+1] //nolint:gosec // G602: the count is even, checked above.
		if value == "" {
			req.Header.Del(key)
			continue
		}
		req.Header.Set(key, value)
	}
	return req
}

// wantError fails unless rec is the status with exactly {"error": message}, as JSON.
func wantError(t *testing.T, what string, rec *httptest.ResponseRecorder, status int, message string) {
	t.Helper()
	want := `{"error":` + mustJSON(t, message) + `}`
	if rec.Code != status || rec.Body.String() != want || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("%s: got %d %q (%s), want %d %s", what, rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"), status, want)
	}
}

func mustJSON(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// guarded is a route behind chain whose handler answers 200 and who it ran for.
func guarded(t *testing.T, method string, chain ...gin.HandlerFunc) *gin.Engine {
	t.Helper()
	engine := newEngine(build{}, nil)
	engine.Handle(method, "/x", append(chain, func(c *gin.Context) {
		caller, err := rpc.CallerFrom(c.Request.Context())
		if err != nil {
			t.Errorf("the handler ran with no caller in its context: %v", err)
		}
		c.String(http.StatusOK, "ran for "+caller.ID)
	})...)
	return engine
}

// sameOrigin is sameOriginRejection of the former app/api/_lib/http.ts: every
// branch of it, and the host Vercel forwards in place of the one the service has.
func TestSameOrigin(t *testing.T) {
	const origin = "https://buzz.test"
	forwarded := []string{"X-Forwarded-Host", "buzz.test", "X-Forwarded-Proto", "https"}
	for name, tc := range map[string]struct {
		headers []string
		want    int
		message string
	}{
		"a page of this site":                     {[]string{"Sec-Fetch-Site", "same-origin"}, 200, ""},
		"a typed address":                         {[]string{"Sec-Fetch-Site", "none"}, 200, ""},
		"a typed address, whatever Origin says":   {[]string{"Sec-Fetch-Site", "none", "Origin", "https://evil.test"}, 200, ""},
		"another site":                            {[]string{"Sec-Fetch-Site", "cross-site", "Origin", "https://evil.test"}, 403, "Forbidden origin"},
		"another site with no Origin":             {[]string{"Sec-Fetch-Site", "cross-site"}, 403, "Origin required"},
		"a sibling site with no Origin":           {[]string{"Sec-Fetch-Site", "same-site"}, 403, "Origin required"},
		"cross-site, but with this site's Origin": {append([]string{"Sec-Fetch-Site", "cross-site", "Origin", origin}, forwarded...), 200, ""},
		"no fetch metadata, no Origin":            {[]string{"Sec-Fetch-Site", ""}, 200, ""},
		"no fetch metadata, another Origin":       {[]string{"Sec-Fetch-Site", "", "Origin", "https://evil.test"}, 403, "Forbidden origin"},
		"no fetch metadata, this Origin":          {append([]string{"Sec-Fetch-Site", "", "Origin", origin}, forwarded...), 200, ""},
		"an Origin of null":                       {append([]string{"Sec-Fetch-Site", "", "Origin", "null"}, forwarded...), 403, "Forbidden origin"},
		"this host over http":                     {append([]string{"Sec-Fetch-Site", "", "Origin", "http://buzz.test"}, forwarded...), 403, "Forbidden origin"},
		"this host on another port":               {append([]string{"Sec-Fetch-Site", "", "Origin", "https://buzz.test:8443"}, forwarded...), 403, "Forbidden origin"},
		"a forwarded host of two values":          {[]string{"Sec-Fetch-Site", "", "Origin", origin, "X-Forwarded-Host", "buzz.test, evil.test", "X-Forwarded-Proto", "https"}, 403, "Forbidden origin"},
		"the forwarded host in capitals":          {[]string{"Sec-Fetch-Site", "", "Origin", origin, "X-Forwarded-Host", "BUZZ.test", "X-Forwarded-Proto", "https"}, 200, ""},
		"the host the service has, over http":     {[]string{"Sec-Fetch-Site", "", "Origin", "http://example.com"}, 200, ""},
		"the forwarded host wins over the host":   {[]string{"Sec-Fetch-Site", "", "Origin", "http://example.com", "X-Forwarded-Host", "buzz.test"}, 403, "Forbidden origin"},
	} {
		req := routeRequest(t, http.MethodPost, "/x", "member", tc.headers...)
		rec := serve(guarded(t, http.MethodPost, sameOrigin, session(cookieCallers, "Sign in.")), req)
		if tc.want == http.StatusOK {
			if rec.Code != http.StatusOK || rec.Body.String() != "ran for ada" {
				t.Errorf("%s: got %d %q, want the handler to run", name, rec.Code, rec.Body.String())
			}
			continue
		}
		wantError(t, name, rec, tc.want, tc.message)
	}
}

// A request that fails the origin check never reaches the session lookup, as in the
// web: a signed-out cross-site request is a 403, not a 401.
func TestSameOriginComesBeforeTheSession(t *testing.T) {
	engine := guarded(t, http.MethodPost, sameOrigin, session(cookieCallers, "Sign in."))
	req := routeRequest(t, http.MethodPost, "/x", "", "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.test")
	wantError(t, "signed out, cross-site", serve(engine, req), http.StatusForbidden, "Forbidden origin")
}

func TestSessionRefusesTheSignedOutWithTheRoutesOwnSentence(t *testing.T) {
	engine := guarded(t, http.MethodGet, session(cookieCallers, "Sign in to download your resume."))
	for name, cookie := range map[string]string{"no cookie": "", "an unknown session": "who"} {
		wantError(t, name, serve(engine, routeRequest(t, http.MethodGet, "/x", cookie)), http.StatusUnauthorized, "Sign in to download your resume.")
	}

	// With no database there is no way to tell who anyone is.
	none := guarded(t, http.MethodGet, session(nil, "Sign in."))
	wantError(t, "no database", serve(none, routeRequest(t, http.MethodGet, "/x", "member")), http.StatusUnauthorized, "Sign in.")

	got := serve(guarded(t, http.MethodGet, session(cookieCallers, "Sign in.")), routeRequest(t, http.MethodGet, "/x", "member"))
	if got.Code != http.StatusOK || got.Body.String() != "ran for ada" {
		t.Errorf("a member: got %d %q, want the handler to run for ada", got.Code, got.Body.String())
	}
}

// A role no access level names is refused as a member method refuses it, a
// failed lookup is a fault that says no more, and one that ran out of time is a 503.
func TestSessionFaults(t *testing.T) {
	engine := guarded(t, http.MethodGet, session(cookieCallers, "Sign in."))
	wantError(t, "a role that is none of ours", serve(engine, routeRequest(t, http.MethodGet, "/x", "odd")), http.StatusForbidden, "Member access required.")
	broken := serve(engine, routeRequest(t, http.MethodGet, "/x", "broken"))
	wantError(t, "a lookup that failed", broken, http.StatusInternalServerError, "Something went wrong.")
	if strings.Contains(broken.Body.String(), "10.0.0.9") {
		t.Errorf("the body names the database host: %s", broken.Body.String())
	}
	wantError(t, "a lookup that ran out of time", serve(engine, routeRequest(t, http.MethodGet, "/x", "slow")), http.StatusServiceUnavailable, "The service is unavailable. Try again shortly.")
}

func TestOfficerNeedsAnAdmin(t *testing.T) {
	engine := guarded(t, http.MethodGet, session(cookieCallers, "Sign in required."), officer)
	wantError(t, "a member", serve(engine, routeRequest(t, http.MethodGet, "/x", "member")), http.StatusForbidden, "Officer access required.")
	wantError(t, "signed out", serve(engine, routeRequest(t, http.MethodGet, "/x", "")), http.StatusUnauthorized, "Sign in required.")
	for who, cookie := range map[string]string{"an admin": "officer", "a super admin": "super"} {
		if rec := serve(engine, routeRequest(t, http.MethodGet, "/x", cookie)); rec.Code != http.StatusOK {
			t.Errorf("%s: got %d %q, want the handler to run", who, rec.Code, rec.Body.String())
		}
	}

	// Without session in front of it there is no caller, and nothing runs.
	alone := guarded(t, http.MethodGet, officer)
	if rec := serve(alone, routeRequest(t, http.MethodGet, "/x", "officer")); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "ran for") {
		t.Errorf("officer without session: got %d %q, want a 500 and no run", rec.Code, rec.Body.String())
	}
}

// webHeader is a header value next.config.ts sends on every route the web serves,
// so the Go routes that replaced its handlers cannot drift from it.
func webHeader(t *testing.T, key string) string {
	t.Helper()
	src, err := os.ReadFile("../../../../sites/web/next.config.ts") //nolint:gosec // G304: a fixed path of this repository.
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)key:\s*"` + regexp.QuoteMeta(key) + `",\s*value:\s*"([^"]+)"`).FindSubmatch(src)
	if m == nil {
		t.Fatalf("next.config.ts has no %s header", key)
	}
	return string(m[1])
}

func TestResponsesCarryTheHeadersOfTheWeb(t *testing.T) {
	want := map[string]string{
		"X-Content-Type-Options": webHeader(t, "X-Content-Type-Options"),
		"X-Frame-Options":        webHeader(t, "X-Frame-Options"),
		"Referrer-Policy":        webHeader(t, "Referrer-Policy"),
		"Permissions-Policy":     webHeader(t, "Permissions-Policy"),
		// Stricter than the web's: an answer here loads nothing, and it is not
		// framed, which the web's policy says too (csp.ts).
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
	}
	csp, err := os.ReadFile("../../../../sites/web/csp.ts") //nolint:gosec // G304: a fixed path of this repository.
	if err != nil || !strings.Contains(string(csp), `"frame-ancestors 'none'"`) {
		t.Fatalf("the web's policy no longer sets frame-ancestors 'none' (%v): this one must follow it", err)
	}

	// cache is what Cache-Control must be: a route that serves a file sets its own.
	check := func(what, cache string, h http.Header) {
		t.Helper()
		if got := h.Values("Cache-Control"); len(got) != 1 || got[0] != cache {
			t.Errorf("%s: Cache-Control = %q, want %q", what, got, cache)
		}
		for key, value := range want {
			if got := h.Values(key); len(got) != 1 || got[0] != value {
				t.Errorf("%s: %s = %q, want %q", what, key, got, value)
			}
		}
	}

	engine := guarded(t, http.MethodGet, privateResponse, session(cookieCallers, "Sign in."))
	for who, cookie := range map[string]string{"served": "member", "refused": ""} {
		check(who, "no-store", serve(engine, routeRequest(t, http.MethodGet, "/x", cookie)).Header())
	}

	file1 := func() (*buzzv1.ResumeServiceDownloadResponse, error) {
		return &buzzv1.ResumeServiceDownloadResponse{FileName: "cv.pdf", Data: []byte("%PDF-1")}, nil
	}
	svc := &fakeResume{
		upload:   saved("cv.pdf", 25),
		download: file1,
		downloadMember: func(string) (*buzzv1.ResumeServiceDownloadMemberResponse, error) {
			return &buzzv1.ResumeServiceDownloadMemberResponse{FileName: "cv.pdf", Data: []byte("%PDF-1")}, nil
		},
	}
	routes := resumeRoutes(svc)
	form, ctype := encodeForm(t, file("cv.pdf", "application/pdf", pdf(25)))
	officerPath := "/api/portal/admin/members/m2/resume"
	check("an upload", "no-store", serve(routes, uploadRequest(t, form, ctype, "member")).Header())
	check("an upload refused", "no-store", serve(routes, uploadRequest(t, form, ctype, "")).Header())
	check("a download", "private, no-store", serve(routes, routeRequest(t, http.MethodGet, resumePath, "member")).Header())
	check("a download refused", "no-store", serve(routes, routeRequest(t, http.MethodGet, resumePath, "")).Header())
	check("an officer's download", "private, no-store", serve(routes, routeRequest(t, http.MethodGet, officerPath, "officer")).Header())
	check("an officer's download refused", "no-store", serve(routes, routeRequest(t, http.MethodGet, officerPath, "member")).Header())
}

// fail gives the statuses and words of the web's goFailure: Go's sentence only
// where it is written for the member, and no cause for a fault.
func TestFailAnswersAsGoFailureDid(t *testing.T) {
	const unavailable = "The service is unavailable. Try again shortly."
	for name, tc := range map[string]struct {
		err     error
		status  int
		message string
	}{
		"a refused file":                  {rpc.Refuse(connect.CodeInvalidArgument, "Upload a PDF."), 400, "Upload a PDF."},
		"a seat that is not theirs":       {rpc.Refuse(connect.CodePermissionDenied, "Officer access required."), 403, "Officer access required."},
		"nothing found":                   {rpc.Refuse(connect.CodeNotFound, "Resume not found."), 404, "Resume not found."},
		"a limit":                         {rpc.Refuse(connect.CodeResourceExhausted, "slow down"), 429, "Too many requests. Try again shortly."},
		"a table that is not there":       {rpc.Refuse(connect.CodeUnavailable, resume.NotReady), 503, resume.NotReady},
		"another service not ready":       {rpc.Refuse(connect.CodeUnavailable, "host 10.0.0.9 is down"), 503, unavailable},
		"a call that ran out of time":     {fmt.Errorf("x: %w", context.DeadlineExceeded), 503, unavailable},
		"a caller that went away":         {context.Canceled, 503, unavailable},
		"an error of the driver":          {errors.New("pq: password for 10.0.0.9 failed"), 500, "Something went wrong."},
		"a code with no sentence of ours": {connect.NewError(connect.CodeNotFound, errors.New("sql: no rows in buzz_resume")), 404, "Request failed."},
		"an internal error":               {connect.NewError(connect.CodeInternal, errors.New("audit failed")), 500, "Something went wrong."},
		"an unknown one":                  {connect.NewError(connect.CodeUnknown, errors.New("boom")), 500, "Something went wrong."},
	} {
		engine := newEngine(build{}, nil)
		engine.GET("/x", func(c *gin.Context) { fail(c, tc.err) })
		rec := serve(engine, routeRequest(t, http.MethodGet, "/x", ""))
		wantError(t, name, rec, tc.status, tc.message)
		if strings.Contains(rec.Body.String(), "10.0.0.9") || strings.Contains(rec.Body.String(), "buzz_resume") {
			t.Errorf("%s: the body leaks the cause: %s", name, rec.Body.String())
		}
	}
}
