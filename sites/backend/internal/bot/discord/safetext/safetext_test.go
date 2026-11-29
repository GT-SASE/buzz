package safetext

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/testsupport"
)

var (
	userID  = testsupport.NumberedID(1)
	otherID = testsupport.NumberedID(2)
	roleID  = testsupport.NumberedID(3)
)

func mustEscape(t *testing.T, raw string) SafeText {
	t.Helper()
	text, err := EscapeUserText(raw, 0)
	if err != nil {
		t.Fatalf("EscapeUserText(%q): %v", raw, err)
	}
	return text
}

func mustUser(t *testing.T, id string) SafeText {
	t.Helper()
	text, err := UserMention(id)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func wantError(t *testing.T, err error, message string) {
	t.Helper()
	var target *Error
	if !errors.As(err, &target) {
		t.Fatalf("got %v, want a *safetext.Error", err)
	}
	if err.Error() != message {
		t.Fatalf("got error %q, want %q", err.Error(), message)
	}
}

func TestTextLengthCountsUTF16Units(t *testing.T) {
	for _, c := range []struct {
		text string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"\u00E9", 1},
		{"\u20AC", 1},
		{"\U0001F600", 2},
		{"\U0001F468\u200D\U0001F469\u200D\U0001F467", 8},
		{"\xed\xa0\x80", 1}, // a lone surrogate
		{"\xed\xb0\x80abc", 4},
		{"\xff\xfe", 2},
		{"\uFFFD", 1},
	} {
		if got := TextLength(c.text); got != c.want {
			t.Errorf("TextLength(%q) = %d, want %d", c.text, got, c.want)
		}
	}
	if !IsWithinLimit("\U0001F600", 2) || IsWithinLimit("\U0001F600", 1) {
		t.Error("an astral character counts as 2")
	}
}

func TestEscapeUserText(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"@everyone", `\@everyone`},
		{"-# small", `\-\# small`},
		{"1. one", `1\. one`},
		{"[a](https://b.c)", `\[a\]\(https\:\/\/b\.c\)`},
		{"<t:1793745000:t>", `\<t\:1793745000\:t\>`},
		{"Bring snacks, please! Is 5 ok?", "Bring snacks, please! Is 5 ok?"},
		{"a\n\n b\r\nc\u2028d\u200De\u034Ff", "a b c def"},
		{"v1.2 e.g. 3.\uFE0F x.y .\u0301z end.", "v1\\.2 e\\.g. 3\\. x\\.y \\.\u0301z end."},
		{"caf\u00E9 cafe\u0301", "caf\u00E9 caf\u00E9"},
		{"  padded   words  ", "padded words"},
		{"a\u0085b\u00A0c\uFEFFd", "a b c d"},
		{"x\u180Ey", "xy"},
	} {
		got, err := EscapeUserText(c.raw, 0)
		if err != nil {
			t.Errorf("EscapeUserText(%q): %v", c.raw, err)
		} else if got.String() != c.want {
			t.Errorf("EscapeUserText(%q) = %q, want %q", c.raw, got.String(), c.want)
		}
	}
}

func TestEscapeUserTextKeepsEmojiJoinersAndDropsStrayOnes(t *testing.T) {
	family := "\U0001F468\u200D\U0001F469\u200D\U0001F467"
	for _, c := range []struct{ raw, want string }{
		{family, family},
		{"\u2764\uFE0F", "\u2764\uFE0F"},
		{"\U0001F468\U0001F3FD\u200D\U0001F4BB", "\U0001F468\U0001F3FD\u200D\U0001F4BB"},
		{"1\uFE0F\u20E3", "1\uFE0F\u20E3"},
		{"a\u200Db", "ab"},
		{"\U0001F600\u200D", "\U0001F600"},
		{"\u200D\U0001F600", "\U0001F600"},
		{"a\uFE0F", "a"},
		{"\u0301abc", "\u0301abc"},
	} {
		got, err := EscapeUserText(c.raw, 0)
		if err != nil {
			t.Errorf("EscapeUserText(%q): %v", c.raw, err)
		} else if got.String() != c.want {
			t.Errorf("EscapeUserText(%q) = %q, want %q", c.raw, got.String(), c.want)
		}
	}
}

