// Package imageproc re-encodes an uploaded image, the job sharp did in the web app: it
// reads a JPEG, PNG or WebP, turns it upright by its EXIF orientation, scales it, and
// writes a new file with no metadata (no GPS, no camera, no profile). What a caller
// stores and serves is never the uploaded file.
//
// The output is a JPEG, or a PNG for a page image that has real transparency. Only the
// standard library and golang.org/x/image are used, so it builds with CGO_ENABLED=0.
package imageproc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"

	_ "golang.org/x/image/webp" // registers the WebP decoder for image.Decode.
)

// The limits, each from the code this replaces (sites/web/src/lib/{image-upload,headshot,
// page-image}.ts and the route that checked the height) and from the table CHECKs.
const (
	// MaxUploadBytes is the largest file a caller may send in.
	MaxUploadBytes = 5 << 20
	// MaxInputPixels is the largest image, width times height, that is decoded: a small
	// file can claim far more pixels than it has bytes.
	MaxInputPixels = 40_000_000

	// HeadshotMaxBytes is what buzz_board_photo's size CHECK allows (204800).
	HeadshotMaxBytes = 200 << 10
	// PageImageMaxBytes is what buzz_page_image's size CHECK allows (1048576).
	PageImageMaxBytes = 1 << 20
	// PageImageMaxWidth and PageImageMaxHeight are what its dimension CHECK allows.
	PageImageMaxWidth  = 1600
	PageImageMaxHeight = 10_000

	headshotSize    = 400
	headshotQuality = 82
	pageQuality     = 80

	etagLength = 32
)

// Why an upload was turned down. Each maps to the sentence the web app showed:
// ErrEmpty "The file is empty.", ErrTooLarge "<Photos|Images> must be 5 MB or smaller.",
// ErrUnsupportedType "Upload a JPEG, PNG or WebP image.", ErrUnreadable "That image could
// not be read.", ErrTooDetailed "That image is too detailed to store. Try another.",
// ErrTooTall "That image is too tall. Crop it and try again."
var (
	ErrEmpty           = errors.New("the file is empty")
	ErrTooLarge        = errors.New("the file is over the upload limit")
	ErrUnsupportedType = errors.New("not a JPEG, PNG or WebP image")
	ErrUnreadable      = errors.New("the image could not be read")
	ErrTooDetailed     = errors.New("the image is too detailed to store")
	ErrTooTall         = errors.New("the image is too tall")
)

// Image is a re-encoded upload, ready to store.
type Image struct {
	Bytes       []byte
	ContentType string // "image/jpeg" or "image/png"
	Width       int
	Height      int
	// ETag is the first 32 hex digits of the SHA-256 of Bytes, which versions the
	// image's public URL.
	ETag string
}

// Headshot is a board photo: a 400 by 400 JPEG, cropped to fill the square (and scaled
// up when the upload is smaller), q82, at most 200 KB. Transparency is flattened onto
// white. It waits for a free place until ctx is done, and returns ctx's error then.
func Headshot(ctx context.Context, b []byte) (Image, error) {
	return process(ctx, b, spec{
		quality:  headshotQuality,
		maxBytes: HeadshotMaxBytes,
		plan:     headshotPlan,
	})
}

// PageImage is an image for a page: at most 1600 px wide (never scaled up) and 10000 px
// tall, at most 1 MB. It is a JPEG at q80, or a PNG when the image has real transparency.
// It waits for a free place until ctx is done, and returns ctx's error then.
func PageImage(ctx context.Context, b []byte) (Image, error) {
	return process(ctx, b, spec{
		quality:    pageQuality,
		maxBytes:   PageImageMaxBytes,
		plan:       pagePlan,
		keepAlpha:  true,
		tallestOut: PageImageMaxHeight,
	})
}

// spec is what Headshot and PageImage differ in.
type spec struct {
	quality  int
	maxBytes int
	// plan takes the size of the upright image and returns the part of it to keep and the
	// size to scale that part to.
	plan func(w, h int) (crop image.Rectangle, outW, outH int)
	// keepAlpha writes a PNG for an image with transparency, instead of flattening it.
	keepAlpha bool
	// tallestOut refuses an output taller than this, before the image is decoded.
	tallestOut int
}

func headshotPlan(w, h int) (image.Rectangle, int, int) {
	crop := image.Rect(0, 0, w, h)
	switch {
	case w > h:
		x := (w - h) / 2
		crop = image.Rect(x, 0, x+h, h)
	case h > w:
		// sharp's "attention" crop has no standard-library twin. A portrait keeps its upper
		// part, where the face is: the window's centre sits a third of the way down.
		y := min(max(h/3-w/2, 0), h-w)
		crop = image.Rect(0, y, w, y+w)
	}
	return crop, headshotSize, headshotSize
}

