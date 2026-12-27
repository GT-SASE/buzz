// Package ratelimit is the fixed-window counter in buzz_rate_limit. It ports
// packages/api/src/rate-limit.ts, whose rows it kept: a row is a key, a window
// start and a count, and every instance of the service counts into one limit.
package ratelimit

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Options is a limit: Limit hits per window of Interval.
type Options struct {
	Limit    int
	Interval time.Duration
}

// A row is dead once its window ends. Keeping it an hour is the slack that lets
// the sweep skip the question of which window length wrote a row, so no limit
// may use a window longer than this.
const pruneAfter = time.Hour

// Each limiter sweeps at most this often, starting with its first hit.
const pruneEvery = 5 * time.Minute

// Limiter counts hits in Postgres.
type Limiter struct {
	q *buzz.Queries
	// now is the clock the windows come from. Instances agree to within NTP
	// skew, which only blurs a boundary, and a test can move it.
	now      func() time.Time
	prunedAt atomic.Int64 // Unix milliseconds of the last sweep.
}

// New returns a limiter on the pool. Pass the pool, never a transaction: a
// refused hit has to stay counted when the caller's own work rolls back.
func New(pool *pgxpool.Pool) *Limiter {
	return NewAt(pool, time.Now)
}

// NewAt is New with now as the clock, for a test that needs its hits to fall in
// one window.
func NewAt(pool *pgxpool.Pool, now func() time.Time) *Limiter {
	return &Limiter{q: buzz.New(pool), now: now}
}

// Take counts one hit for key and reports whether it is within the limit. The
// window is Interval long and starts on a multiple of it; the hit that takes
// the count over Limit is refused, and the next window starts from zero. A
// caller can land Limit hits at the end of one window and Limit more at the
// start of the next, which a code-guessing cap tolerates.
//
// An Interval under a millisecond has no window to count in, and one over the
// prune window would have its live rows swept, which resets the count; both are
// refused rather than counted wrongly.
func (l *Limiter) Take(ctx context.Context, key string, o Options) (bool, error) {
	if o.Interval < time.Millisecond || o.Interval > pruneAfter {
		return false, fmt.Errorf("ratelimit: interval %v is outside [1ms, %v]", o.Interval, pruneAfter)
	}
	now := l.now()
	step := o.Interval.Milliseconds()
	windowStart := time.UnixMilli(now.UnixMilli() / step * step)

	count, err := l.q.TakeToken(ctx, buzz.TakeTokenParams{Key: key, WindowStart: windowStart})
	if err != nil {
		return false, err
	}

	last := l.prunedAt.Load()
	if now.UnixMilli()-last >= pruneEvery.Milliseconds() && l.prunedAt.CompareAndSwap(last, now.UnixMilli()) {
		// Housekeeping: a failed sweep leaves its rows for the next one.
		_ = l.prune(ctx, now)
	}
	return int(count) <= o.Limit, nil
}

// prune deletes the rows whose window ended more than an hour before now.
func (l *Limiter) prune(ctx context.Context, now time.Time) error {
	return l.q.PruneRateLimits(ctx, now.Add(-pruneAfter))
}

// The limits, each per member. All but MemberInviteMail are per minute, and
// TestLimitsArePerMinute pins every number of them.
var (
	MentorshipEnroll  = Options{Limit: 10, Interval: time.Minute}
	MentorshipAward   = Options{Limit: 30, Interval: time.Minute}
	ResumeUpload      = Options{Limit: 8, Interval: time.Minute}
	NotificationPrefs = Options{Limit: 20, Interval: time.Minute}
	ExportRoster      = Options{Limit: 5, Interval: time.Minute}
	MemberProfile     = Options{Limit: 20, Interval: time.Minute}
	LeaderboardPref   = Options{Limit: 20, Interval: time.Minute}
	HeadshotUpload    = Options{Limit: 6, Interval: time.Minute}
	PageImageUpload   = Options{Limit: 12, Interval: time.Minute}
	ElectionAction    = Options{Limit: 20, Interval: time.Minute}
	ExportAttendance  = Options{Limit: 5, Interval: time.Minute}
	CheckIn           = Options{Limit: 10, Interval: time.Minute}
	ManualCheckIn     = Options{Limit: 30, Interval: time.Minute}
	RegenerateCode    = Options{Limit: 10, Interval: time.Minute}
	RSVP              = Options{Limit: 20, Interval: time.Minute} // rsvp and cancelRsvp, under one key
	SiteContentSave   = Options{Limit: 20, Interval: time.Minute}
	Feedback          = Options{Limit: 10, Interval: time.Minute}
)

// MemberInviteMail is how many calendar emails the chapter sends a member for
// their own RSVPs and cancels (the REQUEST and the CANCEL, one each), under the key
// "invite-mail:<id>". RSVP above lets one member make about 1200 of them an hour
// from the chapter's one mail account, and a send its provider refuses once the
// day's quota is spent is never retried, so everyone else's mail would be lost.
// The RSVP, the cancel and the seat are not limited by this: only the email is
// withheld. An hour is the longest window Take counts, and the windows are fixed, so
// a member can have 4 at the end of one hour and 4 at the start of the next.
var MemberInviteMail = Options{Limit: 4, Interval: time.Hour}

// MemberPromotionMail is how many notices of a seat the line gave them ("A seat
// opened") the chapter sends a member, whoever's RSVP or cancel caused it, under the
// key "invite-promo:<id>". It is a budget of its own because a member's own RSVPs
// and cancels must not be able to silence it, and charged to the member it goes to
// because charging the caller would let two accounts promote each other for the
// price of a call each. An account can so get 8 an hour, 192 a day, and many free
// accounts still add up (see docs/go-backend.md).
var MemberPromotionMail = Options{Limit: 4, Interval: time.Hour}

// Assert is Take as the refusal a handler returns: ResourceExhausted with the
// message the TypeScript limiter gave.
func (l *Limiter) Assert(ctx context.Context, key string, o Options) error {
	ok, err := l.Take(ctx, key, o)
	if err != nil {
		return err
	}
	if !ok {
		return rpc.Refuse(connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	}
	return nil
}
