package sitecontent

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"google.golang.org/protobuf/proto"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// The section keys: the primary key of buzz_site_content, the names Get takes,
// and SiteSection in sites/web/src/lib/site-content.ts.
const (
	sectionFAQ          = "faq"
	sectionSponsorTiers = "sponsorTiers"
	sectionSponsors     = "sponsors"
	sectionLinks        = "links"
	sectionPrograms     = "programs"
	sectionGallery      = "gallery"
)

// How many things each list holds, and how long each text is, in code points.
// The forms in the web app carry the same numbers (lib/site-content.ts).
const (
	faqMax, questionMax, answerMax                  = 40, 200, 2000
	tiersMax, tierMax, amountMax, perksMax, perkMax = 8, 60, 40, 12, 200
	sponsorsMax, sponsorNameMax                     = 60, 80
	socialsMax, socialLabelMax                      = 12, 40
	programsMax, programBodyMax, programDetailMax   = 20, 400, 1000
	photosMax, headingMax, leadMax, altMax          = 30, 80, 300, 200
	hrefMax                                         = 500
)

// Where an image or the packet may live: an upload through /api/admin/page-image,
// or a file in the web app's public folder. Nothing else, so a stored value can
// never be another site's address or a `javascript:` one.
var (
	uploadedImage = regexp.MustCompile(`^/page-image/[A-Za-z0-9-]{1,64}$`)
	sponsorFile   = regexp.MustCompile(`^/sponsors/[A-Za-z0-9._-]{1,80}\.(png|webp|svg|jpg|jpeg)$`)
	sponsorPDF    = regexp.MustCompile(`^/sponsors/[A-Za-z0-9._-]{1,80}\.pdf$`)
	photoFile     = regexp.MustCompile(`^/photos/[A-Za-z0-9._-]{1,80}\.(png|webp|jpg|jpeg)$`)
	anchor        = regexp.MustCompile(`^[a-z0-9-]{1,60}$`)
)

// named are the links a page finds by id, so a section holds one of each at most.
var named = map[string]bool{"instagram": true, "linkedin": true, "discord": true, "engage": true, "national": true}

// checked is a section that may be stored: its key, what the audit log calls
// it, and the document, trimmed.
type checked struct {
	section, label string
	doc            proto.Message
}

// empty is a new message for section, inside the SiteContent that carries it.
// The schema has already refused any other name.
func empty(section string) (*buzzv1.SiteContent, proto.Message) {
	out := &buzzv1.SiteContent{}
	switch section {
	case sectionFAQ:
		m := &buzzv1.FaqContent{}
		out.Section = &buzzv1.SiteContent_Faq{Faq: m}
		return out, m
	case sectionSponsorTiers:
		m := &buzzv1.SponsorTiersContent{}
		out.Section = &buzzv1.SiteContent_SponsorTiers{SponsorTiers: m}
		return out, m
	case sectionSponsors:
		m := &buzzv1.SponsorsContent{}
		out.Section = &buzzv1.SiteContent_Sponsors{Sponsors: m}
		return out, m
	case sectionLinks:
		m := &buzzv1.LinksContent{}
		out.Section = &buzzv1.SiteContent_Links{Links: m}
		return out, m
	case sectionPrograms:
		m := &buzzv1.ProgramsContent{}
		out.Section = &buzzv1.SiteContent_Programs{Programs: m}
		return out, m
	default:
		m := &buzzv1.GalleryContent{}
		out.Section = &buzzv1.SiteContent_Gallery{Gallery: m}
		return out, m
	}
}

