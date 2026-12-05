package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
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

// localSiteURL is the site when nothing says otherwise: a local server.
const localSiteURL = "http://localhost:3000"

// siteURL is the origin of the site, from the environment: SITE_URL, else
// https://$VERCEL_PROJECT_PRODUCTION_URL (Vercel sets it on every deployment, a
// preview included), else a local server.
//
// This is the order of internal/siteurl, which is not on main yet: swap this for
// it when it lands.
func siteURL(getenv func(string) string) string {
	if u := getenv("SITE_URL"); u != "" {
		return u
	}
	if host := getenv("VERCEL_PROJECT_PRODUCTION_URL"); host != "" {
		return "https://" + host
	}
	return localSiteURL
}

// SessionCookieName is the cookie Auth.js sets for a site at url: the __Secure-
// name, which a browser accepts only from a secure origin, unless the site is
// plain http (a local server). The web picks it by NODE_ENV, which is
// "production" in every deployment Vercel builds, a preview included. Choosing
// the secure name for anything not plainly http fails closed: a deployment whose
// environment is not what this expects reads a cookie no one can plant, not one
// that http, or a sibling subdomain, can set.
func SessionCookieName(url string) string {
	if strings.HasPrefix(strings.ToLower(url), "http://") {
		return plainSessionCookie
	}
	return secureSessionCookie
}

// Sessions resolves a session token against buzz_session.
type Sessions struct {
	q *buzz.Queries
	// cookie is the name FromRequest reads the token from.
	cookie string
}

// NewSessions reads sessions through pool, and a request's token from the cookie
// this site's Auth.js sets (SessionCookieName of the site's URL).
func NewSessions(pool *pgxpool.Pool) *Sessions {
	return &Sessions{q: buzz.New(pool), cookie: SessionCookieName(siteURL(os.Getenv))}
}

// CookieName is the name of the cookie FromRequest reads, for the startup log.
func (s *Sessions) CookieName() string { return s.cookie }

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