func pagePlan(w, h int) (image.Rectangle, int, int) {
	outW := min(w, PageImageMaxWidth)
	outH := max((h*outW+w/2)/w, 1)
	return image.Rect(0, 0, w, h), outW, outH
}

func process(ctx context.Context, b []byte, s spec) (Image, error) {
	if len(b) == 0 {
		return Image{}, ErrEmpty
	}
	if len(b) > MaxUploadBytes {
		return Image{}, ErrTooLarge
	}
	kind := sniff(b)
	if kind == "" {
		return Image{}, ErrUnsupportedType
	}
	if kind == "webp" {
		b = webpStill(b)
	}
	if kind == "jpeg" && jpegScans(b) > maxJPEGScans {
		return Image{}, fmt.Errorf("%w: more than %d scans", ErrUnreadable, maxJPEGScans)
	}

	// The header alone tells the size, so a file that claims more than the caps is refused
	// before any pixel is decoded.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return Image{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > MaxInputPixels {
		return Image{}, fmt.Errorf("%w: %d by %d pixels is over the %d pixel limit", ErrUnreadable, cfg.Width, cfg.Height, MaxInputPixels)
	}
	orientation, jpegBytesPerPixel := 1, 0.0
	if kind == "jpeg" {
		orientation, jpegBytesPerPixel = jpegInfo(b)
	}
	if need := float64(cfg.Width) * float64(cfg.Height) * decodeBytesPerPixel(kind, b, cfg, jpegBytesPerPixel); need > maxDecodeBytes {
		return Image{}, fmt.Errorf("%w: %d by %d pixels need about %d MB to decode, over the %d MB limit", ErrUnreadable, cfg.Width, cfg.Height, int64(need)>>20, maxDecodeBytes>>20)
	}

	// The plan is made on the upright image, which is the stored one turned on its side
	// for orientations 5 to 8.
	uprightW, uprightH := cfg.Width, cfg.Height
	if orientation >= 5 {
		uprightW, uprightH = uprightH, uprightW
	}
	crop, outW, outH := s.plan(uprightW, uprightH)
	if s.tallestOut > 0 && outH > s.tallestOut {
		return Image{}, ErrTooTall
	}

	// At most maxConcurrent images are in memory at once; a caller that is gone stops waiting.
	// The check first, because a select with a free place and a done context picks either.
	if err := ctx.Err(); err != nil {
		return Image{}, err
	}
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return Image{}, ctx.Err()
	}
	defer func() { <-slots }()
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return Image{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	if src.Bounds().Dx() != cfg.Width || src.Bounds().Dy() != cfg.Height {
		return Image{}, fmt.Errorf("%w: the header and the pixels disagree on the size", ErrUnreadable)
	}

	// Scale the part to keep straight from the stored pixels, then turn the small result
	// upright: the full-size image is never copied.
	from := sourceRect(orientation, crop, cfg.Width, cfg.Height).Add(src.Bounds().Min)
	storedW, storedH := outW, outH
	if orientation >= 5 {
		storedW, storedH = outH, outW
	}
	scaled := image.NewRGBA(image.Rect(0, 0, storedW, storedH))
	scale(scaled, src, from, scaleTempBudget)
	out := upright(scaled, orientation)

	contentType := "image/jpeg"
	if !out.Opaque() {
		if s.keepAlpha {
			contentType = "image/png"
		} else {
			flattenOnWhite(out)
		}
	}
	// The writer refuses past the cap, so an image that will not fit stops being encoded as
	// soon as it is known.
	buf := capped{max: s.maxBytes}
	if contentType == "image/png" {
		err = (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&buf, out)
	} else {
		err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: s.quality})
	}
	if errors.Is(err, errOverCap) {
		return Image{}, ErrTooDetailed
	}
	if err != nil {
		return Image{}, fmt.Errorf("encode %s: %w", contentType, err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return Image{
		Bytes:       buf.Bytes(),
		ContentType: contentType,
		Width:       out.Rect.Dx(),
		Height:      out.Rect.Dy(),
		ETag:        hex.EncodeToString(sum[:])[:etagLength],
	}, nil
}

// sniff is the type a file really is, from its first bytes: "jpeg", "png", "webp", or ""
// for anything else. The declared type and the file name are never consulted.
func sniff(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		return "jpeg"
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

var errOverCap = errors.New("over the size cap")

// capped is a buffer that stops taking bytes at max.
type capped struct {
	bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if c.Len()+len(p) > c.max {
		return 0, errOverCap
	}
	return c.Buffer.Write(p)
}

// flattenOnWhite composites an image over white, in place. The pixels are alpha
// premultiplied, so a pixel's colour plus what the alpha lets through of white is the result.
func flattenOnWhite(img *image.RGBA) {
	for i := 0; i < len(img.Pix); i += 4 {
		gap := 255 - img.Pix[i+3]
		img.Pix[i] += gap
		img.Pix[i+1] += gap
		img.Pix[i+2] += gap
		img.Pix[i+3] = 255
	}
}