// check trims every text of content in place and holds it to the rules of its
// section, which protovalidate cannot, as it does not trim. Every problem is
// reported, each naming the item, as the violations protovalidate would write,
// except that a list over its limit ends the check there: a violation for each
// item of a list of any length would be an answer of any length.
func check(content *buzzv1.SiteContent) (checked, error) {
	c := &checker{}
	var out checked
	switch s := content.GetSection().(type) {
	case *buzzv1.SiteContent_Faq:
		out = checked{sectionFAQ, "FAQ", s.Faq}
		c.faq(s.Faq)
	case *buzzv1.SiteContent_SponsorTiers:
		out = checked{sectionSponsorTiers, "Sponsor tiers", s.SponsorTiers}
		c.tiers(s.SponsorTiers)
	case *buzzv1.SiteContent_Sponsors:
		out = checked{sectionSponsors, "Sponsors", s.Sponsors}
		c.sponsors(s.Sponsors)
	case *buzzv1.SiteContent_Links:
		out = checked{sectionLinks, "Social links", s.Links}
		c.links(s.Links)
	case *buzzv1.SiteContent_Programs:
		out = checked{sectionPrograms, "Programs", s.Programs}
		c.programs(s.Programs)
	case *buzzv1.SiteContent_Gallery:
		out = checked{sectionGallery, "Trip gallery", s.Gallery}
		c.gallery(s.Gallery)
	default:
		c.add("Choose a section to save.")
	}
	if len(c.found) > 0 {
		return checked{}, rpc.Invalid(c.found...)
	}
	return out, nil
}

type checker struct{ found []rpc.Violation }

func (c *checker) add(format string, args ...any) {
	c.found = append(c.found, rpc.Violation{Message: fmt.Sprintf(format, args...)})
}

// unseen is a character a one-line text or an address has no use for, and one
// that can blank it or turn it backwards: a control, a zero-width or direction
// mark, or a line separator.
func unseen(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) }

// nul is the one such character long text refuses, because jsonb cannot hold
// it. An emoji is often several joined by a zero-width one, which stays.
func nul(r rune) bool { return r == 0 }

// field trims *s and holds it to limit, with no character refused matches. what
// names it: "the answer to question 2". It reports whether *s passed.
func (c *checker) field(s *string, limit int, refused func(rune) bool, what string, args ...any) bool {
	*s = jstext.Trim(*s)
	switch {
	case strings.ContainsFunc(*s, refused):
		c.add("Retype %s: it has a character that does not show.", fmt.Sprintf(what, args...))
	case jstext.ZodLen(*s) > limit:
		c.add("Keep %s to %d characters or fewer.", fmt.Sprintf(what, args...), limit)
	default:
		return true
	}
	return false
}

func (c *checker) filled(s, what string, args ...any) {
	if s == "" {
		c.add("Fill in %s.", fmt.Sprintf(what, args...))
	}
}

// required is a one-line text, such as a name or a label, that cannot be empty.
func (c *checker) required(s *string, limit int, what string, args ...any) {
	c.field(s, limit, unseen, what, args...)
	c.filled(*s, what, args...)
}

// requiredText is long text that cannot be empty.
func (c *checker) requiredText(s *string, limit int, what string, args ...any) {
	c.field(s, limit, nul, what, args...)
	c.filled(*s, what, args...)
}

// tooMany reports a list over its limit. The caller then stops.
func (c *checker) tooMany(n, limit int, things string) bool {
	if n <= limit {
		return false
	}
	c.add("Keep the list to %d %s or fewer.", limit, things)
	return true
}

// link holds a trimmed *s to an https address. An empty one passes: a caller
// that needs a link says so.
func (c *checker) link(s *string, what string, args ...any) {
	if c.field(s, hrefMax, unseen, what, args...) && *s != "" && !httpsURL(*s) {
		c.add("Start %s with https:// and give a full address.", fmt.Sprintf(what, args...))
	}
}

// httpsURL reports whether href is an https address with a host, and with no
// user name, white space or backslash, which a browser reads as a slash.
func httpsURL(href string) bool {
	odd := func(r rune) bool { return r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) || r == '\ufeff' }
	if !strings.HasPrefix(href, "https://") || strings.ContainsFunc(href, odd) {
		return false
	}
	u, err := url.Parse(href)
	return err == nil && u.Hostname() != "" && u.User == nil
}

// once reports whether key is new to seen, and records it.
func once(seen map[string]bool, key string) bool {
	if seen[key] {
		return false
	}
	seen[key] = true
	return true
}

func (c *checker) faq(m *buzzv1.FaqContent) {
	if c.tooMany(len(m.Items), faqMax, "questions") {
		return
	}
	ids := map[string]bool{}
	for i, item := range m.Items {
		n := i + 1
		c.required(&item.Q, questionMax, "question %d", n)
		c.requiredText(&item.A, answerMax, "the answer to question %d", n)
		if !anchor.MatchString(item.Id) || !once(ids, item.Id) {
			c.add("Question %d has no anchor of its own. Remove it and add it again.", n)
		}
		if item.Group != "joining" && item.Group != "chapter" {
			c.add("Pick a heading for question %d.", n)
		}
	}
}

