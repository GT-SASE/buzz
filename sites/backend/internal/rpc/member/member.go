// Package member is buzz.v1.MemberService, a port of
// packages/api/src/routers/member.ts and of leaderboard-rank.ts.
//
// A MEMBER method takes the user from rpc.CallerFrom and nowhere else: its
// request names no user. An officer method that acts on a member names them in
// its request, and the access interceptor has already refused a caller below
// the level the method declares.
package member

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Service reads the roster and the board, and writes roles, sessions and what a
// member keeps about themself.
type Service struct {
	pool  *pgxpool.Pool
	q     *buzz.Queries
	limit *ratelimit.Limiter
	// seats is what a removal gives up its RSVPs through.
	seats Seats
	// now is the clock the reporting windows come from. A test moves it.
	now func() time.Time
}

// New serves from pool. A nil pool is for tests of the Mux, which refuse every
// call before a handler runs.
func New(pool *pgxpool.Pool, seats Seats) *Service {
	return &Service{pool: pool, q: buzz.New(pool), limit: ratelimit.New(pool), seats: seats, now: time.Now}
}

// notFound is built per call: a connect error allocates its headers on first
// use, so one shared value would race between requests.
func notFound() error { return rpc.Refuse(connect.CodeNotFound, "Member not found.") }

// roleOf is the enum of a buzz_user.role value. The column's CHECK keeps it to
// the three the enum has.
func roleOf(name string) buzzv1.Role { return buzzv1.Role(buzzv1.Role_value["ROLE_"+name]) }

// roleName is the buzz_user.role value of an enum.
func roleName(r buzzv1.Role) string { return strings.TrimPrefix(r.String(), "ROLE_") }

// int32Of narrows a count or points total to the contract's int32. A total that
// does not fit is an error, never a wrapped number on the roster.
func int32Of(n int64) (int32, error) {
	if n < math.MinInt32 || n > math.MaxInt32 {
		return 0, fmt.Errorf("member: %d does not fit in an int32", n)
	}
	return int32(n), nil
}

// searchMax is the longest search, in the code points zod 4 counts.
const (
	searchMax = 100
	tooLong   = "The search is 100 characters at most."
)

// pattern is the ILIKE pattern of an optional search, and the trimmed text for
// the audit log. A search is trimmed before anything else, and one that is
// blank after that filters nothing: it is unset to the query, though the audit
// row keeps the "" it was. A "100%" is looking for those characters, not for a
// wildcard.
func pattern(search *string) (like pgtype.Text, trimmed *string, err error) {
	if search == nil {
		return pgtype.Text{}, nil, nil
	}
	text := jstext.Trim(*search)
	if utf8.RuneCountInString(text) > searchMax {
		// protovalidate cannot trim first, so this is the rule it would write.
		return pgtype.Text{}, nil, rpc.Invalid(rpc.Violation{Field: "search", Message: tooLong})
	}
	if text == "" {
		return pgtype.Text{}, &text, nil
	}
	return pgtype.Text{String: "%" + escapeLikePattern(text) + "%", Valid: true}, &text, nil
}

// escapeLikePattern ports escapeLikePattern in member.ts. It is one pass, so
// the backslashes it adds are never escaped again, and backslash is already
// LIKE's escape character in Postgres.
func escapeLikePattern(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\\' || r == '%' || r == '_' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
