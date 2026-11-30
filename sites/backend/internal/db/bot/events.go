package bot

import "context"

// ListRecentEventsInChannel is this channel's live events that have a post, open or
// closed, last changed first, for redrawing posts when a forum is added back. limit is
// the most it returns.
func (s *Store) ListRecentEventsInChannel(ctx context.Context, guildID, channelID string, limit int) (Capped[DiscordBotEvent], error) {
	rows, err := read(ctx, s, func(ctx context.Context, q *Queries) ([]DiscordBotEvent, error) {
		return q.ListRecentEventsInChannel(ctx, ListRecentEventsInChannelParams{
			GuildID: guildID, ChannelID: channelID, Limit: int32(limit) + 1, //nolint:gosec // G115: a small cap chosen by the caller.
		})
	})
	return capped(rows, limit), err
}
