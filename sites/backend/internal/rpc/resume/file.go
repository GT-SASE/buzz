package resume

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

const (
	// MaxBytes is the size the table's check repeats. The upload route refuses a
	// body that cannot hold a file this size, and the web's form shows it as a hint
	// (TestUploadHintMatchesTheForm holds the two together).
	MaxBytes = 2 * 1024 * 1024

	// TooLarge is what a member is told about a file over MaxBytes.
	TooLarge = "Resumes must be a PDF of 2 MB or less."

	// NotReady is what an upload says while the migration that makes the table has
	// not run. The upload route passes this one Unavailable sentence on.
	NotReady = "Resume storage is not ready yet."
)

const mimePDF = "application/pdf"

var pdfMagic = []byte("%PDF-")

var (
	// directory is what the JavaScript /^.*[/\\]/ matches: its `.` stops at a
	// line terminator, so a name with one before its last slash keeps the whole
	// name.
	directory = regexp.MustCompile(`^[^\n\r\x{2028}\x{2029}]*[/\\]`)
	control   = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	reserved  = strings.NewReplacer(`"`, "", "<", "", ">", "", "|", "", ":", "", "*", "", "?", "")
	pdfExt    = regexp.MustCompile(`(?i)\.pdf$`)
)

// sanitizeFileName is sanitizeResumeFileName in packages/api/src/resume.ts: no
// directory, no control or reserved character, 170 UTF-16 units at most, and
// always one ".pdf".
func sanitizeFileName(name string) string {
	base := jstext.Trim(directory.ReplaceAllString(name, ""))
	base = jstext.Prefix(reserved.Replace(control.ReplaceAllString(base, "")), 170)
	stem := jstext.Trim(pdfExt.ReplaceAllString(base, ""))
	if stem == "" {
		stem = "resume"
	}
	return stem + ".pdf"
}

// refusal is why an upload was refused, a sentence the member reads.
type refusal string

func (r refusal) Error() string { return string(r) }

// stored is an upload that passed parseUpload, as the table holds it.
type stored struct {
	fileName  string
	byteSize  int32
	fileBytes string // base64, as Buffer.toString("base64") writes it
}

// parseUpload is parseResumeUpload. Its errors are the messages the member
// reads.
func parseUpload(name, contentType string, data []byte) (stored, error) {
	switch {
	case len(data) == 0:
		return stored{}, refusal("The file is empty.")
	case len(data) > MaxBytes:
		return stored{}, refusal(TooLarge)
	}
	// A browser may send no type at all.
	if mime := jstext.Trim(contentType); mime != "" && !strings.EqualFold(mime, mimePDF) {
		return stored{}, refusal("Upload a PDF.")
	}
	if !bytes.HasPrefix(data, pdfMagic) {
		return stored{}, refusal("Upload a PDF.")
	}
	return stored{
		fileName:  sanitizeFileName(name),
		byteSize:  int32(len(data)), //nolint:gosec // at most MaxBytes
		fileBytes: base64.StdEncoding.EncodeToString(data),
	}, nil
}

// DownloadHeaders are the headers of a resume download: the file as an
// attachment that is never cached or sniffed. It is resumeDownloadHeaders of the
// web's former lib/resume.ts. The name is sanitized again, as it was there. A
// header value has to be Latin-1, so the quoted form is an ASCII fallback with
// one "_" for each UTF-16 unit outside printable ASCII, and for a backslash, and
// the whole name travels in filename*.
func DownloadHeaders(fileName string) http.Header {
	safe := sanitizeFileName(fileName)
	var ascii strings.Builder
	for _, r := range safe {
		switch {
		case r == '\\':
			// The web's name kept one when a line break came before its last
			// backslash (see directory), and a backslash in a quoted string escapes
			// what follows. The real name is in filename*.
			ascii.WriteByte('_')
		case r >= ' ' && r <= '~':
			ascii.WriteRune(r)
		case r >= 0x10000:
			ascii.WriteString("__")
		default:
			ascii.WriteByte('_')
		}
	}
	h := http.Header{}
	h.Set("Content-Type", mimePDF)
	// The fallback has no quote (sanitizeFileName took them) and no backslash (the
	// loop above), so the quoted form needs no escaping.
	h.Set("Content-Disposition", `attachment; filename="`+ascii.String()+`"; filename*=UTF-8''`+encodeURIComponent(safe))
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	return h
}

// encodeURIComponent is JavaScript's: every byte but a letter, a digit and
// -_.!~*'() as %XX.
func encodeURIComponent(s string) string {
	const unreserved = "-_.!~*'()"
	var b strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte(unreserved, c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
