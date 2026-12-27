// Package audit is buzz.v1.AuditService, the officer page's two read-only
// lists. It ports packages/api/src/routers/audit.ts. The rows are written by
// the mutations they describe, in the same transaction, and nothing here can
// add, edit or remove one.
package audit

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	record "github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstime"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// defaultLimit is the page size when the request names none.
const defaultLimit = 50

// searchMax is the longest ledger search, in code points once trimmed.
const searchMax = 100

// Service is buzz.v1.AuditService.
type Service struct {
	pool *pgxpool.Pool
	q    *buzz.Queries
}

// New returns the service on pool.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, q: buzz.New(pool)}
}

// filter builds a WHERE clause for the two lists, whose filters are optional.
// Only the fragments written in this file reach the SQL text. A value from a
// request is always a bound parameter: add numbers the placeholders itself.
type filter struct {
	clauses []string
	args    []any
}

// add ANDs clause, a constant with every "?" standing for arg, into the filter.
func (f *filter) add(clause string, arg any) {
	f.args = append(f.args, arg)
	f.clauses = append(f.clauses, strings.ReplaceAll(clause, "?", "$"+strconv.Itoa(len(f.args))))
}

// where is the clause, with its leading space, or "" when nothing filters.
func (f *filter) where() string {
	if len(f.clauses) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(f.clauses, " AND ")
}

// page is the LIMIT and OFFSET that end a query, as the next two parameters.
// Run the count before it: its arguments must not include these two.
func (f *filter) page(limit, offset int32) string {
	n := len(f.args)
	f.args = append(f.args, limit, offset)
	return " LIMIT $" + strconv.Itoa(n+1) + " OFFSET $" + strconv.Itoa(n+2)
}

// window adds the instants every list shares: from is the first one included,
// to the first one left out. An instant outside the years 1 to 9999, which a
// Timestamp can carry but a Date cannot, is refused.
func (f *filter) window(column string, from, to *timestamppb.Timestamp) error {
	if from != nil {
		if from.CheckValid() != nil {
			return rpc.Refuse(connect.CodeInvalidArgument, "Invalid date.")
		}
		f.add(column+" >= ?", from.AsTime())
	}
	if to != nil {
		if to.CheckValid() != nil {
			return rpc.Refuse(connect.CodeInvalidArgument, "Invalid date.")
		}
		f.add(column+" < ?", to.AsTime())
	}
	return nil
}

const logFrom = ` FROM buzz_audit_log a`

// actorEmail is the actor's address, none for a removed account: its email is a
// placeholder.
const actorEmail = `CASE WHEN actor.email LIKE '%@removed.invalid' THEN NULL ELSE actor.email END`

// A member target is shown by their name today; the stored label is what the
// row falls back to once the account is gone.
const logSelect = `SELECT a.id, a.at, a.action, a."actorId", actor.name, ` + actorEmail + `,
  a."targetType", a."targetId", a."targetLabel", target.name,
  CASE WHEN target.email LIKE '%@removed.invalid' THEN NULL ELSE target.email END, a.before, a.after` +
	logFrom + `
LEFT JOIN buzz_user actor ON actor.id = a."actorId"
LEFT JOIN buzz_user target ON a."targetType" = 'member' AND target.id = a."targetId"`

