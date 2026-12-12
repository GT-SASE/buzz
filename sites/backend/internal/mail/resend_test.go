package mail

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Dummy values, built at run time like testPass: a literal key would be a
// secret-shaped string in the repo.
var (
	testKey  = "re_test" + "_dummy"
	testFrom = "notifications" + "@chapter.example.org"
)

// account is what a Mailer sends with: where it connects, who it logs in as, the
// password, and the address messages come from.
type account struct{ host, login, pass, from string }

func accountOf(t *testing.T, m *Mailer) account {
	t.Helper()
	next := m.Transport
	if paced, ok := next.(*pacedTransport); ok {
		next = paced.next
	}
	tr, ok := next.(*smtpTransport)
	if !ok {
		t.Fatalf("transport is %T, want the SMTP transport", m.Transport)
	}
	return account{tr.host, tr.user, tr.pass, m.User}
}

func merged(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestFromEnvPicksTheProvider(t *testing.T) {
	resend := map[string]string{"RESEND_API_KEY": testKey, "MAIL_FROM": testFrom}
	gmailVars := map[string]string{"GMAIL_USER": testUser, "GMAIL_APP_PASSWORD": testPass}
	viaResend := &account{resendHost, "resend", testKey, testFrom}
	viaGmail := &account{gmailHost, testUser, testPass, testUser}

	for _, tc := range []struct {
		name string
		vars map[string]string
		want *account // nil: not configured
		warn string   // a setting the warning names, "" for no warning
	}{
		{"nothing", nil, nil, ""},
		{"gmail only", gmailVars, viaGmail, ""},
		{"resend", resend, viaResend, ""},
		{"resend beats gmail when both are set", merged(resend, gmailVars), viaResend, ""},
		{"key without MAIL_FROM falls back to gmail", merged(gmailVars, map[string]string{"RESEND_API_KEY": testKey}), viaGmail, "MAIL_FROM"},
		{"key with an empty MAIL_FROM falls back to gmail", merged(gmailVars, map[string]string{"RESEND_API_KEY": testKey, "MAIL_FROM": ""}), viaGmail, "MAIL_FROM"},
		{"key without MAIL_FROM and no gmail is not configured", map[string]string{"RESEND_API_KEY": testKey}, nil, "MAIL_FROM"},
		{"MAIL_FROM without a key falls back to gmail", merged(gmailVars, map[string]string{"MAIL_FROM": testFrom}), viaGmail, "RESEND_API_KEY"},
		{"MAIL_FROM with an empty key falls back to gmail", merged(gmailVars, map[string]string{"RESEND_API_KEY": "", "MAIL_FROM": testFrom}), viaGmail, "RESEND_API_KEY"},
		{"MAIL_FROM without a key and no gmail is not configured", map[string]string{"MAIL_FROM": testFrom}, nil, "RESEND_API_KEY"},
		// A paste into Vercel can leave white space around the key, which would fail
		// every login with a 535.
		{"a key with a trailing newline is trimmed", map[string]string{"RESEND_API_KEY": testKey + "\n", "MAIL_FROM": testFrom}, viaResend, ""},
		{"a key with spaces around it is trimmed", map[string]string{"RESEND_API_KEY": "  " + testKey + " \r\n", "MAIL_FROM": testFrom}, viaResend, ""},
		{"a key of white space is no key", merged(gmailVars, map[string]string{"RESEND_API_KEY": " \n", "MAIL_FROM": testFrom}), viaGmail, "RESEND_API_KEY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// MAIL_REPLY_TO applies to whichever account sends.
			getenv := env(merged(tc.vars, map[string]string{"MAIL_REPLY_TO": "officers@example.com"}))
			m := FromEnv(getenv)
			if tc.want == nil {
				if m != nil {
					t.Errorf("got a mailer %+v", m)
				}
			} else {
				if m == nil {
					t.Fatal("no mailer")
				}
				if got := accountOf(t, m); got != *tc.want {
					// The password is left out of the message.
					t.Errorf("account = {host %q login %q from %q}, want {host %q login %q from %q}; password right: %t",
						got.host, got.login, got.from, tc.want.host, tc.want.login, tc.want.from, got.pass == tc.want.pass)
				}
				if m.ReplyTo != "officers@example.com" {
					t.Errorf("ReplyTo = %q", m.ReplyTo)
				}
			}
			assertWarning(t, EnvWarning(getenv), tc.warn)
		})
	}

	// A MAIL_FROM that is not one bare address is a missing one: a display name or a
	// second address would end up in the envelope or the From header, and a line
	// break would add a header.
	for _, from := range []string{
		"Ada <ada@example.org>",
		"<ada@example.org>",
		`"Ada" <ada@example.org>`,
		"ada@example.org (Ada)",
		"ada",
		"@example.org",
		"ada@example.org, bob@example.org",
		"ada@example.org\r\nBcc: bob@example.org",
		"ada@example.org\n",
		" ada@example.org",
		// net/mail takes any non-ASCII rune as part of an address, and the envelope
		// has no SMTPUTF8.
		"ada\u0085@example.org",
		"ada\u2028@example.org",
		"ädä@exämple.org",
	} {
		t.Run("invalid MAIL_FROM "+strconv.QuoteToASCII(from), func(t *testing.T) {
			bad := map[string]string{"RESEND_API_KEY": testKey, "MAIL_FROM": from}
			withGmail := env(merged(bad, gmailVars))
			if m := FromEnv(withGmail); m == nil || accountOf(t, m) != *viaGmail {
				t.Errorf("with gmail set: got %+v, want gmail", m)
			}
			assertWarning(t, EnvWarning(withGmail), "MAIL_FROM")
			alone := env(bad)
			if m := FromEnv(alone); m != nil {
				t.Errorf("without gmail: got a mailer %+v", m)
			}
			assertWarning(t, EnvWarning(alone), "MAIL_FROM")
		})
	}
}

