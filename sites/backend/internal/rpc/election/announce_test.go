// ports: tests/integration/notifications.integration.test.ts (describe "election announcements")
package election

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// outbox is the mail transport and the Discord client of a notifier in these
// tests: nothing here can reach a mail server or Discord. It records each email
// with the election's phase as the database had it at the moment of the send.
type outbox struct {
	pool  *pgxpool.Pool
	mu    sync.Mutex
	mails []sentMail
	posts []string
}

type sentMail struct{ To, Subject, Phase string }

func (o *outbox) Send(ctx context.Context, m mail.Message) error {
	var phase string
	_ = o.pool.QueryRow(ctx, `SELECT phase FROM buzz_election ORDER BY "createdAt" DESC LIMIT 1`).Scan(&phase)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.mails = append(o.mails, sentMail{m.To, m.Subject, phase})
	return nil
}

func (o *outbox) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	var body struct{ Content string }
	_ = json.Unmarshal(b, &body)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.posts = append(o.posts, body.Content)
	return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

func (o *outbox) to() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []string
	for _, m := range o.mails {
		out = append(out, m.To)
	}
	slices.Sort(out)
	return out
}

func (o *outbox) reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.mails, o.posts = nil, nil
}

// announcing is the service on a fresh database, with the flow announcing through
// a real notifier, as the server does. mailOn and hookOn say what is configured.
func announcing(t *testing.T, mailOn, hookOn bool) (rig, *outbox) {
	t.Helper()
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	out := &outbox{pool: pool}
	n := &notify.Notifier{Site: "https://buzzsase.vercel.app", HTTP: &http.Client{Transport: out}}
	if mailOn {
		n.Mail = &mail.Mailer{User: "chapter" + "@example.com", Transport: out}
	}
	if hookOn {
		n.Webhook = strings.Join([]string{"https://discord.com", "api", "webhooks", "1", "x"}, "/")
	}
	r := rig{pool: pool, sent: electiontest.NewSender(pool)}
	r.flow = flow.New(pool, flow.NewSender(n, pool))
	r.srv = rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewElectionServiceHandler(New(pool, r.flow), opts...)
	})
	return r, out
}

// chapter seeds the members of the integration test: a voter and a runner with a
// counted check-in, a member who switched election emails off, one whose only
// check-in is at an archived event, and one with none.
func chapter(t *testing.T, r rig) {
	t.Helper()
	for _, id := range []string{"voter", "runner", "quiet"} {
		rpctest.User(t, r.pool, id, "MEMBER")
		electiontest.CheckIn(t, r.pool, id, 1)
	}
	r.exec(t, `INSERT INTO buzz_notification_preference ("userId", "electionEmails") VALUES ('quiet', false)`)
	rpctest.User(t, r.pool, "lapsed", "MEMBER")
	electiontest.CheckIn(t, r.pool, "lapsed", 1)
	r.exec(t, `UPDATE buzz_event SET "archivedAt" = now() WHERE title LIKE 'GBM lapsed %'`)
	rpctest.User(t, r.pool, "outsider", "MEMBER")
}

func TestCreateTellsMembersWithACountedCheckInThatNominationsOpened(t *testing.T) {
	// ports: notifications.integration "election announcements tell members with a counted check-in this year that nominations opened"
	r, out := announcing(t, true, false)
	chapter(t, r)
	boss := r.officer(t, "boss")

	created := do(t, boss.Create, &buzzv1.ElectionServiceCreateRequest{Title: "Board", Positions: []string{"President"}})

	// The runner and the voter are eligible; the opted-out (counted in skipped), the
	// lapsed (an archived event only) and the outsider (no check-in) hear nothing.
	if n := created.Notice; n.Sent != 2 || n.Skipped != 1 || n.Failed != 0 || n.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_OFF {
		t.Errorf("notice = %v, want 2 sent, 1 skipped, none failed, no channel", n)
	}
	if got := out.to(); !slices.Equal(got, []string{"runner@gatech.edu", "voter@gatech.edu"}) {
		t.Errorf("mailed %v, want the runner and the voter", got)
	}
	for _, m := range out.mails {
		if m.Subject != "Nominations are open: Board" || m.Phase != "nominating" {
			t.Errorf("mail %+v, want the subject of the announcement, sent once the election was stored", m)
		}
	}
}

