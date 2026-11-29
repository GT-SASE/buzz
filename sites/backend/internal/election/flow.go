// Package election is how an election changes phase, a port of
// packages/api/src/election-flow.ts: the one transaction an officer's button,
// the cron and the lazy flip on a member's request all go through.
//
// The election row is locked FOR UPDATE, so a ballot (FOR SHARE) either lands
// before the flip or sees the new phase. Opening voting freezes the voter list
// in the same transaction, and closing it shuffles the ballots in it. The audit
// row commits with the change. The announcement goes out after the commit, so a
// failed send never undoes a flip.
package election

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// Phase is an election's phase, as buzz_election.phase stores it.
type Phase string

const (
	Nominating Phase = "nominating"
	Voting     Phase = "voting"
	Closed     Phase = "closed"
	Published  Phase = "published"
)

// forward is the step after a phase. Voting can also go back to nominating
// while nobody has voted.
var forward = map[Phase]Phase{Nominating: Voting, Voting: Closed, Closed: Published}

// NotReady is why a due election stays in nominations; the officer page shows
// it too.
const NotReady = "Approve at least one candidate before opening voting."

// cronActor is who the audit log names for a flip no officer clicked.
const cronActor = "system:cron"

// announceDeadline bounds an announcement. It is made after the flip has
// committed, in the request that started it unless a Defer says otherwise, so a
// slow mail server must not hold that request open, and it stays under the 15 s
// the facade waits for Go (GO_TIMEOUT_MS in packages/api/src/backend/forward.ts):
// a call that has committed must not time out on its email.
const announceDeadline = 10 * time.Second

// BadRequest is the refusal of a rule of the flow, the TRPCError BAD_REQUEST of
// the TypeScript.
func BadRequest(message string) error {
	return rpc.Refuse(connect.CodeInvalidArgument, message)
}

// NotFound is notFound(subject) of packages/api/src/errors.ts.
func NotFound(subject string) error {
	return rpc.Refuse(connect.CodeNotFound, subject+" not found.")
}

// Recipient is a member an announcement goes to.
type Recipient struct{ ID, Email string }

// Notice is what an officer is told after a change that notified people. Channel
// is "posted", "failed" or "off".
type Notice struct {
	Sent, Failed, Skipped int32
	Channel               string
}

// Announcer tells members about a phase after the change that made it has
// committed: an email to each of the recipients who has not switched election
// emails off, and a post to the chapter's channel. It never fails, and it is
// never called inside a transaction. recipients is the flow's own rule for who
// may take part, so who is told and who may vote cannot drift apart.
type Announcer interface {
	Phase(ctx context.Context, title string, phase Phase, recipients func(context.Context) ([]Recipient, error)) Notice
}

// Defer runs task after the response has gone out, so the member whose request
// happened to trigger a flip never waits on mail. A nil Defer runs the task in
// place.
type Defer func(task func())

