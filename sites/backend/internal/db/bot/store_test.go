package bot

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Open dials nothing, so these need no server. The TLS rule is db.Connect's, which
// Open goes through: a remote host must use TLS, and one with sslmode=require is
// verified against the system roots.
func TestOpen(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("refuses an empty URL, naming the setting", func(t *testing.T) {
		t.Parallel()
		_, err := Open(ctx, "")
		if err == nil || !strings.Contains(err.Error(), "DISCORD_BOT_DATABASE_URL") {
			t.Fatalf("Open(\"\") = %v, want an error naming DISCORD_BOT_DATABASE_URL", err)
		}
	})

	t.Run("refuses a remote host without TLS, and does not print the password", func(t *testing.T) {
		t.Parallel()
		const secret = "hunter2" // built into the URLs at run time, as a secret scanner reads literal URLs
		for _, format := range []string{
			"postgres://bot_app:%s@db.example.com/bot?sslmode=disable",
			"postgres://bot_app:%s@db.example.com/bot",
		} {
			url := fmt.Sprintf(format, secret)
			s, err := Open(ctx, url)
			if err == nil {
				s.Close()
				t.Errorf("Open(%q) accepted a remote host without TLS", format)
				continue
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error shows the password: %v", err)
			}
		}
	})

	t.Run("accepts a remote host with TLS and a local one without", func(t *testing.T) {
		t.Parallel()
		for _, url := range []string{
			"postgres://bot_app:x@db.example.com/bot?sslmode=verify-full",
			"postgres://bot_app:x@localhost:1/bot?sslmode=disable",
		} {
			s, err := Open(ctx, url)
			if err != nil {
				t.Errorf("Open(%q) = %v", url, err)
				continue
			}
			s.Close()
		}
	})
}

func TestWithDeadlineKeepsThePoolAndLeavesTheOriginalAlone(t *testing.T) {
	t.Parallel()
	s, err := Open(t.Context(), "postgres://bot_app:x@localhost:1/bot?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	quick := s.WithDeadline(InteractionDeadline)
	if quick.pool != s.pool || quick.deadline != 2200*time.Millisecond || s.deadline != DefaultDeadline {
		t.Errorf("deadlines = %v and %v, want 2.2s on a copy and %v on the original", quick.deadline, s.deadline, DefaultDeadline)
	}
}
