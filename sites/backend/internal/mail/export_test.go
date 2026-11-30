package mail

import (
	"net/mail"
	"time"
)

// Bytes is the message as the SMTP transport writes it. The tests of a package
// that puts text in a message (invite_test.go) read what goes on the wire.
func (m Message) Bytes(now time.Time, id string) ([]byte, *mail.Address, error) {
	return m.bytes(now, id)
}