func TestEscapeUserTextCapsStackedMarks(t *testing.T) {
	// No letter composes with U+0301 after x, so the marks stay marks.
	got := mustEscape(t, "x"+strings.Repeat("\u0301", 30)+"b")
	if want := "x" + strings.Repeat("\u0301", 8) + "b"; got.String() != want {
		t.Errorf("got %q, want %q", got.String(), want)
	}
	if got := mustEscape(t, "x"+strings.Repeat("\u0301", 8)); utf8.RuneCountInString(got.String()) != 9 {
		t.Errorf("eight marks are kept, got %q", got.String())
	}
}

// golang.org/x/text leaves a vowel sign that NFC composes from two code points decomposed
// once a Hangul syllable or vowel or trailing jamo comes before it. ICU, which the
// TypeScript runs on, composes it.
func TestEscapeUserTextNormalizesAfterHangul(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"\uC279\U00016D67\U00016D67", "\uC279\U00016D68"},
		{"\u1161\U00016D67\U00016D67", "\u1161\U00016D68"},
		{"\u11A8\U000113C2\U000113C2", "\u11A8\U000113C5"},
		{"\u1100\u1161\u11A8\U0001611E\U0001611E", "\uAC01\U00016121"},
		{"\uD55C\U00016D67\U00016D67x", "\uD55C\U00016D68x"},
		{"\u1100\u1161\u11A8", "\uAC01"},
		{"\uAC00\u11A8", "\uAC01"},
	} {
		if got := mustEscape(t, c.raw); got.String() != c.want {
			t.Errorf("EscapeUserText(%+q) = %+q, want %+q", c.raw, got.String(), c.want)
		}
	}
}

func TestEscapeUserTextRefusesWhatHasNothingVisible(t *testing.T) {
	for _, raw := range []string{"", "\u200B\uFEFF", "\u3164", "\xed\xa0\x80", "   ", "\u0378\uFFFF", "\u0301\u0301", "\uFE0F\u200D"} {
		_, err := EscapeUserText(raw, 0)
		wantError(t, err, "Text has no visible characters")
		_, err = PlainLabel(raw, 0)
		wantError(t, err, "Label has no usable characters")
		_, err = TruncateUserText(raw, 100)
		wantError(t, err, "Text has no visible characters")
	}
}

func TestEscapeUserTextMeasuresAfterCleaning(t *testing.T) {
	if _, err := EscapeUserText(strings.Repeat("x", 2000)+strings.Repeat("\u200B", 50), 0); err != nil {
		t.Fatal(err)
	}
	_, err := EscapeUserText(strings.Repeat("private", 400), 0)
	wantError(t, err, "Text is 2800 long, the limit is 2000")
	_, err = EscapeUserText("\U0001F600\U0001F600", 3)
	wantError(t, err, "Text is 4 long, the limit is 3")
	if _, err := EscapeUserText("\U0001F600\U0001F600", 4); err != nil {
		t.Fatal(err)
	}
	// Escaping can then make it longer than the limit.
	long, err := EscapeUserText(strings.Repeat("@", 1500), 0)
	if err != nil || TextLength(long.String()) != 3000 {
		t.Fatalf("got %d, %v", TextLength(long.String()), err)
	}
}

func TestErrorNeverRepeatsTheText(t *testing.T) {
	secret := "SECRET-" + strings.Repeat("x", 3000)
	_, err := EscapeUserText(secret, 0)
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("got %v", err)
	}
	_, err = PlainLabel(secret, 0)
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("got %v", err)
	}
}

func TestTruncateUserText(t *testing.T) {
	family := "\U0001F468\u200D\U0001F469\u200D\U0001F467"
	for _, c := range []struct {
		name, raw string
		max       int
		want      string
	}{
		{"fits whole", "hello world", 11, "hello world"},
		{"escapes then cuts without splitting an escape", strings.Repeat("@", 100), 11, strings.Repeat(`\@`, 5) + "…"},
		{"does not split a grapheme", strings.Repeat(family, 3), 20, family + family + "…"},
		{"cuts inside one grapheme when nothing else fits", family, 6, "\U0001F468\u200D\U0001F469…"},
		{"drops a joiner the cut leaves at the end", family, 5, "\U0001F468…"},
		{"cuts a jamo run by code points", strings.Repeat("\u1100", 30), 6, strings.Repeat("\u1100", 5) + "…"},
		{"a long word", "aaaa bbbb cccc", 8, "aaaa bb…"},
	} {
		got, err := TruncateUserText(c.raw, c.max)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if got.String() != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got.String(), c.want)
		}
	}
	_, err := TruncateUserText("@@@", 2)
	wantError(t, err, "The limit leaves no room for any text")
	_, err = TruncateUserText("hello", 0)
	wantError(t, err, "The limit leaves no room for any text")
	for limit := 1; limit < 40; limit++ {
		got, err := TruncateUserText(strings.Repeat("ab\u0301 @c ", 20), limit)
		if err == nil && !IsWithinLimit(got.String(), limit) {
			t.Errorf("limit %d: %q is %d long", limit, got.String(), TextLength(got.String()))
		}
	}
}

