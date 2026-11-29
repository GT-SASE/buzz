package testsupport

import (
	"testing"
	"unicode/utf8"
)

// ports: sites/discord-bot/src/events/overview.test.ts "hasLiveSyntax"
func TestHasLiveSyntax(t *testing.T) {
	for _, c := range []struct {
		name, content string
		live          bool
	}{
		{"@everyone", "@everyone", true},
		{"@here", "@here", true},
		{"an escaped backslash before @everyone", `\\@everyone`, true},
		{"a masked link after an escaped backslash", `\\](x)`, true},
		{"bold after an escaped backslash", `\\**x**`, true},
		{"a spoiler after an escaped backslash", `\\||x||`, true},
		{"a mention after an escaped backslash", `\\<@1>`, true},
		{"an escaped @everyone", `\@everyone`, false},
		{"an escaped mention", `\<@1>`, false},
		{"an escaped bold", `\**x**`, false},
		{"an escaped masked link", `\](x)`, false},
		{"three backslashes before @everyone", `\\\@everyone`, false},

		{"a role mention", "<@&1>", true},
		{"a channel", "<#1>", true},
		{"a command", "</a b:1>", true},
		{"a timestamp", "<t:1:R>", true},
		{"a custom emoji", "<:a:1>", true},
		{"an animated emoji", "<a:a:1>", true},
		{"an angle bracket", "<b>", false},
		{"a masked link with a space", "[a]  (x)", true},
		{"a masked link with an escaped paren", `[a]\(x)`, true},
		{"a bracket pair", "[a] b (c)", false},
		{"http", "http://x", true},
		{"https", "https://x", true},
		{"an escaped link", `https\:\/\/x`, false},
		{"bold", "**a**", true},
		{"bold across a line", "**a\nb**", false},
		{"a lone bold marker", "**a", false},
		{"three stars", "***", false},
		{"four stars", "****", true},
		{"a spoiler", "||a||", true},
		{"a lone bar", "a | b", false},
		{"a code fence", "```", true},
		{"two backticks", "``", false},
		{"a heading", "# a", true},
		{"a heading after a break", "a\n## b", true},
		{"a heading after blank space", "a\n \n  ### b", true},
		{"a heading after a separator", "a\u2028# b", true},
		{"four hashes", "#### a", false},
		{"a hash in a line", "a # b", false},
		{"a hash without a space", "#a", false},
		{"small text", "-# a", true},
		{"a quote", "> a", true},
		{"a long quote", ">>> a", true},
		{"an escaped heading", `\# a`, false},
		{"a double escaped heading", `\\# a`, true},
		{"a bidi override", "a\u202Eb", true},
		{"a bidi isolate", "a\u2067b", true},
		{"a zero width space", "a\u200Bb", true},
		{"a tag character", "a\U000E0041", true},
		{"plain text", "Bring snacks, please! Is 5 ok?", false},
		{"empty", "", false},
	} {
		if got := HasLiveSyntax(c.content); got != c.live {
			t.Errorf("%s: HasLiveSyntax(%q) = %v, want %v", c.name, c.content, got, c.live)
		}
	}
}

func TestSurrogateCasesAreInvalidUTF8(t *testing.T) {
	for _, row := range UnstorableText[1:] {
		if utf8.ValidString(row.Text) {
			t.Errorf("%q is valid UTF-8, so it cannot stand for a lone surrogate", row.Label)
		}
	}
}
