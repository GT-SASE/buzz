package election

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// The announcement of a phase is an outbox row, buzz_election_announcement: a flip
// writes it in its own transaction, so a flip that commits owes its announcement
// and one that rolls back owes none, and a drain sends it afterwards. The drain
// runs inside a request that something waits for (the web's after() call to
// /internal/election/announcements/drain, an officer's call, the cron), so the
// sends never depend on a goroutine outliving a response.
//
// A drainer claims one row with FOR UPDATE SKIP LOCKED, which stamps a lease
// (claimedAt, two minutes) and a token, and mails the members in id order, five at
// a time. After each batch it saves the last member id and what the batch sent,
// and renews the lease. Every write of the drainer carries its token and changes
// nothing once the row is finished, deleted or held by another: a drainer whose
// lease lapsed, or whose election was deleted, stops at its next save instead of
// mailing on. A drainer that dies is resumed by the next one once the lease has
// lapsed, from the place saved, so at most the one batch in flight is mailed
// twice. The channel post is claimed (channel = 'pending') before it is made, so
// it is made once.

// Sender sends the messages of a phase. The flow never calls it inside a
// transaction.
type Sender interface {
	// OptedOut is who switched election emails off.
	OptedOut(ctx context.Context) (map[string]bool, error)
	// Email sends the message of phase to each of to, and counts what went out.
	Email(ctx context.Context, title string, phase Phase, to []Recipient) (sent, failed int32)
	// Post makes the post to the chapter's channel: "posted", "failed" or "off".
	Post(ctx context.Context, title string, phase Phase) string
}

const (
	// batchSize is how many members are mailed before the place is saved: the
	// SEND_BATCH of notify.ts.
	batchSize = 5
	// batchTimeout bounds one batch, so a budget is overrun by no more than that:
	// an officer's 5 s inline drain ends within the 15 s the web waits for a call, and the
	// 45 s window of the drain endpoint within the 55 s of its run.
	batchTimeout = 6 * time.Second
	// saveTimeout bounds each write of the place, which is made even when the
	// request that started the drain has ended.
	saveTimeout = 5 * time.Second
)

// errLeaseLost is a write that changed no row: the row was finished or deleted, or
// is held by another drainer now. The drainer stops and leaves it to them.
var errLeaseLost = errors.New("election announcement: the row is no longer held")

// announced reports whether a phase has a message. Closing the polls has none,
// and neither does reopening nominations, which the flow does not queue.
func announced(p Phase) bool { return p == Nominating || p == Voting || p == Published }

// Queue writes the announcement a phase change owes, through q, which must be the
// queries of that change's own transaction. It returns the row's id, or "" when
// nothing is owed: the phase has no message, or the flow has no Sender (the shadow
// stack's has none, and its pool could not write it). An announcement of the same
// election that nobody has finished is made stale by the new one: it is finished,
// unsent, in the same transaction.
func (f *Flow) Queue(ctx context.Context, q *buzz.Queries, electionID, title string, phase Phase) (string, error) {
	if f.send == nil || !announced(phase) {
		return "", nil
	}
	if err := q.ElectionAnnouncementSupersede(ctx, electionID); err != nil {
		return "", err
	}
	return q.ElectionAnnouncementEnqueue(ctx, buzz.ElectionAnnouncementEnqueueParams{ElectionId: electionID, Phase: string(phase), Title: title})
}

// Drained is what a Drain did: how many announcements it finished, and how many
// are still owed.
type Drained struct{ Finished, Owed int }

// limit is startUntil, or earlier when ctx ends first: the last moment a batch may
// start and still end, within its own timeout, before ctx does.
func limit(ctx context.Context, startUntil time.Time) time.Time {
	if d, ok := ctx.Deadline(); ok {
		if last := d.Add(-batchTimeout); last.Before(startUntil) {
			return last
		}
	}
	return startUntil
}

// saving is a context for one write of the place: it outlives the request, within
// saveTimeout.
func saving(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
}

