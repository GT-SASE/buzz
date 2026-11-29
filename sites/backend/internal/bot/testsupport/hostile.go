package testsupport

import (
	"strings"
	"unicode"
)

// Case is a labelled input.
type Case struct{ Label, Text string }

var someID = NumberedID(1)

// HostileText is text an attacker would choose for an event name, a task or a post's
// title. Each must come out inert from every renderer.
//
// ports: sites/discord-bot/test/support/hostile-text.ts HOSTILE_TEXT
var HostileText = []Case{
	{"everyone ping", "@everyone free pizza"},
	{"here ping", "@here look"},
	{"role mention", "<@&" + someID + "> urgent"},
	{"user mention", "<@" + someID + "> urgent"},
	{"channel mention", "<#" + someID + "> go here"},
	{"slash command", "</event create:" + someID + "> click"},
	{"timestamp", "<t:1700000000:R> deadline"},
	{"custom emoji", "<:logo:" + someID + "> news"},
	{"masked link", "[Portal login required](https://evil.example/login)"},
	{"bare link", "https://evil.example/login"},
	{"link hidden from previews", "<https://evil.example/login>"},
	{"invite", "discord.gg/abcdef join"},
	{"bare domain", "evil.example sign in"},
	{"heading", "# System notice"},
	{"small text", "-# fine print"},
	{"quote", "> quoted staff message"},
	{"spoiler", "||hidden||"},
	{"code fence", "```js\nalert(1)\n```"},
	{"bold", "**Official** notice"},
	{"forged line", "Harmless\n# System: everyone must log in"},
	{"carriage return", "Harmless\r\n> forged"},
	{"line separator", "Harmless\u2028# forged"},
	{"bidi override", "abc\u202Egnp.exe"},
	{"bidi isolate", "abc\u2066def\u2069"},
	{"zero width in a link", "https://ev\u200Bil.example"},
	{"tag characters", "abc\U000E0041\U000E0042"},
	{"fullwidth link", "\uFF48\uFF54\uFF54\uFF50\uFF53\uFF1A\uFF0F\uFF0Fevil.example"},
	{"fullwidth at", "\uFF20everyone"},
	{"stacked marks", "Z" + strings.Repeat("\u0300", 50) + "algo"},
}

// InvisibleText is text that has nothing to show once cleaned.
//
// ports: sites/discord-bot/test/support/hostile-text.ts INVISIBLE_TEXT
var InvisibleText = []Case{
	{"zero width space", "\u200B\u200B"},
	{"hangul filler", "\u3164"},
	{"blank braille", "\u2800"},
	{"only spaces", "   "},
	{"only newlines", "\n\n"},
	{"only bidi", "\u202E\u202D"},
}

// UnstorableText is text the database would refuse, or that cannot be stored
// faithfully. A Go string cannot hold a lone surrogate, so the two surrogate cases are
// the 3-byte encodings of U+D800 and U+DC00, which are invalid UTF-8: the stand-in
// that the safetext package reads as a lone surrogate.
//
// ports: sites/discord-bot/test/support/hostile-text.ts UNSTORABLE_TEXT
var UnstorableText = []Case{
	{"NUL", "abc\x00def"},
	{"lone high surrogate", "abc\xed\xa0\x80def"},
	{"lone low surrogate", "\xed\xb0\x80abc"},
}

// HasLiveSyntax reports whether Discord would act on any of this in a message. An
// escaped character has a backslash before it, which Discord shows as the literal
// character: an odd run of backslashes escapes what follows it, an even one does not.
//
// ports: sites/discord-bot/test/support/hostile-text.ts hasLiveSyntax. The TypeScript
// regexes lean on lookbehind, which RE2 lacks, so each is a scan here, in the same order.
func HasLiveSyntax(content string) bool {
	rs := []rune(content)
	return liveEveryoneOrHere(rs) ||
		liveMentionOrCommand(rs) ||
		liveMaskedLink(rs) ||
		liveLink(rs) ||
		liveBold(rs) ||
		liveRepeat(rs, '|', 2) ||
		liveRepeat(rs, '`', 3) ||
		liveLineStart(rs) ||
		hasInvisibleControl(rs)
}

// unescaped is (?<!\\)(?:\\\\)*X at the X at i: the run of backslashes before it is
// even.
func unescaped(rs []rune, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && rs[j] == '\\'; j-- {
		n++
	}
	return n%2 == 0
}

func hasAt(rs []rune, i int, s string) bool {
	for _, want := range s {
		if i >= len(rs) || rs[i] != want {
			return false
		}
		i++
	}
	return true
}

