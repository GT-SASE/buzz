package bot

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

const maxChannels = 500

// GetManagedChannel is nil when the guild does not manage the channel.
func (s *Store) GetManagedChannel(ctx context.Context, guildID, channelID string) (*ManagedChannel, error) {
	return read(ctx, s, func(ctx context.Context, q *Queries) (*ManagedChannel, error) {
		return optional(q.GetManagedChannel(ctx, GetManagedChannelParams{GuildID: guildID, ChannelID: channelID}))
	})
}

// ListManagedChannels is the guild's channels, by channel ID.
func (s *Store) ListManagedChannels(ctx context.Context, guildID string) (Capped[ManagedChannel], error) {
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]ManagedChannel, error) {
		return q.ListManagedChannels(ctx, ListManagedChannelsParams{GuildID: guildID, Limit: maxChannels + 1})
	})
	return capped(rows, maxChannels), err
}

// ListActiveManagedChannels is every active channel of every guild, for the
// health check.
func (s *Store) ListActiveManagedChannels(ctx context.Context) (Capped[ManagedChannel], error) {
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]ManagedChannel, error) {
		return q.ListActiveManagedChannels(ctx, maxChannels+1)
	})
	return capped(rows, maxChannels), err
}

// MarkChannelUnavailable is for the health check. False if the channel was not
// active, which is not a failure.
func (s *Store) MarkChannelUnavailable(ctx context.Context, guildID, channelID string) (bool, error) {
	return transact(ctx, s, func(ctx context.Context, q *Queries, tx pgx.Tx) (bool, error) {
		moved, err := updateRecorded[struct{}](ctx, tx, tableManagedChannels,
			[]assign{set("status", "unavailable")},
			"guild_id = $1 AND channel_id = $2 AND status = 'active'", guildID, channelID)
		if err != nil {
			return false, err
		}
		changed := len(moved) > 0

		// The health check reads the latest of these, so the finding is kept either way.
		results, err := json.Marshal(map[string]any{"guild_id": guildID, "channel_id": channelID, "changed": changed})
		if err != nil {
			return false, err
		}
		return changed, q.InsertFinishedJobRun(ctx, InsertFinishedJobRunParams{JobName: "mark_channel_unavailable", Results: results})
	})
}