// assertWarning checks that warning names setting, or is empty when setting is,
// and that it holds neither secret the tests use.
func assertWarning(t *testing.T, warning, setting string) {
	t.Helper()
	if (setting == "") != (warning == "") || !strings.Contains(warning, setting) {
		t.Errorf("warning = %q, want one naming %q", warning, setting)
	}
	for _, secret := range []string{testKey, testPass} {
		if strings.Contains(warning, secret) {
			t.Errorf("the warning holds a secret: %q", warning)
		}
	}
}

// testCert is a certificate for host that signs itself, and a pool that trusts it.
// It names no IP address, so a dial to 127.0.0.1 passes only when the name it asks
// for is host.
func testCert(t *testing.T, host string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: host},
		DNSNames:              []string{host},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// The Resend transport that FromEnv builds, talking to a local server that has the
// certificate of smtp.resend.com: only the address it connects to is replaced, so
// the login, the sender and the TLS check are the ones production uses.
func TestResendTransportSpeaksSMTP(t *testing.T) {
	cert, pool := testCert(t, resendHost)

	for _, method := range []string{"REQUEST", "CANCEL"} {
		t.Run(method, func(t *testing.T) {
			addr, got := fakeSMTPAt(t, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, nil)
			m := FromEnv(env(map[string]string{
				"RESEND_API_KEY": testKey, "MAIL_FROM": testFrom, "MAIL_REPLY_TO": "officers@example.com",
				// Gmail's account must not leak into a Resend send.
				"GMAIL_USER": testUser, "GMAIL_APP_PASSWORD": testPass,
			}))
			paced := m.Transport.(*pacedTransport)
			paced.pacer = newPacer(0) // the shared pacer would make this test wait
			tr := paced.next.(*smtpTransport)
			if tr.host != resendHost {
				t.Fatalf("host = %q, want %q", tr.host, resendHost)
			}
			tr.dial = dialTLS(tr.host, addr, pool)

			// Long lines and "=" make the calendar part quoted-printable.
			ics := "BEGIN:VCALENDAR\r\nMETHOD:" + method + "\r\nSUMMARY:GBM 4, =3D " + strings.Repeat("long ", 30) + "\r\nEND:VCALENDAR"
			text := "Hi Ada,\n\n.\n\nGT SASE"
			if err := m.SendInvite(t.Context(), "ada@example.com", "You're going: GBM 4", text, Invite{Method: method, Content: ics}); err != nil {
				t.Fatal(err)
			}

			select {
			case rec := <-got:
				if want := "|resend|" + testKey; rec.auth != want {
					t.Errorf("AUTH PLAIN is not the user resend with the key (right user: %t)", strings.HasPrefix(rec.auth, "|resend|"))
				}
				if rec.from != "<"+testFrom+">" || rec.rcpt != "<ada@example.com>" {
					t.Errorf("MAIL FROM %q RCPT TO %q", rec.from, rec.rcpt)
				}
				msg, err := mail.ReadMessage(strings.NewReader(rec.data))
				if err != nil {
					t.Fatal(err)
				}
				if got, want := msg.Header.Get("From"), `"GT SASE" <`+testFrom+">"; got != want {
					t.Errorf("From = %q, want %q", got, want)
				}
				if got := msg.Header.Get("Reply-To"); got != "<officers@example.com>" {
					t.Errorf("Reply-To = %q", got)
				}
				if strings.Contains(rec.data, testUser) {
					t.Error("the message names the Gmail account")
				}

				// The bytes are the ones the Gmail path would write for the same message:
				// the transport adds nothing and recodes nothing. Date and Message-ID are
				// the only inputs the send picks itself, so read them back.
				date, err := time.Parse(time.RFC1123Z, msg.Header.Get("Date"))
				if err != nil {
					t.Fatal(err)
				}
				id := strings.TrimSuffix(strings.TrimPrefix(msg.Header.Get("Message-ID"), "<"), "@chapter.example.org>")
				want, _, err := Message{
					From:    mail.Address{Name: SenderName, Address: testFrom},
					ReplyTo: "officers@example.com",
					To:      "ada@example.com",
					Subject: "You're going: GBM 4",
					Text:    text,
					Invite:  &Invite{Method: method, Content: ics},
				}.bytes(date, id)
				if err != nil {
					t.Fatal(err)
				}
				if rec.data != string(want) {
					t.Errorf("the wire differs from the message\ngot\n%q\nwant\n%q", rec.data, want)
				}
				if !strings.Contains(rec.data, "text/calendar; charset=utf-8; method="+method) {
					t.Errorf("no text/calendar part with method=%s", method)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the server saw no message")
			}
		})
	}
}

// The certificate is checked against the host the transport is for, and against
// the system's roots, wherever the address leads.
func TestTLSIsCheckedAgainstTheHostItDials(t *testing.T) {
	cert, pool := testCert(t, resendHost)
	serve := func() string {
		addr, _ := fakeSMTPAt(t, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, nil)
		return addr
	}

	t.Run("accepts the certificate of the host", func(t *testing.T) {
		conn, err := dialTLS(resendHost, serve(), pool)(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
	})

	t.Run("refuses the certificate of another host", func(t *testing.T) {
		_, err := dialTLS(gmailHost, serve(), pool)(t.Context())
		var wrongName x509.HostnameError
		if !errors.As(err, &wrongName) {
			t.Fatalf("err = %v, want a host name mismatch", err)
		}
		if !strings.Contains(err.Error(), gmailHost) {
			t.Errorf("err = %v, want it to say the name asked for was %s", err, gmailHost)
		}
	})

	t.Run("refuses a certificate the system does not trust", func(t *testing.T) {
		_, err := dialTLS(resendHost, serve(), nil)(t.Context())
		var unknown x509.UnknownAuthorityError
		if !errors.As(err, &unknown) {
			t.Fatalf("err = %v, want an unknown authority", err)
		}
	})

	t.Run("each provider's transport is for its own host", func(t *testing.T) {
		if tr := newSMTP(resendHost, "resend", testKey); tr.host != "smtp.resend.com" || tr.user != "resend" {
			t.Errorf("resend transport is for %q as %q", tr.host, tr.user)
		}
		if tr := newSMTP(gmailHost, testUser, testPass); tr.host != "smtp.gmail.com" || tr.user != testUser {
			t.Errorf("gmail transport is for %q as %q", tr.host, tr.user)
		}
	})
}

// net/smtp reports a refused login with the server's own reply, so the key stays
// out of the error that notify logs.
func TestARefusedLoginDoesNotPutTheKeyInTheError(t *testing.T) {
	cert, pool := testCert(t, resendHost)
	addr, _ := fakeSMTPAt(t, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, refusing("AUTH", "535 5.7.8 Authentication failed"))
	tr := newSMTP(resendHost, resendUser, testKey)
	tr.dial = dialTLS(tr.host, addr, pool)
	err := (&Mailer{User: testFrom, Transport: tr}).Send(t.Context(), "ada@example.com", "Hello", "Body")
	if err == nil {
		t.Fatal("a refused login was sent")
	}
	if !strings.Contains(err.Error(), "auth") || !strings.Contains(err.Error(), "535") {
		t.Errorf("err = %v, want the refused login", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("the error holds the key: %v", err)
	}
	var op *net.OpError
	if errors.As(err, &op) {
		t.Errorf("err = %v, want a login error, not a dial error", err)
	}
}
