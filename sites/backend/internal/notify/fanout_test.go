package notify

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// slowMail is a transport whose every send takes the time its recipient was given,
// as a mail server's does, and ends early when its context does. It counts what
// it was asked for, what finished, and how many sends overlapped.
type slowMail struct {
	latency func(to string) time.Duration
	mu      sync.Mutex
	done    int
	started int
	live    int
	mostIn  int
	order   []string // who each send was for, in the order they started
}

func (s *slowMail) Send(ctx context.Context, m mail.Message) error {
	s.mu.Lock()
	s.started++
	s.order = append(s.order, m.To)
	s.live++
	s.mostIn = max(s.mostIn, s.live)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.live--
		s.mu.Unlock()
	}()
	select {
	case <-time.After(s.latency(m.To)):
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	s.done++
	s.mu.Unlock()
	return nil
}

// seeded is n latencies in [lo, hi), the same every run.
func seeded(n int, lo, hi time.Duration) []time.Duration {
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: a seeded shape for a test, not a secret.
	out := make([]time.Duration, n)
	for i := range out {
		out[i] = lo + time.Duration(rng.Int64N(int64(hi-lo)))
	}
	return out
}

// byMember is the latency of "m<i>@example.com", as members() names them.
func byMember(lat []time.Duration) func(string) time.Duration {
	return func(to string) time.Duration {
		i, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(to, "m"), "@example.com"))
		return lat[i]
	}
}

// lockstep is how long the old waves took: five at a time, each wave as long as its
// slowest send.
func lockstep(lat []time.Duration) (total time.Duration) {
	for i := 0; i < len(lat); i += sendBatch {
		var slowest time.Duration
		for _, d := range lat[i:min(i+sendBatch, len(lat))] {
			slowest = max(slowest, d)
		}
		total += slowest
	}
	return total
}

// pooled is how long sendBatch workers take on lat in order, each taking the next
// as soon as it is free.
func pooled(lat []time.Duration) time.Duration {
	free := make([]time.Duration, sendBatch)
	for _, d := range lat {
		w := 0
		for i := range free {
			if free[i] < free[w] {
				w = i
			}
		}
		free[w] += d
	}
	var end time.Duration
	for _, t := range free {
		end = max(end, t)
	}
	return end
}

func rigWith(m mail.Transport) *rig {
	r := newRig()
	r.n.Mail.Transport = m
	return r
}

// warm dials the pool and runs the opt-out read once. A pool dials on its first
// query, 50 ms on an idle machine and over 100 ms on a loaded one, so a test that
// gives the read a short time (a Lookup, or a deadline) would fail for the dial and
// not for the behavior it is about.
func warm(t testing.TB, q *buzz.Queries) {
	t.Helper()
	if _, err := OptedOutOf(t.Context(), q, CategoryEvent); err != nil {
		t.Fatal(err)
	}
}

func TestEventChangeOneSlowSendDoesNotStallTheRest(t *testing.T) {
	pool, _ := testdb.New(t)
	q := buzz.New(pool)
	// 50 members, each send 20 to 160 ms, the shape of the real thing at a fifth
	// of its size: some sends are slow and the rest should not wait for them.
	lat := seeded(50, 20*time.Millisecond, 160*time.Millisecond)
	mailer := &slowMail{latency: byMember(lat)}
	r := rigWith(mailer)

	start := time.Now()
	got := r.n.EventChange(t.Context(), q, Moved, one(fallGBM, members(50)), nil, false)
	wall := time.Since(start)

	if got != (Notice{Sent: 50, Channel: ChannelOff}) {
		t.Errorf("notice = %+v", got)
	}
	if mailer.mostIn != sendBatch {
		t.Errorf("%d sends overlapped at most, want %d", mailer.mostIn, sendBatch)
	}
	waves, pool5 := lockstep(lat), pooled(lat)
	t.Logf("wall %v; waves of %d would take %v, a pool of %d %v", wall, sendBatch, waves, sendBatch, pool5)
	if wall >= waves {
		t.Errorf("took %v, no better than the %v the waves of %d took", wall, waves, sendBatch)
	}
}

