// Package mail sends the chapter's own email through its Gmail account. It
// ports packages/api/src/mail.ts: the same environment variables, the same
// sender name, and "not configured" means "not sent", never an error, so a
// deployment without credentials (a preview, a laptop) still saves everything
// it was asked to.
package mail

import (
	"context"
	"net/mail"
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

// Transport delivers a Message. Gmail's is the only one in production; a test
// passes a fake, and no test ever reaches the network.
type Transport interface {
	Send(ctx context.Context, m Message) error
}

// Mailer is the chapter's Gmail account.
type Mailer struct {
	User      string // GMAIL_USER, the address messages are sent from
	ReplyTo   string // MAIL_REPLY_TO, empty for none
	Transport Transport
}

// FromEnv reads GMAIL_USER, GMAIL_APP_PASSWORD and MAIL_REPLY_TO. It returns
// nil when the account is not configured: callers treat that as "not sent".
func FromEnv(getenv func(string) string) *Mailer {
	user, pass := getenv("GMAIL_USER"), getenv("GMAIL_APP_PASSWORD")
	if user == "" || pass == "" {
		return nil
	}
	return &Mailer{User: user, ReplyTo: getenv("MAIL_REPLY_TO"), Transport: gmail(user, pass)}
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
