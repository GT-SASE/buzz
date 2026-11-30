package resume

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"strings"

	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
)

// maxBytes is RESUME_MAX_BYTES in packages/db/src/schema.ts, which the table's
// size check repeats.
const maxBytes = 2 * 1024 * 1024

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
	case len(data) > maxBytes:
		return stored{}, refusal("Resumes must be a PDF of 2 MB or less.")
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
		byteSize:  int32(len(data)), //nolint:gosec // at most maxBytes
		fileBytes: base64.StdEncoding.EncodeToString(data),
	}, nil
}
