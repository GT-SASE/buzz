package safetext

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// The golden file is what the TypeScript render boundary returned for a corpus of hostile
// and awkward text: frozen output of the TypeScript bot (P34), edited only on purpose. The
// Go port must match it byte for byte, and fail with the same message where the TypeScript
// threw.
//
// An input with a lone surrogate arrives as WTF-8 bytes (inB64), which is invalid UTF-8
// in Go: the stand-in this package reads as a lone surrogate. A long input arrives as
// runs of [unit, count] (rep), and a long result as the SHA-256 of its bytes and its
// length in UTF-16 units (outSha, outLen).

type goldenInput struct {
	In    string  `json:"in"`
	InB64 string  `json:"inB64"`
	Rep   [][]any `json:"rep"`
}

func (c goldenInput) text(t *testing.T) string {
	t.Helper()
	switch {
	case c.Rep != nil:
		var b strings.Builder
		for _, run := range c.Rep {
			unit, _ := run[0].(string)
			count, _ := run[1].(float64)
			b.WriteString(strings.Repeat(unit, int(count)))
		}
		return b.String()
	case c.InB64 != "":
		raw, err := base64.StdEncoding.DecodeString(c.InB64)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	return c.In
}

type goldenOutcome struct {
	Out    *string `json:"out"`
	OutSha string  `json:"outSha"`
	OutLen int     `json:"outLen"`
	Err    *string `json:"err"`
}

type goldenString struct {
	goldenInput
	goldenOutcome
	Max int `json:"max"`
}

type goldenInvite struct {
	goldenInput
	Out bool `json:"out"`
}

type goldenStamp struct {
	goldenOutcome
	Ms    float64 `json:"ms"`
	Style string  `json:"style"`
}

type goldenMention struct {
	goldenOutcome
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type goldenPart struct {
	K     string  `json:"k"`
	T     string  `json:"t"`
	N     int     `json:"n"`
	ID    string  `json:"id"`
	Ms    float64 `json:"ms"`
	Style string  `json:"style"`
}

type goldenLine struct {
	Parts []goldenPart `json:"parts"`
	Users []string     `json:"users"`
}

type goldenChunkOut struct {
	C    *string  `json:"c"`
	CSha string   `json:"cSha"`
	CLen int      `json:"cLen"`
	U    []string `json:"u"`
}

type goldenChunk struct {
	Lines       []goldenLine     `json:"lines"`
	MaxLength   int              `json:"maxLength"`
	MaxMentions int              `json:"maxMentions"`
	Out         []goldenChunkOut `json:"out"`
	Err         *string          `json:"err"`
}

type golden struct {
	Meta struct {
		Bun     string `json:"bun"`
		Unicode string `json:"unicode"`
	} `json:"meta"`
	Escape   []goldenString  `json:"escape"`
	Truncate []goldenString  `json:"truncate"`
	Label    []goldenString  `json:"label"`
	Invite   []goldenInvite  `json:"invite"`
	Stamp    []goldenStamp   `json:"stamp"`
	Mention  []goldenMention `json:"mention"`
	Chunk    []goldenChunk   `json:"chunk"`
}

// mismatches collects failures, and reports the first few with their count.
type mismatches struct {
	t     *testing.T
	count int
}

func (m *mismatches) add(format string, args ...any) {
	m.count++
	if m.count <= 15 {
		m.t.Errorf(format, args...)
	}
}

func (m *mismatches) done(total int) {
	m.t.Helper()
	if m.count > 15 {
		m.t.Errorf("%d more mismatches", m.count-15)
	}
	m.t.Logf("%d of %d cases differ", m.count, total)
}

// sameText reports whether got is the text the TypeScript returned: equal to want, or
// when the TypeScript stored a hash, of that hash and length.
func sameText(got string, want *string, sha string, length int) bool {
	if want != nil {
		return got == *want
	}
	sum := sha256.Sum256([]byte(got))
	return hex.EncodeToString(sum[:]) == sha && TextLength(got) == length
}

func describe(want *string, sha string, length int) string {
	if want != nil {
		return fmt.Sprintf("%q", *want)
	}
	return fmt.Sprintf("a text of %d units with SHA-256 %s", length, sha)
}

// compare checks a result against the TypeScript's: its text, or the message it threw.
func compare(m *mismatches, label string, want goldenOutcome, got string, err error) {
	switch {
	case want.Err != nil && err == nil:
		m.add("%s: TypeScript threw %q, Go returned %q", label, *want.Err, got)
	case want.Err != nil && err.Error() != *want.Err:
		m.add("%s: TypeScript threw %q, Go returned error %q", label, *want.Err, err.Error())
	case want.Err == nil && err != nil:
		m.add("%s: TypeScript returned %s, Go returned error %q", label, describe(want.Out, want.OutSha, want.OutLen), err.Error())
	case want.Err == nil && !sameText(got, want.Out, want.OutSha, want.OutLen):
		m.add("%s: TypeScript returned %s, Go returned %q", label, describe(want.Out, want.OutSha, want.OutLen), got)
	}
	var target *Error
	if err != nil && !errors.As(err, &target) {
		m.add("%s: error %T is not a *safetext.Error", label, err)
	}
}

func shorten(text string) string {
	if len(text) > 80 {
		return text[:80] + "..."
	}
	return text
}

func TestGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	checkGolden(t, g)
}

func checkGolden(t *testing.T, g golden) {
	t.Helper()
	t.Logf("TypeScript run by bun %s, Unicode %s", g.Meta.Bun, g.Meta.Unicode)

	t.Run("escapeUserText", func(t *testing.T) {
		m := &mismatches{t: t}
		for _, c := range g.Escape {
			text := c.text(t)
			got, err := EscapeUserText(text, c.Max)
			compare(m, fmt.Sprintf("escape(%q, %d)", shorten(text), c.Max), c.goldenOutcome, got.String(), err)
		}
		m.done(len(g.Escape))
	})
	t.Run("truncateUserText", func(t *testing.T) {
		m := &mismatches{t: t}
		for _, c := range g.Truncate {
			text := c.text(t)
			got, err := TruncateUserText(text, c.Max)
			compare(m, fmt.Sprintf("truncate(%q, %d)", shorten(text), c.Max), c.goldenOutcome, got.String(), err)
		}
		m.done(len(g.Truncate))
	})
	t.Run("plainLabel", func(t *testing.T) {
		m := &mismatches{t: t}
		for _, c := range g.Label {
			text := c.text(t)
			got, err := PlainLabel(text, c.Max)
			compare(m, fmt.Sprintf("label(%q, %d)", shorten(text), c.Max), c.goldenOutcome, got.String(), err)
		}
		m.done(len(g.Label))
	})
	t.Run("containsInviteOrMaskedLink", func(t *testing.T) {
		m := &mismatches{t: t}
		for _, c := range g.Invite {
			text := c.text(t)
			if got := ContainsInviteOrMaskedLink(text); got != c.Out {
				m.add("invite(%q): TypeScript %v, Go %v", shorten(text), c.Out, got)
			}
		}
		m.done(len(g.Invite))
	})
	t.Run("discordTimestamp", func(t *testing.T) {
		m := &mismatches{t: t}
		for _, c := range g.Stamp {
			got, err := DiscordTimestamp(int64(c.Ms), TimestampStyle(c.Style))
			compare(m, fmt.Sprintf("timestamp(%v, %q)", c.Ms, c.Style), c.goldenOutcome, got.String(), err)
		}
		m.done(len(g.Stamp))
	})
	t.Run("mentions", func(t *testing.T) {
		m := &mismatches{t: t}
		makers := map[string]func(string) (SafeText, error){
			"user": UserMention, "role": RoleMention, "channel": ChannelMention,
		}
		for _, c := range g.Mention {
			got, err := makers[c.Kind](c.ID)
			compare(m, fmt.Sprintf("%s mention(%q)", c.Kind, c.ID), c.goldenOutcome, got.String(), err)
		}
		m.done(len(g.Mention))
	})
	t.Run("chunkMessages", func(t *testing.T) {
		m := &mismatches{t: t}
		for n, c := range g.Chunk {
			checkChunkCase(t, m, n, c)
		}
		m.done(len(g.Chunk))
	})
}

func buildGoldenLine(t *testing.T, parts []goldenPart) SafeText {
	t.Helper()
	built := make([]SafeText, 0, len(parts))
	for _, p := range parts {
		text := strings.Repeat(p.T, max(p.N, 1))
		var (
			part SafeText
			err  error
		)
		switch p.K {
		case "user":
			part, err = EscapeUserText(text, 0)
		case "lit":
			part = Lit(Literal(text))
		case "mention":
			part, err = UserMention(p.ID)
		case "role":
			part, err = RoleMention(p.ID)
		case "channel":
			part, err = ChannelMention(p.ID)
		case "ts":
			part, err = DiscordTimestamp(int64(p.Ms), TimestampStyle(p.Style))
		default:
			t.Fatalf("unknown part kind %q", p.K)
		}
		if err != nil {
			t.Fatalf("part %+v: %v", p, err)
		}
		built = append(built, part)
	}
	return Safe(built...)
}

func checkChunkCase(t *testing.T, m *mismatches, n int, c goldenChunk) {
	t.Helper()
	lines := make([]ChunkLine, len(c.Lines))
	var shown strings.Builder
	for i, l := range c.Lines {
		lines[i] = ChunkLine{Text: buildGoldenLine(t, l.Parts), MentionUserIDs: l.Users}
		fmt.Fprintf(&shown, "%q%v ", shorten(lines[i].Text.String()), l.Users)
	}
	label := fmt.Sprintf("chunk #%d (maxLength %d, maxMentions %d) %s", n, c.MaxLength, c.MaxMentions, shown.String())
	got, err := ChunkMessages(lines, ChunkLimits{MaxLength: c.MaxLength, MaxMentions: c.MaxMentions})
	switch {
	case c.Err != nil && err == nil:
		m.add("%s: TypeScript threw %q, Go returned %d chunks", label, *c.Err, len(got))
	case c.Err != nil && err.Error() != *c.Err:
		m.add("%s: TypeScript threw %q, Go threw %q", label, *c.Err, err.Error())
	case c.Err == nil && err != nil:
		m.add("%s: TypeScript returned %d chunks, Go threw %q", label, len(c.Out), err.Error())
	case c.Err == nil && len(got) != len(c.Out):
		m.add("%s: TypeScript returned %d chunks, Go %d", label, len(c.Out), len(got))
	case c.Err == nil:
		for i, want := range c.Out {
			content := got[i].Content.String()
			if !sameText(content, want.C, want.CSha, want.CLen) || !equalIDs(got[i].MentionUserIDs, want.U) {
				m.add("%s: chunk %d: TypeScript %s %v, Go %q %v", label, i, describe(want.C, want.CSha, want.CLen), want.U, shorten(content), got[i].MentionUserIDs)
			}
		}
	}
}

func equalIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
