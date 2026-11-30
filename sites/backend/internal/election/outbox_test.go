package election_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
)

// drain is a drain with a minute to start batches in.
func (r rig) drain(t *testing.T) election.Drained {
	t.Helper()
	out, err := r.flow.Drain(t.Context(), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// owedRows is how many announcements are queued and not finished.
func (r rig) owedRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_election_announcement WHERE "sentAt" IS NULL`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// row is the outbox row of the one announcement a test queued.
type row struct {
	Phase                 string
	Sent, Failed, Skipped int
	Channel, Last         *string
	Claimed, Done         *time.Time
}

func (r rig) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (r rig) row(t *testing.T) row {
	t.Helper()
	var got row
	err := r.pool.QueryRow(t.Context(), `SELECT phase, sent, failed, skipped, channel, "lastMemberId", "claimedAt", "sentAt" FROM buzz_election_announcement`).
		Scan(&got.Phase, &got.Sent, &got.Failed, &got.Skipped, &got.Channel, &got.Last, &got.Claimed, &got.Done)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// members seeds n members, m01 to mNN, each with a counted check-in, so that
// bytewise order is numeric.
func (r rig) members(t *testing.T, n int) []string {
	t.Helper()
	var ids []string
	for i := 1; i <= n; i++ {
		ids = append(ids, r.member(t, fmt.Sprintf("m%02d", i), 1))
	}
	return ids
}

// opened is an election with n members on its frozen list, opened by an officer
// with no budget to send in, so its announcement is queued and unsent.
func (r rig) opened(t *testing.T, n int) string {
	t.Helper()
	ids := r.members(t, n)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Candidates: ids[:1]})
	if res := r.officerAdvance(t, e.ID, election.Voting); !res.Pending || r.sent.Count() != 0 {
		t.Fatalf("opening = %+v with %d sent, want the announcement queued and not sent", res, r.sent.Count())
	}
	return e.ID
}

func TestAnnouncementsAreMailedInIdOrderFiveAtATimeAndTheRowKeepsTheCounts(t *testing.T) {
	// ports: notify.ts SEND_BATCH and notifyElectionPhase; the rest is the outbox.
	r := newRig(t)
	r.opened(t, 12)

	if out := r.drain(t); out.Finished != 1 || out.Owed != 0 {
		t.Fatalf("drain = %+v, want the one announcement finished", out)
	}

	var sizes []int
	for _, b := range r.sent.Batches {
		sizes = append(sizes, len(b))
	}
	if !slices.Equal(sizes, []int{5, 5, 2}) {
		t.Errorf("batches = %v, want five at a time", sizes)
	}
	if got := r.sent.Calls[0].Recipients; !slices.IsSorted(got) || len(got) != 12 {
		t.Errorf("recipients = %v, want all twelve, in id order", got)
	}
	got := r.row(t)
	if got.Sent != 12 || got.Failed != 0 || got.Skipped != 0 || got.Channel == nil || *got.Channel != "posted" || got.Last == nil || *got.Last != "m12" || got.Done == nil || got.Claimed != nil {
		t.Errorf("row = %+v, want 12 sent, posted, the last member kept, finished and let go", got)
	}
}

func TestOptedOutMembersAreSkippedAndFailuresCounted(t *testing.T) {
	r := newRig(t)
	r.opened(t, 12)
	r.sent.Out = map[string]bool{"m02": true, "m03": true}
	r.sent.Failed = true

	r.drain(t)

	if got := r.row(t); got.Sent != 0 || got.Failed != 10 || got.Skipped != 2 || got.Done == nil {
		t.Errorf("row = %+v, want 10 failed, 2 skipped and the announcement finished all the same", got)
	}
	if r.sent.Mailed("m02") != 0 || r.sent.Mailed("m03") != 0 || r.sent.Mailed("m04") != 1 {
		t.Error("an opted-out member was mailed, or one who was not was not")
	}
}

func TestADrainThatDiedIsResumedFromItsPlaceOnceTheLeaseHasLapsed(t *testing.T) {
	r := newRig(t)
	r.opened(t, 12)
	// A drainer that took the row and saved its place after the fifth member, then
	// died in the loop: the state it leaves is what it saved before the loop, the
	// post claimed (its result is saved only when the post comes back, which it did
	// not live to see), and the counts of the batch it finished.
	r.exec(t, `UPDATE buzz_election_announcement SET "claimedAt" = now() - interval '30 seconds', "claimToken" = gen_random_uuid(), "lastMemberId" = 'm05', sent = 5, channel = 'pending'`)

	// Within the lease nobody else takes it.
	if out := r.drain(t); out.Finished != 0 || out.Owed != 1 || r.sent.Count() != 0 {
		t.Fatalf("drain within the lease = %+v with %d announcements sent, want it left alone", out, r.sent.Count())
	}

	r.exec(t, `UPDATE buzz_election_announcement SET "claimedAt" = now() - interval '3 minutes'`)
	if out := r.drain(t); out.Finished != 1 || out.Owed != 0 {
		t.Fatalf("drain after the lease = %+v, want it resumed and finished", out)
	}

	for i := 1; i <= 12; i++ {
		id := fmt.Sprintf("m%02d", i)
		if want := map[bool]int{true: 0, false: 1}[i <= 5]; r.sent.Mailed(id) != want {
			t.Errorf("%s was mailed %d times, want %d: only those after the saved place", id, r.sent.Mailed(id), want)
		}
	}
	if got := r.row(t); got.Sent != 12 || r.sent.Calls[0].Posted != 0 || got.Channel == nil || *got.Channel != "pending" {
		t.Errorf("row = %+v with %d posts, want 12 sent in all and no second post, whose result nobody saw", got, r.sent.Calls[0].Posted)
	}
}

func TestDrainsRunningTogetherSendEachEmailOnce(t *testing.T) {
	// The facade's drain, another request's and the cron's can overlap: SKIP LOCKED
	// leaves the row to the first, and the rest find nothing to take.
	r := newRig(t)
	ids := r.members(t, 12)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Candidates: ids[:1]})
	r.officerAdvance(t, e.ID, election.Voting)
	r.sent.Each = func(context.Context, []string) { time.Sleep(30 * time.Millisecond) }

	var finished atomic.Int64
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			out, err := r.flow.Drain(t.Context(), time.Now().Add(time.Minute))
			if err != nil {
				t.Error(err)
			}
			finished.Add(int64(out.Finished))
		})
	}
	wg.Wait()

	if finished.Load() != 1 {
		t.Errorf("drains finished %d announcements between them, want 1", finished.Load())
	}
	for _, id := range ids {
		if n := r.sent.Mailed(id); n != 1 {
			t.Errorf("%s was mailed %d times, want once", id, n)
		}
	}
	if r.sent.Calls[0].Posted != 1 {
		t.Errorf("channel posts = %d, want 1", r.sent.Calls[0].Posted)
	}
}

func TestACallThatRunsOutOfBudgetKeepsItsPlaceAndADrainFinishes(t *testing.T) {
	// An officer's call sends for as long as its budget lasts. Out of it, the lease
	// is given up with the place kept, so the next drain takes it at once and no
	// one is mailed twice.
	r := newRig(t)
	ids := r.members(t, 12)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Candidates: ids[:1]})
	r.sent.Each = func(context.Context, []string) { time.Sleep(1100 * time.Millisecond) }

	res, err := r.flow.Advance(t.Context(), election.Options{ElectionID: e.ID, To: election.Voting, ActorID: "officer", Inline: time.Second})
	if err != nil {
		t.Fatal(err)
	}

	if !res.Pending || res.Notice.Sent != 5 || res.Notice.Channel != "posted" {
		t.Fatalf("Advance = %+v, want the first batch of five sent, the post made and the rest still owed", res)
	}
	if got := r.row(t); got.Last == nil || *got.Last != "m05" || got.Claimed != nil || got.Done != nil {
		t.Fatalf("row = %+v, want the place after m05 kept and the lease let go", got)
	}

	r.sent.Each = nil
	if out := r.drain(t); out.Finished != 1 {
		t.Fatalf("drain = %+v, want the rest sent", out)
	}
	for _, id := range ids {
		if n := r.sent.Mailed(id); n != 1 {
			t.Errorf("%s was mailed %d times, want once", id, n)
		}
	}
	if got := r.row(t); got.Sent != 12 || r.sent.Calls[0].Posted != 1 {
		t.Errorf("row = %+v with %d posts, want 12 sent and one post in all", got, r.sent.Calls[0].Posted)
	}
}

func TestAnInlineBudgetSendsAListThatFitsInTheCall(t *testing.T) {
	r := newRig(t)
	ids := r.members(t, 3)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Candidates: ids[:1]})

	res, err := r.flow.Advance(t.Context(), election.Options{ElectionID: e.ID, To: election.Voting, ActorID: "officer", Inline: 5 * time.Second})

	if err != nil || res.Pending || res.Notice.Sent != 3 || res.Notice.Channel != "posted" {
		t.Errorf("Advance = %+v (%v), want the three told and the call to owe nothing", res, err)
	}
}

func TestAFlipQueuesTheAnnouncementInItsOwnTransaction(t *testing.T) {
	r := newRig(t)
	ids := r.members(t, 2)

	t.Run("a flip that is refused queues nothing", func(t *testing.T) {
		e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Nobody", Candidates: nil})
		if _, err := r.flow.Advance(t.Context(), election.Options{ElectionID: e.ID, To: election.Voting, ActorID: "officer"}); err == nil {
			t.Fatal("opening with nobody approved succeeded")
		}
		if n := r.owedRows(t); n != 0 {
			t.Errorf("%d announcements queued, want none", n)
		}
	})

	t.Run("an announcement written in a transaction that rolls back is gone", func(t *testing.T) {
		e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Candidates: ids[:1]})
		err := pgx.BeginFunc(t.Context(), r.pool, func(tx pgx.Tx) error {
			if _, err := r.flow.Queue(t.Context(), buzz.New(tx), e.ID, "Board", election.Voting); err != nil {
				return err
			}
			return errors.New("the change failed after the announcement was written")
		})
		if err == nil || r.owedRows(t) != 0 {
			t.Errorf("rollback = %v with %d announcements queued, want the failure and none", err, r.owedRows(t))
		}
	})
}

func TestOnlyTheStepsThatHaveAMessageAreQueued(t *testing.T) {
	r := newRig(t)
	ids := r.members(t, 2)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Candidates: ids[:1]})

	for _, to := range []election.Phase{election.Voting, election.Closed, election.Published} {
		r.officerAdvance(t, e.ID, to)
	}

	rows, err := r.pool.Query(t.Context(), `SELECT phase FROM buzz_election_announcement ORDER BY "createdAt", id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var phases []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		phases = append(phases, p)
	}
	if !slices.Equal(phases, []string{"voting", "published"}) {
		t.Errorf("queued %v, want voting and the results, not the close", phases)
	}
	// The results made the announcement of voting stale, and it was never sent.
	var finished, owed int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE "sentAt" IS NOT NULL), count(*) FILTER (WHERE "sentAt" IS NULL) FROM buzz_election_announcement`).Scan(&finished, &owed); err != nil {
		t.Fatal(err)
	}
	if finished != 1 || owed != 1 {
		t.Errorf("%d finished and %d owed, want the older one finished and the results owed", finished, owed)
	}
	if r.drain(t).Finished != 1 || r.sent.Count() != 1 || r.sent.Calls[0].Phase != election.Published {
		t.Errorf("sent %+v, want only the results", r.sent.Calls)
	}
}

func TestAnAnnouncementOfAPhaseTheElectionHasLeftIsFinishedUnsent(t *testing.T) {
	// The message says what is so, so it goes only while the election is in the
	// phase of the row: closing the polls before the drain makes "Voting is open"
	// false, and a post of it would mislead.
	r := newRig(t)
	id := r.opened(t, 3)
	r.officerAdvance(t, id, election.Closed)

	if out := r.drain(t); out.Finished != 1 || out.Owed != 0 {
		t.Fatalf("drain = %+v, want the stale announcement finished", out)
	}
	if r.sent.Count() != 0 || r.row(t).Done == nil || r.row(t).Sent != 0 {
		t.Errorf("%d sent, row %+v; want nothing sent, and the row finished", r.sent.Count(), r.row(t))
	}
}

func TestADrainerThatLostItsLeaseStopsAndChangesNothing(t *testing.T) {
	// A save that stalled past the lease lets a second drainer take the row. The
	// first, at its next save, finds the row is not its own: it stops (no more
	// batches), does not move the place back, and its release does not clear the
	// lease that is the new holder's.
	r := newRig(t)
	r.opened(t, 12)
	var token string
	r.sent.Each = func(context.Context, []string) {
		if r.sent.Count() > 0 && token != "" {
			return
		}
		// The first batch is in the air: another drainer takes over.
		r.exec(t, `UPDATE buzz_election_announcement SET "claimToken" = gen_random_uuid()`)
		if err := r.pool.QueryRow(t.Context(), `SELECT "claimToken"::text FROM buzz_election_announcement`).Scan(&token); err != nil {
			t.Error(err)
		}
	}

	out, err := r.flow.Drain(t.Context(), time.Now().Add(time.Minute))

	if err != nil || out.Finished != 0 {
		t.Fatalf("Drain = %+v, %v; want it to stop quietly", out, err)
	}
	if n := len(r.sent.Batches); n != 1 {
		t.Errorf("%d batches were mailed, want the one that was in the air", n)
	}
	var held string
	var last *string
	var claimed *time.Time
	if err := r.pool.QueryRow(t.Context(), `SELECT "claimToken"::text, "lastMemberId", "claimedAt" FROM buzz_election_announcement`).Scan(&held, &last, &claimed); err != nil {
		t.Fatal(err)
	}
	if held != token || last != nil || claimed == nil {
		t.Errorf("row holds %q (want %q), place %v, claimed %v; want the new holder's lease and the place untouched", held, token, last, claimed)
	}
}

func TestADeletedElectionStopsADrainThatIsMailingIt(t *testing.T) {
	r := newRig(t)
	id := r.opened(t, 12)
	r.sent.Each = func(context.Context, []string) {
		if len(r.sent.Batches) == 0 {
			r.exec(t, `DELETE FROM buzz_election WHERE id = $1`, id)
		}
	}

	if _, err := r.flow.Drain(t.Context(), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	if n := len(r.sent.Batches); n != 1 {
		t.Errorf("%d batches were mailed after the election was deleted, want only the one in the air", n)
	}
}

func TestThePlaceOnlyMovesForward(t *testing.T) {
	r := newRig(t)
	r.opened(t, 12)
	q := buzz.New(r.pool)
	a, err := q.ElectionAnnouncementClaim(t.Context(), pgtype.Text{})
	if err != nil {
		t.Fatal(err)
	}
	save := func(last string) int64 {
		n, err := q.ElectionAnnouncementProgress(t.Context(), buzz.ElectionAnnouncementProgressParams{LastMemberID: last, ID: a.ID, Token: a.ClaimToken})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if save("m08") != 1 || save("m05") != 0 || save("m08") != 0 || save("m09") != 1 {
		t.Error("the place moved backwards or stood still, or would not move on")
	}
	if got := r.row(t); got.Last == nil || *got.Last != "m09" {
		t.Errorf("place = %v, want m09", got.Last)
	}
}

func TestThePostIsClaimedBeforeItIsMade(t *testing.T) {
	// Whatever a drainer does after this point, a successor must not post again.
	r := newRig(t)
	r.opened(t, 3)
	var channel *string
	r.sent.Each = func(context.Context, []string) {
		if err := r.pool.QueryRow(t.Context(), `SELECT channel FROM buzz_election_announcement`).Scan(&channel); err != nil {
			t.Error(err)
		}
	}

	r.drain(t)

	if channel == nil {
		t.Error("the first batch was mailed before the post was claimed")
	}
	if got := r.row(t); got.Channel == nil || *got.Channel != "posted" || r.sent.Calls[0].Posted != 1 {
		t.Errorf("row %+v with %d posts, want the one post, saved", got, r.sent.Calls[0].Posted)
	}
}

func TestNominationsGoToTheCohortOfTheYearTheyWereQueuedIn(t *testing.T) {
	// A row drained after the 1 August rollover must not tell the next year's
	// cohort: the members are those who met the rule when the announcement was
	// queued. The row is queued a year back here, which is a drain a year late.
	r := newRig(t)
	r.member(t, "old", 1)
	r.member(t, "new", 1)
	then := time.Now().AddDate(-1, 0, 0)
	r.exec(t, `UPDATE buzz_event_check_in SET "checkedInAt" = $1 WHERE "userId" = 'old'`, then)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Candidates: []string{"new"}})
	r.exec(t, `INSERT INTO buzz_election_announcement ("electionId", phase, title, "createdAt") VALUES ($1, 'nominating', 'Board', $2)`, e.ID, then)

	r.drain(t)

	if r.sent.Mailed("old") != 1 || r.sent.Mailed("new") != 0 {
		t.Errorf("old was mailed %d times and new %d, want the cohort of the year it was queued in: old once, new never", r.sent.Mailed("old"), r.sent.Mailed("new"))
	}
}

func TestADrainWhoseRequestEndsWithinABatchStartsNone(t *testing.T) {
	// A batch ends within its own 6 s, so one may start only that long before the
	// context does: a slow run of flips cannot push a batch past the function's end.
	r := newRig(t)
	r.opened(t, 12)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()

	out, err := r.flow.Drain(ctx, time.Now().Add(time.Minute))

	if err != nil || out.Finished != 0 || out.Owed != 1 || r.sent.Count() != 0 {
		t.Errorf("Drain = %+v (%v) with %d sent, want nothing started and the announcement still owed", out, err, r.sent.Count())
	}
}

func TestReopeningVotingBeforeTheDrainLeavesNothingToSay(t *testing.T) {
	r := newRig(t)
	id := r.opened(t, 3)
	r.officerAdvance(t, id, election.Nominating)

	if out := r.drain(t); out.Finished != 1 {
		t.Fatalf("drain = %+v, want the stale announcement finished", out)
	}

	if r.sent.Count() != 0 || r.row(t).Done == nil {
		t.Errorf("%d announcements sent, row %+v; want none sent, and the row finished", r.sent.Count(), r.row(t))
	}
}

func TestReopeningAndOpeningVotingAgainAnnouncesItOnce(t *testing.T) {
	// Voting opened, put back to nominations, and opened again before any drain:
	// the second opening makes the first announcement stale, so each member is
	// told once, not twice.
	r := newRig(t)
	id := r.opened(t, 6)
	r.officerAdvance(t, id, election.Nominating)
	r.officerAdvance(t, id, election.Voting)

	var finished, owed int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE "sentAt" IS NOT NULL), count(*) FILTER (WHERE "sentAt" IS NULL) FROM buzz_election_announcement`).Scan(&finished, &owed); err != nil {
		t.Fatal(err)
	}
	if finished != 1 || owed != 1 {
		t.Fatalf("%d finished and %d owed, want the first opening finished unsent and the second owed", finished, owed)
	}

	r.drain(t)

	for i := 1; i <= 6; i++ {
		if id := fmt.Sprintf("m%02d", i); r.sent.Mailed(id) != 1 {
			t.Errorf("%s was mailed %d times, want once", id, r.sent.Mailed(id))
		}
	}
}

