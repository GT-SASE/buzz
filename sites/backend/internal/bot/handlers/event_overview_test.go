package handlers

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// refreshOverview reads the event again, and stores the message it posts or that the
// thread is gone.
//
// ports: sites/discord-bot/test/db/event-workflow-commands.test.ts describe("refreshOverview").

// finishContext is what a Finish step reads, for a test that calls the drawing directly.
func (w *eventWorld) finishContext() *FinishContext {
	return &FinishContext{
		RouteContext: RouteContext{DB: w.store, Now: time.Now, Actor: lib.Actor{GuildID: guildID, UserID: memberID}},
		Discord:      w.ed,
		Posts:        eventPosts{},
		Log:          slog.New(slog.NewJSONHandler(w.logs, nil)),
	}
}

// refresh redraws the event's overview, from the row as it was read before.
func (w *eventWorld) refresh(eventID string) bool {
	w.t.Helper()
	event, err := w.store.GetEvent(w.t.Context(), guildID, eventID)
	if err != nil || event == nil {
		w.t.Fatalf("event %s: %v, %v", eventID, event, err)
	}
	return eventPosts{}.RefreshOverview(w.t.Context(), w.finishContext(), *event)
}

func TestRefreshOverview(t *testing.T) {
	t.Parallel()

	// ports: refreshOverview edits the stored message from the row read again, with no pings
	t.Run("edits the stored message from the row read again, with no pings", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		eventID, threadID, messageID := w.postedEvent()
		w.exec(`UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, eventID)
		event, err := w.store.GetEvent(t.Context(), guildID, eventID)
		if err != nil || event == nil {
			t.Fatal(err)
		}
		// The caller holds a copy that still says Active.
		stale := *event
		stale.Status = bot.DiscordBotEventStatusActive

		if !(eventPosts{}).RefreshOverview(t.Context(), w.finishContext(), stale) {
			t.Fatal("the overview should be current")
		}
		edits := w.ed.edits()
		if len(edits) != 1 || edits[0].MessageID != messageID || edits[0].ThreadID != threadID {
			t.Fatalf("edits %+v", edits)
		}
		if !strings.Contains(edits[0].Content, "Status: Closed") {
			t.Errorf("content %q", edits[0].Content)
		}
		if len(edits[0].Mentions.Users) != 0 || len(edits[0].Mentions.Roles) != 0 || len(edits[0].Mentions.Parse) != 0 {
			t.Errorf("mentions %+v", edits[0].Mentions)
		}
		if len(w.ed.posts()) != 0 {
			t.Error("a message was sent")
		}
	})

	// ports: refreshOverview posts a new overview when none is stored, and stores it
	t.Run("posts a new overview when none is stored, and stores it", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		threadID := testsupport.FakeID()
		eventID := w.addEvent(eventSeed{threadID: threadID})
		if !w.refresh(eventID) {
			t.Fatal("the overview should be current")
		}
		sent := w.ed.posts()
		if len(sent) != 1 || sent[0].ThreadID != threadID {
			t.Fatalf("sent %+v", sent)
		}
		stored := w.event(eventID)
		if stored.OverviewID == nil || *stored.OverviewID != sent[0].MessageID || stored.ThreadStatus != "active" {
			t.Fatalf("stored %+v", stored)
		}
	})

	// ports: refreshOverview draws the closed state again when /event close lands during a slow edit
	t.Run("draws the closed state again when /event close lands during a slow edit", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		eventID, _, _ := w.postedEvent()
		w.ed.duringEdit = func() { w.exec(`UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, eventID) }
		if !w.refresh(eventID) {
			t.Fatal("the overview should be current")
		}
		edits := w.ed.edits()
		if len(edits) != 2 || !strings.Contains(edits[0].Content, "Status: Active") || !strings.Contains(edits[1].Content, "Status: Closed") {
			t.Fatalf("edits %+v", edits)
		}
	})

	// ports: refreshOverview reopens an archived post and edits again, posting nothing
	t.Run("reopens an archived post and edits again, posting nothing", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		eventID, threadID, _ := w.postedEvent()
		w.ed.archived[threadID] = true
		if !w.refresh(eventID) {
			t.Fatal("the overview should be current")
		}
		if !slices.Equal(w.ed.reopens, []string{threadID}) || len(w.ed.edits()) != 1 || len(w.ed.posts()) != 0 {
			t.Fatalf("reopened %v, edits %d, posts %d", w.ed.reopens, len(w.ed.edits()), len(w.ed.posts()))
		}
	})

	// ports: refreshOverview posts nothing after error %d, and marks the thread missing only when it is gone
	for _, c := range []struct {
		name         string
		status, code int
		threadStatus string
	}{
		{"missing access", 403, client.CodeMissingAccess, "active"},
		{"an unknown channel", 404, client.CodeUnknownChannel, "missing"},
	} {
		t.Run("posts nothing after "+c.name+", and marks the thread missing only when it is gone", func(t *testing.T) {
			t.Parallel()
			w := newEventWorld(t)
			eventID, _, messageID := w.postedEvent()
			w.ed.editErr = failure(client.OpEditMessage, client.Failure{Kind: client.FailureChannelUnavailable, Status: c.status, Code: c.code, HasCode: true})
			if w.refresh(eventID) {
				t.Fatal("the overview cannot be current")
			}
			stored := w.event(eventID)
			if len(w.ed.posts()) != 0 || stored.OverviewID == nil || *stored.OverviewID != messageID || stored.ThreadStatus != c.threadStatus {
				t.Fatalf("posts %d, stored %+v", len(w.ed.posts()), stored)
			}
		})
	}

	// ports: refreshOverview sends nothing for an event that is %s
	t.Run("sends nothing for an event that is deleted since it was read, or pending", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		eventID, _, _ := w.postedEvent()
		event, err := w.store.GetEvent(t.Context(), guildID, eventID)
		if err != nil || event == nil {
			t.Fatal(err)
		}
		w.exec(`UPDATE discord_bot.events SET deleted_at = now() WHERE id = $1`, eventID)
		if (eventPosts{}).RefreshOverview(t.Context(), w.finishContext(), *event) {
			t.Error("a deleted event drew an overview")
		}
		pending := w.addEvent(eventSeed{})
		if w.refresh(pending) {
			t.Error("a pending event drew an overview")
		}
		if len(w.ed.posts()) != 0 || len(w.ed.edits()) != 0 {
			t.Errorf("posts %d, edits %d", len(w.ed.posts()), len(w.ed.edits()))
		}
	})

	t.Run("gives an active event the buttons of its open steps, and a closed one none", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		eventID, _, messageID := w.postedEvent()
		w.refresh(eventID)
		active, ok := w.ed.lastEdit(messageID)
		if !ok || len(active.buttons()) != 5 || !strings.Contains(active.Content, "**Checklist**") {
			t.Fatalf("active edit %+v", active)
		}
		w.exec(`UPDATE discord_bot.events SET status = 'closed' WHERE id = $1`, eventID)
		w.refresh(eventID)
		closed, _ := w.ed.lastEdit(messageID)
		if !closed.hasComponents || len(closed.buttons()) != 0 {
			t.Fatalf("closed edit %+v", closed)
		}
	})

	t.Run("keeps an active event's buttons when its workflow cannot be read", func(t *testing.T) {
		t.Parallel()
		w := newEventWorld(t)
		eventID, _, messageID := w.postedEvent()
		w.breakRead("event_steps")
		if !w.refresh(eventID) {
			t.Fatal("the overview should still be drawn")
		}
		edit, ok := w.ed.lastEdit(messageID)
		if !ok || edit.hasComponents || strings.Contains(edit.Content, "**Checklist**") {
			t.Fatalf("edit %+v: it must leave the components out, and draw no checklist", edit)
		}
	})
}
