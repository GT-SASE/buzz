package mail

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The account is built at run time: a literal password would be a secret-shaped
// string in the repo.
var (
	testUser = "chapter" + "@example.com"
	testPass = strings.Repeat("p", 16)
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// ports: packages/api/src/mail.ts mailer()
func TestFromEnv(t *testing.T) {
	t.Run("is nil without a Gmail account", func(t *testing.T) {
		for name, vars := range map[string]map[string]string{
			"nothing":        {},
			"no password":    {"GMAIL_USER": testUser},
			"no user":        {"GMAIL_APP_PASSWORD": testPass},
			"empty user":     {"GMAIL_USER": "", "GMAIL_APP_PASSWORD": testPass},
			"empty password": {"GMAIL_USER": testUser, "GMAIL_APP_PASSWORD": ""},
		} {
			if m := FromEnv(env(vars)); m != nil {
				t.Errorf("%s: got a mailer", name)
			}
		}
	})

	t.Run("reads the account and the reply-to", func(t *testing.T) {
		m := FromEnv(env(map[string]string{"GMAIL_USER": testUser, "GMAIL_APP_PASSWORD": testPass, "MAIL_REPLY_TO": "officers@example.com"}))
		if m == nil || m.User != testUser || m.ReplyTo != "officers@example.com" || m.Transport == nil {
			t.Fatalf("got %+v", m)
		}
		// Empty and unset are the same: no Reply-To.
		m = FromEnv(env(map[string]string{"GMAIL_USER": testUser, "GMAIL_APP_PASSWORD": testPass, "MAIL_REPLY_TO": ""}))
		if m.ReplyTo != "" {
			t.Errorf("ReplyTo = %q, want none", m.ReplyTo)
		}
	})
}

type spy struct {
	sent     []Message
	deadline time.Time // of the last send's context
}

func (s *spy) Send(ctx context.Context, m Message) error {
	s.sent = append(s.sent, m)
	s.deadline, _ = ctx.Deadline()
	return nil
}

func TestSendAddressesTheMessageFromTheChapter(t *testing.T) {
	s := &spy{}
	m := &Mailer{User: testUser, ReplyTo: "officers@example.com", Transport: s}
	if err := m.Send(t.Context(), "ada@example.com", "Hello", "Body"); err != nil {
		t.Fatal(err)
	}
	want := Message{
		From:    mail.Address{Name: "GT SASE", Address: testUser},
		ReplyTo: "officers@example.com",
		To:      "ada@example.com",
		Subject: "Hello",
		Text:    "Body",
	}
	if len(s.sent) != 1 || s.sent[0] != want {
		t.Errorf("sent %+v, want %+v", s.sent, want)
	}
}

func TestMessageBytes(t *testing.T) {
	now := time.Date(2026, 11, 28, 15, 4, 5, 0, time.UTC)
	m := Message{
		From:    mail.Address{Name: SenderName, Address: testUser},
		ReplyTo: "officers@example.com",
		To:      "ada@example.com",
		Subject: "Your GT SASE committee application: accepted",
		Text:    "Hi Ada,\n\nYou are in. =)\n\nGT SASE",
	}

	t.Run("is one RFC 5322 message", func(t *testing.T) {
		got, to, err := m.bytes(now, "abc123")
		if err != nil {
			t.Fatal(err)
		}
		want := "Date: Sat, 28 Nov 2026 15:04:05 +0000\r\n" +
			"From: \"GT SASE\" <" + testUser + ">\r\n" +
			"To: <ada@example.com>\r\n" +
			"Reply-To: <officers@example.com>\r\n" +
			"Subject: Your GT SASE committee application: accepted\r\n" +
			"Message-ID: <abc123@example.com>\r\n" +
			"MIME-Version: 1.0\r\n" +
			"Content-Type: text/plain; charset=utf-8\r\n" +
			"Content-Transfer-Encoding: quoted-printable\r\n" +
			"\r\n" +
			"Hi Ada,\r\n\r\nYou are in. =3D)\r\n\r\nGT SASE"
		if string(got) != want {
			t.Errorf("got\n%q\nwant\n%q", got, want)
		}
		if to.Address != "ada@example.com" {
			t.Errorf("recipient = %q", to.Address)
		}
	})

	t.Run("leaves out Reply-To when there is none", func(t *testing.T) {
		m := m
		m.ReplyTo = ""
		got, _, err := m.bytes(now, "abc123")
		if err != nil || strings.Contains(string(got), "Reply-To") {
			t.Errorf("err = %v, message has Reply-To:\n%s", err, got)
		}
	})

	t.Run("encodes a subject that is not ASCII", func(t *testing.T) {
		m := m
		m.Subject = "Résumé book"
		got, _, err := m.bytes(now, "abc123")
		if err != nil || !strings.Contains(string(got), "Subject: =?utf-8?q?R=C3=A9sum=C3=A9_book?=\r\n") {
			t.Errorf("err = %v, message:\n%s", err, got)
		}
	})

	t.Run("refuses what would add a header or send to the wrong place", func(t *testing.T) {
		for name, mod := range map[string]func(*Message){
			"subject with a line break": func(m *Message) { m.Subject = "Hi\r\nBcc: all@example.com" },
			"to with a line break":      func(m *Message) { m.To = "ada@example.com\r\nBcc: all@example.com" },
			"to that is not an address": func(m *Message) { m.To = "ada" },
			"reply-to that is not one":  func(m *Message) { m.ReplyTo = "not an address" },
		} {
			m := m
			mod(&m)
			if _, _, err := m.bytes(now, "abc123"); err == nil {
				t.Errorf("%s: accepted", name)
			}
		}
	})
}

// ports: packages/api/src/calendar-invite.ts sendCalendarInvite, which gives
// nodemailer an icalEvent.
func TestAnInviteIsAnAlternativeOfTheText(t *testing.T) {
	now := time.Date(2026, 11, 28, 15, 4, 5, 0, time.UTC)
	ics := "BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nSUMMARY:GBM 4, =3D\r\nEND:VCALENDAR"
	m := Message{
		From:    mail.Address{Name: SenderName, Address: testUser},
		To:      "ada@example.com",
		Subject: "You're going: GBM 4",
		Text:    "See you at GBM 4.",
		Invite:  &Invite{Method: "REQUEST", Content: ics},
	}
	raw, _, err := m.bytes(now, "abc123")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" || params["boundary"] != "abc123" {
		t.Fatalf("Content-Type = %q (%v)", msg.Header.Get("Content-Type"), err)
	}
	r := multipart.NewReader(msg.Body, params["boundary"])
	var got [][2]string
	for {
		p, err := r.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		// The reader decodes quoted-printable parts itself.
		body, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, [2]string{p.Header.Get("Content-Type"), string(body)})
	}
	want := [][2]string{
		{"text/plain; charset=utf-8", "See you at GBM 4."},
		{"text/calendar; charset=utf-8; method=REQUEST", ics},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("parts = %q, want %q", got, want)
	}

	m.Invite = &Invite{Method: "REQUEST\r\nBcc: all@example.com", Content: ics}
	if _, _, err := m.bytes(now, "abc123"); err == nil {
		t.Error("an invite whose method would add a header was accepted")
	}
}