func TestSetPhaseAnnouncesVotingAndResultsNotTheClose(t *testing.T) {
	// ports: notifications.integration "election announcements announce voting and results, not the polls closing or a reopening"
	r, out := announcing(t, true, false)
	chapter(t, r)
	boss := r.officer(t, "boss")
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Board", Candidates: []string{"runner"}})
	move := func(to buzzv1.ElectionPhase) *buzzv1.Notice {
		t.Helper()
		out.reset()
		return do(t, boss.SetPhase, &buzzv1.ElectionServiceSetPhaseRequest{ElectionId: e.ID, Phase: to}).Notice
	}

	opened := move(buzzv1.ElectionPhase_ELECTION_PHASE_VOTING)
	if opened.Sent != 2 || opened.Skipped != 1 {
		t.Errorf("opening told %v, want 2 sent and the opt-out skipped", opened)
	}
	// Each email left only after the phase had committed, to the members on the
	// frozen list.
	if got := out.to(); !slices.Equal(got, []string{"runner@gatech.edu", "voter@gatech.edu"}) {
		t.Errorf("opening mailed %v", got)
	}
	for _, m := range out.mails {
		if m.Subject != "Voting is open: Board" || m.Phase != "voting" {
			t.Errorf("opening mail %+v", m)
		}
	}

	closed := move(buzzv1.ElectionPhase_ELECTION_PHASE_CLOSED)
	if closed.Sent != 0 || closed.Failed != 0 || closed.Skipped != 0 || closed.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_OFF || len(out.mails) != 0 {
		t.Errorf("closing told %v and mailed %d, want nobody", closed, len(out.mails))
	}

	published := move(buzzv1.ElectionPhase_ELECTION_PHASE_PUBLISHED)
	if published.Sent != 2 {
		t.Errorf("publishing told %v, want 2 sent", published)
	}
	for _, m := range out.mails {
		if m.Subject != "Results are in: Board" || m.Phase != "published" {
			t.Errorf("results mail %+v", m)
		}
	}
}

func TestReopeningNominationsIsACorrectionAndIsNotAnnounced(t *testing.T) {
	// ports: notifications.integration "election announcements do not announce reopening nominations, which is a correction"
	r, out := announcing(t, true, true)
	chapter(t, r)
	boss := r.officer(t, "boss")
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	do(t, boss.SetPhase, &buzzv1.ElectionServiceSetPhaseRequest{ElectionId: e.ID, Phase: buzzv1.ElectionPhase_ELECTION_PHASE_VOTING})
	out.reset()

	back := do(t, boss.SetPhase, &buzzv1.ElectionServiceSetPhaseRequest{ElectionId: e.ID, Phase: buzzv1.ElectionPhase_ELECTION_PHASE_NOMINATING})

	if back.Notice.Sent != 0 || back.Notice.Failed != 0 || back.Notice.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_OFF || len(out.mails) != 0 || len(out.posts) != 0 {
		t.Errorf("reopening told %v, mailed %d, posted %d, want nobody", back.Notice, len(out.mails), len(out.posts))
	}
}

func TestAPhaseChangeIsKeptWhenMailIsNotConfiguredAndTheOfficerIsTold(t *testing.T) {
	// ports: notifications.integration "election announcements keep the phase change when email is not configured, and report it"
	r, out := announcing(t, false, false)
	chapter(t, r)
	boss := r.officer(t, "boss")
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})

	res := do(t, boss.SetPhase, &buzzv1.ElectionServiceSetPhaseRequest{ElectionId: e.ID, Phase: buzzv1.ElectionPhase_ELECTION_PHASE_VOTING})

	if res.Phase != buzzv1.ElectionPhase_ELECTION_PHASE_VOTING || res.Notice.Failed < 1 || res.Notice.Sent != 0 || len(out.mails) != 0 {
		t.Errorf("answered %v, want voting with the emails counted as failed", res)
	}
	if got := r.phase(t, e.ID); got != "voting" {
		t.Errorf("stored phase = %q, want voting", got)
	}
}

func TestAnnouncementsPostToTheChannelWhenAWebhookIsConfigured(t *testing.T) {
	// ports: notifications.integration "election announcements post to the channel when a webhook is configured"
	r, out := announcing(t, true, true)
	chapter(t, r)
	boss := r.officer(t, "boss")

	created := do(t, boss.Create, &buzzv1.ElectionServiceCreateRequest{Title: "Board", Positions: []string{"President"}})

	if created.Notice.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_POSTED {
		t.Errorf("notice = %v, want the channel posted", created.Notice)
	}
	if len(out.posts) != 1 || out.posts[0] != "Nominations are open: Board\nhttps://buzzsase.vercel.app/portal/elections" {
		t.Errorf("posts = %q", out.posts)
	}
}

