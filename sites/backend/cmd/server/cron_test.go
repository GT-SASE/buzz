package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

func TestElectionsCronRefusesEveryoneWithoutTheSecretAndFlipsDueElectionsWithIt(t *testing.T) {
	// ports: elections-v2 "the cron route refuses everyone without the secret and flips due elections with it"
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "runner", "MEMBER")
	electiontest.CheckIn(t, pool, "runner", 1)
	past := time.Now().Add(-time.Minute)
	due := electiontest.Elect(t, pool, electiontest.Spec{Title: "Due", OpensAt: &past, Candidates: []string{"runner"}})
	stuck := electiontest.Elect(t, pool, electiontest.Spec{Title: "Stuck", OpensAt: &past})
	secret := strings.Repeat("c", 40)
	engine := newEngine(build{}, nil)
	swept := 0
	mountCron(engine, flow.New(pool, nil), func(context.Context) error {
		swept++
		return errors.New("a sweep that failed does not fail the run")
	}, secret)

	call := func(method, authorization string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, electionsPath, http.NoBody)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	phase := func(id string) string {
		var p string
		if err := pool.QueryRow(t.Context(), `SELECT phase FROM buzz_election WHERE id = $1`, id).Scan(&p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	for name, authorization := range map[string]string{"no header": "", "a wrong secret": "Bearer nope", "the bare secret": secret} {
		if rec := call(http.MethodGet, authorization); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s answered %d, want 401", name, rec.Code)
		}
	}
	// The route answers GET only, whoever asks.
	if rec := call(http.MethodPost, "Bearer "+secret); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST answered %d, want 405", rec.Code)
	}
	if got := phase(due.ID); got != "nominating" {
		t.Fatalf("phase = %q after refused calls, want nominating", got)
	}

	rec := call(http.MethodGet, "Bearer "+secret)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"flipped":1,"skipped":1}` {
		t.Errorf("an authorized call answered %d %q, want one election opened and one skipped", rec.Code, rec.Body.String())
	}
	if got := phase(due.ID); got != "voting" {
		t.Errorf("the due election is %q, want voting", got)
	}
	if got := phase(stuck.ID); got != "nominating" {
		t.Errorf("the election with nobody approved is %q, want it left alone", got)
	}
	var actor string
	if err := pool.QueryRow(t.Context(), `SELECT "actorId" FROM buzz_audit_log WHERE "targetId" = $1 AND action = 'election.set_phase'`, due.ID).Scan(&actor); err != nil || actor != "system:cron" {
		t.Errorf("the flip was audited as %q (%v), want system:cron", actor, err)
	}
	// Nothing is left to do, but the one that cannot open is still said.
	if rec := call(http.MethodGet, "Bearer "+secret); rec.Body.String() != `{"flipped":0,"skipped":1}` {
		t.Errorf("a second run answered %q, want nothing flipped", rec.Body.String())
	}
	if swept != 2 {
		t.Errorf("the sweep ran %d times, want once for each authorized run", swept)
	}
}

func TestElectionsCronWithoutADatabaseFailsAfterTheSecret(t *testing.T) {
	secret := strings.Repeat("c", 40)
	engine := newEngine(build{}, nil)
	mountCron(engine, nil, nil, secret)
	for authorization, want := range map[string]int{"": http.StatusUnauthorized, "Bearer " + secret: http.StatusInternalServerError} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, electionsPath, http.NoBody)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		if rec.Code != want || strings.Contains(rec.Body.String(), "DATABASE_URL") {
			t.Errorf("with %q: %d %q, want %d and no cause in the reply", authorization, rec.Code, rec.Body.String(), want)
		}
	}
}

// sink is the mail transport of a notifier in a test: nothing here can reach a
// mail server.
type sink struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (s *sink) Send(_ context.Context, m mail.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, m)
	return nil
}

func TestElectionsCronAnnouncesWhatItOpens(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	for _, id := range []string{"runner", "voter"} {
		rpctest.User(t, pool, id, "MEMBER")
		electiontest.CheckIn(t, pool, id, 1)
	}
	past := time.Now().Add(-time.Minute)
	electiontest.Elect(t, pool, electiontest.Spec{Title: "Due", OpensAt: &past, Candidates: []string{"runner"}})
	// Something left on a removed account, which the same run clears.
	rpctest.User(t, pool, "gone", "MEMBER")
	for _, sql := range []string{
		`UPDATE buzz_user SET email = 'removed-gone@removed.invalid' WHERE id = 'gone'`,
		`INSERT INTO buzz_session ("sessionToken", "userId", expires) VALUES ('late', 'gone', now() + interval '1 day')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	out := &sink{}
	n := &notify.Notifier{Mail: &mail.Mailer{User: "chapter" + "@example.com", Transport: out}}
	secret := strings.Repeat("c", 40)
	engine := newEngine(build{}, nil)
	mountCron(engine, cronFlow(pool, n), cronSweep(pool, n), secret)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, electionsPath, http.NoBody)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != `{"flipped":1,"skipped":0}` {
		t.Fatalf("the cron answered %d %q", rec.Code, rec.Body.String())
	}
	var to []string
	for _, m := range out.sent {
		to = append(to, m.To)
		if m.Subject != "Voting is open: Due" {
			t.Errorf("subject = %q, want the announcement of voting", m.Subject)
		}
	}
	slices.Sort(to)
	if !slices.Equal(to, []string{"runner@gatech.edu", "voter@gatech.edu"}) {
		t.Errorf("mailed %v, want the members on the frozen list", to)
	}
	var held bool
	if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM buzz_session WHERE "userId" = 'gone')`).Scan(&held); err != nil || held {
		t.Errorf("the removed account still holds a session (%v %v), want the sweep to have run", held, err)
	}
}

func TestCronFlowWithNoDatabaseIsNone(t *testing.T) {
	if cronFlow(nil, &notify.Notifier{}) != nil {
		t.Error("a cron flow with no pool")
	}
}
