package bot

import "context"

// ClaimInteraction is true for the first caller with this interaction ID, false
// for every later one: Discord retries, and a retry must do nothing twice. It is a
// write, so it runs under the deadline's server-side limits.
func (s *Store) ClaimInteraction(ctx context.Context, interactionID string) (bool, error) {
	claimed, err := write(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.ClaimInteraction(ctx, interactionID)
	})
	return claimed > 0, err
}

// ExpireInteractionClaims deletes claims older than a day and returns how many
// went.
func (s *Store) ExpireInteractionClaims(ctx context.Context) (int64, error) {
	return write(ctx, s, func(ctx context.Context, q *Queries) (int64, error) {
		return q.ExpireInteractionClaims(ctx)
	})
}
