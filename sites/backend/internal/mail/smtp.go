package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// Both providers speak SMTP over implicit TLS on port 465 with AUTH PLAIN.
// gmailHost is what nodemailer's `service: "gmail"` connects to. Resend takes
// the user "resend" and an API key as the password.
const (
	gmailHost  = "smtp.gmail.com"
	resendHost = "smtp.resend.com"
	resendUser = "resend"
)

// smtpTransport sends over SMTP with AUTH PLAIN, as nodemailer does for Gmail's
// app passwords. dial is a field so a test can point it at a local server.
type smtpTransport struct {
	host, user, pass string
	dial             func(ctx context.Context) (net.Conn, error)
}

func newSMTP(host, user, pass string) *smtpTransport {
	return &smtpTransport{host: host, user: user, pass: pass, dial: dialTLS(host, net.JoinHostPort(host, "465"), nil)}
}

// dialTLS connects to addr over implicit TLS and checks the certificate against
// host, wherever addr points. nil roots is the system's.
func dialTLS(host, addr string, roots *x509.CertPool) func(ctx context.Context) (net.Conn, error) {
	d := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config:    &tls.Config{ServerName: host, RootCAs: roots, MinVersion: tls.VersionTLS12},
	}
	return func(ctx context.Context) (net.Conn, error) { return d.DialContext(ctx, "tcp", addr) }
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
	header("Subject", foldWords(mime.QEncoding.Encode("utf-8", m.Subject)))
	header("Message-ID", "<"+id+"@"+domain+">")
	header("MIME-Version", "1.0")
	if m.Invite == nil {
		header("Content-Type", "text/plain; charset=utf-8")
		header("Content-Transfer-Encoding", "quoted-printable")
		b.WriteString("\r\n")
		if err := writeQuotedPrintable(&b, m.Text); err != nil {
			return nil, nil, err
		}
		return b.Bytes(), to, nil
	}

	// The text and the calendar entry are two alternatives of one message, as
	// nodemailer sends an icalEvent: a client that reads the entry offers it, and
	// one that does not shows the text.
	if m.Invite.Method != "REQUEST" && m.Invite.Method != "CANCEL" {
		return nil, nil, fmt.Errorf("mail: invite method %q is not REQUEST or CANCEL", m.Invite.Method)
	}
	header("Content-Type", "multipart/alternative; boundary="+id)
	b.WriteString("\r\n")
	w := multipart.NewWriter(&b)
	if err := w.SetBoundary(id); err != nil {
		return nil, nil, err
	}
	for _, p := range []struct{ contentType, body string }{
		{"text/plain; charset=utf-8", m.Text},
		{"text/calendar; charset=utf-8; method=" + m.Invite.Method, m.Invite.Content},
	} {
		part, err := w.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {p.contentType},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, nil, err
		}
		if err := writeQuotedPrintable(part, p.body); err != nil {
			return nil, nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, nil, err
	}
	return b.Bytes(), to, nil
}

func writeQuotedPrintable(w io.Writer, s string) error {
	qp := quotedprintable.NewWriter(w)
	if _, err := qp.Write([]byte(s)); err != nil {
		return err
	}
	return qp.Close()
}

// foldWords puts a line break before each encoded word after the first. Go
// writes the words of a long Subject one line, a space apart; a header line may
// not pass 998 octets (RFC 5322), and the words here are at most 75 each, so a
// folded line is at most 76 (RFC 2047). A reader joins the words again: the white
// space between two encoded words is not part of the text.
func foldWords(encoded string) string {
	return strings.ReplaceAll(encoded, "?= =?", "?=\r\n =?")
}