// received is what the fake server was sent.
type received struct{ auth, from, rcpt, data string }

// fakeSMTP is a one-connection SMTP server on localhost: no mail leaves the
// machine. It records the conversation and answers 250 to everything.
func fakeSMTP(t *testing.T) (addr string, got <-chan received) {
	t.Helper()
	return fakeSMTPAt(t, nil, nil)
}

// fakeSMTPAt is fakeSMTP that speaks TLS from the first byte, as port 465 does,
// when tlsConf is not nil. refuse, when not nil, is asked about the greeting
// (cmd ""), each command line and the end of the message (cmd "."), and a reply it
// returns is sent in place of the usual one.
func fakeSMTPAt(t *testing.T, tlsConf *tls.Config, refuse func(cmd string) string) (addr string, got <-chan received) {
	t.Helper()
	if refuse == nil {
		refuse = func(string) string { return "" }
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if tlsConf != nil {
		ln = tls.NewListener(ln, tlsConf)
	}
	t.Cleanup(func() { _ = ln.Close() })
	out := make(chan received, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		reply := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }
		r := bufio.NewReader(conn)
		var rec received
		reply(cmp.Or(refuse(""), "220 fake ESMTP"))
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.TrimRight(line, "\r\n")
			if refusal := refuse(cmd); refusal != "" {
				reply(refusal)
				continue
			}
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				reply("250-fake")
				reply("250 AUTH PLAIN")
			case strings.HasPrefix(cmd, "AUTH PLAIN "):
				b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(cmd, "AUTH PLAIN "))
				rec.auth = strings.ReplaceAll(string(b), "\x00", "|")
				reply("235 ok")
			case strings.HasPrefix(cmd, "MAIL FROM:"):
				rec.from = strings.TrimPrefix(cmd, "MAIL FROM:")
				reply("250 ok")
			case strings.HasPrefix(cmd, "RCPT TO:"):
				rec.rcpt = strings.TrimPrefix(cmd, "RCPT TO:")
				reply("250 ok")
			case cmd == "DATA":
				reply("354 go")
				var data strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					// The client stuffs a leading dot; the server takes one off.
					data.WriteString(strings.TrimPrefix(l, "."))
				}
				rec.data = data.String()
				reply(cmp.Or(refuse("."), "250 ok"))
			case cmd == "QUIT":
				reply("221 bye")
				out <- rec
				return
			default:
				reply("250 ok")
			}
		}
	}()
	return ln.Addr().String(), out
}

