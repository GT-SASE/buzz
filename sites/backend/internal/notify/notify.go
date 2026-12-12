// Package notify is every message the chapter sends on its own: an email to an
// applicant, a calendar invite to the members who RSVPed, a post to the Discord
// channel. It ports the committee decision, the event change, the waitlist
// promotion, the election announcement and the channel post of
// packages/api/src/notify.ts, and calendar-invite.ts.
//
// Rules every caller relies on, as in the TypeScript:
//   - Nothing here fails. A failed send is logged and counted in the Notice the
//     officer sees; it never undoes the change that triggered it.
//   - Nothing here runs inside a transaction. Call after the commit.
//   - Email goes through internal/mail (Resend or Gmail; unconfigured means not
//     sent). The Discord post is a plain channel webhook, skipped silently when
//     NOTIFY_DISCORD_WEBHOOK_URL is unset.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/mail"
	"github.com/GT-SASE/buzz/sites/backend/internal/siteurl"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// postTimeout bounds the channel post, as AbortSignal.timeout(5000) does.
const postTimeout = 5 * time.Second

// Channel is how the Discord channel post went.
type Channel string

const (
	ChannelPosted Channel = "posted"
	ChannelFailed Channel = "failed"
	// ChannelOff means no webhook is configured.
	ChannelOff Channel = "off"
)

// Notice is what an officer is told after a change that notified people.
type Notice struct {
	Sent    int32
	Failed  int32
	Skipped int32 // members who switched this kind of email off: not a failure
	Channel Channel
}

// NoNotice is the Notice of a change that told nobody.
var NoNotice = Notice{Channel: ChannelOff}

// Notifier sends. The zero value sends nothing: Mail nil counts an email as
// failed and an empty Webhook posts nothing.
type Notifier struct {
	Mail    *mail.Mailer
	Site    string       // the public origin links in messages start with: SITE_URL
	Webhook string       // NOTIFY_DISCORD_WEBHOOK_URL
	HTTP    *http.Client // nil uses a client that does not follow redirects
	Log     *slog.Logger // nil uses slog.Default
	// Budget is how long a member's own message of an RSVP or cancel gets (see
	// WithBudget); zero is DefaultBudget. Ceiling is how long an officer's edit, and
	// the members an RSVP or cancel moved onto a seat, get (see WithCeiling); zero is
	// DefaultCeiling. Lookup is how long one read of who to tell gets; zero is
	// DefaultLookup.
	Budget, Ceiling, Lookup time.Duration
}

// FromEnv reads the environment variables of mail.FromEnv, SITE_URL (see
// internal/siteurl) and NOTIFY_DISCORD_WEBHOOK_URL.
func FromEnv(getenv func(string) string) *Notifier {
	return &Notifier{Mail: mail.FromEnv(getenv), Site: siteurl.FromEnv(getenv), Webhook: getenv("NOTIFY_DISCORD_WEBHOOK_URL")}
}

func (n *Notifier) log() *slog.Logger {
	if n.Log != nil {
		return n.Log
	}
	return slog.Default()
}

// Logger is where the notifier logs, for a handler that withholds a message
// before it reaches the notifier and has to say so in the same place.
func (n *Notifier) Logger() *slog.Logger { return n.log() }

// Category is an optional kind of email a member can switch off. A committee
// decision is not one: it answers something the member did.
type Category string

const (
	CategoryEvent    Category = "event"
	CategoryElection Category = "election"
)

