package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// callDrain is a POST to the drain route with the given internal secret header, and
// the shadow header when shadow is set.
func callDrain(t *testing.T, h http.Handler, method, internal string, shadow bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, drainPath, http.NoBody)
	if internal != "" {
		req.Header.Set(auth.InternalHeader, internal)
	}
	if shadow {
		req.Header.Set(rpc.ShadowHeader, "1")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// owedAnnouncement is a database with one election opened by an officer's call
// that had no budget to send in: its announcement is queued, and nothing is sent.
func owedAnnouncement(t *testing.T) (*flow.Flow, *electiontest.Sender) {
	t.Helper()
	pool, _ := testdb.New(t)
	for _, id := range []string{"runner", "voter"} {
		rpctest.User(t, pool, id, "MEMBER")
		electiontest.CheckIn(t, pool, id, 1)
	}
	e := electiontest.Elect(t, pool, electiontest.Spec{Title: "Board", Candidates: []string{"runner"}})
	sent := electiontest.NewSender(pool)
	f := flow.New(pool, sent)
	res, err := f.Advance(t.Context(), flow.Options{ElectionID: e.ID, To: flow.Voting, ActorID: "officer"})
	if err != nil || !res.Pending {
		t.Fatalf("Advance = %+v (%v), want the announcement queued", res, err)
	}
	return f, sent
}

func TestDrainRouteRefusesEveryoneWithoutTheInternalSecretAndSendsWithIt(t *testing.T) {
	f, sent := owedAnnouncement(t)
	mux := http.NewServeMux()
	mountDrain(mux, f, testSecret)

	for name, internal := range map[string]string{"no header": "", "a wrong secret": strings.Repeat("x", auth.MinSecretLen), "a prefix of it": testSecret[:len(testSecret)-1]} {
		if rec := callDrain(t, mux, http.MethodPost, internal, false); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s answered %d, want 401", name, rec.Code)
		}
	}
	// The route answers POST only, whoever asks.
	if rec := callDrain(t, mux, http.MethodGet, testSecret, false); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET answered %d, want 405", rec.Code)
	}
	if sent.Count() != 0 {
		t.Fatalf("%d announcements went out for refused calls, want none", sent.Count())
	}

	rec := callDrain(t, mux, http.MethodPost, testSecret, false)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"finished":1,"owed":0}`+"\n" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("an authorized call answered %d %q (%q), want the one announcement finished and no caching", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	if sent.Count() != 1 || sent.Mailed("runner") != 1 || sent.Mailed("voter") != 1 {
		t.Errorf("sent = %+v, want the one announcement, each member once", sent.Calls)
	}
	// Nothing is left, and a second call says so without sending again.
	if rec := callDrain(t, mux, http.MethodPost, testSecret, false); rec.Body.String() != `{"finished":0,"owed":0}`+"\n" || sent.Mailed("voter") != 1 {
		t.Errorf("a second call answered %q and %d mailings of the voter, want nothing more", rec.Body.String(), sent.Mailed("voter"))
	}
}

func TestDrainRouteFailsClosedWhenTheSecretIsUnsetOrShort(t *testing.T) {
	// A deployment that forgot BACKEND_INTERNAL_SECRET (a dev server, a preview)
	// refuses every call, whatever header it carries, and nothing crashes. The
	// announcement stays queued for a deployment that has the secret.
	f, sent := owedAnnouncement(t)
	for _, secret := range []string{"", "short", strings.Repeat(" ", 64)} {
		mux := http.NewServeMux()
		mountDrain(mux, f, secret)
		for _, internal := range []string{"", secret, "short", testSecret} {
			if rec := callDrain(t, mux, http.MethodPost, internal, false); rec.Code != http.StatusUnauthorized {
				t.Errorf("secret %q, header %q: answered %d, want 401", secret, internal, rec.Code)
			}
		}
	}
	if sent.Count() != 0 {
		t.Errorf("%d announcements went out with no usable secret, want none", sent.Count())
	}
}

func TestDrainRouteRefusesAShadowCallAndHasNoDatabaseCause(t *testing.T) {
	f, sent := owedAnnouncement(t)
	mux := http.NewServeMux()
	mountDrain(mux, f, testSecret)

	// The shadow header marks a call made only to compare; it is never a reason to
	// send. Refused after the secret, so a stranger learns nothing from the status.
	if rec := callDrain(t, mux, http.MethodPost, testSecret, true); rec.Code != http.StatusBadRequest {
		t.Errorf("a shadow call answered %d, want 400", rec.Code)
	}
	if rec := callDrain(t, mux, http.MethodPost, "", true); rec.Code != http.StatusUnauthorized {
		t.Errorf("a shadow call with no secret answered %d, want 401", rec.Code)
	}
	if sent.Count() != 0 {
		t.Errorf("%d announcements went out for a shadow call, want none", sent.Count())
	}

	// Without a database the secret still comes first, and no cause is in the reply.
	none := http.NewServeMux()
	mountDrain(none, nil, testSecret)
	if rec := callDrain(t, none, http.MethodPost, "", false); rec.Code != http.StatusUnauthorized {
		t.Errorf("no database and no secret: %d, want 401", rec.Code)
	}
	if rec := callDrain(t, none, http.MethodPost, testSecret, false); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "DATABASE_URL") {
		t.Errorf("no database: %d %q, want 503 and no cause in the reply", rec.Code, rec.Body.String())
	}
}

func TestTheDrainRouteIsNotAnRPCAndNoServiceReachesIt(t *testing.T) {
	// The browser proxy only forwards /rpc, and a service is only mounted under it:
	// nothing under /rpc is the drain, and the drain is not mounted by mountRPC.
	mux := rpcServer(t, testSecret)
	for _, path := range []string{drainPath, "/rpc" + drainPath} {
		if rec := post(t, mux, path, testSecret); rec.Code != http.StatusNotFound {
			t.Errorf("%s answered %d on the RPC mux, want 404", path, rec.Code)
		}
	}
}

func TestTheCronDrainsWhatARequestLeftBehind(t *testing.T) {
	// The 09:00 backstop: an announcement a request queued, whose drain never came
	// (the function ended, the secret was unset), is sent by the next cron run.
	f, sent := owedAnnouncement(t)
	secret := strings.Repeat("c", 40)
	mux := http.NewServeMux()
	mountCron(mux, f, secret)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, electionsPath, http.NoBody)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != `{"flipped":0,"skipped":0}` {
		t.Fatalf("the cron answered %d %q, want its usual answer", rec.Code, rec.Body.String())
	}
	if sent.Count() != 1 || sent.Mailed("runner") != 1 || sent.Mailed("voter") != 1 {
		t.Errorf("sent = %+v, want the announcement the cron found", sent.Calls)
	}
}

func TestADrainStartsNoBatchesOutsideItsWindow(t *testing.T) {
	// The drain and the cron start batches for 45 s, and a batch ends within its own
	// 6 s: inside the 55 s of a cron run and the 60 s of the function.
	if drainWindow+6*time.Second > drainTimeout {
		t.Errorf("window %v and a batch of 6 s overrun the timeout %v", drainWindow, drainTimeout)
	}
	if drainTimeout >= 60*time.Second {
		t.Errorf("timeout %v is not under the 60 s of the function", drainTimeout)
	}
}
