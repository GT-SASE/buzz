package imageproc_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/image/webp"

	"github.com/GT-SASE/buzz/sites/backend/internal/imageproc"
)

// The WebP fixtures in testdata are real encoder output (Pillow 12, libwebp): photo.webp is
// a lossy 96x64 with red, green, blue and yellow quadrants; alpha.webp a lossless 64x48
// whose right half is transparent; animated.webp two lossy 48x32 frames, red then blue;
// animated_alpha.webp the same with the top right quarter of the first frame transparent
// (a lossy frame with an ALPH chunk). progressive.jpg, cmyk.jpg and phone_orientation6.jpg
// are 160x96 JPEGs from Pillow's encoder (libjpeg), the last with EXIF orientation 6, a
// camera make and model and a GPS directory. Everything else is made here.

type rgb struct{ r, g, b uint8 }

var (
	red    = rgb{255, 0, 0}
	green  = rgb{0, 255, 0}
	blue   = rgb{0, 0, 255}
	yellow = rgb{255, 255, 0}
	white  = rgb{255, 255, 255}
)

func (c rgb) nrgba() color.NRGBA { return color.NRGBA{c.r, c.g, c.b, 255} }

// near says whether a pixel is the colour, give or take what JPEG does to an edge.
func near(c color.Color, want rgb) bool {
	r, g, b, _ := c.RGBA()
	d := func(got uint32, w uint8) int { return int(got>>8) - int(w) }
	abs := func(n int) int { return max(n, -n) }
	return abs(d(r, want.r)) < 70 && abs(d(g, want.g)) < 70 && abs(d(b, want.b)) < 70
}

func expectColor(t *testing.T, img image.Image, x, y int, want rgb, where string) {
	t.Helper()
	if got := img.At(x, y); !near(got, want) {
		r, g, b, a := got.RGBA()
		t.Errorf("%s: pixel (%d,%d) is rgba(%d,%d,%d,%d), want about %v", where, x, y, r>>8, g>>8, b>>8, a>>8, want)
	}
}

// quadrants is w by h with red top left, green top right, blue bottom left and yellow
// bottom right.
func quadrants(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := [2][2]rgb{{red, green}, {blue, yellow}}[y*2/h][x*2/w]
			img.SetNRGBA(x, y, c.nrgba())
		}
	}
	return img
}

// bands is w by h in three equal bands, red, green and blue, top to bottom, or left to
// right when wide is set.
func bands(w, h int, wide bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			i := y * 3 / h
			if wide {
				i = x * 3 / w
			}
			img.SetNRGBA(x, y, []rgb{red, green, blue}[i].nrgba())
		}
	}
	return img
}

func solid(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:], []byte{c.R, c.G, c.B, c.A})
	}
	return img
}

func encodeJPEG(t testing.TB, img image.Image, quality int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodePNG(t testing.TB, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// segment is a JPEG marker segment.
func segment(marker byte, payload []byte) []byte {
	out := binary.BigEndian.AppendUint16([]byte{0xff, marker}, uint16(len(payload)+2)) //nolint:gosec // G115: a few bytes.
	return append(out, payload...)
}

// exifSegment is an APP1 segment with a TIFF block holding the orientation tag, and
// text after it that stands in for GPS and camera tags.
func exifSegment(orientation int, order endian, trailing string) []byte {
	tiff := []byte("MM")
	if order == binary.LittleEndian {
		tiff = []byte("II")
	}
	tiff = order.AppendUint16(tiff, 42)
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 1) // one entry
	tiff = order.AppendUint16(tiff, 0x0112)
	tiff = order.AppendUint16(tiff, 3) // SHORT
	tiff = order.AppendUint32(tiff, 1)
	tiff = order.AppendUint16(tiff, uint16(orientation)) //nolint:gosec // G115: 0 to 9.
	tiff = order.AppendUint16(tiff, 0)
	tiff = order.AppendUint32(tiff, 0) // no next directory
	tiff = append(tiff, trailing...)
	return segment(0xe1, append([]byte("Exif\x00\x00"), tiff...))
}

// withSegments puts segments right after the SOI of a JPEG.
func withSegments(jpg []byte, segments ...[]byte) []byte {
	out := append([]byte{}, jpg[:2]...)
	for _, s := range segments {
		out = append(out, s...)
	}
	return append(out, jpg[2:]...)
}

// markersBeforeScan are the markers of a JPEG up to its first scan.
func markersBeforeScan(t *testing.T, b []byte) []byte {
	t.Helper()
	var markers []byte
	for i := 2; i+4 <= len(b); {
		if b[i] != 0xff {
			t.Fatalf("no marker at byte %d", i)
		}
		markers = append(markers, b[i+1])
		if b[i+1] == 0xda {
			return markers
		}
		i += 2 + int(b[i+2])<<8 + int(b[i+3])
	}
	t.Fatal("no scan in the JPEG")
	return nil
}

func pngChunk(kind string, data []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(data))) //nolint:gosec // G115: a few bytes.
	out = append(out, kind...)
	out = append(out, data...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(append([]byte(kind), data...)))
}

