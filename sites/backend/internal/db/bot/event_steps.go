package bot

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"
)

// maxUserSteps is how many assignments a list reads before it says there are more.
const maxUserSteps = 100

// UserStep is one of a member's live assignments, for /mytasks. EventDate is
// YYYY-MM-DD. PickupTime is HH:MM, or nil when the event has none.
type UserStep struct {
	AssignmentID string
	EventID      string
	EventName    string
	EventDate    string
	Kind         DiscordBotEventStepKind
	StepStatus   DiscordBotTaskStatus
	PickupTime   *string
}

// hoursAndMinutes is a time of day as HH:MM.
func hoursAndMinutes(t pgtype.Time) *string {
	if !t.Valid {
		return nil
	}
	minutes := t.Microseconds / 60_000_000
	text := fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
	return &text
}

// stepKindOrder is the order of the kinds that can be assigned.
var stepKindOrder = []DiscordBotEventStepKind{
	DiscordBotEventStepKindBudgetSheet,
	DiscordBotEventStepKindEngagePost,
	DiscordBotEventStepKindSlides,
	DiscordBotEventStepKindFoodPickup,
}

// ListOpenStepsForUser is a member's open Budget Sheet, Engage post and Slides steps,
// Slides only while it is needed, and their Food pickups from today on, on live active
// events in one guild. Today is YYYY-MM-DD. Events from today on come first, soonest
// first, then the open steps of events already past, most recent first. Done steps and
// past pickups are left out by the query, and the cap keeps the events from today on
// before any that are past, so a member with many old assignments still sees what is
// coming up.
func (s *Store) ListOpenStepsForUser(ctx context.Context, guildID, userID, today string) (Capped[UserStep], error) {
	date, ok := dbDate(today)
	if !ok {
		return Capped[UserStep]{}, fail(InvalidInput, "")
	}
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]ListOpenStepsForUserRow, error) {
		return q.ListOpenStepsForUser(ctx, ListOpenStepsForUserParams{
			GuildID: guildID, UserID: userID, Limit: maxUserSteps + 1, Today: date,
		})
	})
	if err != nil {
		return Capped[UserStep]{}, err
	}
	list := capped(rows, maxUserSteps)
	steps := make([]UserStep, len(list.Rows))
	for i, row := range list.Rows {
		steps[i] = UserStep{
			AssignmentID: row.AssignmentID, EventID: row.EventID, EventName: row.EventName,
			EventDate: dateText(row.EventDate), Kind: row.Kind, StepStatus: row.StepStatus,
			PickupTime: hoursAndMinutes(row.PickupTime),
		}
	}
	slices.SortFunc(steps, func(a, b UserStep) int {
		aPast, bPast := a.EventDate < today, b.EventDate < today
		if aPast != bPast {
			if aPast {
				return 1
			}
			return -1
		}
		if a.EventDate != b.EventDate {
			// Upcoming soonest first, and past ones most recent first, as the cap keeps them.
			if (a.EventDate < b.EventDate) == aPast {
				return 1
			}
			return -1
		}
		return cmp.Or(
			slices.Index(stepKindOrder, a.Kind)-slices.Index(stepKindOrder, b.Kind),
			cmp.Compare(a.EventID, b.EventID),
		)
	})
	return Capped[UserStep]{Rows: steps, Truncated: list.Truncated}, nil
}