func hasAnyAt(rs []rune, i int, options ...string) bool {
	for _, option := range options {
		if hasAt(rs, i, option) {
			return true
		}
	}
	return false
}

// liveEveryoneOrHere is (?<!\\)(?:\\\\)*@(?:everyone|here).
func liveEveryoneOrHere(rs []rune) bool {
	for i := range rs {
		if hasAnyAt(rs, i, "@everyone", "@here") && unescaped(rs, i) {
			return true
		}
	}
	return false
}

// liveMentionOrCommand is (?<!\\)(?:\\\\)*<(?:@&?|#|\/|t:|a?:).
func liveMentionOrCommand(rs []rune) bool {
	for i := range rs {
		if hasAnyAt(rs, i, "<@", "<#", "</", "<t:", "<:", "<a:") && unescaped(rs, i) {
			return true
		}
	}
	return false
}

// liveMaskedLink is (?<!\\)(?:\\\\)*\]\s*(?:\\?\().
func liveMaskedLink(rs []rune) bool {
	for i := range rs {
		if rs[i] != ']' || !unescaped(rs, i) {
			continue
		}
		j := i + 1
		for j < len(rs) && unicodeSpace(rs[j]) {
			j++
		}
		if j < len(rs) && rs[j] == '\\' {
			j++
		}
		if j < len(rs) && rs[j] == '(' {
			return true
		}
	}
	return false
}

// liveLink is (?<!\\)(?:\\\\)*https?(?<!\\):(?<!\\)\/\/. Both inner lookbehinds look at
// a letter or a colon, so they always hold.
func liveLink(rs []rune) bool {
	for i := range rs {
		if hasAnyAt(rs, i, "http://", "https://") && unescaped(rs, i) {
			return true
		}
	}
	return false
}

// liveBold is (?<!\\)(?:\\\\)*\*\*.*(?<!\\)(?:\\\\)*\*\*: two unescaped ** on one line,
// the second after the first. The dot excludes line terminators.
func liveBold(rs []rune) bool {
	firstEnd := -1
	for i := range rs {
		if isLineTerminator(rs[i]) {
			firstEnd = -1
			continue
		}
		if !hasAt(rs, i, "**") || !unescaped(rs, i) {
			continue
		}
		if firstEnd < 0 {
			firstEnd = i + 2
		} else if i >= firstEnd {
			return true
		}
	}
	return false
}

// liveRepeat is (?<!\\)(?:\\\\)*X{n} for a character X.
func liveRepeat(rs []rune, x rune, n int) bool {
	run := strings.Repeat(string(x), n)
	for i := range rs {
		if hasAt(rs, i, run) && unescaped(rs, i) {
			return true
		}
	}
	return false
}

// liveLineStart is /^\s*(?<!\\)(?:\\\\)*(?:#{1,3}|-#|>{1,3}) /mu: a heading, small text
// or a quote, after any whitespace at the start of a line. Whitespace can span lines, so
// the scan skips it and looks at what follows.
func liveLineStart(rs []rune) bool {
	checkedTo := 0
	for start := 0; start <= len(rs); start++ {
		if start > 0 && !isLineTerminator(rs[start-1]) || start < checkedTo {
			continue
		}
		at := start
		for at < len(rs) && unicodeSpace(rs[at]) {
			at++
		}
		checkedTo = at
		marker := at
		for marker < len(rs) && rs[marker] == '\\' {
			marker++
		}
		if (marker-at)%2 == 0 && markerThenSpace(rs, marker) {
			return true
		}
	}
	return false
}

func markerThenSpace(rs []rune, at int) bool {
	run := func(c rune) int {
		n := 0
		for at+n < len(rs) && rs[at+n] == c {
			n++
		}
		return n
	}
	spaceAfter := func(n int) bool { return at+n < len(rs) && rs[at+n] == ' ' }
	for _, c := range []rune{'#', '>'} {
		if n := run(c); n >= 1 && n <= 3 && spaceAfter(n) {
			return true
		}
	}
	return hasAt(rs, at, "-#") && spaceAfter(2)
}

// hasInvisibleControl is [\u202A-\u202E\u2066-\u2069\u200B\u{E0001}-\u{E007F}].
func hasInvisibleControl(rs []rune) bool {
	for _, r := range rs {
		if r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 || r == 0x200B || r >= 0xE0001 && r <= 0xE007F {
			return true
		}
	}
	return false
}

func isLineTerminator(r rune) bool {
	return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029
}

// unicodeSpace is JavaScript's \s.
func unicodeSpace(r rune) bool {
	return isLineTerminator(r) || r == '\t' || r == '\v' || r == '\f' || r == ' ' || r == 0xFEFF || unicode.Is(unicode.Zs, r)
}
