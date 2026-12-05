// ports: tests/api/page-slug.test.ts (pageSlugProblem, "reserved slugs track the app router")
// Not ported: slugFromTitle, which only the web editor calls.
package page

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestSlugProblem(t *testing.T) {
	t.Run("accepts", func(t *testing.T) {
		for _, slug := range []string{"spring-kickoff", "a", "2026", "tech-talk-2"} {
			if p := slugProblem(slug); p != "" {
				t.Errorf("%q: %s", slug, p)
			}
		}
	})

	t.Run("rejects", func(t *testing.T) {
		for _, slug := range []string{
			"", "Spring", "-lead", "trail-", "double--hyphen", "has space", "under_score",
			"dot.dot", "slash/es", "café", strings.Repeat("a", slugMax+1),
		} {
			if slugProblem(slug) == "" {
				t.Errorf("%q was accepted", slug)
			}
		}
	})

	t.Run("allows exactly the maximum length", func(t *testing.T) {
		if p := slugProblem(strings.Repeat("a", slugMax)); p != "" {
			t.Error(p)
		}
	})

	t.Run("rejects a reserved route name", func(t *testing.T) {
		if p := slugProblem("about"); !strings.Contains(p, "already a page") {
			t.Errorf("about: %q", p)
		}
		for _, slug := range []string{"website-team", "sitemap"} {
			if slugProblem(slug) == "" {
				t.Errorf("%q was accepted", slug)
			}
		}
	})

	// Go only: the words are the editor's, so each reason keeps its own.
	t.Run("says why", func(t *testing.T) {
		for slug, want := range map[string]string{
			"":                             "Enter a URL.",
			strings.Repeat("a", 61):        "Keep the URL under 60 characters.",
			"Spring":                       "Use lowercase letters, numbers, and single hyphens.",
			"events.ics":                   "Use lowercase letters, numbers, and single hyphens.",
			"about":                        `"about" is already a page.`,
			strings.Repeat("😀", 31):        "Keep the URL under 60 characters.", // 62 UTF-16 units, 31 characters
			strings.Repeat("a", 59) + "-b": "Keep the URL under 60 characters.",
		} {
			if got := slugProblem(slug); got != want {
				t.Errorf("%q: got %q, want %q", slug, got, want)
			}
		}
	})
}

// Next resolves a static folder before [slug], so a route that is added without
// being reserved would silently hide any page published at its name.
func TestReservedSlugsTrackTheAppRouter(t *testing.T) {
	appDir := filepath.Join("..", "..", "..", "..", "web", "src", "app")
	metadataFiles := map[string]bool{
		"apple-icon": true, "favicon": true, "icon": true, "manifest": true,
		"opengraph-image": true, "robots": true, "sitemap": true, "twitter-image": true,
	}
	skipped := regexp.MustCompile(`^[_[@]`)

	var topLevel func(dir string) []string
	topLevel = func(dir string) []string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			name := e.Name()
			switch {
			case strings.HasPrefix(name, "("):
				if e.IsDir() {
					names = append(names, topLevel(filepath.Join(dir, name))...)
				}
			case e.IsDir():
				if !skipped.MatchString(name) {
					names = append(names, name)
				}
			default:
				stem := name
				if dot := strings.LastIndex(name, "."); dot > 0 {
					stem = name[:dot]
				}
				if metadataFiles[stem] {
					names = append(names, stem)
				}
			}
		}
		return names
	}

	segments := topLevel(appDir)
	for _, want := range []string{"about", "sitemap"} {
		if !slices.Contains(segments, want) {
			t.Fatalf("the walk of %s did not find %q: %v", appDir, want, segments)
		}
	}
	for _, name := range segments {
		if !reservedSlugs[name] {
			t.Errorf("%q is a top-level route and is not reserved", name)
		}
	}
}

// A path the root vercel.toml rewrites to the backend is served by Go, and no
// folder of sites/web holds it, so a page published at its first segment would be
// shadowed all the same.
func TestReservedSlugsCoverTheBackendRewrites(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "vercel.toml"))
	if err != nil {
		t.Fatal(err)
	}
	rewrite := regexp.MustCompile(`(?m)^source = "/([^"/(]+)[^"]*"\ndestination = \{ service = "backend" \}$`)
	var segments []string
	for _, m := range rewrite.FindAllStringSubmatch(string(src), -1) {
		segments = append(segments, m[1])
	}
	for _, want := range []string{"api", "board", "page-image"} {
		if !slices.Contains(segments, want) {
			t.Fatalf("vercel.toml's backend rewrites have no source under /%s: %v", want, segments)
		}
	}
	for _, name := range segments {
		if !reservedSlugs[name] {
			t.Errorf("vercel.toml rewrites /%s to the backend and it is not reserved", name)
		}
	}
}

// The Go list is a copy of the one the web editor and the public site use, in
// sites/web/src/lib/page-slug.ts.
func TestReservedSlugsMatchTheWebs(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "web", "src", "lib", "page-slug.ts"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	block := regexp.MustCompile(`(?s)RESERVED_PAGE_SLUGS[^=]*=\s*new Set\(\[(.*?)\]\)`).FindStringSubmatch(text)
	if block == nil {
		t.Fatal("RESERVED_PAGE_SLUGS not found in sites/web/src/lib/page-slug.ts")
	}
	var web []string
	for _, m := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(block[1], -1) {
		web = append(web, m[1])
	}
	if len(web) != len(reservedSlugs) {
		t.Errorf("the web reserves %d slugs, Go %d", len(web), len(reservedSlugs))
	}
	for _, slug := range web {
		if !reservedSlugs[slug] {
			t.Errorf("the web reserves %q, Go does not", slug)
		}
	}

	if m := regexp.MustCompile(`PAGE_SLUG_MAX = (\d+)`).FindStringSubmatch(text); m == nil || m[1] != "60" {
		t.Errorf("PAGE_SLUG_MAX is %v, Go says %d", m, slugMax)
	}
	if m := regexp.MustCompile(`ANNOUNCEMENT_SLUG = "([^"]+)"`).FindStringSubmatch(text); m == nil || m[1] != announcementSlug {
		t.Errorf("ANNOUNCEMENT_SLUG is %v, Go says %q", m, announcementSlug)
	}
}