func TestADeletedElectionTakesItsAnnouncementWithIt(t *testing.T) {
	r := newRig(t)
	id := r.opened(t, 3)
	r.exec(t, `DELETE FROM buzz_election WHERE id = $1`, id)

	if out := r.drain(t); out.Finished != 0 || out.Owed != 0 || r.sent.Count() != 0 {
		t.Errorf("drain = %+v with %d sent, want nothing to do", out, r.sent.Count())
	}
}

func TestAFlowWithNoSenderQueuesAndSendsNothing(t *testing.T) {
	// The shadow stack's flow has none: its pool is read only, and nothing it does
	// is a reason to tell anyone.
	r := newRig(t)
	ids := r.members(t, 2)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Candidates: ids[:1]})
	silent := election.New(r.pool, nil)

	res, err := silent.Advance(t.Context(), election.Options{ElectionID: e.ID, To: election.Voting, ActorID: "officer", Inline: time.Second})
	if err != nil || !res.Changed || res.Pending || res.Notice.Channel != "off" {
		t.Fatalf("Advance = %+v (%v), want the flip, with nothing owed and no channel", res, err)
	}
	if r.owedRows(t) != 0 {
		t.Error("a flow with no sender queued an announcement")
	}

	// And a drain of its own takes nothing: not its own, and not another stack's.
	r.exec(t, `INSERT INTO buzz_election_announcement ("electionId", phase, title) VALUES ($1, 'voting', 'Board')`, e.ID)
	if out, err := silent.Drain(t.Context(), time.Now().Add(time.Minute)); err != nil || out.Finished != 0 {
		t.Errorf("Drain = %+v (%v), want it to do nothing", out, err)
	}
	if got, pending := silent.DrainOne(t.Context(), "", time.Minute); pending || got.Channel != "off" || r.sent.Count() != 0 || r.owedRows(t) != 1 {
		t.Errorf("DrainOne with no id = %+v, pending %v; want it to take nothing", got, pending)
	}
}
