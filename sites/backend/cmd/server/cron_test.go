package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

func TestElectionsCronRefusesEveryoneWithoutTheSecretAndFlipsDueElectionsWithIt(t *testing.T) {
	// ports: elections-v2 "the cron route refuses everyone without the secret and flips due elections with it"
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "runner", "MEMBER")
	electiontest.CheckIn(t, pool, "runner", 1)
	past := time.Now().Add(-time.Minute)
	due := electiontest.Elect(t, pool, electiontest.Spec{Title: "Due", OpensAt: &past, Candidates: []string{"runner"}})
	stuck := electiontest.Elect(t, pool, electiontest.Spec{Title: "Stuck", OpensAt: &past})
	secret := strings.Repeat("c", 40)
	mux := http.NewServeMux()
	mountCron(mux, flow.New(pool, nil), secret)

	call := func(method, authorization string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, electionsPath, http.NoBody)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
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
}

func TestElectionsCronWithoutADatabaseFailsAfterTheSecret(t *testing.T) {
	secret := strings.Repeat("c", 40)
	mux := http.NewServeMux()
	mountCron(mux, nil, secret)
	for authorization, want := range map[string]int{"": http.StatusUnauthorized, "Bearer " + secret: http.StatusInternalServerError} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, electionsPath, http.NoBody)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != want || strings.Contains(rec.Body.String(), "DATABASE_URL") {
			t.Errorf("with %q: %d %q, want %d and no cause in the reply", authorization, rec.Code, rec.Body.String(), want)
		}
	}
}
