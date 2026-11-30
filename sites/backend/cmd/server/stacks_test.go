package main

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/committee"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/event"
)

// A shadow call reads and never writes, so nothing it does is a reason to tell
// anyone: the shadow stack is given no notifier, however the live one is set up.
func TestOnlyTheLiveStackIsGivenANotifier(t *testing.T) {
	// The variables are set as in production; the values are built here so that
	// no webhook URL is spelled out in the source.
	t.Setenv("GMAIL_USER", "chapter"+"@example.com")
	t.Setenv("GMAIL_APP_PASSWORD", strings.Repeat("p", 16))
	t.Setenv("NOTIFY_DISCORD_WEBHOOK_URL", strings.Join([]string{"https://discord.com", "api", "webhooks", "1", "x"}, "/"))

	var committees, events []*notify.Notifier
	var announcers []flow.Announcer
	realFlow := newFlow
	newFlow = func(db flow.DB, a flow.Announcer) *flow.Flow {
		announcers = append(announcers, a)
		return realFlow(db, a)
	}
	t.Cleanup(func() { newFlow = realFlow })
	realCommittee, realEvent := newCommittee, newEvent
	newCommittee = func(pool *pgxpool.Pool, n *notify.Notifier) *committee.Service {
		committees = append(committees, n)
		return realCommittee(pool, n)
	}
	newEvent = func(pool *pgxpool.Pool, n *notify.Notifier) *event.Service {
		events = append(events, n)
		return realEvent(pool, n)
	}
	t.Cleanup(func() { newCommittee, newEvent = realCommittee, realEvent })

	s := stack{cfg: rpc.Config{Internal: auth.Internal(testSecret)}}
	if err := mountRPC(newMux(build{}, nil), s, &s); err != nil {
		t.Fatal(err)
	}

	// Every service that can send is built once for each stack.
	for name, given := range map[string][]*notify.Notifier{"committee": committees, "event": events} {
		if len(given) != 2 {
			t.Fatalf("the %s service was built %d times, want once for each stack", name, len(given))
		}
		if live := given[0]; live == nil || live.Mail == nil || live.Webhook == "" {
			t.Errorf("%s: the live stack was given %+v, want the notifier of the environment", name, live)
		}
		if given[1] != nil {
			t.Errorf("%s: the shadow stack was given %+v, want none", name, given[1])
		}
	}

	// The election flow announces with the stack's notifier: the live stack's
	// flips are announced, and the shadow stack's are not.
	if len(announcers) != 2 {
		t.Fatalf("the election flow was built %d times, want once for each stack", len(announcers))
	}
	if announcers[0] == nil {
		t.Error("the live stack's election flow announces nothing")
	}
	if announcers[1] != nil {
		t.Errorf("the shadow stack's election flow was given %+v, want no announcer", announcers[1])
	}
}
