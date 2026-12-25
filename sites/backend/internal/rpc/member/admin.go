package member

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

const (
	superAdmin = "SUPER_ADMIN"
	memberRole = "MEMBER"
	// needSuperAdmin is the refusal the access interceptor gives a caller below
	// SUPER_ADMIN, for a caller who stopped being one after it ran.
	needSuperAdmin = "Super admin access required."
)

// RevokeSessions drops every session of an account. An officer may do it to
// members and to other officers; a super admin's sessions are an edit of a
// super admin, which only a super admin may make. The audit row, with how many
// sessions went, is written in the transaction that drops them; an id that
// matches no one has nothing to log.
func (s *Service) RevokeSessions(ctx context.Context, req *connect.Request[buzzv1.MemberServiceRevokeSessionsRequest]) (*connect.Response[buzzv1.MemberServiceRevokeSessionsResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	var revoked int64
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// An id that matches no one has no sessions either, so it is not an error.
		target, err := q.UserRole(ctx, req.Msg.UserId)
		found := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if found && target.Role == superAdmin && c.Role != superAdmin {
			return rpc.Refuse(connect.CodePermissionDenied, "Only a super admin can edit a super admin.")
		}
		if revoked, err = q.DeleteSessionsOf(ctx, req.Msg.UserId); err != nil || !found {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "member.revoke_sessions",
			TargetType:  "member",
			TargetID:    req.Msg.UserId,
			TargetLabel: target.Email,
			After:       map[string]any{"sessions": revoked},
		})
	})
	if err != nil {
		return nil, err
	}
	n, err := int32Of(revoked)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MemberServiceRevokeSessionsResponse{Success: true, Revoked: n}), nil
}

// SetRole promotes or demotes. It is the only writer of buzz_user.role, and the
// access interceptor admits only a super admin, so an officer cannot change
// anyone's role or demote a super admin. The value written is the one asked
// for. The only super admin could otherwise lock everyone out of role changes
// with one confirm, so nobody changes their own role to anything but the one
// they hold: another super admin has to step them down.
//
// The interceptor read the caller's role before this transaction, so the
// transaction locks the caller's row too and reads it again. Two super admins
// who demote each other at once would otherwise both commit and leave none.
func (s *Service) SetRole(ctx context.Context, req *connect.Request[buzzv1.MemberServiceSetRoleRequest]) (*connect.Response[buzzv1.MemberServiceSetRoleResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	if m.UserId == c.ID && m.Role != buzzv1.Role_ROLE_SUPER_ADMIN {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "Ask another super admin to change your role.")
	}
	var updated buzz.SetUserRoleRow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		locked, err := q.LockUsersForRoleChange(ctx, []string{c.ID, m.UserId})
		if err != nil {
			return err
		}
		rows := make(map[string]buzz.LockUsersForRoleChangeRow, len(locked))
		for _, row := range locked {
			rows[row.ID] = row
		}
		if rows[c.ID].Role != superAdmin {
			return rpc.Refuse(connect.CodePermissionDenied, needSuperAdmin)
		}
		before, ok := rows[m.UserId]
		if !ok || isRemoved(before.Email) {
			return notFound()
		}
		updated, err = q.SetUserRole(ctx, buzz.SetUserRoleParams{ID: m.UserId, Role: roleName(m.Role)})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		// Saving the role someone already has changes nothing, so it leaves
		// nothing in the log either.
		if before.Role == updated.Role {
			return nil
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "member.set_role",
			TargetType:  "member",
			TargetID:    m.UserId,
			TargetLabel: before.Email,
			Before:      map[string]any{"role": before.Role},
			After:       map[string]any{"role": updated.Role},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MemberServiceSetRoleResponse{Success: true, Role: roleOf(updated.Role)}), nil
}

// GraduationYears is the year of each listed member who has one. Members with
// none are left out, and a deployment whose profile table does not exist yet
// has none.
func (s *Service) GraduationYears(ctx context.Context, req *connect.Request[buzzv1.MemberServiceGraduationYearsRequest]) (*connect.Response[buzzv1.MemberServiceGraduationYearsResponse], error) {
	years := map[string]int32{}
	if len(req.Msg.UserIds) > 0 {
		rows, err := s.q.GraduationYears(ctx, req.Msg.UserIds)
		if err != nil && !db.IsUndefinedTable(err) {
			return nil, err
		}
		for _, r := range rows {
			if r.GraduationYear.Valid {
				years[r.UserId] = int32(r.GraduationYear.Int16)
			}
		}
	}
	return connect.NewResponse(&buzzv1.MemberServiceGraduationYearsResponse{Years: years}), nil
}

// SetGraduationYear is an officer's correction of a member's year. It is logged
// like every other officer edit, in the transaction that makes it, and saving
// the year a member already has logs nothing.
func (s *Service) SetGraduationYear(ctx context.Context, req *connect.Request[buzzv1.MemberServiceSetGraduationYearRequest]) (*connect.Response[buzzv1.MemberServiceSetGraduationYearResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		email, err := q.UserEmail(ctx, m.UserId)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && isRemoved(email)) {
			return notFound()
		}
		if err != nil {
			return err
		}
		// Locked so the logged "before" is the year this edit replaces.
		was, err := q.LockProfileYear(ctx, m.UserId)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		next := year(m.GraduationYear)
		if err := q.SaveGraduationYear(ctx, buzz.SaveGraduationYearParams{UserId: m.UserId, GraduationYear: next}); err != nil {
			return err
		}
		if was == next {
			return nil
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "member.set_graduation_year",
			TargetType:  "member",
			TargetID:    m.UserId,
			TargetLabel: email,
			Before:      map[string]any{"graduationYear": yearValue(was)},
			After:       map[string]any{"graduationYear": yearValue(next)},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MemberServiceSetGraduationYearResponse{GraduationYear: m.GraduationYear}), nil
}

// year is the column value of an optional year, which protovalidate has kept
// within 2000 to 2100: unset is NULL.
func year(y *int32) pgtype.Int2 {
	if y == nil {
		return pgtype.Int2{}
	}
	return pgtype.Int2{Int16: int16(*y), Valid: true} //nolint:gosec // 2000 to 2100
}

// yearValue is a year as the audit row holds it: a number, or null.
func yearValue(y pgtype.Int2) any {
	if !y.Valid {
		return nil
	}
	return y.Int16
}
