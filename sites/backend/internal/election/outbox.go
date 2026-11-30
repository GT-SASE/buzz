package election

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// The announcement of a phase is an outbox row, buzz_election_announcement: a flip
// writes it in its own transaction, so a flip that commits owes its announcement
// and one that rolls back owes none, and a drain sends it afterwards. The drain
// runs inside a request that something waits for (the facade's after() call to
// /internal/election/announcements/drain, an officer's call, the cron), so the
// sends never depend on a goroutine outliving a response.
//
// A drainer claims one row with FOR UPDATE SKIP LOCKED, which also stamps a lease
// (claimedAt, two minutes), and mails the members in id order, five at a time. After
// each batch it saves the last member id and what the batch sent, and renews the
// lease. A drainer that dies is resumed by the next one once the lease lapses, from
// the place saved, so at most one batch can be mailed twice.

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
	// an officer's 5 s inline drain ends within the 15 s the facade waits, and the
	// 50 s of the drain endpoint within the 60 s of the function.
	batchTimeout = 6 * time.Second
)

// announced reports whether a phase has a message. Closing the polls has none,
// and neither does reopening nominations, which the flow does not queue.
func announced(p Phase) bool { return p == Nominating || p == Voting || p == Published }

// Queue writes the announcement a phase change owes, through q, which must be the
// queries of that change's own transaction. It returns the row's id, or "" when
// nothing is owed: the phase has no message, or the flow has no Sender (the shadow
// stack's has none, and its pool could not write it).
func (f *Flow) Queue(ctx context.Context, q *buzz.Queries, electionID, title string, phase Phase) (string, error) {
	if f.send == nil || !announced(phase) {
		return "", nil
	}
	return q.ElectionAnnouncementEnqueue(ctx, buzz.ElectionAnnouncementEnqueueParams{ElectionId: electionID, Phase: string(phase), Title: title})
}

// Drained is what a Drain did: how many announcements it finished, and how many
// are still owed.
type Drained struct{ Finished, Owed int }

// Drain sends the announcements that are owed, oldest first, and starts no batch
// after startUntil. It is safe to run from several places at once: each row is held
// by one drainer at a time.
func (f *Flow) Drain(ctx context.Context, startUntil time.Time) (Drained, error) {
	var d Drained
	if f.send == nil {
		return d, nil
	}
	for ctx.Err() == nil && time.Now().Before(startUntil) {
		a, err := f.claim(ctx, "")
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return d, err
		}
		finished, err := f.work(ctx, a, startUntil)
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
		if _, err := f.work(ctx, a, time.Now().Add(budget)); err != nil {
			slog.ErrorContext(ctx, "election announcement failed", "err", err)
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		slog.ErrorContext(ctx, "election announcement could not be claimed", "err", err)
	}
	t, err := f.q.ElectionAnnouncementTotals(context.WithoutCancel(ctx), id)
	if err != nil {
		return none, true
	}
	channel := "off"
	if t.Channel.Valid {
		channel = t.Channel.String
	}
	return Notice{Sent: t.Sent, Failed: t.Failed, Skipped: t.Skipped, Channel: channel}, !t.Done
}

// work sends what is left of the announcement a, and reports whether it finished.
// A batch is started only before startUntil; one that has started runs to its own
// end (batchTimeout). The place is saved after every batch, and the lease is given
// up, with the place kept, when the budget ends or anything fails.
func (f *Flow) work(ctx context.Context, a buzz.ElectionAnnouncementClaimRow, startUntil time.Time) (finished bool, err error) {
	// What is saved must be saved even when the budget has ended.
	save := context.WithoutCancel(ctx)
	defer func() {
		if !finished {
			_ = f.q.ElectionAnnouncementRelease(save, a.ID)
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
	if phase == Voting && Phase(e.Phase) == Nominating {
		// Voting was reopened to nominations before the drain: there is nothing to
		// announce, and the post would say something that is no longer so.
		return true, f.q.ElectionAnnouncementFinish(save, a.ID)
	}
	to, err := f.recipients(ctx, e, phase)
	if err != nil {
		return false, err
	}
	optedOut, err := f.send.OptedOut(ctx)
	if err != nil {
		return false, err
	}

	// The post goes out beside the emails, once.
	var posted chan string
	if !a.Channel.Valid {
		posted = make(chan string, 1)
		go func() { posted <- f.send.Post(save, a.Title, phase) }()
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
			bctx, cancel := context.WithTimeout(save, batchTimeout)
			sent, failed = f.send.Email(bctx, a.Title, phase, wanted)
			cancel()
		}
		failure = f.q.ElectionAnnouncementProgress(save, buzz.ElectionAnnouncementProgressParams{
			LastMemberID: pgtype.Text{String: batch[len(batch)-1].ID, Valid: true},
			Sent:         sent, Failed: failed, Skipped: skipped, ID: a.ID,
		})
	}
	if posted != nil {
		if err := f.q.ElectionAnnouncementChannel(save, buzz.ElectionAnnouncementChannelParams{Channel: pgtype.Text{String: <-posted, Valid: true}, ID: a.ID}); failure == nil {
			failure = err
		}
	}
	if failure != nil || len(rest) > 0 {
		return false, failure
	}
	return true, f.q.ElectionAnnouncementFinish(save, a.ID)
}

// recipients is who an announcement goes to, by id, which is the order its place
// is kept in. Nominations are told to the members who meet the election's rule now;
// voting and the results, to the list that was frozen when voting opened.
func (f *Flow) recipients(ctx context.Context, e buzz.BuzzElection, phase Phase) ([]Recipient, error) {
	if phase == Nominating {
		window := terms.SchoolYearWindow(time.Now())
		rows, err := f.q.ElectionRuleRecipients(ctx, buzz.ElectionRuleRecipientsParams{FromAt: window.From, ToAt: window.To, MinCheckIns: e.MinCheckIns})
		return recipientsOf(rows), err
	}
	rows, err := f.q.ElectionRollRecipients(ctx, e.ID)
	return recipientsOf(rows), err
}
