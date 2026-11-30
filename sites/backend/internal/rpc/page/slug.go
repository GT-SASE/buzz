package page

import (
	"fmt"
	"regexp"
)

// announcementSlug is the row of buzz_page that holds the site banner. It is
// reserved: no page lives there, and the page editor never shows it.
const announcementSlug = "site-banner"

const slugMax = 60

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// reservedSlugs is every name a top-level URL already answers to, as
// RESERVED_PAGE_SLUGS in packages/api/src/page-slug.ts lists them. A page at
// one of these would be shadowed by the static route, or would shadow a
// metadata file. TestReservedSlugs keeps the two lists, and the route folders
// of sites/web, in step.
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
// (pageSlugProblem).
func slugProblem(slug string) string {
	switch n := utf16Len(slug); {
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

// utf16Len is JavaScript's string length, which the limits of the zod schemas
// were written in: an emoji counts twice.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r >= 0x10000 {
			n++
		}
	}
	return n
}
