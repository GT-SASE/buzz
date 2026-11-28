package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// SessionHeader carries the value of Auth.js's session cookie.
const SessionHeader = "x-buzz-session"

// Sessions resolves a session token against buzz_session.
type Sessions struct{ q *buzz.Queries }

// NewSessions reads sessions through pool.
func NewSessions(pool *pgxpool.Pool) *Sessions { return &Sessions{q: buzz.New(pool)} }

// Authenticate is an rpc.Authenticate. A missing, unknown or expired token is
// anonymous, not an error. Each call reads the session and its user's current
// role, so a demotion, or revokeSessions deleting the rows, takes effect on the
// next call. The token is a credential: it goes to the query and nowhere else.
func (s *Sessions) Authenticate(ctx context.Context, h http.Header) (*rpc.Caller, error) {
	token := h.Get(SessionHeader)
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
