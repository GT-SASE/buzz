package page

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/imageproc"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// What the table's CHECKs allow, which PAGE_IMAGE_MAX_STORED_BYTES,
// PAGE_IMAGE_MAX_WIDTH and the route's height limit also name.
const (
	imageMaxBytes  = 1 << 20
	imageMaxWidth  = 1600
	imageMaxHeight = 10_000
	imageNameMax   = 120
)

// imageKey is the limiter key of an upload, the one the route used.
func imageKey(userID string) string { return "page-image:" + userID }

// ReserveImage counts one upload against the officer's limit and does nothing
// else. The route calls it before it decodes anything, as it took its token
// before sharp did, so a refused officer costs no image work. It must come after
// the route's same-origin check: the call is the officer's own, and a cross-site
// request could otherwise spend their tokens.
func (s *Service) ReserveImage(ctx context.Context) error {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return err
	}
	return s.limit.Assert(ctx, imageKey(c.ID), ratelimit.PageImageUpload)
}

// ReserveImageUpload is ReserveImage as an RPC.
func (s *Service) ReserveImageUpload(ctx context.Context, _ *connect.Request[buzzv1.PageServiceReserveImageUploadRequest]) (*connect.Response[buzzv1.PageServiceReserveImageUploadResponse], error) {
	if err := s.ReserveImage(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.PageServiceReserveImageUploadResponse{}), nil
}

// StoreImage stores an image internal/imageproc has re-encoded, and the
// page.upload_image audit row, in one transaction. It takes no token:
// ReserveImage did, so an upload costs one. It still holds the bytes to what the
// table's CHECKs allow (size and dimensions), and returns the new image's id.
func (s *Service) StoreImage(ctx context.Context, fileName string, img imageproc.Image) (string, error) {
	w, h := int32(img.Width), int32(img.Height) //nolint:gosec // G115: imageproc caps both at 10000.
	if err := checkImageSize(img.Bytes, w, h); err != nil {
		return "", err
	}
	return s.storeImage(ctx, fileName, img.ContentType, img.Bytes, w, h)
}

// UploadImage stores an image the web app has already re-encoded as WebP, the RPC
// twin of StoreImage. It takes no token: ReserveImageUpload did. It checks the
// size, the dimensions and the WebP header against what the table's CHECKs allow,
// and computes the etag from the bytes.
func (s *Service) UploadImage(ctx context.Context, req *connect.Request[buzzv1.PageServiceUploadImageRequest]) (*connect.Response[buzzv1.PageServiceUploadImageResponse], error) {
	m := req.Msg
	if err := checkImage(m.Data, m.Width, m.Height); err != nil {
		return nil, err
	}
	id, err := s.storeImage(ctx, m.FileName, "image/webp", m.Data, m.Width, m.Height)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.PageServiceUploadImageResponse{Id: id}), nil
}

func (s *Service) storeImage(ctx context.Context, fileName, contentType string, data []byte, width, height int32) (string, error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)

	var id string
	err = s.inTx(ctx, func(q *buzz.Queries) (err error) {
		id, err = q.PageImageInsert(ctx, buzz.PageImageInsertParams{
			ByteSize:    int32(len(data)), //nolint:gosec // at most imageMaxBytes
			Width:       width,
			Height:      height,
			Bytes:       base64.StdEncoding.EncodeToString(data),
			Etag:        hex.EncodeToString(sum[:])[:32],
			CreatedById: pgText(c.ID),
			ContentType: contentType,
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "page.upload_image",
			TargetType:  "page",
			TargetID:    id,
			TargetLabel: jstext.Prefix(fileName, imageNameMax),
			After:       map[string]any{"width": width, "height": height, "bytes": len(data)},
		})
	})
	if db.IsUndefinedTable(err) {
		return "", rpc.Refuse(connect.CodeUnavailable, "Image uploads are not ready yet.")
	}
	return id, err
}

// checkImage is checkImageSize for the RPC, whose bytes must also be a WebP file.
func checkImage(data []byte, width, height int32) error {
	if len(data) > 0 && len(data) <= imageMaxBytes &&
		(len(data) < 12 || !bytes.HasPrefix(data, []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP"))) {
		return rpc.Refuse(connect.CodeInvalidArgument, "That image could not be read.")
	}
	return checkImageSize(data, width, height)
}

// checkImageSize holds a stored image to the table's CHECKs.
func checkImageSize(data []byte, width, height int32) error {
	refuse := func(message string) error { return rpc.Refuse(connect.CodeInvalidArgument, message) }
	switch {
	case len(data) == 0:
		return refuse("Choose an image to upload.")
	case len(data) > imageMaxBytes:
		return refuse("That image is too detailed to store. Try another.")
	case height > imageMaxHeight:
		return refuse("That image is too tall. Crop it and try again.")
	case width < 1 || width > imageMaxWidth || height < 1:
		return refuse("That image's size is not allowed.")
	}
	return nil
}
