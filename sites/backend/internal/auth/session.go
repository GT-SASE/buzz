package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// SessionHeader carries the value of Auth.js's session cookie.
const SessionHeader = "x-buzz-session"

// The names of Auth.js's session cookie. packages/auth/src/config.ts and
// packages/contract/src/client.ts pick between them by NODE_ENV, and
// TestSessionCookieNamesMatchTheWebs fails when either stops saying these two.
const (
	secureSessionCookie = "__Secure-authjs.session-token"
	plainSessionCookie  = "authjs.session-token"
)

// SessionCookieName is the cookie Auth.js sets in a deployment whose VERCEL_ENV is
// vercelEnv. The web picks the secure name when NODE_ENV is "production", which
// is every deployment Vercel builds, a preview included, and not `vercel dev`
// (VERCEL_ENV "development", where Next runs in development) or a local server.
func SessionCookieName(vercelEnv string) string {
	if vercelEnv == "production" || vercelEnv == "preview" {
		return secureSessionCookie
	}
	return plainSessionCookie
}

// Sessions resolves a session token against buzz_session.
type Sessions struct {
	q *buzz.Queries
	// cookie is the name FromRequest reads the token from.
	cookie string
}

// NewSessions reads sessions through pool, and a request's token from the cookie
// this deployment's Auth.js sets (SessionCookieName of $VERCEL_ENV).
func NewSessions(pool *pgxpool.Pool) *Sessions {
	return &Sessions{q: buzz.New(pool), cookie: SessionCookieName(os.Getenv("VERCEL_ENV"))}
}

// Authenticate is an rpc.Authenticate: the token is the header the Next app
// copies the cookie into. A missing, unknown or expired token is anonymous, not
// an error. Each call reads the session and its user's current role, so a
// demotion, or revokeSessions deleting the rows, takes effect on the next call.
// The token is a credential: it goes to the query and nowhere else.
func (s *Sessions) Authenticate(ctx context.Context, h http.Header) (*rpc.Caller, error) {
	return s.lookup(ctx, h.Get(SessionHeader))
}

// FromRequest is who a browser's request is from, by the Auth.js session cookie
// it carries: for a route the browser calls itself, with no Next app between. No
// cookie, or a token that is unknown or expired, is anonymous (nil, nil); only
// the header Authenticate reads is ignored, so no caller can name its own
// session there. The first cookie of that name counts, as it does in the web.
func (s *Sessions) FromRequest(r *http.Request) (*rpc.Caller, error) {
	c, err := r.Cookie(s.cookie)
	if err != nil {
		return nil, nil //nolint:nilerr // http.ErrNoCookie is the only error: an anonymous request
	}
	return s.lookup(r.Context(), c.Value)
}

func (s *Sessions) lookup(ctx context.Context, token string) (*rpc.Caller, error) {
	// Postgres refuses text that is not UTF-8, and a real token never is: that
	// is an anonymous caller, not a database fault to log at error level.
	if token == "" || !utf8.ValidString(token) {
		return nil, nil
	}
	u, err := s.q.SessionUser(ctx, token)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("auth: session lookup: %w", err)
	}
	c := &rpc.Caller{ID: u.ID, Email: u.Email, Role: u.Role}
	if u.Name.Valid {
		c.Name = &u.Name.String
	}
	return c, nil
}