func TestContainsInviteOrMaskedLink(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{
		{"DISCORD.GG/abc", true},
		{"discord.com/invite/abc", true},
		{"discordapp.com/invite/abc", true},
		{"discordapp.gg/abc", true},
		{"dsc.gg", true},
		{"[Portal login](https://evil.example)", true},
		{"discord.\u200Bgg/abc", true},
		{"[log in]\u034F(evil)", true},
		{"disc\u034Ford.gg/x", true},
		{"discord\uFE00.gg/x", true},
		{"di\u017Fcord.gg", true},
		{"https://forms.example/sign-up", false},
		{"Budget (draft) [v2]", false},
		{"discord.com/channels/1/2", false},
		{"xdiscord.gg", false},
		{"\u017Fdiscord.gg", false},
		{"\u212Adiscord.gg", false},
		{"dsc.ggx", false},
		{"dsc.gg_", false},
		{"dsc.gg!", true},
		{"discord.", false},
		{"", false},
	} {
		if got := ContainsInviteOrMaskedLink(c.text); got != c.want {
			t.Errorf("ContainsInviteOrMaskedLink(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

func TestPlainLabel(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"Caf\u00E9 \u2615 night & Mixer 2026!", "Caf\u00E9 \u2615 night & Mixer 2026!"},
		{"@everyone free pizza", "everyone free pizza"},
		{"https://evil.example/login", "https evil example login"},
		{"[Portal](https://x.y)", "Portal (https x y)"},
		{"<@123> hi", "123 hi"},
		{"(a), b-c's d?", "(a), b-c's d?"},
		{"\u0301\u0301abc \u0301def", "abc def"},
		{"\U0001F468\u200D\U0001F469 \U0001F44D\U0001F3FD", "\U0001F468\u200D\U0001F469 \U0001F44D\U0001F3FD"},
		{"x\u0301 \u200D\uFE0F b", "x\u0301 b"},
	} {
		got, err := PlainLabel(c.raw, 0)
		if err != nil {
			t.Errorf("PlainLabel(%q): %v", c.raw, err)
		} else if got.String() != c.want {
			t.Errorf("PlainLabel(%q) = %q, want %q", c.raw, got.String(), c.want)
		}
	}
	_, err := PlainLabel("@#:/", 0)
	wantError(t, err, "Label has no usable characters")
	_, err = PlainLabel(strings.Repeat("x", 101), 0)
	wantError(t, err, "Label is 101 long, the limit is 100")
	_, err = PlainLabel(strings.Repeat("x", 46), LimitModalTitle)
	wantError(t, err, "Label is 46 long, the limit is 45")
	if _, err := PlainLabel(strings.Repeat("x", 45), LimitModalTitle); err != nil {
		t.Fatal(err)
	}
	if _, err := PlainLabel(strings.Repeat("\U0001F600", 51), 0); err == nil {
		t.Fatal("51 emoji are 102 units")
	}
}

func TestLitSafeAndPlainLit(t *testing.T) {
	text := Safe(Lit("Due: "), mustEscape(t, "a*b"), Lit(" for "), mustUser(t, userID))
	if want := `Due: a\*b for <@` + userID + ">"; text.String() != want {
		t.Errorf("got %q, want %q", text.String(), want)
	}
	if Safe().String() != "" || Lit("").String() != "" {
		t.Error("empty")
	}
	if PlainLit("Mark done").String() != "Mark done" {
		t.Error("PlainLit")
	}
}

func TestMentions(t *testing.T) {
	for _, c := range []struct {
		name string
		make func(string) (SafeText, error)
		want string
	}{
		{"user", UserMention, "<@" + userID + ">"},
		{"role", RoleMention, "<@&" + userID + ">"},
		{"channel", ChannelMention, "<#" + userID + ">"},
	} {
		got, err := c.make(userID)
		if err != nil || got.String() != c.want {
			t.Errorf("%s: got %q, %v, want %q", c.name, got.String(), err, c.want)
		}
		for _, bad := range []string{"everyone", "", userID + "><@&1", "0" + userID, "1", "\u0663" + strings.Repeat("1", 17)} {
			_, err := c.make(bad)
			wantError(t, err, "A mention needs a Discord ID")
		}
	}
}

func TestDiscordTimestamp(t *testing.T) {
	instant := time.Date(2026, time.November, 3, 22, 30, 0, 0, time.UTC).UnixMilli()
	got, err := DiscordTimestamp(instant+999, StyleRelative)
	if want := "<t:" + strconv.FormatInt(instant/1000, 10) + ":R>"; err != nil || got.String() != want {
		t.Errorf("got %q, %v, want %q", got.String(), err, want)
	}
	for ms, want := range map[int64]string{0: "<t:0:t>", 999: "<t:0:t>", -1: "<t:-1:t>", -1000: "<t:-1:t>", -1001: "<t:-2:t>"} {
		got, err := DiscordTimestamp(ms, StyleShortTime)
		if err != nil || got.String() != want {
			t.Errorf("%d: got %q, %v, want %q", ms, got.String(), err, want)
		}
	}
	for _, style := range []TimestampStyle{"t", "T", "d", "D", "f", "F", "R"} {
		if _, err := DiscordTimestamp(instant, style); err != nil {
			t.Errorf("style %q: %v", style, err)
		}
	}
	for _, style := range []TimestampStyle{"", "x", "x>", "tt", "r"} {
		_, err := DiscordTimestamp(instant, style)
		wantError(t, err, "A timestamp needs a real instant and style")
	}
	// 2^53 - 1 seconds is the last whole number JavaScript holds exactly.
	for _, ms := range []int64{math.MaxInt64, math.MinInt64, (1<<53)*1000 + 1000, -(1<<53)*1000 - 1000} {
		_, err = DiscordTimestamp(ms, StyleShortTime)
		wantError(t, err, "A timestamp needs a real instant and style")
	}
	if got, err := DiscordTimestamp((1<<53-1)*1000, StyleShortTime); err != nil || got.String() != "<t:9007199254740991:t>" {
		t.Errorf("got %q, %v", got.String(), err)
	}
}

func pieces(t *testing.T, chunks []Chunk) []string {
	t.Helper()
	out := make([]string, len(chunks))
	for i, chunk := range chunks {
		out[i] = chunk.Content.String()
	}
	return out
}

func chunkOf(t *testing.T, line ChunkLine, limits ChunkLimits) []Chunk {
	t.Helper()
	chunks, err := ChunkMessages([]ChunkLine{line}, limits)
	if err != nil {
		t.Fatal(err)
	}
	return chunks
}

func TestChunkMessagesNeverSplitsATimestamp(t *testing.T) {
	stamp, err := DiscordTimestamp(time.Date(2026, time.November, 3, 22, 30, 0, 0, time.UTC).UnixMilli(), StyleLongDateTime)
	if err != nil {
		t.Fatal(err)
	}
	text := Safe(mustEscape(t, "xxxxx"), stamp, stamp)
	got := pieces(t, chunkOf(t, ChunkLine{Text: text}, ChunkLimits{MaxLength: 24}))
	if len(got) < 2 || strings.Join(got, "") != text.String() {
		t.Fatalf("got %q", got)
	}
	for _, chunk := range got {
		if rest := strings.ReplaceAll(chunk, stamp.String(), ""); strings.Trim(rest, "x") != "" {
			t.Errorf("chunk %q splits a timestamp", chunk)
		}
	}
}

func TestChunkMessagesNeverSplitsAMentionAndNeutralisesLineStarts(t *testing.T) {
	mention := mustUser(t, userID)
	got := pieces(t, chunkOf(t, ChunkLine{Text: Safe(mustEscape(t, "xxxxx"), mention, mention), MentionUserIDs: []string{userID}}, ChunkLimits{MaxLength: 30}))
	if len(got) < 2 {
		t.Fatalf("got %q", got)
	}
	for _, chunk := range got {
		if rest := strings.ReplaceAll(chunk, mention.String(), ""); strings.Trim(rest, "x") != "" {
			t.Errorf("chunk %q splits a mention", chunk)
		}
	}
	heading := pieces(t, chunkOf(t, ChunkLine{Text: Safe(mustEscape(t, strings.Repeat("a", 12)), Lit(" # title"))}, ChunkLimits{MaxLength: 12}))
	if want := []string{strings.Repeat("a", 12), `\# title`}; !slices.Equal(heading, want) {
		t.Errorf("got %q, want %q", heading, want)
	}
}

func TestChunkMessagesNeutralisesEveryMarkerOnAContinuation(t *testing.T) {
	for _, c := range []struct{ tail, want string }{
		{"# h", `\# h`},
		{"## h", `\## h`},
		{"### h", `\### h`},
		{"#### h", "#### h"},
		{"#h", "#h"},
		{"-# s", `\-# s`},
		{"- i", `\- i`},
		{"* i", `\* i`},
		{"+ i", `\+ i`},
		{"> q", `\> q`},
		{">>> q", `\>>> q`},
		{">>>> q", ">>>> q"},
		{"1. i", `1\. i`},
		{"12. i", `12\. i`},
		{"1.i", "1.i"},
		{"-x", "-x"},
	} {
		line := ChunkLine{Text: Lit(Literal("aaaaaaaaaa " + c.tail))}
		got := pieces(t, chunkOf(t, line, ChunkLimits{MaxLength: 12}))
		if len(got) != 2 || got[1] != c.want {
			t.Errorf("%q: got %q, want a continuation %q", c.tail, got, c.want)
		}
	}
	// The first chunk is a line start already, so it is left alone.
	got := pieces(t, chunkOf(t, ChunkLine{Text: Lit("# aaaaaaaaaaaaaaaaaaaaaa")}, ChunkLimits{MaxLength: 12}))
	if got[0] != "# aaaaaaaaaa" || got[1] != "aaaaaaaaaaa" {
		t.Errorf("got %q", got)
	}
}

func TestChunkMessagesPingsOnlyUsersNamedAndShown(t *testing.T) {
	ids := make([]string, 250)
	text := mustEscape(t, "Due")
	for i := range ids {
		ids[i] = testsupport.NumberedID(uint64(i))
		text = Safe(text, Lit(" "), mustUser(t, ids[i]))
	}
	chunks := chunkOf(t, ChunkLine{Text: text, MentionUserIDs: ids}, ChunkLimits{})
	var all []string
	for _, chunk := range chunks {
		content := chunk.Content.String()
		shown := strings.Count(content, "<@")
		if len(chunk.MentionUserIDs) > 100 || TextLength(content) > 2000 || shown != len(chunk.MentionUserIDs) {
			t.Errorf("chunk with %d shown and %d pinged, %d long", shown, len(chunk.MentionUserIDs), TextLength(content))
		}
		all = append(all, chunk.MentionUserIDs...)
	}
	slices.Sort(all)
	if !slices.Equal(all, ids) {
		t.Errorf("each user is pinged once: got %d ids", len(all))
	}
	named := chunkOf(t, ChunkLine{Text: Safe(mustUser(t, userID)), MentionUserIDs: nil}, ChunkLimits{})
	if len(named) != 1 || len(named[0].MentionUserIDs) != 0 {
		t.Errorf("a user not named is not pinged: %+v", named)
	}
	unshown := chunkOf(t, ChunkLine{Text: Lit("nobody"), MentionUserIDs: []string{userID}}, ChunkLimits{})
	if len(unshown) != 1 || len(unshown[0].MentionUserIDs) != 0 {
		t.Errorf("a user not shown is not pinged: %+v", unshown)
	}
}

func TestChunkMessagesListsAUserOnTheChunkThatShowsThem(t *testing.T) {
	text := Safe(mustUser(t, userID), Lit(" "), mustEscape(t, strings.Repeat("a", 30)), Lit(" "), mustUser(t, otherID))
	chunks := chunkOf(t, ChunkLine{Text: text, MentionUserIDs: []string{userID, otherID}}, ChunkLimits{MaxLength: 60})
	if len(chunks) != 2 {
		t.Fatalf("got %q", pieces(t, chunks))
	}
	if !slices.Equal(chunks[0].MentionUserIDs, []string{userID}) || !slices.Equal(chunks[1].MentionUserIDs, []string{otherID}) {
		t.Errorf("got %v and %v", chunks[0].MentionUserIDs, chunks[1].MentionUserIDs)
	}
}

func TestChunkMessagesLimitsMentionsPerMessage(t *testing.T) {
	lines := []ChunkLine{
		{Text: Safe(mustUser(t, userID)), MentionUserIDs: []string{userID}},
		{Text: Safe(mustUser(t, otherID)), MentionUserIDs: []string{otherID}},
		{Text: Safe(mustUser(t, roleID)), MentionUserIDs: []string{roleID}},
	}
	chunks, err := ChunkMessages(lines, ChunkLimits{MaxMentions: 2})
	if err != nil || len(chunks) != 2 {
		t.Fatalf("got %d, %v", len(chunks), err)
	}
	if !slices.Equal(chunks[0].MentionUserIDs, []string{userID, otherID}) || !slices.Equal(chunks[1].MentionUserIDs, []string{roleID}) {
		t.Errorf("got %v and %v", chunks[0].MentionUserIDs, chunks[1].MentionUserIDs)
	}
}

func TestChunkMessagesPacksLinesAndDropsBlankOnes(t *testing.T) {
	lines := []ChunkLine{{Text: Lit("one")}, {Text: Lit("")}, {Text: Lit("two")}, {Text: Lit("  ")}}
	chunks, err := ChunkMessages(lines, ChunkLimits{})
	if err != nil || len(chunks) != 1 || chunks[0].Content.String() != "one\n\ntwo" {
		t.Fatalf("got %q, %v", pieces(t, chunks), err)
	}
	chunks, err = ChunkMessages([]ChunkLine{{Text: Lit("abcd")}, {Text: Lit("efgh")}}, ChunkLimits{MaxLength: 6})
	if err != nil || !slices.Equal(pieces(t, chunks), []string{"abcd", "efgh"}) {
		t.Fatalf("got %q, %v", pieces(t, chunks), err)
	}
	if none, err := ChunkMessages(nil, ChunkLimits{}); err != nil || len(none) != 0 {
		t.Fatalf("got %v, %v", none, err)
	}
}

func TestChunkMessagesSplitsAtASpaceInTheSecondHalf(t *testing.T) {
	got := pieces(t, chunkOf(t, ChunkLine{Text: Lit("aaaa bbbb cccc dddd")}, ChunkLimits{MaxLength: 12}))
	if want := []string{"aaaa bbbb", "cccc dddd"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// A space in the first half would leave a short message, so the cut falls in the word.
	got = pieces(t, chunkOf(t, ChunkLine{Text: Lit("aa bbbbbbbbbbbbbbbbbbbb")}, ChunkLimits{MaxLength: 12}))
	if want := []string{"aa bbbbbbbbb", "bbbbbbbbbbb"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestChunkMessagesNeverSplitsALinkOrEscape(t *testing.T) {
	link := "https://example.com/a/very/long/path/that/never/ends"
	got := pieces(t, chunkOf(t, ChunkLine{Text: Lit(Literal("see " + link + " for details"))}, ChunkLimits{MaxLength: 60}))
	if !slices.ContainsFunc(got, func(chunk string) bool { return strings.Contains(chunk, link) }) {
		t.Errorf("the link is cut: %q", got)
	}
	escaped := mustEscape(t, strings.Repeat("@#", 30))
	for _, chunk := range pieces(t, chunkOf(t, ChunkLine{Text: escaped}, ChunkLimits{MaxLength: 9})) {
		if strings.HasSuffix(chunk, `\`) && !strings.HasSuffix(chunk, `\\`) {
			t.Errorf("chunk %q ends in the middle of an escape", chunk)
		}
	}
}

func TestChunkMessagesRefusesACharacterLongerThanTheLimit(t *testing.T) {
	family := "\U0001F468\u200D\U0001F469\u200D\U0001F467"
	_, err := ChunkMessages([]ChunkLine{{Text: mustEscape(t, "ab "+family)}}, ChunkLimits{MaxLength: 5})
	wantError(t, err, "One character is longer than the limit")
	if _, err := ChunkMessages([]ChunkLine{{Text: mustEscape(t, "ab "+family)}}, ChunkLimits{MaxLength: 8}); err != nil {
		t.Fatal(err)
	}
	_, err = ChunkMessages([]ChunkLine{{Text: Lit("a b")}}, ChunkLimits{MaxLength: 1})
	if err != nil {
		t.Fatalf("one unit characters fit a limit of 1: %v", err)
	}
}

func TestChunkMessagesCutsAnOversizedLine(t *testing.T) {
	chunks := chunkOf(t, ChunkLine{Text: Lit(Literal(strings.Repeat("x ", 1500)))}, ChunkLimits{})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks", len(chunks))
	}
	for _, chunk := range chunks {
		if TextLength(chunk.Content.String()) > LimitContent {
			t.Errorf("a chunk is %d long", TextLength(chunk.Content.String()))
		}
	}
}

func TestCategoriesPartitionTheCodeSpace(t *testing.T) {
	// isInvisible reads Go's C as the five other categories together.
	for r := rune(0); r <= unicode.MaxRune; r++ {
		inC := unicode.Is(unicode.C, r)
		inOthers := unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z)
		if inC == inOthers {
			t.Fatalf("U+%04X is in C: %v and in another category: %v", r, inC, inOthers)
		}
	}
}

func TestJSWhitespace(t *testing.T) {
	for _, r := range []rune{'\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2000, 0x200A, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF} {
		if !isJSSpace(r) {
			t.Errorf("U+%04X is JavaScript whitespace", r)
		}
	}
	for _, r := range []rune{0x85, 0x180E, 0x200B, 0x1C, 0x1F, 0x2B, 'a', 0} {
		if isJSSpace(r) {
			t.Errorf("U+%04X is not JavaScript whitespace", r)
		}
	}
	if got := trimJS("\u00A0\uFEFF a \u2028\n"); got != "a" {
		t.Errorf("got %q", got)
	}
	if got := trimJS("\u0085a\u180E"); got != "\u0085a\u180E" {
		t.Errorf("NEL and the Mongolian vowel separator are not trimmed: %q", got)
	}
}

func TestStaysQuickOnLongHostileInput(t *testing.T) {
	const budget = 15 * time.Second
	started := time.Now()
	if _, err := TruncateUserText(strings.Repeat("\u200D", 50_000)+strings.Repeat("<@", 50_000), 2000); err != nil {
		t.Fatal(err)
	}
	ContainsInviteOrMaskedLink(strings.Repeat("discord.", 12_500))
	ContainsInviteOrMaskedLink(strings.Repeat("]", 100_000))
	long := strings.Repeat("word ", 40_000)
	if _, err := ChunkMessages([]ChunkLine{{Text: Lit(Literal(long))}}, ChunkLimits{}); err != nil {
		t.Fatal(err)
	}
	if _, err := PlainLabel(strings.Repeat("a\u0301 ", 50_000), 1<<20); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > budget {
		t.Fatalf("took %v", elapsed)
	}
}

func TestLimitsAreDiscordsOwn(t *testing.T) {
	for name, got := range map[string][2]int{
		"content": {LimitContent, 2000}, "thread name": {LimitThreadName, 100},
		"mentioned users": {LimitMentionedUsers, 100}, "mentioned roles": {LimitMentionedRoles, 100},
		"button label": {LimitButtonLabel, 80}, "custom id": {LimitCustomID, 100},
		"select option label": {LimitSelectOptionLabel, 100}, "select option value": {LimitSelectOptionValue, 100},
		"select placeholder": {LimitSelectPlaceholder, 150}, "select options": {LimitSelectOptions, 25},
		"autocomplete choice name": {LimitAutocompleteChoiceName, 100}, "autocomplete choice value": {LimitAutocompleteChoiceValue, 100},
		"autocomplete choices": {LimitAutocompleteChoices, 25}, "command options": {LimitCommandOptions, 25},
		"modal title": {LimitModalTitle, 45}, "text input label": {LimitTextInputLabel, 45},
		"action rows": {LimitActionRows, 5}, "buttons per row": {LimitButtonsPerRow, 5},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %d, want %d", name, got[0], got[1])
		}
	}
}
