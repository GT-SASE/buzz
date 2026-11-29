package main

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/committee"
)

// A shadow call reads and never writes, so nothing it does is a reason to tell
// anyone: the shadow stack is given no notifier, however the live one is set up.
func TestOnlyTheLiveStackIsGivenANotifier(t *testing.T) {
	// The variables are set as in production; the values are built here so that
	// no webhook URL is spelled out in the source.
	t.Setenv("GMAIL_USER", "chapter"+"@example.com")
	t.Setenv("GMAIL_APP_PASSWORD", strings.Repeat("p", 16))
	t.Setenv("NOTIFY_DISCORD_WEBHOOK_URL", strings.Join([]string{"https://discord.com", "api", "webhooks", "1", "x"}, "/"))

	var given []*notify.Notifier
	real := newCommittee
	newCommittee = func(pool *pgxpool.Pool, n *notify.Notifier) *committee.Service {
		given = append(given, n)
		return real(pool, n)
	}
	t.Cleanup(func() { newCommittee = real })

	s := stack{cfg: rpc.Config{Internal: auth.Internal(testSecret)}}
	if err := mountRPC(newMux(build{}, nil), s, &s); err != nil {
		t.Fatal(err)
	}

	if len(given) != 2 {
		t.Fatalf("the committee service was built %d times, want once for each stack", len(given))
	}
	if live := given[0]; live == nil || live.Mail == nil || live.Webhook == "" {
		t.Errorf("the live stack was given %+v, want the notifier of the environment", live)
	}
	if given[1] != nil {
		t.Errorf("the shadow stack was given %+v, want none", given[1])
	}
}