// pngChunkTypes are the chunk types of a PNG, in order.
func pngChunkTypes(t *testing.T, b []byte) []string {
	t.Helper()
	var types []string
	for i := 8; i+8 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[i:]))
		types = append(types, string(b[i+4:i+8]))
		i += 12 + n
	}
	return types
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func decodeJPEG(t *testing.T, img imageproc.Image) image.Image {
	t.Helper()
	if img.ContentType != "image/jpeg" {
		t.Fatalf("content type %q, want image/jpeg", img.ContentType)
	}
	if !bytes.HasPrefix(img.Bytes, []byte{0xff, 0xd8, 0xff}) {
		t.Fatalf("bytes start % x, want the JPEG magic", img.Bytes[:min(4, len(img.Bytes))])
	}
	out, err := jpeg.Decode(bytes.NewReader(img.Bytes))
	if err != nil {
		t.Fatal(err)
	}
	checkSize(t, img, out)
	return out
}

func decodePNG(t *testing.T, img imageproc.Image) image.Image {
	t.Helper()
	if img.ContentType != "image/png" {
		t.Fatalf("content type %q, want image/png", img.ContentType)
	}
	if !bytes.HasPrefix(img.Bytes, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("bytes start % x, want the PNG magic", img.Bytes[:min(8, len(img.Bytes))])
	}
	out, err := png.Decode(bytes.NewReader(img.Bytes))
	if err != nil {
		t.Fatal(err)
	}
	checkSize(t, img, out)
	return out
}

// checkSize holds Width and Height to the pixels of the bytes.
func checkSize(t *testing.T, img imageproc.Image, decoded image.Image) {
	t.Helper()
	if b := decoded.Bounds(); b.Dx() != img.Width || b.Dy() != img.Height {
		t.Errorf("the bytes are %dx%d, Image says %dx%d", b.Dx(), b.Dy(), img.Width, img.Height)
	}
}