func TestEventChangeSpreadsAnEditsOccurrencesOverOnePoolAndLooksUpOptOutsOnce(t *testing.T) {
	pool, _ := testdb.New(t)
	for i := range 3 {
		if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_user (id, email) VALUES ($1, $2)`, fmt.Sprintf("m%d", i), fmt.Sprintf("m%d@example.com", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO buzz_notification_preference ("userId", "eventEmails") VALUES ('m1', false)`); err != nil {
		t.Fatal(err)
	}
	counted := &countingDB{DBTX: pool}
	q := buzz.New(counted)
	const occurrences = 10
	var series []Occurrence
	for i := range occurrences {
		e := fallGBM
		e.ID = fmt.Sprintf("evt-%d", i)
		series = append(series, one(e, members(3))...)
	}
	mailer := &slowMail{latency: func(string) time.Duration { return 100 * time.Millisecond }}
	r := rigWith(mailer)

	start := time.Now()
	got := r.n.EventChange(t.Context(), q, Moved, series, nil, false)
	wall := time.Since(start)

	// m1 opted out: two sent and one skipped in each occurrence.
	if want := (Notice{Sent: 2 * occurrences, Skipped: occurrences, Channel: ChannelOff}); got != want {
		t.Errorf("notice = %+v, want %+v", got, want)
	}
	if n := counted.queries("buzz_notification_preference"); n != 1 {
		t.Errorf("the opt-outs were read %d times for one edit, want once", n)
	}
	// 20 sends on 5 senders are 4 rounds. Occurrence by occurrence, the two sends
	// of each would have been 10 rounds.
	if limit := 7 * 100 * time.Millisecond; wall >= limit {
		t.Errorf("took %v, want under %v", wall, limit)
	}
	if mailer.mostIn > sendBatch {
		t.Errorf("%d sends overlapped, want at most %d", mailer.mostIn, sendBatch)
	}
}

// countingDB counts the queries that mention a table.
type countingDB struct {
	buzz.DBTX
	mu  sync.Mutex
	sql []string
}

func (c *countingDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	c.mu.Lock()
	c.sql = append(c.sql, sql)
	c.mu.Unlock()
	return c.DBTX.Query(ctx, sql, args...)
}

func (c *countingDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return c.DBTX.Exec(ctx, sql, args...)
}

func (c *countingDB) queries(table string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.sql {
		if strings.Contains(s, table) {
			n++
		}
	}
	return n
}

func TestEventChangeEndsWithItsDeadlineAndCountsWhatWasNotSentAsFailed(t *testing.T) {
	pool, _ := testdb.New(t)
	q := buzz.New(pool)
	warm(t, q)

	t.Run("a mail server that never answers", func(t *testing.T) {
		mailer := &slowMail{latency: func(string) time.Duration { return time.Hour }}
		r := rigWith(mailer)
		r.n.Webhook = webhook
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()

		start := time.Now()
		got := r.n.EventChange(ctx, q, Moved, one(fallGBM, members(50)), nil, true)

		if wall := time.Since(start); wall > 2*time.Second {
			t.Errorf("took %v for a deadline of 200ms", wall)
		}
		// Five were started and cut off, 45 never started: all 50 are failed, and the
		// channel post, which does not wait for the mail, still went out.
		if got != (Notice{Failed: 50, Channel: ChannelPosted}) {
			t.Errorf("notice = %+v", got)
		}
		if mailer.started != sendBatch {
			t.Errorf("%d sends started, want only the first %d", mailer.started, sendBatch)
		}
		if !strings.Contains(r.log.String(), "Messages not sent") {
			t.Error("the log does not say messages were left unsent")
		}
	})

	t.Run("some of the messages made it", func(t *testing.T) {
		mailer := &slowMail{latency: func(string) time.Duration { return 100 * time.Millisecond }}
		r := rigWith(mailer)
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()

		got := r.n.EventChange(ctx, q, Moved, one(fallGBM, members(50)), nil, false)

		// Rounds of five go out until the deadline cuts the rest off. How many rounds
		// fit depends on the machine, so this asks only for some sent and the rest
		// failed, 50 in all.
		if got.Sent <= 0 || got.Sent >= 50 || got.Failed != 50-got.Sent {
			t.Errorf("notice = %+v, want some sent and the rest failed, 50 in all", got)
		}
	})
}

