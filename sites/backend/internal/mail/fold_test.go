package mail

import (
	"mime"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

func TestALongSubjectIsFoldedAtItsEncodedWords(t *testing.T) {
	from := netmail.Address{Name: "GT SASE", Address: "chapter@example.com"}
	for name, subject := range map[string]string{
		"120 emoji":            "Voting is open: " + strings.Repeat("\U0001F600", 120),
		"120 accented letters": "Voting is open: " + strings.Repeat("\u00e9", 120),
		"120 CJK characters":   "Nominations are open: " + strings.Repeat("\u6280", 120),
		"mixed":                "Results are in: Board \U0001F389 caf\u00e9 \u6280\u8853 " + strings.Repeat("x", 100),
		"plain ASCII":          "Voting is open: " + strings.Repeat("a", 120),
		"short, not ASCII":     "Voting is open: caf\u00e9",
	} {
		b, _, err := Message{From: from, To: "m@example.com", Subject: subject, Text: "x"}.bytes(time.Now(), "id")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		head, _, _ := strings.Cut(string(b), "\r\n\r\n")
		for _, line := range strings.Split(head, "\r\n") {
			// The hard limit is 998; the words keep it to 84 with the name of the
			// header, and 76 on a folded line.
			if len(line) > 140 && strings.Contains(line, "=?utf-8?") {
				t.Errorf("%s: a line of %d octets: %.60q", name, len(line), line)
			}
			if len(line) > 998 {
				t.Errorf("%s: a line of %d octets passes the limit of 998", name, len(line))
			}
		}
		// What a mail reader makes of the header is the subject that was sent.
		_, after, _ := strings.Cut(head, "\r\nSubject: ")
		value, _, _ := strings.Cut(after, "\r\nMessage-ID:")
		got, err := new(mime.WordDecoder).DecodeHeader(strings.ReplaceAll(value, "\r\n ", " "))
		if err != nil || got != subject {
			t.Errorf("%s: the header reads %q (%v), want %q", name, got, err, subject)
		}
	}
}

func TestEncodedWordsOfALongSubjectAreEachOnTheirOwnLine(t *testing.T) {
	b, _, err := Message{
		From: netmail.Address{Name: "GT SASE", Address: "chapter@example.com"}, To: "m@example.com",
		Subject: "Voting is open: " + strings.Repeat("\U0001F600", 120), Text: "x",
	}.bytes(time.Now(), "id")
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(string(b), "\r\n\r\n")
	var folded []string
	inSubject := false
	for _, line := range strings.Split(head, "\r\n") {
		switch {
		case strings.HasPrefix(line, "Subject: "):
			inSubject = true
			folded = append(folded, line)
		case inSubject && strings.HasPrefix(line, " "):
			folded = append(folded, line)
		default:
			inSubject = false
		}
	}
	if len(folded) < 10 {
		t.Fatalf("the subject is %d lines, want it folded", len(folded))
	}
	for i, line := range folded {
		limit := 76
		if i == 0 {
			limit = len("Subject: ") + 75
		}
		if len(line) > limit {
			t.Errorf("line %d is %d octets, want at most %d", i, len(line), limit)
		}
		if !strings.HasSuffix(line, "?=") {
			t.Errorf("line %d does not end an encoded word: %q", i, line)
		}
	}
}