// OptedOutOf is the ids of the members who turned category off. A deployment
// whose migration has not run yet has no opt-outs to honour.
func OptedOutOf(ctx context.Context, q *buzz.Queries, category Category) (map[string]bool, error) {
	query := q.EventEmailOptOuts
	if category == CategoryElection {
		query = q.ElectionEmailOptOuts
	}
	ids, err := query(ctx)
	if db.IsUndefinedTable(err) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// addressLike is what looks like an email address in a line of text.
var addressLike = regexp.MustCompile(`[^\s<>"'(),;:\[\]]+@[^\s<>"'(),;:\[\]]+`)

// redactAddresses is s with each address in it replaced: a mail server's reply
// to a refused recipient echoes the address, and a log is not where a member's
// address belongs.
func redactAddresses(s string) string { return addressLike.ReplaceAllString(s, "<address>") }

// Applicant is who a committee decision is for. Name is empty when the member
// has none.
type Applicant struct{ Email, Name string }

// firstName is the first word of name, or "there".
func firstName(name string) string {
	t := jstext.Trim(name)
	if i := strings.IndexFunc(t, func(r rune) bool { return jstext.Trim(string(r)) == "" }); i >= 0 {
		t = t[:i]
	}
	if t == "" {
		return "there"
	}
	return t
}

// ApplicationDecision emails the applicant a committee decision. It is
// transactional: it answers something the member did, so it ignores opt-outs.
// Only an acceptance or a decline is a decision; every other status change is
// internal and tells nobody.
func (n *Notifier) ApplicationDecision(ctx context.Context, applicant Applicant, decision, cycle string) Notice {
	if decision != "accepted" && decision != "declined" {
		return NoNotice
	}
	term := terms.SemesterLabel(cycle)
	greeting := "Hi " + firstName(applicant.Name) + ","
	subject, text := "Your GT SASE committee application", ""
	if decision == "accepted" {
		subject = "Your GT SASE committee application: accepted"
		text = greeting + "\n\nYou have been accepted to a GT SASE committee for " + term + ". An officer will follow up with next steps. Questions? Reply to this email.\n\nYour application: " + n.Site + "/portal/committees\n\nGT SASE"
	} else {
		text = greeting + "\n\nThank you for applying to a GT SASE committee for " + term + ". We are not able to offer you a place this cycle. You are always welcome at our events, and we hope you apply again next semester. Questions? Reply to this email.\n\nGT SASE"
	}

	// The change has committed. A request that is cancelled now must not drop
	// the message, so the send outlives the request.
	ctx = context.WithoutCancel(ctx)
	if n.Mail == nil {
		return Notice{Failed: 1, Channel: ChannelOff}
	}
	if err := n.Mail.Send(ctx, applicant.Email, subject, text); err != nil {
		n.log().ErrorContext(ctx, "Application decision email failed", "err", redactAddresses(err.Error()))
		return Notice{Failed: 1, Channel: ChannelOff}
	}
	return Notice{Sent: 1, Channel: ChannelOff}
}

var webhookPattern = regexp.MustCompile(`^https://(?:(?:ptb|canary)\.)?discord(?:app)?\.com/api/webhooks/`)

// discordLimit is the longest message Discord takes, in UTF-16 units.
const discordLimit = 2000

// PostToChannel posts to the chapter's Discord channel through the webhook. The
// webhook URL is a secret, so it is never logged, and an error from the client,
// which names it, is not either. allowed_mentions is empty so an event title
// that contains @everyone cannot ping anyone.
func (n *Notifier) PostToChannel(ctx context.Context, content string) Channel {
	if n.Webhook == "" {
		return ChannelOff
	}
	if !webhookPattern.MatchString(n.Webhook) {
		n.log().ErrorContext(ctx, "NOTIFY_DISCORD_WEBHOOK_URL is not a Discord webhook URL.")
		return ChannelFailed
	}
	body, err := json.Marshal(map[string]any{
		"username":         mail.SenderName,
		"content":          jstext.Prefix(content, discordLimit),
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	if err != nil {
		n.log().ErrorContext(ctx, "Discord post failed", "kind", "encode")
		return ChannelFailed
	}
	ctx, stop := detach(ctx)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.Webhook, bytes.NewReader(body))
	if err != nil {
		n.log().ErrorContext(ctx, "Discord post failed", "kind", "request")
		return ChannelFailed
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := n.client().Do(req)
	if err != nil {
		// err is a *url.Error and prints the URL: log only what kind it is.
		n.log().ErrorContext(ctx, "Discord post failed", "kind", fmt.Sprintf("%T", err))
		return ChannelFailed
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		n.log().ErrorContext(ctx, fmt.Sprintf("Discord post failed: HTTP %d", res.StatusCode))
		return ChannelFailed
	}
	return ChannelPosted
}

// client does not follow redirects: a redirect would carry the webhook's
// secret path to a host nobody chose, and Discord does not redirect.
func (n *Notifier) client() *http.Client {
	if n.HTTP != nil {
		return n.HTTP
	}
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
