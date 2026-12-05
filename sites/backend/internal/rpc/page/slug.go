package page

import (
	"fmt"
	"regexp"

	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

// announcementSlug is the row of buzz_page that holds the site banner. It is
// reserved: no page lives there, and the page editor never shows it.
const announcementSlug = "site-banner"

const slugMax = 60

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// reservedSlugs is every name a top-level URL already answers to, as
// RESERVED_PAGE_SLUGS in sites/web/src/lib/page-slug.ts lists them. A page at
// one of these would be shadowed by the static route, or would shadow a
// metadata file. TestReservedSlugsMatchTheWebs and TestReservedSlugsTrackTheAppRouter
// keep the two lists, and the route folders of sites/web, in step, and
// TestReservedSlugsCoverTheBackendRewrites does the same for the paths that
// vercel.toml sends to Go, which no folder holds.
var reservedSlugs = map[string]bool{
	"about":           true,
	"api":             true,
	"board":           true,
	"contact":         true,
	"discord":         true,
	"events":          true,
	"events.ics":      true,
	"faq":             true,
	"join":            true,
	"portal":          true,
	"programs":        true,
	"site-banner":     true,
	"sponsors":        true,
	"status":          true,
	"website-team":    true,
	"apple-icon":      true,
	"favicon":         true,
	"icon":            true,
	"manifest":        true,
	"opengraph-image": true,
	"page-image":      true,
	"robots":          true,
	"sitemap":         true,
	"twitter-image":   true,
}

// slugProblem is the reason a slug is unusable, or "" when it is fine
// (pageSlugProblem). That function reads `slug.length` itself, not through a zod
// limit, so the length is in UTF-16 units.
func slugProblem(slug string) string {
	switch n := jstext.UTF16Len(slug); {
	case n == 0:
		return "Enter a URL."
	case n > slugMax:
		return fmt.Sprintf("Keep the URL under %d characters.", slugMax)
	case !slugPattern.MatchString(slug):
		return "Use lowercase letters, numbers, and single hyphens."
	case reservedSlugs[slug]:
		return fmt.Sprintf(`"%s" is already a page.`, slug)
	}
	return ""
}

// IsValidSlug is isValidPageSlug: whether a page could live at slug, which the
// public reads check before they ask the database anything.
func IsValidSlug(slug string) bool { return slugProblem(slug) == "" }
