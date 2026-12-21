package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/gin-gonic/gin"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/resume"
)

// The resume routes, which the web's route handlers under app/api/portal were.
// The rules of the file and the limiter token are the service's (internal/rpc/resume);
// the route reads the form, in the order the web did:
//
//   - a request whose Content-Length is well over the limit (413) is refused before
//     its body is read, and a body of no known length (chunked) is read through a
//     reader that stops at the same limit and answers 413 too (the web answered 411,
//     which would refuse every upload if a proxy sent the form chunked);
//   - a form with no file (400), and a file over the limit (400), are refused
//     without calling the service, so they spend no limiter token: nothing is
//     written, and the session check is all they cost;
//   - a body that stops arriving (a slow link, a dropped connection) is 408, which
//     is not the same as a form with no file.
//
// The service takes its token itself, before it looks at the file.
const (
	resumePath       = "/api/portal/resume"
	memberResumePath = "/api/portal/admin/members/:id/resume"

	// uploadFormSlack is what a multipart form adds to the file it carries, with
	// room to spare.
	uploadFormSlack = 64 * 1024

	// maxMemberIDLen is the length of buzz_user.id, a varchar(255).
	maxMemberIDLen = 255

	// uploadAnswerSlack is what the answer to an upload may take to be written,
	// once the service has answered.
	uploadAnswerSlack = 5 * time.Second
)

// uploadReadTimeout is how long a signed-in member's form has to arrive. The
// server's own ReadTimeout (15 s, in run) covers a whole request and would cut a
// file of 2 MB sent over a slow link, so the upload extends it. It is read time
// and the service's call (callTimeout) together that have to fit in 60 s, the
// least a maxDuration of the backend may be (tests/repo/deploy.test.ts), and
// 45 s is 2 MB at about 370 kbit/s. A variable so that a test can shorten it.
var uploadReadTimeout = 45 * time.Second

// resumeService is what the routes call: *resume.Service.
type resumeService interface {
	Upload(context.Context, *connect.Request[buzzv1.ResumeServiceUploadRequest]) (*connect.Response[buzzv1.ResumeServiceUploadResponse], error)
	Download(context.Context, *connect.Request[buzzv1.ResumeServiceDownloadRequest]) (*connect.Response[buzzv1.ResumeServiceDownloadResponse], error)
	DownloadMember(context.Context, *connect.Request[buzzv1.ResumeServiceDownloadMemberRequest]) (*connect.Response[buzzv1.ResumeServiceDownloadMemberResponse], error)
}

// mountResume serves the resume routes on engine: a member uploads and downloads
// their own file, and an officer downloads anyone's, which writes an audit row.
// The cross-site check is on the two that change something or write a row; the
// member's own download is a read of their own file.
func mountResume(engine *gin.Engine, svc resumeService, authenticate authenticateRequest) {
	engine.GET(resumePath, privateResponse, session(authenticate, "Sign in to download your resume."), downloadResume(svc))
	engine.POST(resumePath, privateResponse, sameOrigin, session(authenticate, "Sign in to upload a resume."), uploadResume(svc))
	engine.GET(memberResumePath, privateResponse, sameOrigin, session(authenticate, "Sign in required."), officer, downloadMemberResume(svc))
}

// formUpload is the "file" entry of a form, as a browser's FormData gives it.
type formUpload struct {
	isFile      bool // the first entry named "file" has a file name, even an empty one
	tooLarge    bool // it is over the limit readForm was given: its bytes were not kept
	name        string
	contentType string
	data        []byte
}

// readForm reads a whole multipart form. Any fault of the form (not multipart, no
// boundary, a part that is cut short or malformed, a body over body's limit) is an
// error, as it was for the web's formData(), which parsed all of it or none. A
// file over limit bytes is not kept.
func readForm(body io.Reader, contentType string, limit int) (formUpload, error) {
	var f formUpload
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		return f, errors.New("not a multipart form")
	}
	form := multipart.NewReader(body, params["boundary"])
	named := false
	for {
		// A raw part keeps its bytes as sent, as FormData does: no
		// quoted-printable decoding.
		part, err := form.NextRawPart()
		//nolint:errorlint // only the bare EOF is the closing boundary: a form cut short is "multipart: NextPart: EOF", which wraps it
		if err == io.EOF {
			return f, nil
		}
		if err != nil {
			return f, err
		}
		// The first entry of the name is the one FormData.get returns, whatever
		// the later ones are.
		if named || part.FormName() != "file" {
			continue
		}
		named = true
		_, disposition, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if err != nil {
			return f, err
		}
		f.name, f.isFile = disposition["filename"]
		if !f.isFile {
			continue
		}
		f.contentType = part.Header.Get("Content-Type")
		data, err := io.ReadAll(io.LimitReader(part, int64(limit)+1))
		if err != nil {
			return f, err
		}
		f.tooLarge = len(data) > limit
		if !f.tooLarge {
			f.data = data
		}
	}
}

// allowSlowUpload moves the deadlines of this one request out to what an upload
// needs: uploadReadTimeout to read the form, and after it the service's call and
// the small answer, because the server's WriteTimeout runs from the headers too.
// A server that cannot move them (not net/http's) keeps its own, and says so.
func allowSlowUpload(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	now := time.Now()
	if err := rc.SetReadDeadline(now.Add(uploadReadTimeout)); err != nil {
		slog.Warn("upload keeps the server's read deadline", "err", err)
		return
	}
	if err := rc.SetWriteDeadline(now.Add(uploadReadTimeout + callTimeout + uploadAnswerSlack)); err != nil {
		slog.Warn("upload keeps the server's write deadline", "err", err)
	}
}

