// ports: tests/api/resume.test.ts (sanitizeResumeFileName and parseResumeUpload;
// resumeDownloadHeaders stays in Next with the route handlers)
package resume

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func pdfBytes(extra int) []byte {
	return append([]byte("%PDF-"), make([]byte, extra)...)
}

func TestSanitizeResumeFileName(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		// The three cases of resume.test.ts.
		"keeps a normal pdf name":                         {"Ada Lovelace.pdf", "Ada Lovelace.pdf"},
		"strips a windows path and forces .pdf":           {"C:\\\\Users\\\\ada\\\\resume.PDF", "resume.pdf"},
		"drops characters that break Content-Disposition": {`bad"name?.docx`, "badname.docx.pdf"},

		// Go only. Each expected value is what sanitizeResumeFileName returns
		// for the same input, run under bun.
		"a unix path":             {"/home/ada/cv.pdf", "cv.pdf"},
		"mixed slashes":           {"a\\b/c\\d.PDF", "d.pdf"},
		"only an extension":       {".pdf", "resume.pdf"},
		"only spaces":             {"   ", "resume.pdf"},
		"a BOM is white space":    {"\uFEFFcv\uFEFF.pdf", "cv.pdf"},
		"a NEL is not":            {"\u0085cv\u0085.pdf", "\u0085cv\u0085.pdf"},
		"only the last .pdf goes": {"cv.pdf.pdf", "cv.pdf.pdf"},
		"control characters":      {"c\x00v\x7f.pdf", "cv.pdf"},
		"reserved characters":     {`a"b<c>d|e:f*g?.pdf`, "abcdefg.pdf"},
		"trailing dot and space":  {"cv .pdf ", "cv.pdf"},
		"a line break before the last slash keeps the slash": {"a\nb/c.pdf", "ab/c.pdf"},
		"so does a carriage return":                          {"a\rb/c.pdf", "ab/c.pdf"},
		"so does a line separator":                           {"a\u2028b/c.pdf", "a\u2028b/c.pdf"},
		"170 units of ASCII":                                 {strings.Repeat("x", 200) + ".pdf", strings.Repeat("x", 170) + ".pdf"},
		"170 units is 85 emoji":                              {strings.Repeat("🚀", 100) + ".pdf", strings.Repeat("🚀", 85) + ".pdf"},
		"a cut inside an emoji leaves U+FFFD":                {"a" + strings.Repeat("🚀", 100), "a" + strings.Repeat("🚀", 84) + "\uFFFD.pdf"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := sanitizeFileName(tc.in); got != tc.want {
				t.Errorf("sanitizeFileName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseResumeUpload(t *testing.T) {
	t.Run("accepts a small pdf", func(t *testing.T) {
		data := pdfBytes(20)
		got, err := parseUpload("resume.pdf", "application/pdf", data)
		if err != nil {
			t.Fatal(err)
		}
		if got.fileName != "resume.pdf" || got.byteSize != 25 {
			t.Errorf("got %+v, want resume.pdf, 25 bytes", got)
		}
		if raw, err := base64.StdEncoding.DecodeString(got.fileBytes); err != nil || !bytes.Equal(raw, data) {
			t.Errorf("fileBytes does not decode to the upload: %v", err)
		}
	})

	t.Run("accepts a pdf with an empty browser mime type", func(t *testing.T) {
		got, err := parseUpload("resume.pdf", "", pdfBytes(0))
		if err != nil || got.fileName != "resume.pdf" {
			t.Errorf("got %+v, %v, want resume.pdf", got, err)
		}
	})

	for name, tc := range map[string]struct {
		file, mime string
		data       []byte
		want       string
	}{
		"rejects a non-pdf":               {"photo.png", "image/png", []byte{137, 80, 78, 71}, "Upload a PDF."},
		"rejects a pdf that is too large": {"resume.pdf", "application/pdf", pdfBytes(maxBytes), "Resumes must be a PDF of 2 MB or less."},
		"rejects an empty file":           {"resume.pdf", "application/pdf", nil, "The file is empty."},

		// Go only: the rest of parseResumeUpload's branches.
		"accepts exactly 2 MB":                   {"resume.pdf", "application/pdf", pdfBytes(maxBytes - 5), ""},
		"accepts the type in any case":           {"resume.pdf", " Application/PDF ", pdfBytes(0), ""},
		"rejects another declared type":          {"resume.pdf", "text/plain", pdfBytes(0), "Upload a PDF."},
		"rejects a pdf type on other bytes":      {"resume.pdf", "application/pdf", []byte("PK\x03\x04 zip"), "Upload a PDF."},
		"rejects bytes shorter than the magic":   {"resume.pdf", "", []byte("%PDF"), "Upload a PDF."},
		"checks size before type":                {"resume.pdf", "image/png", pdfBytes(maxBytes), "Resumes must be a PDF of 2 MB or less."},
		"rejects a dotted capital I in the type": {"resume.pdf", "applİcation/pdf", pdfBytes(0), "Upload a PDF."},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseUpload(tc.file, tc.mime, tc.data)
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("got %v, want it accepted", err)
			case tc.want != "" && (err == nil || err.Error() != tc.want):
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}
