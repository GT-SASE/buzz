package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/gin-gonic/gin"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/resume"
)

// The routes a signed-in browser calls itself, with no Next app between (the
// upload and download routes that were route handlers of the web): the session
// is the Auth.js cookie, which Sessions.FromRequest reads, and a route calls a
// service directly with that caller in the context. What the Connect Mux does
// for a call is done here instead, and in this order: privateResponse, sameOrigin
// (a write, or a read that writes an audit row), session (the access level of a
// member), officer (the level of an officer), then the route, whose service call
// has callTimeout and whose error goes through fail.

// callTimeout is how long a route waits for one call of the database, session
// lookup included: the 15 s the web gave a call to Go (CALL_TIMEOUT_MS). A route
// does not count the time its body takes to arrive.
const callTimeout = 15 * time.Second

// authenticateRequest is who a request is from, by its session cookie:
// (*auth.Sessions).FromRequest. A nil caller is anonymous.
type authenticateRequest func(*http.Request) (*rpc.Caller, error)

// The response headers next.config.ts sent on every route the web served, which
// these routes were before they moved, and TestResponsesCarryTheHeadersOfTheWeb
// reads from there: Referrer-Policy and Permissions-Policy as the web has them. The
// CSP is stricter than the web's, because an answer here is JSON or a file to
// download and loads nothing.
const (
	referrerPolicy        = "strict-origin-when-cross-origin"
	permissionsPolicy     = "camera=(self), microphone=(), geolocation=()"
	contentSecurityPolicy = "default-src 'none'; frame-ancestors 'none'"
)

// privateResponse marks the answer as one that belongs to its caller, so no cache
// keeps it, and that a browser neither sniffs, frames nor lets load anything. A
// route that serves a file sets its own Cache-Control over this.
func privateResponse(c *gin.Context) {
	h := c.Writer.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", referrerPolicy)
	h.Set("Permissions-Policy", permissionsPolicy)
	h.Set("Content-Security-Policy", contentSecurityPolicy)
}

// writeJSON answers status with v as JSON.
func writeJSON(c *gin.Context, status int, v any) {
	// Every v here is a struct of strings and numbers.
	body, _ := json.Marshal(v)
	c.Data(status, "application/json", body)
}

// refuse answers status with {"error": message}, the body every route gives a
// refusal, and stops the chain.
func refuse(c *gin.Context, status int, message string) {
	c.Abort()
	writeJSON(c, status, struct {
		Error string `json:"error"`
	}{message})
}

// requestOrigin is the origin the browser addressed: the scheme and host Vercel
// forwards (X-Forwarded-Proto and X-Forwarded-Host), else the request's own. A
// header that holds more than one value is not an origin, so nothing equals it.
func requestOrigin(r *http.Request) string {
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	scheme := r.Header.Get("X-Forwarded-Proto")
	if scheme == "" {
		scheme = "http"
		if r.TLS != nil {
			scheme = "https"
		}
	}
	return strings.ToLower(scheme + "://" + host)
}

// sameOrigin refuses a write that another site made, and is sameOriginRejection
// of the web's former app/api/_lib/http.ts. A browser that sends Sec-Fetch-Site
// passes when the request is from this site or from no page at all (a typed
// address). Any other request must carry an Origin that is this site's, and one
// that sends Sec-Fetch-Site and no Origin is refused. One that sends neither is
// no browser that holds a member's cookie in a cross-site request, and passes.
func sameOrigin(c *gin.Context) {
	site := c.GetHeader("Sec-Fetch-Site")
	if site == "same-origin" || site == "none" {
		return
	}
	origin := c.GetHeader("Origin")
	switch {
	case origin == "" && site == "":
		return
	case origin == "":
		refuse(c, http.StatusForbidden, "Origin required")
	case origin != requestOrigin(c.Request):
		refuse(c, http.StatusForbidden, "Forbidden origin")
	}
}

// session requires a signed-in member and puts them in the request's context, as
// the Mux's access check does for a Connect call. Without a session the answer is
// 401 with signIn, the sentence of that route. A role no access level knows is
// refused as a member method refuses it. authenticate is nil when no database is
// configured, and then no request is signed in.
func session(authenticate authenticateRequest, signIn string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var caller *rpc.Caller
		if authenticate != nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), callTimeout)
			defer cancel()
			var err error
			if caller, err = authenticate(c.Request.WithContext(ctx)); err != nil {
				fail(c, err)
				return
			}
		}
		if caller == nil {
			refuse(c, http.StatusUnauthorized, signIn)
			return
		}
		if err := rpc.Require(caller, buzzv1.Access_ACCESS_MEMBER); err != nil {
			fail(c, err)
			return
		}
		c.Request = c.Request.WithContext(rpc.WithCaller(c.Request.Context(), caller))
	}
}

// officer requires an ADMIN or SUPER_ADMIN, after session.
func officer(c *gin.Context) {
	caller, err := rpc.CallerFrom(c.Request.Context())
	if err == nil {
		err = rpc.Require(&caller, buzzv1.Access_ACCESS_OFFICER)
	}
	if err != nil {
		fail(c, err)
	}
}

// notReady are the sentences of a service whose table is not there yet, the only
// text of an unavailable call that is Go's to pass on.
var notReady = []string{resume.NotReady, "Board photos are not ready yet.", "Image uploads are not ready yet."}

// fail answers a failed call in the statuses and words the web's goFailure gave:
// a sentence Go wrote for the member (a refused file, nothing found, a seat that
// is not theirs) goes on as it is, a limit is one fixed sentence, a call that
// ran out of time or could not be made is a 503 that says no more, and anything
// else is a fault of ours that says so without saying what. The cause is logged.
func fail(c *gin.Context, err error) {
	failLimit(c, err, "Too many requests. Try again shortly.")
}

// failLimit is fail with the sentence of a route that has its own for a limit.
func failLimit(c *gin.Context, err error, limit string) {
	shown := rpc.Public(err)
	status, message := http.StatusInternalServerError, "Something went wrong."
	switch shown.Code() {
	case connect.CodeInvalidArgument:
		status, message = http.StatusBadRequest, shown.Message()
	case connect.CodeUnauthenticated:
		status, message = http.StatusUnauthorized, shown.Message()
	case connect.CodePermissionDenied:
		status, message = http.StatusForbidden, shown.Message()
	case connect.CodeNotFound:
		status, message = http.StatusNotFound, shown.Message()
	case connect.CodeResourceExhausted:
		status, message = http.StatusTooManyRequests, limit
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeCanceled:
		status, message = http.StatusServiceUnavailable, "The service is unavailable. Try again shortly."
		// Only the sentences for a table that is not there yet are Go's to say.
		if slices.Contains(notReady, shown.Message()) {
			message = shown.Message()
		}
	}
	level := slog.LevelWarn
	if status >= http.StatusInternalServerError {
		level = slog.LevelError
	}
	attrs := []any{"route", c.FullPath(), "code", shown.Code().String(), "status", status, "err", err}
	if caller, callerErr := rpc.CallerFrom(c.Request.Context()); callerErr == nil {
		attrs = append(attrs, "userId", caller.ID, "role", caller.Role)
	}
	slog.Log(c.Request.Context(), level, "portal route failed", attrs...)
	refuse(c, status, message)
}
