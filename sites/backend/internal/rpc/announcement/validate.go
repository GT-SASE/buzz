package announcement

import (
	"net/netip"
	"strconv"
	"strings"
	"unicode/utf16"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// The limits of ANNOUNCEMENT_*_MAX, in UTF-16 code units: that is how zod
// counts them.
const (
	messageMax = 200
	labelMax   = 40
	hrefMax    = 500
)

// banner is a request after zod's .trim().
type banner struct{ message, linkLabel, linkHref string }

// parse is announcementInput: each text is trimmed first, and the limits apply
// to what is left. protovalidate counts code points and cannot trim, so none of
// this is in the schema. Every problem is reported, as zod reports them: the
// field limits first, then the one about the link as a whole, which zod files
// under the form (`zodError.formErrors`) and the form shows. They are written as
// the violations protovalidate would write (rpc.Invalid), so the facade makes the
// same ZodError of them.
func parse(m *buzzv1.AnnouncementServiceSetRequest) (banner, error) {
	b := banner{jstext.Trim(m.Message), jstext.Trim(m.LinkLabel), jstext.Trim(m.LinkHref)}
	var found []rpc.Violation
	switch {
	case b.message == "":
		found = append(found, rpc.Violation{Field: "message", Message: "Enter a message."})
	case units(b.message) > messageMax:
		found = append(found, rpc.Violation{Field: "message", Message: "Keep the message to 200 characters or fewer."})
	}
	if units(b.linkLabel) > labelMax {
		found = append(found, rpc.Violation{Field: "link_label", Message: "Keep the link label to 40 characters or fewer."})
	}
	if units(b.linkHref) > hrefMax {
		found = append(found, rpc.Violation{Field: "link_href", Message: "Keep the link to 500 characters or fewer."})
	}
	if problem := hrefProblem(b.linkHref); problem != "" {
		found = append(found, rpc.Violation{Message: problem})
	} else if (b.linkLabel == "") != (b.linkHref == "") {
		found = append(found, rpc.Violation{Message: "Give the link both a label and an address, or neither."})
	}
	if len(found) > 0 {
		return banner{}, rpc.Invalid(found...)
	}
	return b, nil
}

// units is s.length in JavaScript: UTF-16 code units.
func units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// hrefProblem is announcementHrefProblem: a site path or an https URL, and
// nothing else (`javascript:`, `//host`, `/\host`: a browser reads a backslash
// after the slash as a second slash). It returns "" for an acceptable link.
func hrefProblem(href string) string {
	switch {
	case href == "":
		return ""
	case hasSpace(href):
		return "The link cannot contain spaces."
	case strings.HasPrefix(href, "/") && !strings.HasPrefix(href, "//") && !strings.HasPrefix(href, `/\`):
		return ""
	case !strings.HasPrefix(href, "https://"):
		return "Start the link with / for a page on this site or https:// for another site."
	case !validURL(href):
		return "That link is not a valid URL."
	}
	return ""
}

// hasSpace is /\s/.test(s). The set is the one String.prototype.trim drops, so
// a rune is a space when trimming it leaves nothing.
func hasSpace(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return jstext.Trim(string(r)) == "" })
}

// validURL reports whether `new URL(href)` takes an https URL that holds no
// white space. It checks what the WHATWG parser refuses in the authority and
// that a person can plausibly type: an empty host, a port above 65535, a
// malformed IPv6 literal and a forbidden host character. It does not run IDNA
// or the IPv4 number parser, so a host such as 999.1.1.1 passes here and fails
// there. Nothing after the authority can fail.
func validURL(href string) bool {
	authority := strings.TrimLeft(strings.TrimPrefix(href, "https:"), `/\`)
	if i := strings.IndexAny(authority, `/\?#`); i >= 0 {
		authority = authority[:i]
	}
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		authority = authority[i+1:]
	}
	var port string
	if strings.HasPrefix(authority, "[") {
		end := strings.Index(authority, "]")
		if end < 0 {
			return false
		}
		addr, err := netip.ParseAddr(authority[1:end])
		if err != nil || !addr.Is6() || addr.Zone() != "" {
			return false
		}
		after := authority[end+1:]
		if after != "" && after[0] != ':' {
			return false
		}
		port = strings.TrimPrefix(after, ":")
	} else {
		var host string
		host, port, _ = strings.Cut(authority, ":")
		if host == "" || forbiddenHost(host) {
			return false
		}
	}
	if port == "" {
		return true
	}
	_, err := strconv.ParseUint(port, 10, 16)
	return err == nil
}

// forbiddenHost reports a forbidden domain code point in host once its
// percent-escapes are decoded. A "%" that starts no valid escape stays "%",
// which is one.
func forbiddenHost(host string) bool {
	var decoded []byte
	for i := 0; i < len(host); i++ {
		if host[i] == '%' && i+3 <= len(host) {
			if n, err := strconv.ParseUint(host[i+1:i+3], 16, 8); err == nil {
				decoded = append(decoded, byte(n))
				i += 2
				continue
			}
		}
		decoded = append(decoded, host[i])
	}
	return strings.ContainsFunc(string(decoded), func(r rune) bool {
		return r <= 0x20 || r == 0x7f || strings.ContainsRune(`#%/:<>?@[\]^|`, r)
	})
}
