package member

import (
	"context"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Removing an account: RemoveSelf by the member, Remove by a super admin. The
// row stays and goes anonymous; db/queries/buzz/removal.sql says what happens
// to everything else.

// removedDomain ends the email of a removed account. removal.sql writes it, and
// the queries that list people leave it out.
const removedDomain = "@removed.invalid"

func isRemoved(email string) bool { return strings.HasSuffix(email, removedDomain) }

// Seats gives up the seats and places in line a member holds, inside the
// transaction that removes them, and returns what to do once it has committed.
// event.Service is one.
type Seats interface {
	Release(ctx context.Context, tx pgx.Tx, userID string) (func(context.Context), error)
}

// RemoveSelf removes the caller's own account.
func (s *Service) RemoveSelf(ctx context.Context, _ *connect.Request[buzzv1.MemberServiceRemoveSelfRequest]) (*connect.Response[buzzv1.MemberServiceRemoveSelfResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.remove(ctx, c, c.ID); err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MemberServiceRemoveSelfResponse{Success: true}), nil
}

// Remove removes someone else's account.
func (s *Service) Remove(ctx context.Context, req *connect.Request[buzzv1.MemberServiceRemoveRequest]) (*connect.Response[buzzv1.MemberServiceRemoveResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.remove(ctx, c, req.Msg.UserId); err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.MemberServiceRemoveResponse{Success: true}), nil
}

// remove does the whole removal in one transaction. Only a member can be
// removed, and SetRole never leaves the chapter without a super admin (nobody
// demotes themself), so no removal can either. The rows are locked and read
// again, so a role change or a demotion that lands first is seen.
func (s *Service) remove(ctx context.Context, c rpc.Caller, id string) error {
	self := c.ID == id
	var after func(context.Context)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		locked, err := q.LockUsersForRemoval(ctx, []string{c.ID, id})
		if err != nil {
			return err
		}
		rows := make(map[string]buzz.LockUsersForRemovalRow, len(locked))
		for _, row := range locked {
			rows[row.ID] = row
		}
		if !self && rows[c.ID].Role != superAdmin {
			return rpc.Refuse(connect.CodePermissionDenied, needSuperAdmin)
		}
		target, ok := rows[id]
		if !ok || isRemoved(target.Email) {
			return notFound()
		}
		if target.Role != memberRole {
			message := "Change their role to Member first."
			if self {
				message = "Officers are changed to Member before their account can be removed. Ask a super admin."
			}
			return rpc.Refuse(connect.CodeFailedPrecondition, message)
		}

		// The seats first: the event rows are what the RSVPs, cancels and officer
		// edits queue on.
		if after, err = s.seats.Release(ctx, tx, id); err != nil {
			return err
		}
		// The elections are locked before the nominations are read, so a flip to
		// voting lands before or after the withdrawal and never under it.
		elections, err := q.RemovalLockElections(ctx, id)
		if err != nil {
			return err
		}
		if err := q.RemovalNominations(ctx, id); err != nil {
			return err
		}
		if err := q.RemovalStatements(ctx, id); err != nil {
			return err
		}
		name := target.Name.String
		if name == "" {
			name = target.Email
		}
		if err := q.RemovalScrubAudit(ctx, buzz.RemovalScrubAuditParams{
			UserID: id, Email: target.Email, Name: name, ElectionIds: elections,
		}); err != nil {
			return err
		}
		if _, err := q.DeleteSessionsOf(ctx, id); err != nil {
			return err
		}
		if _, err := q.DeleteBoardPhoto(ctx, id); err != nil {
			return err
		}
		if err := q.RemovalDelete(ctx, buzz.RemovalDeleteParams{UserID: id, Email: target.Email}); err != nil {
			return err
		}
		if err := q.RemovalAnonymise(ctx, id); err != nil {
			return err
		}
		// No label: the log must not keep who this was.
		return audit.Record(ctx, q, audit.Entry{
			ActorID: c.ID, Action: "member.remove", TargetType: "member", TargetID: id,
		})
	})
	if err != nil {
		return err
	}
	after(ctx)
	return nil
}