// Log is the audit log, newest first. The order says NULLS LAST, which "at" can
// never be (NOT NULL), because the log's indexes are (at DESC NULLS LAST): a bare
// DESC means NULLS FIRST, which none of them can serve, so the whole log was sorted
// for every page. Ledger below does the same.
func (s *Service) Log(ctx context.Context, req *connect.Request[buzzv1.AuditServiceLogRequest]) (*connect.Response[buzzv1.AuditServiceLogResponse], error) {
	m := req.Msg
	var f filter
	if m.ActorId != nil {
		f.add(`a."actorId" = ?`, m.GetActorId())
	}
	if m.Action != nil {
		f.add(`a.action = ?`, m.GetAction())
	}
	if err := f.window("a.at", m.From, m.To); err != nil {
		return nil, err
	}

	var total int32
	if err := s.pool.QueryRow(ctx, `SELECT count(*)::int`+logFrom+f.where(), f.args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("audit.log: count: %w", err)
	}
	// page adds the last two arguments, so it runs before f.args is read.
	query := logSelect + f.where() + ` ORDER BY a.at DESC NULLS LAST, a.id DESC` + f.page(cmp.Or(m.GetLimit(), defaultLimit), m.GetOffset())
	rows, err := s.pool.Query(ctx, query, f.args...)
	if err != nil {
		return nil, fmt.Errorf("audit.log: %w", err)
	}
	defer rows.Close()

	res := &buzzv1.AuditServiceLogResponse{Rows: []*buzzv1.AuditEntry{}, Total: total}
	for rows.Next() {
		var (
			e             = &buzzv1.AuditEntry{}
			at            time.Time
			before, after []byte
		)
		if err := rows.Scan(&e.Id, &at, &e.Action, &e.ActorId, &e.ActorName, &e.ActorEmail,
			&e.TargetType, &e.TargetId, &e.TargetLabel, &e.TargetName, &e.TargetEmail, &before, &after); err != nil {
			return nil, fmt.Errorf("audit.log: %w", err)
		}
		e.At = jstime.Timestamp(at)
		if e.Before, err = object(before); err != nil {
			return nil, fmt.Errorf("audit.log: row %s: before: %w", e.Id, err)
		}
		if e.After, err = object(after); err != nil {
			return nil, fmt.Errorf("audit.log: row %s: after: %w", e.Id, err)
		}
		delete(e.After.GetFields(), record.SaveIDKey)
		res.Rows = append(res.Rows, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit.log: %w", err)
	}
	return connect.NewResponse(res), nil
}

// object reads a jsonb column holding an object. NULL, and the JSON null that
// stands for it, are unset.
func object(raw []byte) (*structpb.Struct, error) {
	if raw == nil {
		return nil, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, nil
	}
	return structpb.NewStruct(m)
}

// Actors is everyone who appears in the log, for the actor filter.
func (s *Service) Actors(ctx context.Context, _ *connect.Request[buzzv1.AuditServiceActorsRequest]) (*connect.Response[buzzv1.AuditServiceActorsResponse], error) {
	rows, err := s.q.AuditActors(ctx)
	if err != nil {
		return nil, fmt.Errorf("audit.actors: %w", err)
	}
	res := &buzzv1.AuditServiceActorsResponse{Actors: make([]*buzzv1.AuditActor, 0, len(rows))}
	for _, r := range rows {
		res.Actors = append(res.Actors, &buzzv1.AuditActor{Id: r.ID, Name: text(r.Name), Email: text(r.Email)})
	}
	return connect.NewResponse(res), nil
}

func text(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

const ledgerFrom = ` FROM buzz_points_ledger l
JOIN buzz_user u ON u.id = l."userId"`

const ledgerSelect = `SELECT l.id, l.at, l.delta, l.reason, l.source, l."eventId", u.id, u.name,
  CASE WHEN u.email LIKE '%@removed.invalid' THEN '' ELSE u.email END, actor.name, ` + actorEmail +
	ledgerFrom + `
LEFT JOIN buzz_user actor ON actor.id = l."actedByUserId"`

// likeEscaper makes a search term literal for LIKE: backslash is already its
// default escape character in Postgres, so no ESCAPE clause is needed. Port of
// escapeLikePattern in packages/api/src/routers/member.ts.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Ledger is the points ledger, newest first. net is the sum of every row the
// filters match, not of the page.
func (s *Service) Ledger(ctx context.Context, req *connect.Request[buzzv1.AuditServiceLedgerRequest]) (*connect.Response[buzzv1.AuditServiceLedgerResponse], error) {
	m := req.Msg
	var f filter
	// zod trims the search, then counts what is left in code points.
	search := jstext.Trim(m.GetSearch())
	if jstext.ZodLen(search) > searchMax {
		return nil, rpc.Invalid(rpc.Violation{Field: "search", Message: "Too big: expected string to have <=100 characters"})
	}
	if search != "" {
		f.add(`(u.name ILIKE ? OR u.email ILIKE ?)`, "%"+likeEscaper.Replace(search)+"%")
	}
	if m.Source != nil {
		f.add(`l.source = ?`, m.GetSource())
	}
	if err := f.window("l.at", m.From, m.To); err != nil {
		return nil, err
	}

	res := &buzzv1.AuditServiceLedgerResponse{Rows: []*buzzv1.LedgerEntry{}}
	if err := s.pool.QueryRow(ctx, `SELECT count(*)::int, coalesce(sum(l.delta), 0)::int`+ledgerFrom+f.where(), f.args...).Scan(&res.Total, &res.Net); err != nil {
		return nil, fmt.Errorf("audit.ledger: totals: %w", err)
	}
	// page adds the last two arguments, so it runs before f.args is read.
	query := ledgerSelect + f.where() + ` ORDER BY l.at DESC NULLS LAST, l.id DESC` + f.page(cmp.Or(m.GetLimit(), defaultLimit), m.GetOffset())
	rows, err := s.pool.Query(ctx, query, f.args...)
	if err != nil {
		return nil, fmt.Errorf("audit.ledger: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			e  = &buzzv1.LedgerEntry{}
			at time.Time
		)
		if err := rows.Scan(&e.Id, &at, &e.Delta, &e.Reason, &e.Source, &e.EventId, &e.UserId, &e.Name, &e.Email, &e.ActorName, &e.ActorEmail); err != nil {
			return nil, fmt.Errorf("audit.ledger: %w", err)
		}
		e.At = jstime.Timestamp(at)
		res.Rows = append(res.Rows, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit.ledger: %w", err)
	}
	return connect.NewResponse(res), nil
}