// faultReader remembers the first error its reader gave other than the end, so a
// failure of the connection can be told from a form that does not parse (which
// multipart reports without saying which of the two it was).
type faultReader struct {
	io.ReadCloser
	err error
}

func (f *faultReader) Read(p []byte) (int, error) {
	n, err := f.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && f.err == nil {
		f.err = err
	}
	return n, err
}

// receiveForm reads the form of an upload whose file may have limit bytes, and
// answers for a form that cannot be used, so that its caller goes on only when ok:
// 413 for a body over the limit and a form's envelope, 408 for a body that did
// not arrive, 400 noFile for a form with no file (or a form that does not parse)
// and 400 tooLarge for a file over the limit.
func receiveForm(c *gin.Context, limit int, noFile, tooLarge string) (form formUpload, ok bool) {
	allowSlowUpload(c.Writer)
	body := &faultReader{ReadCloser: c.Request.Body}
	form, err := readForm(http.MaxBytesReader(c.Writer, body, int64(limit)+uploadFormSlack), c.GetHeader("Content-Type"), limit)
	var overflow *http.MaxBytesError
	switch {
	case errors.As(err, &overflow):
		refuse(c, http.StatusRequestEntityTooLarge, tooLarge)
	case body.err != nil:
		// The connection failed, or the body did not arrive in time: not a
		// fault of the form, so not the sentence of one.
		slog.Warn("upload body failed", "err", body.err)
		refuse(c, http.StatusRequestTimeout, "The upload did not finish. Check your connection and try again.")
	case err != nil || !form.isFile:
		refuse(c, http.StatusBadRequest, noFile)
	case form.tooLarge:
		refuse(c, http.StatusBadRequest, tooLarge)
	default:
		return form, true
	}
	return form, false
}

// uploadResume is POST /api/portal/resume. It answers the saved file's name, size
// and time.
func uploadResume(svc resumeService) gin.HandlerFunc {
	return func(c *gin.Context) {
		// net/http has parsed the Content-Length (it refuses one that is not a number
		// before a handler runs) and is -1 for a body of no known length. A length
		// over the limit is refused before the body is read; the cap below holds
		// for any other, and for one that is not known.
		const most = resume.MaxBytes + uploadFormSlack
		if c.Request.ContentLength > most {
			refuse(c, http.StatusRequestEntityTooLarge, resume.TooLarge)
			return
		}

		form, ok := receiveForm(c, resume.MaxBytes, "Choose a PDF to upload.", resume.TooLarge)
		if !ok {
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), callTimeout)
		defer cancel()
		res, err := svc.Upload(ctx, connect.NewRequest(&buzzv1.ResumeServiceUploadRequest{
			FileName:    validUTF8(form.name),
			ContentType: validUTF8(form.contentType),
			Data:        form.data,
		}))
		if err != nil {
			fail(c, err)
			return
		}
		writeJSON(c, http.StatusOK, struct {
			FileName   string `json:"fileName"`
			ByteSize   int32  `json:"byteSize"`
			UploadedAt string `json:"uploadedAt"`
		}{res.Msg.FileName, res.Msg.ByteSize, res.Msg.UploadedAt.AsTime().UTC().Format("2006-01-02T15:04:05.000Z")})
	}
}

// validUTF8 is s with each run of bytes that are not UTF-8 replaced by U+FFFD, as
// decoding a header made it for the web, and with its NULs dropped. A name or type is
// text from a header, and Postgres refuses text that is not UTF-8 or holds a NUL (a name
// can carry one as a filename* of %00).
func validUTF8(s string) string {
	s = strings.ReplaceAll(s, "\x00", "")
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "�")
}

// downloadResume is GET /api/portal/resume: the member's own file.
func downloadResume(svc resumeService) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), callTimeout)
		defer cancel()
		res, err := svc.Download(ctx, connect.NewRequest(&buzzv1.ResumeServiceDownloadRequest{}))
		if err != nil {
			fail(c, err)
			return
		}
		sendResume(c, res.Msg.FileName, res.Msg.Data)
	}
}

// downloadMemberResume is GET /api/portal/admin/members/:id/resume, for an
// officer. The service writes the audit row before it returns the bytes, and
// returns nothing when it cannot, so there is nothing to log here.
func downloadMemberResume(svc resumeService) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := memberID(c.Param("id"))
		if !ok {
			refuse(c, http.StatusNotFound, "Resume not found.")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), callTimeout)
		defer cancel()
		res, err := svc.DownloadMember(ctx, connect.NewRequest(&buzzv1.ResumeServiceDownloadMemberRequest{MemberId: id}))
		if err != nil {
			fail(c, err)
			return
		}
		sendResume(c, res.Msg.FileName, res.Msg.Data)
	}
}

// memberID is the member a download names, from the path as the engine hands it
// (still escaped, because it routes on the escaped path). An id has at most 255
// bytes (the column), is UTF-8 and holds no control character; anything else
// names nobody, and is not sent to the database.
func memberID(escaped string) (string, bool) {
	id, err := url.PathUnescape(escaped)
	if err != nil || id == "" || len(id) > maxMemberIDLen || !utf8.ValidString(id) {
		return "", false
	}
	for _, r := range id {
		if r < ' ' || r == 0x7f {
			return "", false
		}
	}
	return id, true
}

// sendResume writes a stored file with its download headers.
func sendResume(c *gin.Context, fileName string, data []byte) {
	h := c.Writer.Header()
	for key, values := range resume.DownloadHeaders(fileName) {
		h[key] = values
	}
	h.Set("Content-Length", strconv.Itoa(len(data)))
	c.Data(http.StatusOK, "application/pdf", data)
}

var _ resumeService = (*resume.Service)(nil)