func TestAFlipARequestStartsIsQueuedAndAnnouncedByTheDrainItAsksFor(t *testing.T) {
	// The request that flips answers without sending anything: it queues the
	// announcement with the flip and says so in a response header, and the web
	// then asks the Go service to drain, after the member has their answer.
	r, out := announcing(t, true, false)
	chapter(t, r)
	member := r.client("voter")
	past := time.Now().Add(-time.Minute)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Lazy", Candidates: []string{"runner"}, OpensAt: &past})

	res, err := member.Current(t.Context(), connect.NewRequest(&buzzv1.ElectionServiceCurrentRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if view := electionIn(t, res.Msg, e.ID); view.Phase != buzzv1.ElectionPhase_ELECTION_PHASE_VOTING {
		t.Fatalf("phase = %v, want the request to have opened voting", view.Phase)
	}
	if got := res.Header().Get(rpc.DrainHeader); got != "election" {
		t.Errorf("%s = %q, want election: an announcement is owed", rpc.DrainHeader, got)
	}
	if len(out.mails) != 0 || r.owedRows(t) != 1 {
		t.Fatalf("mailed %d with %d owed, want the request to send nothing and queue one announcement", len(out.mails), r.owedRows(t))
	}

	if d := r.drain(t); d.Finished != 1 || d.Owed != 0 {
		t.Errorf("drain = %+v, want it to finish the one announcement", d)
	}
	if got := out.to(); !slices.Equal(got, []string{"runner@gatech.edu", "voter@gatech.edu"}) {
		t.Errorf("mailed %v, want the members on the frozen list", got)
	}
	// Once only: the next request finds nothing left to do, and says so.
	again, err := member.Current(t.Context(), connect.NewRequest(&buzzv1.ElectionServiceCurrentRequest{}))
	if err != nil || again.Header().Get(rpc.DrainHeader) != "" {
		t.Errorf("a second request answered %q (%v), want no drain asked for", again.Header().Get(rpc.DrainHeader), err)
	}
	if d := r.drain(t); d.Finished != 0 || len(out.mails) != 2 {
		t.Errorf("a second drain finished %d and %d emails are out, want 0 and still 2", d.Finished, len(out.mails))
	}
}

func TestARefusedCallAfterAFlipStillSaysADrainIsOwed(t *testing.T) {
	// The flip committed and queued its announcement, and the call then failed: a
	// vote for a candidate who is not on the ballot. The error carries the header,
	// so the web asks for the drain all the same.
	r, out := announcing(t, true, false)
	chapter(t, r)
	member := r.client("voter")
	past := time.Now().Add(-time.Minute)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Lazy", Candidates: []string{"runner"}, OpensAt: &past})

	_, err := member.Vote(t.Context(), connect.NewRequest(&buzzv1.ElectionServiceVoteRequest{PositionId: e.Positions[0], CandidateId: "nobody"}))

	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
		t.Fatalf("Vote = %v, want the refusal of a candidate who is not on the ballot", err)
	}
	if got := ce.Meta().Get(rpc.DrainHeader); got != "election" {
		t.Errorf("the error carries %s = %q, want election", rpc.DrainHeader, got)
	}
	if len(out.mails) != 0 || r.owedRows(t) != 1 {
		t.Errorf("mailed %d with %d owed, want nothing sent and the announcement queued", len(out.mails), r.owedRows(t))
	}
	// A refusal with nothing owed says nothing.
	r.drain(t)
	_, err = member.Vote(t.Context(), connect.NewRequest(&buzzv1.ElectionServiceVoteRequest{PositionId: e.Positions[0], CandidateId: "nobody"}))
	if errors.As(err, &ce); ce.Meta().Get(rpc.DrainHeader) != "" {
		t.Errorf("a refusal with nothing owed carries %q", ce.Meta().Get(rpc.DrainHeader))
	}
}

func TestOnlyTheRequestThatWinsTheFlipAnnouncesIt(t *testing.T) {
	// Many requests see the election as due at once: members reading it, an officer
	// listing it, and the cron's own run. One of them takes the row lock and moves
	// the phase; the rest find it moved ("already moved") and say nothing. So the
	// members on the frozen list get one email each, not one per request.
	r, out := announcing(t, true, true)
	chapter(t, r)
	member, boss := r.client("voter"), r.officer(t, "boss")
	past := time.Now().Add(-time.Minute)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Race", Candidates: []string{"runner"}, OpensAt: &past})

	errs := concurrently(12, func(i int) error {
		switch i % 3 {
		case 0:
			return try(member.Current, &buzzv1.ElectionServiceCurrentRequest{})
		case 1:
			return try(boss.List, &buzzv1.ElectionServiceListRequest{})
		}
		_, err := r.flow.RunScheduledFlips(context.Background(), time.Now())
		return err
	})
	for i, err := range errs {
		if err != nil {
			t.Errorf("caller %d: %v", i, err)
		}
	}

	if got := r.phase(t, e.ID); got != "voting" {
		t.Fatalf("phase = %q, want voting", got)
	}
	if n := r.owedRows(t); n != 1 {
		t.Fatalf("announcements queued = %d, want 1: one request won the flip", n)
	}
	// The drains race as the web's calls and the cron's would: one sends it.
	for i, err := range concurrently(4, func(int) error {
		_, err := r.flow.Drain(context.Background(), time.Now().Add(time.Minute))
		return err
	}) {
		if err != nil {
			t.Errorf("drain %d: %v", i, err)
		}
	}
	if got := out.to(); !slices.Equal(got, []string{"runner@gatech.edu", "voter@gatech.edu"}) {
		t.Errorf("mailed %v, want each member on the list once", got)
	}
	if len(out.posts) != 1 {
		t.Errorf("channel posts = %d, want 1", len(out.posts))
	}
	if n := r.count(t, `SELECT count(*) FROM buzz_audit_log WHERE "targetId" = $1 AND action = 'election.set_phase'`, e.ID); n != 1 {
		t.Errorf("phase audit rows = %d, want 1", n)
	}
}
