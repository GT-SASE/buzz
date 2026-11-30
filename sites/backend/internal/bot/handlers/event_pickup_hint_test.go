package handlers

import (
	"strings"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

// The hint after a person is put on Food pickup is advice, given once the change is saved.
// A read that fails then must leave a reply that says the change was made.
//
// ports: sites/discord-bot/src/events/workflow.ts pickupHint, which reads a failed workflow as no hint

func TestPickupHintIsAdvice(t *testing.T) {
	t.Parallel()

	t.Run("says the time is missing when it is", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()
		w.assign(ev, "food_pickup", person, wfOfficer())
		requireContains(t, w.reply(), "Set the pickup time with /event pickup.")
	})

	t.Run("gives no hint, and still a success, when the read after the write fails", func(t *testing.T) {
		t.Parallel()
		w := workflowWorld(t)
		ev := w.seedPosted(eventSeed{})
		person := testsupport.FakeID()
		// The person is put on and told in the post first. The guild's settings, which the
		// workflow read joins, stop being readable between that and the hint.
		w.ed.duringSend = func() { w.exec(`REVOKE SELECT ON discord_bot.guild_config FROM bot_app`) }

		w.assign(ev, "food_pickup", person, wfOfficer())

		reply := w.reply()
		requireContains(t, reply, "Put <@"+person+"> on Food pickup")
		for _, failed := range []string{maybeSaved, unavailableText.String(), "Set the pickup time"} {
			if strings.Contains(reply, failed) {
				t.Errorf("reply %q must not say %q", reply, failed)
			}
		}
		requireEqual(t, w.owners(ev.id, "food_pickup"), []string{person})
		requireContains(t, w.logs.String(), "event workflow pickup hint failed")
	})
}
