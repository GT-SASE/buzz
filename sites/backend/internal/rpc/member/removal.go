package member

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// Removing an account: RemoveSelf by the member, Remove by a super admin. The
// row stays and goes anonymous; db/queries/buzz/removal.sql says what happens
// to everything else. Sweep, run daily, clears what landed on the row after.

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
		// Someone who was an officer does not take their own name off what they did.
		if self {
			acted, err := q.RemovalActorHistory(ctx, id)
			if err != nil {
				return err
			}
			if acted {
				return rpc.Refuse(connect.CodeFailedPrecondition, "You have officer history. Ask a super admin to remove your account.")
			}
		}
		// The elections are locked before the ballot is read, so a flip to voting
		// lands before or after the removal and never under it.
		if err := q.RemovalLockElections(ctx, id); err != nil {
			return err
		}
		voting, err := q.RemovalOnBallot(ctx, buzz.RemovalOnBallotParams{UserID: id, SchoolYear: terms.SchoolYear(s.now())})
		if err != nil {
			return err
		}
		if voting {
			return rpc.Refuse(connect.CodeFailedPrecondition, "Voting is open. Try again after it closes.")
		}

		if after, err = s.clear(ctx, tx, id, target.Email); err != nil {
			return err
		}
		// After clear, which waits for a review in progress, so that its row is
		// there to scrub.
		name := target.Name.String
		if name == "" {
			name = target.Email
		}
		if err := q.RemovalScrubAudit(ctx, buzz.RemovalScrubAuditParams{UserID: id, Email: target.Email, Name: name}); err != nil {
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

// clear gives up and deletes what the account holds, inside tx, with its
// elections locked. It is safe to run again on an account already cleared. The
// function it returns is Seats.Release's.
func (s *Service) clear(ctx context.Context, tx pgx.Tx, id, email string) (func(context.Context), error) {
	q := s.q.WithTx(tx)
	// The seats first: the event rows are what the RSVPs, cancels and officer
	// edits queue on.
	after, err := s.seats.Release(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err := q.RemovalNominations(ctx, id); err != nil {
		return nil, err
	}
	if err := q.RemovalStatements(ctx, id); err != nil {
		return nil, err
	}
	if _, err := q.DeleteSessionsOf(ctx, id); err != nil {
		return nil, err
	}
	if _, err := q.DeleteBoardPhoto(ctx, id); err != nil {
		return nil, err
	}
	if err := q.RemovalSignups(ctx, id); err != nil {
		return nil, err
	}
	return after, q.RemovalDelete(ctx, buzz.RemovalDeleteParams{UserID: id, Email: email})
}

// Sweep clears what was written to removed accounts after they were removed, by
// requests already past their sign-in check: a seat taken then goes to the line.
// The daily cron runs it. One account's failure does not stop the others.
func (s *Service) Sweep(ctx context.Context) error {
	ids, err := s.q.RemovalLeftovers(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, id := range ids {
		var after func(context.Context)
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			locked, err := q.LockUsersForRemoval(ctx, []string{id})
			if err != nil || len(locked) == 0 || !isRemoved(locked[0].Email) {
				return err
			}
			if err := q.RemovalLockElections(ctx, id); err != nil {
				return err
			}
			email := locked[0].Email
			if after, err = s.clear(ctx, tx, id, email); err != nil {
				return err
			}
			// Rows logged late, by account: the name and address are long gone.
			return q.RemovalScrubAudit(ctx, buzz.RemovalScrubAuditParams{UserID: id, Email: email, Name: email})
		})
		switch {
		case err != nil:
			failed = append(failed, fmt.Errorf("sweeping removed account %s: %w", id, err))
		case after != nil:
			after(ctx)
		}
	}
	return errors.Join(failed...)
}