// gated is a transport that holds one recipient's message until the others' have
// gone out, as a slow promotion does while the rest of an edit waits behind it.
type gated struct {
	slow    string
	others  int // how many other messages free the slow one
	mu      sync.Mutex
	freed   chan struct{}
	done    int
	slowEnd bool
}

func (g *gated) Send(ctx context.Context, m mail.Message) error {
	if m.To == g.slow {
		select {
		case <-g.freed:
			g.mu.Lock()
			g.slowEnd = true
			g.mu.Unlock()
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.done++; g.done == g.others {
		close(g.freed)
	}
	return nil
}

// An edit's promotions and its invites are one queue for one set of senders. A
// promotion that is slow holds one sender; the invites go out through the others,
// and the promotion is not waited for before they start.
func TestEventChangeSendsTheInvitesWhileAPromotionIsStillGoing(t *testing.T) {
	pool, _ := testdb.New(t)
	q := buzz.New(pool)
	g := &gated{slow: "slow@example.com", others: 20, freed: make(chan struct{})}
	r := rigWith(g)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	seated := []Promotion{{Event: fallGBM, Members: []Recipient{{ID: "slow", Email: "slow@example.com"}}}}

	got := r.n.EventChange(ctx, q, Moved, one(fallGBM, members(20)), seated, false)

	// The invites are counted; the promotion is not, and it went out too.
	if got != (Notice{Sent: 20, Channel: ChannelOff}) {
		t.Errorf("notice = %+v, want the 20 invites sent", got)
	}
	if !g.slowEnd {
		t.Error("the promotion was not sent")
	}
}

// hangs is a lookup that never answers: it ends only with the context it is given.
func hangs(ctx context.Context) ([]Recipient, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// The members an edit moved onto a seat do not depend on any lookup: they are queued
// and sent before one, and while one hangs. A lookup that runs to the deadline of the
// messages must not leave them unsent, for nothing tells them later.
func TestEventChangeTellsThePromotedMembersWhileALookupHangsUntilTheDeadline(t *testing.T) {
	pool, _ := testdb.New(t)
	q := buzz.New(pool)
	r := newRig()
	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	seated := []Promotion{{Event: fallGBM, Members: []Recipient{{ID: "p0", Email: "p0@example.com"}, {ID: "p1", Email: "p1@example.com"}, {ID: "p2", Email: "p2@example.com"}}}}

	start := time.Now()
	got := r.n.EventChange(ctx, q, Moved, one(fallGBM, hangs), seated, false)

	if wall := time.Since(start); wall > 2*time.Second {
		t.Errorf("took %v for a deadline of 400ms", wall)
	}
	// The lookup failed, which counts as one, and the three promotions went out.
	if got != (Notice{Failed: 1, Channel: ChannelOff}) {
		t.Errorf("notice = %+v", got)
	}
	if sent := tos(r.m.sent); !slices.Equal(sent, []string{"p0@example.com", "p1@example.com", "p2@example.com"}) {
		t.Errorf("sent to %v, want the three promoted members", sent)
	}
}

// A lookup has its own time, well under the deadline of the messages. The one that
// hangs costs the occurrences after it that time, and they are still told.
func TestEventChangeLooksUpTheOccurrencesAfterOneThatHangs(t *testing.T) {
	pool, _ := testdb.New(t)
	q := buzz.New(pool)
	warm(t, q)
	r := newRig()
	r.n.Lookup = 100 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	later := fallGBM
	later.ID = "evt-2"
	occurrences := []Occurrence{{Event: fallGBM, Recipients: hangs}, {Event: later, Recipients: members(3)}}

	start := time.Now()
	got := r.n.EventChange(ctx, q, Moved, occurrences, nil, false)

	if wall := time.Since(start); wall > 3*time.Second {
		t.Errorf("took %v: the lookup that hangs should end at its own 100ms", wall)
	}
	if got != (Notice{Sent: 3, Failed: 1, Channel: ChannelOff}) {
		t.Errorf("notice = %+v, want the second occurrence's 3 sent and the first's lookup failed", got)
	}
}

// slowMembers is the Recipients of occurrence i: three members of its own, found
// after the time a read takes, as a database that is slow does.
func slowMembers(i int, took time.Duration) func(context.Context) ([]Recipient, error) {
	return func(ctx context.Context) ([]Recipient, error) {
		select {
		case <-time.After(took):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		out := make([]Recipient, 3)
		for j := range out {
			out[j] = Recipient{ID: fmt.Sprintf("o%dm%d", i, j), Email: fmt.Sprintf("o%dm%d@example.com", i, j)}
		}
		return out, nil
	}
}

// An occurrence's invites are queued when its own read returns, so the reads of the
// occurrences after it, however slow, do not hold them back. Here the reads of ten
// occurrences take 1.5 s together, over the second the messages have: the first ones
// are told, and the last are not read at all, and counted failed. Reading them all
// first left nobody told, as the opt-outs were read after them, with the time gone.
func TestEventChangeSendsAnOccurrencesInvitesAsSoonAsItsLookupReturns(t *testing.T) {
	pool, _ := testdb.New(t)
	q := buzz.New(pool)
	warm(t, q)
	r := newRig()
	var series []Occurrence
	for i := range 10 {
		e := fallGBM
		e.ID = fmt.Sprintf("evt-%d", i)
		series = append(series, Occurrence{Event: e, Recipients: slowMembers(i, 150*time.Millisecond)})
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	start := time.Now()
	got := r.n.EventChange(ctx, q, Moved, series, nil, false)

	if wall := time.Since(start); wall > 3*time.Second {
		t.Errorf("took %v for a deadline of 1 s", wall)
	}
	if got.Sent < 3 || got.Sent >= 30 || got.Failed == 0 {
		t.Errorf("notice = %+v, want the first occurrences' invites sent and the last read too late", got)
	}
	if sent := tos(r.m.sent); !slices.Contains(sent, "o0m0@example.com") || slices.Contains(sent, "o9m0@example.com") {
		t.Errorf("sent to %v, want the first occurrence told and the last not", sent)
	}
}

// The reads of who to tell together get half of the time the messages have, so what
// they find has the other half to go out in. Five reads of 200 ms under a second: the
// ones that end by half a second are told, and the rest are not read at all. Without
// the cap the reads would go on to 800 ms and tell four.
func TestEventChangeStopsReadingWhenHalfOfItsTimeIsGone(t *testing.T) {
	pool, _ := testdb.New(t)
	q := buzz.New(pool)
	warm(t, q)
	r := newRig()
	var series []Occurrence
	for i := range 5 {
		e := fallGBM
		e.ID = fmt.Sprintf("evt-%d", i)
		series = append(series, Occurrence{Event: e, Recipients: slowMembers(i, 200*time.Millisecond)})
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	got := r.n.EventChange(ctx, q, Moved, series, nil, false)

	if got.Sent < 3 || got.Sent > 6 || got.Failed < 3 {
		t.Errorf("notice = %+v, want the first two occurrences' invites sent and the rest failed unread", got)
	}
}

// A member's own message and the promotions share one set of senders: never more
// than sendBatch on the wire, and the member's own is among the first to start, not
// behind a line of promotions.
func TestMemberChangeKeepsToSendBatchOnTheWireAndSendsTheMembersOwnFirst(t *testing.T) {
	mailer := &slowMail{latency: func(string) time.Duration { return 100 * time.Millisecond }}
	r := rigWith(mailer)
	var line []Recipient
	for i := range 12 {
		line = append(line, Recipient{ID: fmt.Sprintf("p%d", i), Email: fmt.Sprintf("p%d@example.com", i)})
	}
	var ownSent bool
	own := func(ctx context.Context) bool {
		ownSent = r.n.PromotionInvite(ctx, fallGBM, "own@example.com")
		return ownSent
	}

	got := r.n.MemberChange(t.Context(), fallGBM, own, line)

	if !ownSent || got != (Notice{Sent: 12, Channel: ChannelOff}) {
		t.Errorf("own sent %v, notice = %+v, want the 12 promotions sent and own too", ownSent, got)
	}
	if mailer.mostIn != sendBatch {
		t.Errorf("%d sends on the wire at once, want %d: the member's own message is one of them", mailer.mostIn, sendBatch)
	}
	if i := slices.Index(mailer.order, "own@example.com"); i < 0 || i >= sendBatch {
		t.Errorf("own message started %dth, want among the first %d: %v", i+1, sendBatch, mailer.order)
	}
}

func TestMemberChangePromotionsEndWithTheCeiling(t *testing.T) {
	r := rigWith(&slowMail{latency: func(string) time.Duration { return time.Hour }})
	r.n.Ceiling = 100 * time.Millisecond
	promoted := []Recipient{{ID: "a", Email: "a@example.com"}, {ID: "b", Email: "b@example.com"}}

	start := time.Now()
	got := r.n.MemberChange(t.Context(), fallGBM, nil, promoted)

	if got != (Notice{Failed: 2, Channel: ChannelOff}) || time.Since(start) > 2*time.Second {
		t.Errorf("notice = %+v after %v", got, time.Since(start))
	}
}

func TestWithBudget(t *testing.T) {
	n := &Notifier{}

	t.Run("gives a request with no deadline the default budget", func(t *testing.T) {
		ctx, cancel := n.WithBudget(t.Context())
		defer cancel()
		d, ok := ctx.Deadline()
		if !ok || time.Until(d) > DefaultBudget || time.Until(d) < DefaultBudget-time.Second {
			t.Errorf("deadline %v (set %v), want about %v from now", d, ok, DefaultBudget)
		}
	})

	t.Run("takes the notifier's own budget", func(t *testing.T) {
		ctx, cancel := (&Notifier{Budget: time.Minute}).WithBudget(t.Context())
		defer cancel()
		if d, _ := ctx.Deadline(); time.Until(d) < 50*time.Second {
			t.Errorf("deadline in %v, want about a minute", time.Until(d))
		}
	})

	t.Run("leaves the answer a second when the request's own deadline is nearer", func(t *testing.T) {
		parent, stop := context.WithTimeout(t.Context(), 3*time.Second)
		defer stop()
		ctx, cancel := n.WithBudget(parent)
		defer cancel()
		d, _ := ctx.Deadline()
		if left := time.Until(d); left > 2*time.Second || left < time.Second {
			t.Errorf("deadline in %v, want about %v: the request's 3 s less the second kept for the answer", left, 2*time.Second)
		}
	})

	t.Run("outlives a request that is cancelled", func(t *testing.T) {
		parent, stop := context.WithCancel(t.Context())
		ctx, cancel := n.WithBudget(parent)
		defer cancel()
		stop()
		if err := ctx.Err(); err != nil {
			t.Errorf("the budget ended with the request: %v", err)
		}
	})
}

func TestWithCeiling(t *testing.T) {
	n := &Notifier{}

	t.Run("gives an edit the default ceiling", func(t *testing.T) {
		ctx, cancel := n.WithCeiling(t.Context())
		defer cancel()
		d, ok := ctx.Deadline()
		if !ok || time.Until(d) > DefaultCeiling || time.Until(d) < DefaultCeiling-time.Second {
			t.Errorf("deadline %v (set %v), want about %v from now", d, ok, DefaultCeiling)
		}
	})

	t.Run("takes the notifier's own ceiling", func(t *testing.T) {
		ctx, cancel := (&Notifier{Ceiling: time.Minute}).WithCeiling(t.Context())
		defer cancel()
		if d, _ := ctx.Deadline(); time.Until(d) < 50*time.Second {
			t.Errorf("deadline in %v, want about a minute", time.Until(d))
		}
	})

	t.Run("is not cut short by the deadline of the request", func(t *testing.T) {
		parent, stop := context.WithTimeout(t.Context(), 3*time.Second)
		defer stop()
		ctx, cancel := n.WithCeiling(parent)
		defer cancel()
		if d, _ := ctx.Deadline(); time.Until(d) < DefaultCeiling-time.Second {
			t.Errorf("deadline in %v, want about %v: the request's 3 s do not reach the edit's messages", time.Until(d), DefaultCeiling)
		}
	})

	t.Run("outlives a request that is cancelled", func(t *testing.T) {
		parent, stop := context.WithCancel(t.Context())
		ctx, cancel := n.WithCeiling(parent)
		defer cancel()
		stop()
		if err := ctx.Err(); err != nil {
			t.Errorf("the ceiling ended with the request: %v", err)
		}
	})
}

// The web gives up on a call after CALL_TIMEOUT_MS. A member's RSVP or cancel has
// committed by the time its messages go out, and the member waits for the answer,
// so the messages must end well before that.
func TestDefaultBudgetIsUnderTheWebsCallTimeout(t *testing.T) {
	b, err := os.ReadFile("../../../web/src/rpc/shared.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`CALL_TIMEOUT_MS\s*=\s*([\d_]+)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("shared.ts has no CALL_TIMEOUT_MS")
	}
	ms, err := strconv.Atoi(strings.ReplaceAll(string(m[1]), "_", ""))
	if err != nil {
		t.Fatal(err)
	}
	if limit := time.Duration(ms) * time.Millisecond; DefaultBudget+answerSlack >= limit {
		t.Errorf("DefaultBudget %v and the answer's second are not under the web's call timeout %v", DefaultBudget, limit)
	}
}

// An officer's edit keeps sending past the web's 15 s, so what ends it is the
// server: its WriteTimeout is the longest a handler may run before the connection
// is cut, and the ceiling must come first.
func TestDefaultCeilingIsUnderTheServersWriteTimeout(t *testing.T) {
	b, err := os.ReadFile("../../cmd/server/main.go")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`WriteTimeout:\s*(\d+) \* time\.Second`).FindSubmatch(b)
	if m == nil {
		t.Fatal("main.go sets no WriteTimeout")
	}
	secs, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if limit := time.Duration(secs) * time.Second; DefaultCeiling >= limit {
		t.Errorf("DefaultCeiling %v is not under the server's WriteTimeout %v", DefaultCeiling, limit)
	}
}

// BenchmarkEventChangeFanOut is one edit that emails 50 members, each send taking
// 100 to 800 ms (seeded), as a mail server under load does. Run it with
// -benchtime=3x; one iteration is several seconds.
func BenchmarkEventChangeFanOut(b *testing.B) {
	pool, _ := testdb.New(b)
	q := buzz.New(pool)
	lat := seeded(50, 100*time.Millisecond, 800*time.Millisecond)
	r := rigWith(&slowMail{latency: byMember(lat)})
	b.Logf("waves of %d: %v, a pool of %d: %v", sendBatch, lockstep(lat), sendBatch, pooled(lat))
	b.ResetTimer()
	for range b.N {
		if got := r.n.EventChange(context.Background(), q, Moved, one(fallGBM, members(50)), nil, false); got.Sent != 50 {
			b.Fatalf("notice = %+v", got)
		}
	}
}