func mustPageImage(t *testing.T, b []byte) imageproc.Image {
	t.Helper()
	img, err := imageproc.PageImage(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func mustHeadshot(t *testing.T, b []byte) imageproc.Image {
	t.Helper()
	img, err := imageproc.Headshot(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// The corners of the upright image, top left, top right, bottom left, bottom right, that
// each EXIF orientation shows for a source with red, green, blue and yellow in those
// places. From the EXIF table: 2 mirrors, 3 turns 180, 4 flips, 5 mirrors and turns 270
// clockwise, 6 turns 90 clockwise, 7 mirrors and turns 90 clockwise, 8 turns 270.
var upright = map[int][4]rgb{
	1: {red, green, blue, yellow},
	2: {green, red, yellow, blue},
	3: {yellow, blue, green, red},
	4: {blue, yellow, red, green},
	5: {red, blue, green, yellow},
	6: {blue, red, yellow, green},
	7: {yellow, green, blue, red},
	8: {green, yellow, red, blue},
}

func TestPageImageAppliesEveryOrientation(t *testing.T) {
	for orientation, want := range upright {
		for _, order := range []endian{binary.BigEndian, binary.LittleEndian} {
			t.Run(order.String()+strconv.Itoa(orientation), func(t *testing.T) {
				// 64x32 is landscape as stored; 5 to 8 stand it up.
				src := withSegments(encodeJPEG(t, quadrants(64, 32), 100), exifSegment(orientation, order, ""))
				out := mustPageImage(t, src)
				w, h := 64, 32
				if orientation >= 5 {
					w, h = 32, 64
				}
				if out.Width != w || out.Height != h {
					t.Fatalf("size %dx%d, want %dx%d", out.Width, out.Height, w, h)
				}
				img := decodeJPEG(t, out)
				expectColor(t, img, w/4, h/4, want[0], "top left")
				expectColor(t, img, 3*w/4, h/4, want[1], "top right")
				expectColor(t, img, w/4, 3*h/4, want[2], "bottom left")
				expectColor(t, img, 3*w/4, 3*h/4, want[3], "bottom right")
			})
		}
	}
}

func TestOrientationOutOfRangeAndMalformedExifAreIgnored(t *testing.T) {
	jpg := encodeJPEG(t, quadrants(64, 32), 100)
	exif := exifSegment(6, binary.BigEndian, "")
	cases := map[string][]byte{
		"orientation 0":     withSegments(jpg, exifSegment(0, binary.BigEndian, "")),
		"orientation 9":     withSegments(jpg, exifSegment(9, binary.BigEndian, "")),
		"no EXIF":           jpg,
		"XMP is not EXIF":   withSegments(jpg, segment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta/>"))),
		"a cut IFD":         withSegments(jpg, segment(0xe1, []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x05"))),
		"an offset past it": withSegments(jpg, segment(0xe1, []byte("Exif\x00\x00MM\x00\x2a\xff\xff\xff\xff"))),
		"a bad TIFF magic":  withSegments(jpg, segment(0xe1, append([]byte("Exif\x00\x00MM\x00\x2b"), exif[14:]...))),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			out := mustPageImage(t, src)
			if out.Width != 64 || out.Height != 32 {
				t.Errorf("size %dx%d, want it left as stored, 64x32", out.Width, out.Height)
			}
		})
	}
}

func TestExifAfterAnXMPSegmentIsFound(t *testing.T) {
	xmp := segment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta/>"))
	src := withSegments(encodeJPEG(t, quadrants(64, 32), 100), xmp, exifSegment(6, binary.BigEndian, ""))
	if out := mustPageImage(t, src); out.Width != 32 || out.Height != 64 {
		t.Errorf("size %dx%d, want 32x64", out.Width, out.Height)
	}
}

// bandsStoredFor is the bands image as a source that orientation turns into it: what a
// phone would have stored. It is built with flips and quarter turns, the way the EXIF
// table describes each orientation, not with the code under test.
func bandsStoredFor(orientation int, upright *image.NRGBA) *image.NRGBA {
	flip := func(in *image.NRGBA) *image.NRGBA {
		b := in.Bounds()
		out := image.NewNRGBA(b)
		for y := range b.Dy() {
			for x := range b.Dx() {
				out.SetNRGBA(x, y, in.NRGBAAt(b.Dx()-1-x, y))
			}
		}
		return out
	}
	clockwise := func(in *image.NRGBA) *image.NRGBA {
		b := in.Bounds()
		out := image.NewNRGBA(image.Rect(0, 0, b.Dy(), b.Dx()))
		for y := range b.Dx() {
			for x := range b.Dy() {
				out.SetNRGBA(x, y, in.NRGBAAt(y, b.Dy()-1-x))
			}
		}
		return out
	}
	counter := func(in *image.NRGBA) *image.NRGBA { return clockwise(clockwise(clockwise(in))) }
	switch orientation {
	case 2:
		return flip(upright)
	case 3:
		return clockwise(clockwise(upright))
	case 4: // a vertical flip is a half turn and a mirror
		return flip(clockwise(clockwise(upright)))
	case 5: // shown as mirror, then 270 clockwise
		return flip(clockwise(upright))
	case 6:
		return counter(upright)
	case 7: // shown as mirror, then 90 clockwise
		return flip(counter(upright))
	case 8:
		return clockwise(upright)
	}
	return upright
}

func TestHeadshotCropsToTheSquareAndKeepsTheUpperPart(t *testing.T) {
	// A portrait, 100x300, in red, green and blue bands of 100. The 100 px window sits
	// with its centre a third of the way down, rows 50 to 150: red, then green.
	for orientation := 1; orientation <= 8; orientation++ {
		t.Run("portrait orientation "+strconv.Itoa(orientation), func(t *testing.T) {
			src := withSegments(encodeJPEG(t, bandsStoredFor(orientation, bands(100, 300, false)), 100), exifSegment(orientation, binary.BigEndian, ""))
			out := mustHeadshot(t, src)
			if out.Width != 400 || out.Height != 400 {
				t.Fatalf("size %dx%d, want 400x400", out.Width, out.Height)
			}
			img := decodeJPEG(t, out)
			for _, x := range []int{40, 200, 360} {
				expectColor(t, img, x, 100, red, "upper half")
				expectColor(t, img, x, 300, green, "lower half")
			}
		})
	}

	t.Run("landscape is centred", func(t *testing.T) {
		// 300x100 in bands of 100 across: the square is the middle one.
		out := mustHeadshot(t, encodeJPEG(t, bands(300, 100, true), 100))
		img := decodeJPEG(t, out)
		for _, p := range [][2]int{{20, 20}, {200, 200}, {380, 380}, {20, 380}} {
			expectColor(t, img, p[0], p[1], green, "the middle band")
		}
	})

	t.Run("a tall thin image does not leave the picture", func(t *testing.T) {
		out := mustHeadshot(t, encodeJPEG(t, bands(16, 480, false), 100))
		img := decodeJPEG(t, out)
		// 16x480: the window is rows 80 to 96 of every 160... its centre is row 160, so rows 152 to 168: green and red.
		expectColor(t, img, 200, 10, red, "top")
		expectColor(t, img, 200, 390, green, "bottom")
	})
}

func TestHeadshotIsAlwaysA400SquareJPEG(t *testing.T) {
	for name, src := range map[string]image.Image{
		"larger":      solid(800, 600, color.NRGBA{10, 120, 200, 255}),
		"smaller":     solid(100, 50, color.NRGBA{10, 120, 200, 255}),
		"one pixel":   solid(1, 1, color.NRGBA{10, 120, 200, 255}),
		"exactly 400": solid(400, 400, color.NRGBA{10, 120, 200, 255}),
	} {
		t.Run(name, func(t *testing.T) {
			out := mustHeadshot(t, encodePNG(t, src))
			if out.Width != 400 || out.Height != 400 {
				t.Errorf("size %dx%d, want 400x400", out.Width, out.Height)
			}
			expectColor(t, decodeJPEG(t, out), 200, 200, rgb{10, 120, 200}, "centre")
		})
	}
}

func TestPageImageScalesDownAndNeverUp(t *testing.T) {
	for _, tc := range []struct{ w, h, wantW, wantH int }{
		{2400, 1200, 1600, 800},
		{1600, 900, 1600, 900},
		{1601, 1000, 1600, 999},
		{800, 600, 800, 600},
		{1, 1, 1, 1},
		{3200, 1, 1600, 1}, // a height never reaches 0
	} {
		out := mustPageImage(t, encodePNG(t, solid(tc.w, tc.h, color.NRGBA{200, 50, 50, 255})))
		if out.Width != tc.wantW || out.Height != tc.wantH {
			t.Errorf("%dx%d came out %dx%d, want %dx%d", tc.w, tc.h, out.Width, out.Height, tc.wantW, tc.wantH)
		}
		expectColor(t, decodeJPEG(t, out), out.Width/2, out.Height/2, rgb{200, 50, 50}, "centre")
	}
}

func TestPageImageHeightLimit(t *testing.T) {
	if _, err := imageproc.PageImage(t.Context(), encodePNG(t, solid(1, 10_000, color.NRGBA{A: 255}))); err != nil {
		t.Errorf("1x10000: %v", err)
	}
	if _, err := imageproc.PageImage(t.Context(), encodePNG(t, solid(1, 10_001, color.NRGBA{A: 255}))); !errors.Is(err, imageproc.ErrTooTall) {
		t.Errorf("1x10001: %v, want ErrTooTall", err)
	}
	// The height that counts is the stored one: 1700x10700 scales to 1600x10071.
	tall := image.NewGray(image.Rect(0, 0, 1700, 10_700))
	if _, err := imageproc.PageImage(t.Context(), encodePNG(t, tall)); !errors.Is(err, imageproc.ErrTooTall) {
		t.Errorf("1700x10700: %v, want ErrTooTall", err)
	}
	// The headshot has no height rule: a tall photo is cropped.
	if _, err := imageproc.Headshot(t.Context(), encodePNG(t, tall)); err != nil {
		t.Errorf("headshot of 1700x10700: %v", err)
	}
}

func TestTransparency(t *testing.T) {
	half := solid(64, 48, color.NRGBA{200, 30, 30, 255})
	for y := range 48 {
		for x := 32; x < 64; x++ {
			half.SetNRGBA(x, y, color.NRGBA{})
		}
	}

	t.Run("a page image keeps it as a PNG", func(t *testing.T) {
		out := mustPageImage(t, encodePNG(t, half))
		img := decodePNG(t, out)
		if out.Width != 64 || out.Height != 48 {
			t.Errorf("size %dx%d, want 64x48", out.Width, out.Height)
		}
		if _, _, _, a := img.At(48, 24).RGBA(); a != 0 {
			t.Errorf("the transparent half has alpha %d", a)
		}
		expectColor(t, img, 16, 24, rgb{200, 30, 30}, "the opaque half")
	})
	t.Run("a headshot is flattened onto white", func(t *testing.T) {
		img := decodeJPEG(t, mustHeadshot(t, encodePNG(t, half)))
		expectColor(t, img, 300, 200, white, "the transparent half")
		expectColor(t, img, 100, 200, rgb{200, 30, 30}, "the opaque half")
	})
	t.Run("a PNG that is opaque everywhere is a JPEG", func(t *testing.T) {
		for name, src := range map[string]image.Image{
			"NRGBA with alpha 255": solid(40, 40, color.NRGBA{9, 99, 199, 255}),
			"RGBA": func() image.Image {
				m := image.NewRGBA(image.Rect(0, 0, 40, 40))
				copy(m.Pix, bytes.Repeat([]byte{9, 99, 199, 255}, 1600))
				return m
			}(),
			"gray": image.NewGray(image.Rect(0, 0, 40, 40)),
		} {
			out := mustPageImage(t, encodePNG(t, src))
			if out.ContentType != "image/jpeg" {
				t.Errorf("%s: %s, want image/jpeg", name, out.ContentType)
			}
		}
	})
	t.Run("a faint alpha still counts", func(t *testing.T) {
		src := solid(40, 40, color.NRGBA{9, 99, 199, 255})
		src.SetNRGBA(20, 20, color.NRGBA{9, 99, 199, 200})
		if out := mustPageImage(t, encodePNG(t, src)); out.ContentType != "image/png" {
			t.Errorf("%s, want image/png", out.ContentType)
		}
	})
}

func TestWebP(t *testing.T) {
	t.Run("a lossy still", func(t *testing.T) {
		for name, out := range map[string]imageproc.Image{
			"page":     mustPageImage(t, fixture(t, "photo.webp")),
			"headshot": mustHeadshot(t, fixture(t, "photo.webp")),
		} {
			img := decodeJPEG(t, out)
			w, h := out.Width, out.Height
			if name == "page" && (w != 96 || h != 64) {
				t.Errorf("page image is %dx%d, want 96x64", w, h)
			}
			if name == "headshot" && (w != 400 || h != 400) {
				t.Errorf("headshot is %dx%d, want 400x400", w, h)
			}
			if name == "page" {
				expectColor(t, img, w/4, h/4, red, "top left")
				expectColor(t, img, 3*w/4, 3*h/4, yellow, "bottom right")
			}
		}
	})
	t.Run("a lossless one with transparency", func(t *testing.T) {
		img := decodePNG(t, mustPageImage(t, fixture(t, "alpha.webp")))
		if _, _, _, a := img.At(48, 12).RGBA(); a != 0 {
			t.Errorf("the transparent quadrant has alpha %d", a)
		}
		expectColor(t, img, 16, 12, red, "the opaque quadrant")
	})
	t.Run("an animation is cut to its first frame", func(t *testing.T) {
		if _, err := webp.Decode(bytes.NewReader(fixture(t, "animated.webp"))); err == nil {
			t.Fatal("the decoder reads the animated fixture itself, so the test proves nothing")
		}
		out := mustPageImage(t, fixture(t, "animated.webp"))
		if out.Width != 48 || out.Height != 32 {
			t.Errorf("size %dx%d, want 48x32", out.Width, out.Height)
		}
		expectColor(t, decodeJPEG(t, out), 24, 16, red, "the first frame, not the second (blue)")
		expectColor(t, decodeJPEG(t, mustHeadshot(t, fixture(t, "animated.webp"))), 200, 200, red, "headshot")
	})
	t.Run("an animation with transparency", func(t *testing.T) {
		img := decodePNG(t, mustPageImage(t, fixture(t, "animated_alpha.webp")))
		if _, _, _, a := img.At(36, 8).RGBA(); a != 0 {
			t.Errorf("the transparent quarter has alpha %d", a)
		}
		expectColor(t, img, 10, 16, red, "the first frame, not the second (blue)")
		expectColor(t, img, 36, 24, red, "the opaque quarter")
	})
}

func TestRefusals(t *testing.T) {
	jpg := encodeJPEG(t, solid(40, 40, color.NRGBA{A: 255}), 90)
	pngBytes := encodePNG(t, solid(40, 40, color.NRGBA{A: 255}))
	webpBytes := fixture(t, "photo.webp")

	for _, tc := range []struct {
		name string
		in   []byte
		want error
	}{
		{"nothing", nil, imageproc.ErrEmpty},
		{"empty", []byte{}, imageproc.ErrEmpty},
		{"over 5 MB", append(append([]byte{}, jpg...), make([]byte, imageproc.MaxUploadBytes)...), imageproc.ErrTooLarge},
		// The limit is on the file: a file of exactly 5 MB gets as far as being read.
		{"exactly 5 MB", append(append([]byte{}, jpg...), make([]byte, imageproc.MaxUploadBytes-len(jpg))...), nil},
		{"text", []byte("hello, this is not an image"), imageproc.ErrUnsupportedType},
		{"GIF", []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), imageproc.ErrUnsupportedType},
		{"SVG", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), imageproc.ErrUnsupportedType},
		{"a RIFF file that is not WebP", []byte("RIFF\x24\x00\x00\x00WAVEfmt "), imageproc.ErrUnsupportedType},
		{"a truncated JPEG", jpg[:len(jpg)/2], imageproc.ErrUnreadable},
		{"a JPEG with only its magic", []byte{0xff, 0xd8, 0xff}, imageproc.ErrUnreadable},
		{"a truncated PNG", pngBytes[:len(pngBytes)/2], imageproc.ErrUnreadable},
		{"a PNG with only its magic", []byte("\x89PNG\r\n\x1a\n"), imageproc.ErrUnreadable},
		{"a truncated WebP", webpBytes[:len(webpBytes)/2], imageproc.ErrUnreadable},
		{"a WebP with only its magic", []byte("RIFF\x04\x00\x00\x00WEBP"), imageproc.ErrUnreadable},
		{"an animated WebP cut short", fixture(t, "animated.webp")[:100], imageproc.ErrUnreadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, process := range map[string]func(context.Context, []byte) (imageproc.Image, error){"Headshot": imageproc.Headshot, "PageImage": imageproc.PageImage} {
				out, err := process(t.Context(), tc.in)
				if tc.name == "exactly 5 MB" {
					// A JPEG followed by 5 MB of zeros is a valid JPEG with trailing bytes.
					if err != nil {
						t.Errorf("%s: %v", name, err)
					}
					continue
				}
				if !errors.Is(err, tc.want) {
					t.Errorf("%s: error %v, want %v", name, err, tc.want)
				}
				if out.Bytes != nil || out.ETag != "" {
					t.Errorf("%s: an error came with an image: %+v", name, out)
				}
			}
		})
	}
}

// ihdr is a PNG that is only its header: the size, 8 or 16 bits of RGBA, and the
// interlace method (0 none, 1 Adam7).
func ihdr(w, h uint32, depth, interlace byte) []byte {
	return ihdrOf(w, h, depth, 6, interlace)
}

// ihdrOf is ihdr with the colour type (0 grey, 2 RGB, 6 RGBA) and the chunks that follow
// the header, before the end of the file (a tRNS, say).
func ihdrOf(w, h uint32, depth, colorType, interlace byte, chunks ...[]byte) []byte {
	data := binary.BigEndian.AppendUint32(nil, w)
	data = binary.BigEndian.AppendUint32(data, h)
	data = append(data, depth, colorType, 0, 0, interlace)
	out := append([]byte("\x89PNG\r\n\x1a\n"), pngChunk("IHDR", data)...)
	for _, c := range chunks {
		out = append(out, c...)
	}
	return append(out, pngChunk("IEND", nil)...)
}

// rgbJPEG is a frame header of three full-size components that the decoder takes for RGB:
// no JFIF segment, and either the ids R, G, B or an Adobe segment with transform 0.
func rgbJPEG(marker byte, w, h uint16, ids string, adobe bool, sampling ...byte) []byte {
	payload := binary.BigEndian.AppendUint16([]byte{8}, h)
	payload = binary.BigEndian.AppendUint16(payload, w)
	payload = append(payload, byte(len(sampling))) //nolint:gosec // G115: a few components.
	for i, s := range sampling {
		payload = append(payload, ids[i], s, 0)
	}
	out := []byte{0xff, 0xd8}
	if adobe {
		out = append(out, segment(0xee, []byte("Adobe\x00\x64\x00\x00\x00\x00\x00"))...)
	}
	out = append(out, segment(marker, payload)...)
	// Without a JFIF segment DecodeConfig reads on to the scan, so there is one.
	return append(out, segment(0xda, []byte{1, 1, 0, 0, 63, 0})...)
}

// sofOnly is a JPEG that is only a JFIF segment and a frame header (SOF marker 0xc0 for
// baseline, 0xc2 for progressive), with one component per sampling byte given (0x11 is
// full size, 0x22 is twice the size in each direction).
func sofOnly(marker byte, w, h uint16, sampling ...byte) []byte {
	payload := binary.BigEndian.AppendUint16([]byte{8}, h)
	payload = binary.BigEndian.AppendUint16(payload, w)
	payload = append(payload, byte(len(sampling))) //nolint:gosec // G115: a few components.
	for i, s := range sampling {
		payload = append(payload, byte(i+1), s, 0) //nolint:gosec // G115: a few components.
	}
	jfif := segment(0xe0, []byte{'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0})
	return append(append([]byte{0xff, 0xd8}, jfif...), segment(marker, payload)...)
}

// vp8x is a WebP that is only its VP8X header, with a canvas of the size.
func vp8x(w, h uint32) []byte { return vp8xWith(w, h, 0) }

// vp8xWith is vp8x with the flags byte and the chunks that follow the header, each as
// the chunk's type and its payload (a VP8L body, an ALPH chunk).
func vp8xWith(w, h uint32, flags byte, chunks ...[2]string) []byte {
	body := []byte("WEBPVP8X\x0a\x00\x00\x00")
	body = append(body, flags, 0, 0, 0)
	body = append(body, binary.LittleEndian.AppendUint32(nil, w-1)[:3]...) // 24 bit, little endian
	body = append(body, binary.LittleEndian.AppendUint32(nil, h-1)[:3]...)
	for _, c := range chunks {
		body = append(body, c[0]...)
		body = binary.LittleEndian.AppendUint32(body, uint32(len(c[1]))) //nolint:gosec // G115: a few bytes.
		body = append(body, c[1]...)
		if len(c[1])%2 == 1 {
			body = append(body, 0)
		}
	}
	return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...) //nolint:gosec // G115: 22.
}

const (
	baseline    = 0xc0
	progressive = 0xc2
	yuv420      = 0x22 // for the first component; the others are 0x11
)

// A header can claim more pixels than the file has bytes. These files are a few dozen
// bytes long and are refused from the header, by the pixel limit and not by running into
// the end of the data.
func TestHeaderClaimingTooManyPixelsIsRefusedBeforeDecoding(t *testing.T) {
	png8 := func(w, h uint32) []byte { return ihdr(w, h, 8, 0) }
	jpeg420 := func(w, h uint16) []byte { return sofOnly(baseline, w, h, yuv420, 0x11, 0x11) }
	for name, src := range map[string][]byte{
		"PNG 50000x50000":        png8(50_000, 50_000),
		"PNG 40001x1000":         png8(40_001, 1000),
		"PNG 1x40000001":         png8(1, 40_000_001),
		"JPEG 50000x50000":       jpeg420(50_000, 50_000),
		"JPEG 40001x1000":        jpeg420(40_001, 1000),
		"WebP canvas 16384x8192": vp8x(16_384, 8_192),
	} {
		t.Run(name, func(t *testing.T) {
			for _, process := range []func(context.Context, []byte) (imageproc.Image, error){imageproc.Headshot, imageproc.PageImage} {
				_, err := process(t.Context(), src)
				if !errors.Is(err, imageproc.ErrUnreadable) || !strings.Contains(err.Error(), "pixel limit") {
					t.Errorf("error %v, want ErrUnreadable from the pixel limit", err)
				}
			}
		})
	}

	// 40000x1000 is exactly the limit: past the header check, then the missing data fails it.
	_, err := imageproc.PageImage(t.Context(), png8(40_000, 1000))
	if !errors.Is(err, imageproc.ErrUnreadable) || strings.Contains(err.Error(), "pixel limit") || strings.Contains(err.Error(), "to decode") {
		t.Errorf("40000x1000: %v, want it past the limits and unreadable for its missing data", err)
	}
}

func TestSizeCaps(t *testing.T) {
	// Random black and white is as hard to compress as an image gets. At 1600x1200 it is
	// over 1 MB at q80; a 400x400 headshot cannot reach 200 KB at q82 (cap_test.go holds
	// that check to a smaller cap). The upload is a PNG of a few hundred KB.
	noise := image.NewGray(image.Rect(0, 0, 1600, 1200))
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: repeatable test data.
	for i := range noise.Pix {
		noise.Pix[i] = 255 * byte(rng.UintN(2)) //nolint:gosec // G115: 0 or 1.
	}
	if _, err := imageproc.PageImage(t.Context(), encodePNG(t, noise)); !errors.Is(err, imageproc.ErrTooDetailed) {
		t.Errorf("page image of noise: %v, want ErrTooDetailed", err)
	}

	// An ordinary photo-sized image is well inside both.
	smooth := image.NewNRGBA(image.Rect(0, 0, 1600, 1200))
	for y := range 1200 {
		for x := range 1600 {
			smooth.SetNRGBA(x, y, color.NRGBA{uint8(x / 7), uint8(y / 5), uint8((x + y) / 12), 255})
		}
	}
	src := encodeJPEG(t, smooth, 92)
	if out := mustPageImage(t, src); len(out.Bytes) > imageproc.PageImageMaxBytes {
		t.Errorf("page image is %d bytes, over %d", len(out.Bytes), imageproc.PageImageMaxBytes)
	}
	if out := mustHeadshot(t, src); len(out.Bytes) > imageproc.HeadshotMaxBytes {
		t.Errorf("headshot is %d bytes, over %d", len(out.Bytes), imageproc.HeadshotMaxBytes)
	}
}

func TestETagIsTheFirst32HexOfTheSHA256(t *testing.T) {
	src := encodeJPEG(t, quadrants(64, 32), 90)
	out := mustPageImage(t, src)
	sum := sha256.Sum256(out.Bytes)
	if want := hex.EncodeToString(sum[:])[:32]; out.ETag != want {
		t.Errorf("ETag %q, want %q", out.ETag, want)
	}
	if again := mustPageImage(t, src); again.ETag != out.ETag || !bytes.Equal(again.Bytes, out.Bytes) {
		t.Error("the same upload came out differently the second time")
	}
	if other := mustPageImage(t, encodeJPEG(t, quadrants(64, 48), 90)); other.ETag == out.ETag {
		t.Error("two different images have the same ETag")
	}
	if head := mustHeadshot(t, src); head.ETag == out.ETag || len(head.ETag) != 32 {
		t.Errorf("headshot ETag %q", head.ETag)
	}
}

func TestMetadataIsDropped(t *testing.T) {
	const marker = "SECRET-GPS-33.7756N-84.3963W"
	t.Run("JPEG", func(t *testing.T) {
		src := withSegments(encodeJPEG(t, quadrants(64, 32), 90),
			segment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00"+marker)),
			exifSegment(6, binary.BigEndian, marker),
			segment(0xe2, []byte("ICC_PROFILE\x00"+marker)),
			segment(0xfe, []byte(marker)),
		)
		if !bytes.Contains(src, []byte(marker)) {
			t.Fatal("the input has no secret")
		}
		for name, process := range map[string]func(context.Context, []byte) (imageproc.Image, error){"Headshot": imageproc.Headshot, "PageImage": imageproc.PageImage} {
			out, err := process(t.Context(), src)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(out.Bytes, []byte(marker)) || bytes.Contains(out.Bytes, []byte("Exif")) {
				t.Errorf("%s: the output still carries the metadata", name)
			}
			for _, m := range markersBeforeScan(t, out.Bytes) {
				if m >= 0xe0 && m <= 0xef || m == 0xfe {
					t.Errorf("%s: the output has marker %#x, an APPn or COM segment", name, m)
				}
			}
		}
	})
	t.Run("PNG", func(t *testing.T) {
		base := encodePNG(t, quadrants(64, 32))
		// tEXt and eXIf right after IHDR, which is 8+25 bytes in.
		src := append(append(append([]byte{}, base[:33]...), pngChunk("tEXt", []byte("GPS\x00"+marker))...), pngChunk("eXIf", []byte("MM\x00*"+marker))...)
		src = append(src, base[33:]...)
		if _, err := png.Decode(bytes.NewReader(src)); err != nil {
			t.Fatalf("the test's PNG does not decode: %v", err)
		}
		out := mustPageImage(t, src)
		if bytes.Contains(out.Bytes, []byte(marker)) {
			t.Error("the output still carries the metadata")
		}
		// An opaque PNG comes out a JPEG; a transparent one has to be checked as a PNG.
		half := solid(64, 32, color.NRGBA{255, 0, 0, 255})
		half.SetNRGBA(0, 0, color.NRGBA{})
		base = encodePNG(t, half)
		src = append(append(append([]byte{}, base[:33]...), pngChunk("tEXt", []byte("GPS\x00"+marker))...), base[33:]...)
		out = mustPageImage(t, src)
		decodePNG(t, out)
		if bytes.Contains(out.Bytes, []byte(marker)) {
			t.Error("the PNG output still carries the text chunk")
		}
		for _, kind := range pngChunkTypes(t, out.Bytes) {
			if kind != "IHDR" && kind != "IDAT" && kind != "IEND" {
				t.Errorf("the PNG output has a %s chunk", kind)
			}
		}
	})
}

// FuzzUpload holds the whole path, parsers and decoders, to not panic or hang on bytes that
// are almost an image. go test runs the seeds; `go test -fuzz FuzzUpload` mutates them.
func FuzzUpload(f *testing.F) {
	jpg := encodeJPEG(f, quadrants(16, 16), 90)
	for _, seed := range [][]byte{
		withSegments(jpg, exifSegment(6, binary.BigEndian, "")),
		withSegments(jpg, exifSegment(8, binary.LittleEndian, "tail")),
		jpg,
		encodePNG(f, quadrants(16, 16)),
	} {
		f.Add(seed)
	}
	for _, name := range []string{"photo.webp", "alpha.webp", "animated.webp", "animated_alpha.webp", "progressive.jpg", "cmyk.jpg", "phone_orientation6.jpg"} {
		b, err := fs.ReadFile(os.DirFS("testdata"), name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, process := range []func(context.Context, []byte) (imageproc.Image, error){imageproc.Headshot, imageproc.PageImage} {
			out, err := process(t.Context(), b)
			if err != nil {
				continue
			}
			if out.Width < 1 || out.Height < 1 || len(out.Bytes) == 0 || len(out.ETag) != 32 {
				t.Fatalf("a success with a bad image: %dx%d, %d bytes, etag %q", out.Width, out.Height, len(out.Bytes), out.ETag)
			}
		}
	})
}

// endian is a byte order that can also append.
type endian interface {
	binary.ByteOrder
	binary.AppendByteOrder
}