// Drain sends the announcements that are owed, oldest first, and starts no batch
// after startUntil, or too late for ctx's own deadline. It is safe to run from
// several places at once: each row is held by one drainer at a time.
func (f *Flow) Drain(ctx context.Context, startUntil time.Time) (Drained, error) {
	var d Drained
	if f.send == nil {
		return d, nil
	}
	startUntil = limit(ctx, startUntil)
	for ctx.Err() == nil && time.Now().Before(startUntil) {
		a, err := f.claim(ctx, "")
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return d, err
		}
		finished, err := f.work(ctx, a, startUntil)
		if errors.Is(err, errLeaseLost) {
			continue
		}
		if err != nil {
			return d, err
		}
		if !finished {
			break
		}
		d.Finished++
	}
	owed, err := f.q.ElectionAnnouncementsOwed(context.WithoutCancel(ctx))
	d.Owed = int(owed)
	return d, err
}

// claim takes the announcement with id, or with no id the oldest one that is owed.
func (f *Flow) claim(ctx context.Context, id string) (buzz.ElectionAnnouncementClaimRow, error) {
	return f.q.ElectionAnnouncementClaim(ctx, pgtype.Text{String: id, Valid: id != ""})
}

// DrainOne sends the announcement id, which a change has just queued, for as long
// as budget allows, and answers what it had sent by then and whether it is still
// owed. With no id (nothing was queued) it does nothing, and with no budget it
// sends nothing and the announcement waits for a drain.
func (f *Flow) DrainOne(ctx context.Context, id string, budget time.Duration) (Notice, bool) {
	none := Notice{Channel: "off"}
	if id == "" {
		return none, false
	}
	if budget <= 0 {
		return none, true
	}
	a, err := f.claim(ctx, id)
	if err == nil {
		if _, err := f.work(ctx, a, limit(ctx, time.Now().Add(budget))); err != nil {
			slog.ErrorContext(ctx, "election announcement failed", "err", err)
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		slog.ErrorContext(ctx, "election announcement could not be claimed", "err", err)
	}
	sctx, cancel := saving(ctx)
	defer cancel()
	t, err := f.q.ElectionAnnouncementTotals(sctx, id)
	if err != nil {
		return none, true
	}
	channel := "off"
	if t.Channel.Valid && (t.Channel.String == "posted" || t.Channel.String == "failed") {
		channel = t.Channel.String
	}
	return Notice{Sent: t.Sent, Failed: t.Failed, Skipped: t.Skipped, Channel: channel}, !t.Done
}

// finish ends the announcement a, sent or not, and reports whether it did.
func (f *Flow) finish(ctx context.Context, a buzz.ElectionAnnouncementClaimRow) (bool, error) {
	sctx, cancel := saving(ctx)
	defer cancel()
	n, err := f.q.ElectionAnnouncementFinish(sctx, buzz.ElectionAnnouncementFinishParams{ID: a.ID, Token: a.ClaimToken})
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, errLeaseLost
	}
	return true, nil
}

