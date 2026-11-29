package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

// gmailHost is what nodemailer's `service: "gmail"` connects to: implicit TLS
// on port 465.
const gmailHost = "smtp.gmail.com"

// smtpTransport sends over SMTP with AUTH PLAIN, as nodemailer does for Gmail's
// app passwords. dial is a field so a test can point it at a local server.
type smtpTransport struct {
	host, user, pass string
	dial             func(ctx context.Context) (net.Conn, error)
}

func gmail(user, pass string) *smtpTransport {
	d := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config:    &tls.Config{ServerName: gmailHost, MinVersion: tls.VersionTLS12},
	}
	return &smtpTransport{
		host: gmailHost, user: user, pass: pass,
		dial: func(ctx context.Context) (net.Conn, error) { return d.DialContext(ctx, "tcp", gmailHost+":465") },
	}
}

func (t *smtpTransport) Send(ctx context.Context, m Message) error {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	body, to, err := m.bytes(time.Now(), hex.EncodeToString(id))
	if err != nil {
		return err
	}
	conn, err := t.dial(ctx)
	if err != nil {
		return fmt.Errorf("mail: connect: %w", err)
	}
	defer func() { _ = conn.Close() }()
	// The context ends the send: a deadline sets the connection's, and a cancel
	// closes it under whatever the client is waiting on.
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()

	c, err := smtp.NewClient(conn, t.host)
	if err != nil {
		return fmt.Errorf("mail: greeting: %w", err)
	}
	if err := c.Auth(smtp.PlainAuth("", t.user, t.pass, t.host)); err != nil {
		return fmt.Errorf("mail: auth: %w", err)
	}
	if err := c.Mail(m.From.Address); err != nil {
		return fmt.Errorf("mail: sender: %w", err)
	}
	if err := c.Rcpt(to.Address); err != nil {
		return fmt.Errorf("mail: recipient: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail: data: %w", err)
	}
	if _, err := w.Write(body); err != nil {
		return fmt.Errorf("mail: data: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: data: %w", err)
	}
	// The server has accepted the message; a failed goodbye does not unsend it.
	_ = c.Quit()
	return nil
}

// bytes is the message as RFC 5322 text and its parsed recipient. A To, Reply-To
// or Subject that holds a line break is refused: it would add headers.
func (m Message) bytes(now time.Time, id string) ([]byte, *mail.Address, error) {
	to, err := mail.ParseAddress(m.To)
	if err != nil {
		return nil, nil, fmt.Errorf("mail: recipient: %w", err)
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		return nil, nil, errors.New("mail: subject has a line break")
	}
	domain := m.From.Address[strings.LastIndex(m.From.Address, "@")+1:]

	var b bytes.Buffer
	header := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	header("Date", now.Format(time.RFC1123Z))
	header("From", m.From.String())
	header("To", to.String())
	if m.ReplyTo != "" {
		reply, err := mail.ParseAddress(m.ReplyTo)
		if err != nil {
			return nil, nil, fmt.Errorf("mail: reply-to: %w", err)
		}
		header("Reply-To", reply.String())
	}
	header("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	header("Message-ID", "<"+id+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	if _, err := qp.Write([]byte(m.Text)); err != nil {
		return nil, nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, nil, err
	}
	return b.Bytes(), to, nil
}
