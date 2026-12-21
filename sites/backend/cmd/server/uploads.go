package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"connectrpc.com/connect"
	"github.com/gin-gonic/gin"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/imageproc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// The image upload routes, which the web's route handlers under app/api/portal/headshot
// and app/api/admin/page-image were, with internal/imageproc in place of sharp. Each
// takes its checks in the order the web did:
//
//   - privateResponse, sameOrigin, session (and for a page image an officer); then a
//     body whose Content-Length is well over the limit is 413 before it is read;
//   - the service's Reserve: for a headshot the seat, then the member's upload token;
//     for a page image the officer's token. It comes before the form is read and the
//     image decoded, so a form with no file, or a file that is refused, still counts,
//     as it did, and a member with no seat costs no image work;
//   - the form (a file named "file"), then imageproc, which is the gate on the image,
//     then the service stores what imageproc made, with its type and ETag.
//
// The web's cache of the board is not Go's to drop: the settings page calls the
// refreshBoard server action once this route has answered.
const (
	headshotPath  = "/api/portal/headshot"
	pageImagePath = "/api/admin/page-image"

	// imageTooLarge is the sentence the web's pickers use (lib/upload-limit.ts) for a
	// file over the cap: Vercel refuses a body over 4.5 MB before Go sees it, so the
	// web says 4. A file over imageproc.MaxUploadBytes that reaches Go gets it too.
	imageTooLarge = "That image is too large. Choose one under 4 MB."
	noImage       = "Choose an image to upload."
	imageLimit    = "Too many uploads. Try again shortly."
	headshotLimit = "Too many requests. Try again shortly."
)

// headshotService is what the headshot routes call: *headshot.Service.
type headshotService interface {
	Reserve(context.Context) error
	Save(ctx context.Context, photo []byte, contentType, etag string) (string, error)
	RemoveOwn(context.Context) error
}

// pageImageService is what the page-image route calls: *page.Service.
type pageImageService interface {
	ReserveImage(context.Context) error
	StoreImage(ctx context.Context, fileName string, img imageproc.Image) (string, error)
}

// mountUploads serves the image routes on engine: a member on the board uploads or
// removes their own photo, and an officer uploads an image for a page.
func mountUploads(engine *gin.Engine, headshots headshotService, pages pageImageService, authenticate authenticateRequest) {
	engine.POST(headshotPath, privateResponse, sameOrigin, session(authenticate, "Sign in to add a photo."), uploadHeadshot(headshots))
	engine.DELETE(headshotPath, privateResponse, sameOrigin, session(authenticate, "Sign in to add a photo."), removeHeadshot(headshots))
	engine.POST(pageImagePath, privateResponse, sameOrigin, session(authenticate, "Sign in to upload an image."), officerForImages, uploadPageImage(pages))
}

// officerForImages is officer with the sentence of the page-image route.
func officerForImages(c *gin.Context) {
	caller, err := rpc.CallerFrom(c.Request.Context())
	if err == nil {
		err = rpc.Require(&caller, buzzv1.Access_ACCESS_OFFICER)
	}
	switch {
	case err == nil:
	case connect.CodeOf(rpc.Public(err)) == connect.CodePermissionDenied:
		refuse(c, http.StatusForbidden, "Only officers can upload page images.")
	default:
		fail(c, err)
	}
}

// imageRefusal is the sentence the web showed for an image imageproc turned down,
// and whether err is one of those refusals.
func imageRefusal(err error) (string, bool) {
	switch {
	case errors.Is(err, imageproc.ErrEmpty):
		return "The file is empty.", true
	case errors.Is(err, imageproc.ErrTooLarge):
		return imageTooLarge, true
	case errors.Is(err, imageproc.ErrUnsupportedType):
		return "Upload a JPEG, PNG or WebP image.", true
	case errors.Is(err, imageproc.ErrUnreadable):
		return "That image could not be read.", true
	case errors.Is(err, imageproc.ErrTooDetailed):
		return "That image is too detailed to store. Try another.", true
	case errors.Is(err, imageproc.ErrTooTall):
		return "That image is too tall. Crop it and try again.", true
	}
	return "", false
}

// receiveImage is the part of both uploads after the service's Reserve: the form,
// then imageproc's verdict through process. It answers for a refusal, and the
// caller goes on only when ok.
func receiveImage(c *gin.Context, process func(context.Context, []byte) (imageproc.Image, error)) (img imageproc.Image, name string, ok bool) {
	form, ok := receiveForm(c, imageproc.MaxUploadBytes, noImage, imageTooLarge)
	if !ok {
		return img, "", false
	}
	img, err := process(c.Request.Context(), form.data)
	if err != nil {
		if c.Request.Context().Err() != nil {
			// The client is gone while the image waited for a place: nobody reads an answer.
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return img, "", false
		}
		if sentence, refused := imageRefusal(err); refused {
			refuse(c, http.StatusBadRequest, sentence)
		} else {
			fail(c, err)
		}
		return img, "", false
	}
	return img, validUTF8(form.name), true
}

// tooBig refuses a body whose declared length is over the limit and the form's
// envelope, before it is read. A body of no known length is capped as it is read.
func tooBig(c *gin.Context) bool {
	if c.Request.ContentLength > imageproc.MaxUploadBytes+uploadFormSlack {
		refuse(c, http.StatusRequestEntityTooLarge, imageTooLarge)
		return true
	}
	return false
}

// reserve calls a service's Reserve with the call's own deadline, and answers for
// a refusal, with limit for a limit: the headshot route never had a sentence of its
// own, the page-image route had one.
func reserve(c *gin.Context, call func(context.Context) error, limit string) bool {
	ctx, cancel := context.WithTimeout(c.Request.Context(), callTimeout)
	defer cancel()
	if err := call(ctx); err != nil {
		failLimit(c, err, limit)
		return false
	}
	return true
}

// uploadHeadshot is POST /api/portal/headshot. It answers the photo's version.
func uploadHeadshot(svc headshotService) gin.HandlerFunc {
	return func(c *gin.Context) {
		if tooBig(c) || !reserve(c, svc.Reserve, headshotLimit) {
			return
		}
		img, _, ok := receiveImage(c, imageproc.Headshot)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), callTimeout)
		defer cancel()
		version, err := svc.Save(ctx, img.Bytes, img.ContentType, img.ETag)
		if err != nil {
			fail(c, err)
			return
		}
		writeJSON(c, http.StatusOK, struct {
			Version string `json:"version"`
		}{version})
	}
}

// removeHeadshot is DELETE /api/portal/headshot: the member's own photo.
func removeHeadshot(svc headshotService) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), callTimeout)
		defer cancel()
		if err := svc.RemoveOwn(ctx); err != nil {
			fail(c, err)
			return
		}
		writeJSON(c, http.StatusOK, struct {
			Removed bool `json:"removed"`
		}{true})
	}
}

// uploadPageImage is POST /api/admin/page-image. It answers the new image's id,
// the URL to put in Markdown and its size.
func uploadPageImage(svc pageImageService) gin.HandlerFunc {
	return func(c *gin.Context) {
		if tooBig(c) || !reserve(c, svc.ReserveImage, imageLimit) {
			return
		}
		img, name, ok := receiveImage(c, imageproc.PageImage)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), callTimeout)
		defer cancel()
		id, err := svc.StoreImage(ctx, name, img)
		if err != nil {
			fail(c, err)
			return
		}
		writeJSON(c, http.StatusOK, struct {
			ID     string `json:"id"`
			URL    string `json:"url"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		}{id, "/page-image/" + url.PathEscape(id), img.Width, img.Height})
	}
}