func (c *checker) tiers(m *buzzv1.SponsorTiersContent) {
	if c.tooMany(len(m.Tiers), tiersMax, "tiers") {
		return
	}
	names := map[string]bool{}
	for i, tier := range m.Tiers {
		n := i + 1
		c.required(&tier.Tier, tierMax, "the name of tier %d", n)
		c.required(&tier.Amount, amountMax, "the amount of tier %d", n)
		if tier.Tier != "" && !once(names, strings.ToLower(tier.Tier)) {
			c.add("Two tiers are named %s. Give each its own name.", tier.Tier)
		}
		if c.tooMany(len(tier.Perks), perksMax, "perks in a tier") {
			return
		}
		for j := range tier.Perks {
			c.required(&tier.Perks[j], perkMax, "perk %d of tier %d", j+1, n)
		}
	}
}

func (c *checker) sponsors(m *buzzv1.SponsorsContent) {
	if c.tooMany(len(m.Sponsors), sponsorsMax, "sponsors") {
		return
	}
	names := map[string]bool{}
	for i, sponsor := range m.Sponsors {
		n := i + 1
		c.required(&sponsor.Name, sponsorNameMax, "the name of sponsor %d", n)
		if sponsor.Name != "" && !once(names, strings.ToLower(sponsor.Name)) {
			c.add("%s is listed twice.", sponsor.Name)
		}
		if !uploadedImage.MatchString(sponsor.Logo) && !sponsorFile.MatchString(sponsor.Logo) {
			c.add("Add a logo for sponsor %d.", n)
		}
		c.link(&sponsor.Href, "the website of sponsor %d", n)
	}
	m.Packet = jstext.Trim(m.Packet)
	if !sponsorPDF.MatchString(m.Packet) {
		c.link(&m.Packet, "the sponsorship packet link")
	}
}

func (c *checker) links(m *buzzv1.LinksContent) {
	if c.tooMany(len(m.Socials), socialsMax, "links") {
		return
	}
	ids, labels := map[string]bool{}, map[string]bool{}
	for i, social := range m.Socials {
		n := i + 1
		c.required(&social.Label, socialLabelMax, "the label of link %d", n)
		if social.Label != "" && !once(labels, strings.ToLower(social.Label)) {
			c.add("Two links are labelled %s. Give each its own label.", social.Label)
		}
		switch {
		case named[social.Id]:
			if !once(ids, social.Id) {
				c.add("Link %d repeats a kind of link. Keep one of each, or choose Other.", n)
			}
		case social.Id != "other":
			c.add("Choose what kind of link %d is.", n)
		}
		c.link(&social.Href, "the address of link %d", n)
		if social.Href == "" {
			c.add("Fill in the address of link %d.", n)
		}
	}
	c.link(&m.CommitteeDiscord, "the committee Discord invite")
}

func (c *checker) programs(m *buzzv1.ProgramsContent) {
	if c.tooMany(len(m.Programs), programsMax, "programs") {
		return
	}
	slugs := map[string]bool{}
	for i, program := range m.Programs {
		n := i + 1
		if !anchor.MatchString(program.Slug) || !once(slugs, program.Slug) {
			c.add("Program %d does not name a program of its own.", n)
		}
		c.requiredText(&program.Body, programBodyMax, "the summary of program %d", n)
		c.requiredText(&program.Detail, programDetailMax, "the details of program %d", n)
	}
}

func (c *checker) gallery(m *buzzv1.GalleryContent) {
	c.required(&m.Heading, headingMax, "the gallery heading")
	c.field(&m.Lead, leadMax, nul, "the line under the heading")
	if c.tooMany(len(m.Photos), photosMax, "photos") {
		return
	}
	seen := map[string]bool{}
	for i, photo := range m.Photos {
		n := i + 1
		if !uploadedImage.MatchString(photo.Src) && !photoFile.MatchString(photo.Src) {
			c.add("Upload a picture for photo %d.", n)
		} else if !once(seen, photo.Src) {
			c.add("Photo %d is already in the gallery.", n)
		}
		c.requiredText(&photo.Alt, altMax, "the description of photo %d", n)
	}
}
