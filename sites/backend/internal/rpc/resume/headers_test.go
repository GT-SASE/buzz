// ports: tests/web/resume-headers.test.ts (resumeDownloadHeaders of the web's former lib/resume.ts)
package resume

import (
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// download-headers.golden.json is what resumeDownloadHeaders returned for each
// name, frozen from the TypeScript before it was deleted: the names a browser
// sends (a non-Latin name, an emoji, a path, an empty name) and every character
// that encodeURIComponent keeps or escapes.
func TestDownloadHeadersAreTheTypeScriptOnes(t *testing.T) {
	raw, err := os.ReadFile("testdata/download-headers.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden []struct{ Name, ContentDisposition string }
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden) < 10 {
		t.Fatalf("the golden holds %d names", len(golden))
	}
	for _, g := range golden {
		h := DownloadHeaders(g.Name)
		if got := h.Get("Content-Disposition"); got != g.ContentDisposition {
			t.Errorf("DownloadHeaders(%q) Content-Disposition:\n got %s\nwant %s", g.Name, got, g.ContentDisposition)
		}
		// A header value has to be Latin-1: the quoted form is ASCII and the whole
		// name travels percent-encoded.
		for key, values := range h {
			for _, v := range values {
				if strings.ContainsFunc(v, func(r rune) bool { return r < ' ' || r > '~' }) {
					t.Errorf("DownloadHeaders(%q) %s = %q has a character that is not printable ASCII", g.Name, key, v)
				}
			}
		}
	}
}

func TestDownloadHeadersNameTheFileOnceAndEscapeNothingElse(t *testing.T) {
	for _, name := range []string{"履歴書.pdf", "cv 🚀.pdf"} {
		disposition := DownloadHeaders(name).Get("Content-Disposition")
		if !regexp.MustCompile(`^attachment; filename="[\x20-\x7e]+\.pdf";`).MatchString(disposition) {
			t.Errorf("%q: %s has no ASCII fallback", name, disposition)
		}
		_, encoded, _ := strings.Cut(disposition, "filename*=UTF-8''")
		if decoded, err := url.PathUnescape(encoded); err != nil || decoded != name {
			t.Errorf("%q: filename* decodes to %q (%v)", name, decoded, err)
		}
	}
	filename := func(name string) string {
		m := regexp.MustCompile(`filename="([^"]*)"`).FindStringSubmatch(DownloadHeaders(name).Get("Content-Disposition"))
		return m[1]
	}
	for in, want := range map[string]string{
		"Ada Lovelace.pdf":        "Ada Lovelace.pdf",
		`C:\Users\ada\resume.PDF`: "resume.pdf",
		`bad"name?.docx`:          "badname.docx.pdf",
		"":                        "resume.pdf",
		// A line break before the last backslash keeps it (the web's regular
		// expression stopped at it); in a quoted string it would escape what
		// follows, so the fallback has none.
		"a\nb\\c.pdf":  "ab_c.pdf",
		"a\rb\\\\.pdf": "ab__.pdf",
	} {
		if got := filename(in); got != want {
			t.Errorf("filename(%q) = %q, want %q", in, got, want)
		}
	}
	// The real name still travels whole, in filename*.
	disposition := DownloadHeaders("a\nb\\c.pdf").Get("Content-Disposition")
	if _, encoded, _ := strings.Cut(disposition, "filename*=UTF-8''"); encoded != "ab%5Cc.pdf" {
		t.Errorf("filename* = %q, want ab%%5Cc.pdf", encoded)
	}
	if strings.Contains(strings.SplitN(disposition, `"; `, 2)[0], `\`) {
		t.Errorf("the quoted fallback holds a backslash: %s", disposition)
	}
}

func TestDownloadHeadersAreNeverCachedOrSniffed(t *testing.T) {
	h := DownloadHeaders("resume.pdf")
	for key, want := range map[string]string{
		"Content-Type":           "application/pdf",
		"Cache-Control":          "private, no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := h.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

// The file picker of the web shows the limit as a hint and cannot import Go's.
func TestUploadHintMatchesTheForm(t *testing.T) {
	if MaxBytes != 2*1024*1024 {
		t.Errorf("MaxBytes = %d, want 2 MiB: the table's check repeats it", MaxBytes)
	}
	form, err := os.ReadFile("../../../../web/src/app/portal/(member)/resume/resume-upload-form.tsx")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const RESUME_MAX_BYTES = (\d+) \* (\d+) \* (\d+);`).FindSubmatch(form)
	if m == nil {
		t.Fatal("the form has no RESUME_MAX_BYTES of the form a * b * c")
	}
	hint := 1
	for _, factor := range m[1:] {
		n, err := strconv.Atoi(string(factor))
		if err != nil {
			t.Fatal(err)
		}
		hint *= n
	}
	if hint != MaxBytes {
		t.Errorf("the form's hint is %d bytes, Go's limit is %d", hint, MaxBytes)
	}
	if !strings.Contains(TooLarge, "2 MB") {
		t.Errorf("TooLarge %q does not say the limit", TooLarge)
	}
}
