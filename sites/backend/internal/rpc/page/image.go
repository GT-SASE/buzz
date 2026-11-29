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

// ReserveImageUpload counts one upload against the officer's limit and does
// nothing else. The web app calls it before it decodes anything, as the route
// took its token before sharp, so a refused officer costs no image work. It
// must come after the route's same-origin check: the call is the officer's own,
// and a cross-site request could otherwise spend their tokens.
func (s *Service) ReserveImageUpload(ctx context.Context, _ *connect.Request[buzzv1.PageServiceReserveImageUploadRequest]) (*connect.Response[buzzv1.PageServiceReserveImageUploadResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, imageKey(c.ID), ratelimit.PageImageUpload); err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.PageServiceReserveImageUploadResponse{}), nil
}

// UploadImage stores an image the web app has already re-encoded as WebP, the
// write half of POST /api/admin/page-image. It takes no token: ReserveImageUpload
// did, so an upload costs one. It trusts the caller for nothing the table does
// not also enforce: the size, the dimensions and the WebP header are checked,
// and the etag is computed here from the bytes.
func (s *Service) UploadImage(ctx context.Context, req *connect.Request[buzzv1.PageServiceUploadImageRequest]) (*connect.Response[buzzv1.PageServiceUploadImageResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	if err := checkImage(m.Data, m.Width, m.Height); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(m.Data)

	var id string
	err = s.inTx(ctx, func(q *buzz.Queries) (err error) {
		id, err = q.PageImageInsert(ctx, buzz.PageImageInsertParams{
			ByteSize:    int32(len(m.Data)), //nolint:gosec // at most imageMaxBytes
			Width:       m.Width,
			Height:      m.Height,
			Bytes:       base64.StdEncoding.EncodeToString(m.Data),
			Etag:        hex.EncodeToString(sum[:])[:32],
			CreatedById: pgText(c.ID),
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID:     c.ID,
			Action:      "page.upload_image",
			TargetType:  "page",
			TargetID:    id,
			TargetLabel: jstext.Prefix(m.FileName, imageNameMax),
			After:       map[string]any{"width": m.Width, "height": m.Height, "bytes": len(m.Data)},
		})
	})
	if db.IsUndefinedTable(err) {
		return nil, rpc.Refuse(connect.CodeUnavailable, "Image uploads are not ready yet.")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.PageServiceUploadImageResponse{Id: id}), nil
}

func checkImage(data []byte, width, height int32) error {
	refuse := func(message string) error { return rpc.Refuse(connect.CodeInvalidArgument, message) }
	switch {
	case len(data) == 0:
		return refuse("Choose an image to upload.")
	case len(data) > imageMaxBytes:
		return refuse("That image is too detailed to store. Try another.")
	case len(data) < 12 || !bytes.HasPrefix(data, []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")):
		return refuse("That image could not be read.")
	case height > imageMaxHeight:
		return refuse("That image is too tall. Crop it and try again.")
	case width < 1 || width > imageMaxWidth || height < 1:
		return refuse("That image's size is not allowed.")
	}
	return nil
}