// work sends what is left of the announcement a, which the caller has claimed, and
// reports whether it finished. A batch is started only before startUntil; one that
// has started runs to its own end (batchTimeout). The place is saved after every
// batch. The lease is given up, with the place kept, when the budget ends or
// anything fails, and the work stops at once, leaving the row alone, when a write
// finds it is no longer this drainer's (errLeaseLost).
func (f *Flow) work(ctx context.Context, a buzz.ElectionAnnouncementClaimRow, startUntil time.Time) (finished bool, err error) {
	startUntil = limit(ctx, startUntil)
	defer func() {
		// Not when the row is no longer ours: the release would be a no-op, and if the
		// row is still ours by some fault, holding it until the lease lapses beats
		// taking it again at once.
		if !finished && !errors.Is(err, errLeaseLost) {
			sctx, cancel := saving(ctx)
			defer cancel()
			_ = f.q.ElectionAnnouncementRelease(sctx, buzz.ElectionAnnouncementReleaseParams{ID: a.ID, Token: a.ClaimToken})
		}
	}()

	e, err := f.q.ElectionGet(ctx, a.ElectionId)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil // deleted while it waited: the row went with it
	}
	if err != nil {
		return false, err
	}
	phase := Phase(a.Phase)
	if Phase(e.Phase) != phase {
		// The election has moved on, or been put back: what the message says is no
		// longer so, and a post of it would mislead.
		return f.finish(ctx, a)
	}
	to, err := f.recipients(ctx, e, phase, a.CreatedAt)
	if err != nil {
		return false, err
	}
	optedOut, err := f.send.OptedOut(ctx)
	if err != nil {
		return false, err
	}

	// The post is claimed before it is made, and goes out beside the emails.
	var post sync.WaitGroup
	if !a.Channel.Valid {
		sctx, cancel := saving(ctx)
		n, err := f.q.ElectionAnnouncementClaimPost(sctx, buzz.ElectionAnnouncementClaimPostParams{ID: a.ID, Token: a.ClaimToken})
		cancel()
		if err != nil {
			return false, err
		}
		if n == 0 {
			return false, errLeaseLost
		}
		post.Go(func() {
			pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), batchTimeout)
			result := f.send.Post(pctx, a.Title, phase)
			cancel()
			sctx, cancel := saving(ctx)
			defer cancel()
			// No row changed: the row is no longer held, and the result has nowhere to go.
			_, _ = f.q.ElectionAnnouncementChannel(sctx, buzz.ElectionAnnouncementChannelParams{
				Channel: pgtype.Text{String: result, Valid: true}, ID: a.ID, Token: a.ClaimToken,
			})
		})
	}

	rest := to
	if a.LastMemberId.Valid {
		rest = slices.DeleteFunc(slices.Clone(to), func(r Recipient) bool { return r.ID <= a.LastMemberId.String })
	}
	var failure error
	for len(rest) > 0 && failure == nil && time.Now().Before(startUntil) {
		batch := rest[:min(batchSize, len(rest))]
		rest = rest[len(batch):]
		var wanted []Recipient
		var skipped int32
		for _, r := range batch {
			if optedOut[r.ID] {
				skipped++
			} else {
				wanted = append(wanted, r)
			}
		}
		var sent, failed int32
		if len(wanted) > 0 {
			bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), batchTimeout)
			sent, failed = f.send.Email(bctx, a.Title, phase, wanted)
			cancel()
		}
		sctx, cancel := saving(ctx)
		n, err := f.q.ElectionAnnouncementProgress(sctx, buzz.ElectionAnnouncementProgressParams{
			LastMemberID: batch[len(batch)-1].ID, Sent: sent, Failed: failed, Skipped: skipped, ID: a.ID, Token: a.ClaimToken,
		})
		cancel()
		switch {
		case err != nil:
			failure = err
		case n == 0:
			failure = errLeaseLost
		}
	}
	post.Wait()
	if failure != nil || len(rest) > 0 {
		return false, failure
	}
	return f.finish(ctx, a)
}

// recipients is who an announcement goes to, by id, which is the order its place
// is kept in. Nominations are told to the members who meet the election's rule in
// the school year the announcement was queued in (queuedAt, as the flip's own
// clock was before the outbox), not the year it is drained in: a drain after the
// 1 August rollover must not tell the next year's cohort. Voting and the results
// go to the list that was frozen when voting opened.
func (f *Flow) recipients(ctx context.Context, e buzz.BuzzElection, phase Phase, queuedAt time.Time) ([]Recipient, error) {
	if phase == Nominating {
		window := terms.SchoolYearWindow(queuedAt)
		rows, err := f.q.ElectionRuleRecipients(ctx, buzz.ElectionRuleRecipientsParams{FromAt: window.From, ToAt: window.To, MinCheckIns: e.MinCheckIns})
		return recipientsOf(rows), err
	}
	rows, err := f.q.ElectionRollRecipients(ctx, e.ID)
	return recipientsOf(rows), err
}