// DB is the pool: reads on it, and a transaction from Begin.
type DB interface {
	buzz.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Flow changes the phases of elections.
type Flow struct {
	db       DB
	q        *buzz.Queries
	announce Announcer
}

// New runs the flow on db. A nil announcer tells nobody.
func New(db DB, announce Announcer) *Flow {
	return &Flow{db: db, q: buzz.New(db), announce: announce}
}

// Options says which election moves where, and who asked.
type Options struct {
	ElectionID string
	To         Phase
	// ActorID is the officer, or empty for the cron.
	ActorID string
	// Scheduled flips only act when the schedule says they are due.
	Scheduled bool
	// Now is the clock the schedule and the voter list are read at. Zero is now.
	Now time.Time
	// Defer sends the announcement after the response. Nil sends it in place.
	Defer Defer
}

// Result is what Advance did. Reason says why nothing changed.
type Result struct {
	Changed bool
	ID      string
	Phase   Phase
	Notice  Notice
	Reason  string
}

// Advance moves the election one step, the officer's button and the cron alike.
// It refuses a step that is not the next one (and the way back, which needs
// that nobody has voted), and a voting phase with nobody approved.
func (f *Flow) Advance(ctx context.Context, o Options) (Result, error) {
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.Truncate(time.Millisecond) // a JavaScript Date holds no more
	var moved struct {
		election buzz.ElectionLockRow
		changed  bool
		announce bool
		reason   string
	}
	err := pgx.BeginFunc(ctx, f.db, func(tx pgx.Tx) error {
		q := f.q.WithTx(tx)
		e, err := q.ElectionLock(ctx, o.ElectionID)
		if errors.Is(err, pgx.ErrNoRows) {
			return NotFound("Election")
		}
		if err != nil {
			return err
		}
		from := Phase(e.Phase)
		isForward := forward[from] == o.To
		back := from == Voting && o.To == Nominating
		// Someone else (the cron, a manual flip, another request) got here first.
		if o.Scheduled && !isForward {
			moved.reason = "already moved"
			return nil
		}
		if !isForward && !back {
			return BadRequest(fmt.Sprintf("An election cannot go from %s to %s.", from, o.To))
		}
		if o.Scheduled {
			// Only nominations open and voting closes on a schedule: no other
			// phase has a due time, whatever the two columns hold.
			var dueAt pgtype.Timestamptz
			switch from {
			case Nominating:
				dueAt = e.OpensAt
			case Voting:
				dueAt = e.ClosesAt
			}
			if !dueAt.Valid || dueAt.Time.After(now) {
				moved.reason = "not due"
				return nil
			}
		}

		if back {
			n, err := q.ElectionVoterCount(ctx, e.ID)
			if err != nil {
				return err
			}
			if n > 0 {
				return BadRequest("Votes have been cast, so voting cannot be reopened for nominations.")
			}
		}

		after := map[string]any{"phase": string(o.To)}
		if o.Scheduled {
			after["scheduled"] = true
		}
		frozenAt := e.RollFrozenAt
		if o.To == Voting {
			approved, err := q.ElectionApprovedCount(ctx, e.ID)
			if err != nil {
				return err
			}
			if approved == 0 {
				return BadRequest(NotReady)
			}
			window := terms.SchoolYearWindow(now)
			listed, err := q.ElectionFreezeRoll(ctx, buzz.ElectionFreezeRollParams{
				ElectionID: e.ID, FromAt: window.From, ToAt: window.To, MinCheckIns: e.MinCheckIns,
			})
			if err != nil {
				return err
			}
			after["voters"] = listed
			frozenAt = pgtype.Timestamptz{Time: now, Valid: true}
		}
		if back {
			if err := q.ElectionDeleteRoll(ctx, e.ID); err != nil {
				return err
			}
			frozenAt = pgtype.Timestamptz{}
		}

		if err := q.ElectionSetPhase(ctx, buzz.ElectionSetPhaseParams{Phase: string(o.To), RollFrozenAt: frozenAt, ID: e.ID}); err != nil {
			return err
		}
		actor := o.ActorID
		if actor == "" {
			actor = cronActor
		}
		if err := audit.Record(ctx, q, audit.Entry{
			ActorID: actor, Action: "election.set_phase", TargetType: "election",
			TargetID: e.ID, TargetLabel: e.Title,
			Before: map[string]any{"phase": e.Phase}, After: after,
		}); err != nil {
			return err
		}
		if o.To == Closed {
			if err := shuffleBallots(ctx, q, e.ID); err != nil {
				return err
			}
		}
		e.RollFrozenAt = frozenAt
		moved.election, moved.changed, moved.announce = e, true, isForward
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	if !moved.changed {
		return Result{Reason: moved.reason}, nil
	}

	// After the commit: a failed send never undoes the phase change, and never
	// fails the call.
	res := Result{Changed: true, ID: moved.election.ID, Phase: o.To, Notice: Notice{Channel: "off"}}
	if !moved.announce {
		return res, nil
	}
	if o.Defer != nil {
		o.Defer(func() { f.Announce(ctx, moved.election, o.To, now) })
	} else {
		res.Notice = f.Announce(ctx, moved.election, o.To, now)
	}
	return res, nil
}

// Announce tells the members who may take part that the election is in phase,
// after the change that put it there has committed. It never fails and never
// runs in a transaction. The send outlives the request that started it, within
// announceDeadline. With no Announcer it tells nobody.
func (f *Flow) Announce(ctx context.Context, e buzz.ElectionLockRow, phase Phase, now time.Time) Notice {
	if f.announce == nil {
		return Notice{Channel: "off"}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), announceDeadline)
	defer cancel()
	return f.announce.Phase(ctx, e.Title, phase, func(ctx context.Context) ([]Recipient, error) {
		return f.recipients(ctx, e, now)
	})
}

// recipients is who an announcement goes to: the frozen voter list once there
// is one, else the members who meet the election's rule now.
func (f *Flow) recipients(ctx context.Context, e buzz.ElectionLockRow, now time.Time) ([]Recipient, error) {
	if e.RollFrozenAt.Valid {
		rows, err := f.q.ElectionRollRecipients(ctx, e.ID)
		return recipientsOf(rows), err
	}
	window := terms.SchoolYearWindow(now)
	rows, err := f.q.ElectionRuleRecipients(ctx, buzz.ElectionRuleRecipientsParams{FromAt: window.From, ToAt: window.To, MinCheckIns: e.MinCheckIns})
	return recipientsOf(rows), err
}

// recipientsOf is the id and email of each row of a recipients query.
func recipientsOf[R ~struct{ ID, Email string }](rows []R) []Recipient {
	out := make([]Recipient, len(rows))
	for i, r := range rows {
		out[i] = Recipient(r)
	}
	return out
}

// shuffleBallots rewrites an election's ballots in random order under new
// random ids. While voting, a ballot and its voter were written in one
// transaction, so a reader of the database could pair them by xmin or physical
// order. After this every ballot shares one xmin and the order says nothing.
// The caller holds the election row FOR UPDATE, so no ballot can be cast
// meanwhile.
func shuffleBallots(ctx context.Context, q *buzz.Queries, electionID string) error {
	moved, err := q.ElectionTakeBallots(ctx, electionID)
	if err != nil {
		return err
	}
	// Fisher-Yates over the platform's random numbers, so no order survives
	// from the read.
	for i := len(moved) - 1; i > 0; i-- {
		j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return err
		}
		moved[i], moved[j.Int64()] = moved[j.Int64()], moved[i]
	}
	args := buzz.ElectionPutBallotsParams{PositionIds: make([]string, len(moved)), CandidateIds: make([]string, len(moved))}
	for i, b := range moved {
		args.PositionIds[i], args.CandidateIds[i] = b.PositionId, b.CandidateId
	}
	return q.ElectionPutBallots(ctx, args)
}

// Flip is an election the schedule moved.
type Flip struct {
	ID    string
	Phase Phase
}

// Skip is a due election that stayed where it was, and why.
type Skip struct{ ID, Reason string }

// ScheduledRun is what RunScheduledFlips did.
type ScheduledRun struct {
	Flipped []Flip
	Skipped []Skip
}

// RunScheduledFlips is what the cron does, and what every request that reads
// elections does first: each election whose open or close time has passed moves
// one step, up to two (an outage can leave both times behind). An election that
// cannot open, say with nobody approved, is skipped and tried again on the next
// run.
func (f *Flow) RunScheduledFlips(ctx context.Context, now time.Time, d Defer) (ScheduledRun, error) {
	var run ScheduledRun
	due, err := f.q.ElectionsDue(ctx, pgtype.Timestamptz{Time: now, Valid: true})
	if err != nil {
		return run, err
	}

	// A read-only look first: an election that cannot open (nobody approved) is
	// passed over without a transaction, so every page load while it waits costs
	// one cheap query, not a lock and a failed write.
	var opening []string
	for _, row := range due {
		if Phase(row.Phase) == Nominating {
			opening = append(opening, row.ID)
		}
	}
	ready := map[string]bool{}
	if len(opening) > 0 {
		ids, err := f.q.ElectionsWithApproved(ctx, opening)
		if err != nil {
			return run, err
		}
		for _, id := range ids {
			ready[id] = true
		}
	}

	for _, row := range due {
		if Phase(row.Phase) == Nominating && !ready[row.ID] {
			run.Skipped = append(run.Skipped, Skip{ID: row.ID, Reason: NotReady})
			continue
		}
		for step := 0; step < 2; step++ {
			phase, err := f.q.ElectionPhase(ctx, row.ID)
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			if err != nil {
				return run, err
			}
			to := forward[Phase(phase)]
			if to != Voting && to != Closed {
				break
			}
			res, err := f.Advance(ctx, Options{ElectionID: row.ID, To: to, Scheduled: true, Now: now, Defer: d})
			if connect.CodeOf(err) == connect.CodeInvalidArgument {
				var ce *connect.Error
				errors.As(err, &ce)
				run.Skipped = append(run.Skipped, Skip{ID: row.ID, Reason: ce.Message()})
				break
			}
			if err != nil {
				return run, err
			}
			if !res.Changed {
				if step == 0 {
					run.Skipped = append(run.Skipped, Skip{ID: row.ID, Reason: res.Reason})
				}
				break
			}
			run.Flipped = append(run.Flipped, Flip{ID: row.ID, Phase: res.Phase})
		}
	}
	return run, nil
}
