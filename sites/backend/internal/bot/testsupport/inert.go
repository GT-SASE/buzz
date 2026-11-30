package testsupport

import (
	"encoding/json"
	"sort"
	"testing"
)

// contents collects every `content` string in a decoded body, at any depth:
// messages, posts and text displays.
func contents(value any) []string {
	switch v := value.(type) {
	case []any:
		var all []string
		for _, item := range v {
			all = append(all, contents(item)...)
		}
		return all
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var all []string
		for _, key := range keys {
			if text, ok := v[key].(string); ok && key == "content" {
				all = append(all, text)
			} else {
				all = append(all, contents(v[key])...)
			}
		}
		return all
	}
	return nil
}

// LiveText says what in this JSON body Discord would render live: a ping to
// all, or a masked link.
//
// ports: sites/discord-bot/test/support/discord-server.ts liveText.
func LiveText(body []byte) []string {
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return []string{"a body that is not JSON"}
	}
	var live []string
	for _, text := range contents(decoded) {
		rs := []rune(text)
		if liveEveryoneOrHere(rs) {
			live = append(live, "a live @everyone or @here in "+text)
		}
		if liveMaskedLink(rs) {
			live = append(live, "a masked link in "+text)
		}
	}
	return live
}

// ExpectInert fails the test if Discord would render anything in this body live.
func ExpectInert(t testing.TB, body []byte) {
	t.Helper()
	if live := LiveText(body); len(live) > 0 {
		t.Errorf("a body has live text: %q", live)
	}
}