func TestSMTPTransportSpeaksSMTP(t *testing.T) {
	addr, got := fakeSMTP(t)
	tr := &smtpTransport{host: "127.0.0.1", user: testUser, pass: testPass,
		dial: func(ctx context.Context) (net.Conn, error) { return (&net.Dialer{}).DialContext(ctx, "tcp", addr) }}

	m := &Mailer{User: testUser, ReplyTo: "officers@example.com", Transport: tr}
	// A line that is a lone dot would end the message early unless stuffed.
	text := "Hi Ada,\n\n.\n\nGT SASE"
	if err := m.Send(t.Context(), "ada@example.com", "Hello", text); err != nil {
		t.Fatal(err)
	}

	select {
	case rec := <-got:
		if rec.auth != "|"+testUser+"|"+testPass {
			t.Errorf("auth = %q, want the account", rec.auth)
		}
		if rec.from != "<"+testUser+">" || rec.rcpt != "<ada@example.com>" {
			t.Errorf("from %q to %q", rec.from, rec.rcpt)
		}
		msg, err := mail.ReadMessage(strings.NewReader(rec.data))
		if err != nil {
			t.Fatal(err)
		}
		if msg.Header.Get("Subject") != "Hello" || msg.Header.Get("To") != "<ada@example.com>" {
			t.Errorf("headers = %v", msg.Header)
		}
		body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
		if err != nil {
			t.Fatal(err)
		}
		// The data ends with the line break SMTP needs before the final dot.
		if want := strings.ReplaceAll(text, "\n", "\r\n") + "\r\n"; string(body) != want {
			t.Errorf("body = %q, want %q", body, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server saw no message")
	}
}

func TestSMTPTransportFailsWithoutHangingWhenTheServerIsGone(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	tr := &smtpTransport{host: "127.0.0.1", user: testUser, pass: testPass,
		dial: func(ctx context.Context) (net.Conn, error) { return (&net.Dialer{}).DialContext(ctx, "tcp", addr) }}
	err = (&Mailer{User: testUser, Transport: tr}).Send(t.Context(), "ada@example.com", "Hello", "Body")
	if err == nil {
		t.Fatal("sent to nobody")
	}
	var op *net.OpError
	if !errors.As(err, &op) {
		t.Errorf("err = %v, want the dial error", err)
	}
}

// A call that has committed must not time out on its email: the web waits
// CALL_TIMEOUT_MS for Go (sites/web/src/rpc/shared.ts), and a send is cut off
// before that.
func TestSendTimeoutIsUnderTheWebsCallTimeout(t *testing.T) {
	b, err := os.ReadFile("../../../web/src/rpc/shared.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`CALL_TIMEOUT_MS\s*=\s*([\d_]+)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("shared.ts has no CALL_TIMEOUT_MS")
	}
	ms, err := strconv.Atoi(strings.ReplaceAll(string(m[1]), "_", ""))
	if err != nil {
		t.Fatal(err)
	}
	if limit := time.Duration(ms) * time.Millisecond; sendTimeout >= limit {
		t.Errorf("sendTimeout %v is not under the web's call timeout %v", sendTimeout, limit)
	}
}

func TestSendIsBoundedByTheTimeout(t *testing.T) {
	deadline := func(parent context.Context) time.Duration {
		t.Helper()
		s := &spy{}
		start := time.Now()
		if err := (&Mailer{User: testUser, Transport: s}).Send(parent, "ada@example.com", "Hello", "Body"); err != nil {
			t.Fatal(err)
		}
		if s.deadline.IsZero() {
			t.Fatal("the send had no deadline")
		}
		return s.deadline.Sub(start)
	}
	slack := time.Second
	if got := deadline(context.Background()); got < sendTimeout-slack || got > sendTimeout+slack {
		t.Errorf("a send with no deadline of its own is cut off after %v, want %v", got, sendTimeout)
	}
	long, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if got := deadline(long); got > sendTimeout+slack {
		t.Errorf("a send under a minute-long request is cut off after %v, want %v", got, sendTimeout)
	}
	short, cancelShort := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelShort()
	if got := deadline(short); got > 2*time.Second+slack {
		t.Errorf("a send under a 2 s request is cut off after %v, want the request's own deadline", got)
	}
}
