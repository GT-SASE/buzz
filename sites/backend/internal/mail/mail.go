// Package mail sends the chapter's own email over SMTP, through Resend when
// RESEND_API_KEY and MAIL_FROM are set and through the chapter's Gmail account
// otherwise. It ports packages/api/src/mail.ts: the same sender name, and "not
// configured" means "not sent", never an error, so a deployment without
// credentials (a preview, a laptop) still saves everything it was asked to.
package mail

import (
	"context"
	"net/mail"
	"strings"
	"time"
)

// SenderName is the display name every message goes out under.
const SenderName = "GT SASE"

// sendTimeout bounds one send, connection included. A message is sent after
// the change it announces has committed, so a hung server must not hold the
// request open, and it stays under the 15 s the web waits for a call
// (CALL_TIMEOUT_MS in sites/web/src/rpc/shared.ts): a call that has committed
// must not time out on its email. TestSendTimeoutIsUnderTheWebsCallTimeout
// keeps the two apart.
const sendTimeout = 10 * time.Second

// Message is one plain-text email, with a calendar entry when Invite is set.
type Message struct {
	From    mail.Address
	ReplyTo string // empty for none
	To      string
	Subject string
	Text    string
	Invite  *Invite
}

// Invite is the calendar entry of a message, as nodemailer's icalEvent is: the
// text of an iCalendar object and the METHOD it was made for (REQUEST or
// CANCEL), which a mail client reads to put the entry on a calendar or take it
// off.
type Invite struct{ Method, Content string }

// Transport delivers a Message. SMTP is the only one in production; a test
// passes a fake, and no test ever reaches the network.
type Transport interface {
	Send(ctx context.Context, m Message) error
}

// Mailer is the chapter's mail account.
type Mailer struct {
	User      string // the address messages are sent from: MAIL_FROM, or GMAIL_USER
	ReplyTo   string // MAIL_REPLY_TO, empty for none
	Transport Transport
}

// FromEnv picks the account from the environment. RESEND_API_KEY with a MAIL_FROM
// that is one bare address sends through Resend from MAIL_FROM. Otherwise
// GMAIL_USER with GMAIL_APP_PASSWORD sends through Gmail, as before. MAIL_REPLY_TO
// applies to both. It returns nil when neither is configured: callers treat that
// as "not sent". A half-set Resend is not used, and EnvWarning says why.
func FromEnv(getenv func(string) string) *Mailer {
	m, _ := fromEnv(getenv)
	return m
}

// EnvWarning is what to log once at start when Resend is half set up, or "" when
// there is nothing to say. It names the setting and never a value, the API key
// least of all.
func EnvWarning(getenv func(string) string) string {
	_, warning := fromEnv(getenv)
	return warning
}

func fromEnv(getenv func(string) string) (*Mailer, string) {
	// A key pasted into Vercel with a trailing newline would fail every login.
	key, from, replyTo := strings.TrimSpace(getenv("RESEND_API_KEY")), getenv("MAIL_FROM"), getenv("MAIL_REPLY_TO")
	var warning string
	switch {
	case key == "" && from == "":
	case key == "":
		warning = "MAIL_FROM is set but RESEND_API_KEY is not. Resend is not used."
	case from == "":
		warning = "RESEND_API_KEY is set but MAIL_FROM is not. Resend is not used."
	case !bareAddress(from):
		warning = "RESEND_API_KEY is set but MAIL_FROM is not one bare email address. Resend is not used."
	default:
		return &Mailer{User: from, ReplyTo: replyTo, Transport: newResend(key)}, ""
	}
	user, pass := getenv("GMAIL_USER"), getenv("GMAIL_APP_PASSWORD")
	if user == "" || pass == "" {
		return nil, warning
	}
	return &Mailer{User: user, ReplyTo: replyTo, Transport: newSMTP(gmailHost, user, pass)}, warning
}

// bareAddress reports whether s is one address and nothing else: no display name,
// no angle brackets, no comment, no space or line break, and ASCII only:
// net/mail takes any non-ASCII rune, U+0085 and U+2028 too, as part of an address,
// and the envelope goes out without SMTPUTF8.
func bareAddress(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Name == "" && a.Address == s
}

// Send sends one message. The error is the transport's; a caller logs it and
// counts the message as failed.
func (m *Mailer) Send(ctx context.Context, to, subject, text string) error {
	return m.send(ctx, to, subject, text, nil)
}

// SendInvite sends a message that puts an event on the recipient's calendar, or
// takes it off.
func (m *Mailer) SendInvite(ctx context.Context, to, subject, text string, invite Invite) error {
	return m.send(ctx, to, subject, text, &invite)
}

func (m *Mailer) send(ctx context.Context, to, subject, text string, invite *Invite) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	return m.Transport.Send(ctx, Message{
		From:    mail.Address{Name: SenderName, Address: m.User},
		ReplyTo: m.ReplyTo,
		To:      to,
		Subject: subject,
		Text:    text,
		Invite:  invite,
	})
}
