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
// request open, and it stays under the 15 s the facade waits for Go
// (GO_TIMEOUT_MS in packages/api/src/backend/forward.ts): a call that has
// committed must not time out on its email. TestSendTimeoutIsUnderTheFacades
// keeps the two apart.
const sendTimeout = 10 * time.Second

// Message is one plain-text email.
type Message struct {
	From    mail.Address
	ReplyTo string // empty for none
	To      string
	Subject string
	Text    string
}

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
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	return m.Transport.Send(ctx, Message{
		From:    mail.Address{Name: SenderName, Address: m.User},
		ReplyTo: m.ReplyTo,
		To:      to,
		Subject: subject,
		Text:    text,
	})
}
