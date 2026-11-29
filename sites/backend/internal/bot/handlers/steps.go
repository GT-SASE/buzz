package handlers

import (
	"fmt"
	"regexp"
	"strconv"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/safetext"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// How an event's workflow steps are named and their pickup time shown, as far as
// /mytasks needs them. The checklist and the buttons come with the event commands.
//
// ports: sites/discord-bot/src/events/steps.ts stepName and pickupTimeText.

var pickupTimePattern = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)

// stepName is the step's name as people know it, such as "Budget Sheet".
func stepName(kind bot.DiscordBotEventStepKind) safetext.SafeText {
	switch kind {
	case bot.DiscordBotEventStepKindBudgetSheet:
		return lit("Budget Sheet")
	case bot.DiscordBotEventStepKindEngagePost:
		return lit("Engage post")
	case bot.DiscordBotEventStepKindEngagePicture:
		return lit("Engage picture added")
	case bot.DiscordBotEventStepKindBudgetApproved:
		return lit("Budget approved")
	case bot.DiscordBotEventStepKindSlides:
		return lit("Slides")
	case bot.DiscordBotEventStepKindFoodPickup:
		return lit("Food pickup")
	}
	return lit("Step")
}

// pickupTimeText is a stored pickup time, which is the guild's local time on the
// event's date, as a Discord timestamp that each reader sees in their own zone. The
// instant uses the offset in force on that date, so it is right across a daylight
// saving change. Without a zone this runtime knows it is a 12-hour time such as
// "5:30 PM", and a value that is not a time is shown escaped, so a bad value is
// visible rather than hidden.
func pickupTimeText(eventDate lib.DateOnly, clock, timeZone string) (safetext.SafeText, error) {
	if !pickupTimePattern.MatchString(clock) {
		return safetext.EscapeUserText(clock, 0)
	}
	hours, _ := strconv.Atoi(clock[:2])
	minutes, _ := strconv.Atoi(clock[3:])
	if lib.IsUsableTimeZone(timeZone) {
		instant, err := lib.InstantInZone(eventDate, hours, minutes, timeZone)
		if err != nil {
			return safetext.SafeText{}, err
		}
		return safetext.DiscordTimestamp(instant.UnixMilli(), safetext.StyleShortTime)
	}
	half := "AM"
	if hours >= 12 {
		half = "PM"
	}
	shown := hours % 12
	if shown == 0 {
		shown = 12
	}
	return safetext.EscapeUserText(fmt.Sprintf("%d:%02d %s", shown, minutes, half), 0)
}
