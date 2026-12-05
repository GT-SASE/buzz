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

// The services that can send are given the notifier of the environment.
func TestTheStackIsGivenTheNotifier(t *testing.T) {
	// The variables are set as in production; the values are built here so that
	// no webhook URL is spelled out in the source.
	t.Setenv("GMAIL_USER", "chapter"+"@example.com")
	t.Setenv("GMAIL_APP_PASSWORD", strings.Repeat("p", 16))
	t.Setenv("NOTIFY_DISCORD_WEBHOOK_URL", strings.Join([]string{"https://discord.com", "api", "webhooks", "1", "x"}, "/"))

	var committees, events []*notify.Notifier
	var senders []flow.Sender
	realFlow := newFlow
	newFlow = func(db flow.DB, send flow.Sender) *flow.Flow {
		senders = append(senders, send)
		return realFlow(db, send)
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
	if err := mountRPC(newEngine(build{}, nil), s); err != nil {
		t.Fatal(err)
	}

	// Every service that can send is built once.
	for name, given := range map[string][]*notify.Notifier{"committee": committees, "event": events} {
		if len(given) != 1 {
			t.Fatalf("the %s service was built %d times, want once", name, len(given))
		}
		if n := given[0]; n == nil || n.Mail == nil || n.Webhook == "" {
			t.Errorf("%s: the service was given %+v, want the notifier of the environment", name, n)
		}
	}

	// The election flow sends with the notifier: its flips are announced.
	if len(senders) != 1 {
		t.Fatalf("the election flow was built %d times, want once", len(senders))
	}
	if senders[0] == nil {
		t.Error("the election flow sends nothing")
	}
}
