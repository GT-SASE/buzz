package imageproc_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/imageproc"
)

var both = map[string]func(context.Context, []byte) (imageproc.Image, error){"Headshot": imageproc.Headshot, "PageImage": imageproc.PageImage}

// A progressive JPEG has about ten scans, and the decoder walks every block of the image once
// for each. This is a 40 megapixel header followed by thousands of tiny scans, which would
// take hours to decode, in a few hundred KB; it is refused from its bytes, before the header
// is even read.
func TestJPEGWithManyScansIsRefusedAtOnce(t *testing.T) {
	// SOS: one component, tables 0, spectral selection 1 to 63, then a little entropy data.
	scan := append(segment(0xda, []byte{1, 1, 0, 1, 63, 0}), make([]byte, 20)...)
	build := func(w, h uint16, scans int) []byte {
		b := sofOnly(progressive, w, h, 0x11)
		for range scans {
			b = append(b, scan...)
		}
		return b
	}

	bomb := build(6324, 6324, 5000)
	start := time.Now()
	for name, process := range both {
		if _, err := process(t.Context(), bomb); !errors.Is(err, imageproc.ErrUnreadable) || !strings.Contains(err.Error(), "scans") {
			t.Errorf("%s: %v, want ErrUnreadable for its scans", name, err)
		}
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %v to refuse it", took)
	}

	// 100 scans is the most that is let through to the decoder, which fails this one on its data.
	if _, err := imageproc.PageImage(t.Context(), build(600, 600, 100)); !errors.Is(err, imageproc.ErrUnreadable) || strings.Contains(err.Error(), "scans") {
		t.Errorf("100 scans: %v, want it past the scan limit and unreadable for its data", err)
	}
	if _, err := imageproc.PageImage(t.Context(), build(600, 600, 101)); !errors.Is(err, imageproc.ErrUnreadable) || !strings.Contains(err.Error(), "scans") {
		t.Errorf("101 scans: %v, want it refused for its scans", err)
	}
}

// What the decoder will hold is worked out from the header, so a small file cannot ask for
// gigabytes: the limit is 192 MB for one image, however the pixels are stored.
func TestDecodeMemoryIsRefusedFromTheHeader(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      []byte
		refused bool
	}{
		{"PNG 8-bit RGBA, 30 MP: 120 MB", ihdr(30_000, 1000, 8, 0), false},
		{"PNG 8-bit RGBA, 40 MP: 160 MB", ihdr(40_000, 1000, 8, 0), false},
		{"PNG 16-bit RGBA, 30 MP: 240 MB", ihdr(30_000, 1000, 16, 0), true},
		{"PNG 16-bit RGBA, 20 MP: 160 MB", ihdr(20_000, 1000, 16, 0), false},
		{"PNG 8-bit RGBA interlaced, 30 MP: 240 MB", ihdr(30_000, 1000, 8, 1), true},
		{"JPEG 4:2:0, 40 MP: 60 MB", sofOnly(baseline, 40_000, 1000, yuv420, 0x11, 0x11), false},
		{"JPEG 4:2:0 progressive, 20 MP: 150 MB", sofOnly(progressive, 20_000, 1000, yuv420, 0x11, 0x11), false},
		{"JPEG 4:2:0 progressive, 30 MP: 225 MB", sofOnly(progressive, 30_000, 1000, yuv420, 0x11, 0x11), true},
		{"JPEG 4:4:4 progressive, 12 MP: 180 MB", sofOnly(progressive, 4000, 3000, 0x11, 0x11, 0x11), false},
		{"JPEG 4:4:4 progressive, 14 MP: 210 MB", sofOnly(progressive, 4000, 3500, 0x11, 0x11, 0x11), true},
		{"JPEG CMYK, 20 MP: 160 MB", sofOnly(baseline, 20_000, 1000, 0x11, 0x11, 0x11, 0x11), false},
		{"JPEG CMYK progressive, 10 MP: 240 MB", sofOnly(progressive, 10_000, 1000, 0x11, 0x11, 0x11, 0x11), true},
		{"JPEG grey progressive, 30 MP: 150 MB", sofOnly(progressive, 30_000, 1000, 0x11), false},
		{"JPEG grey progressive, 40 MP: 200 MB is 191 MiB", sofOnly(progressive, 40_000, 1000, 0x11), false},
		// 192 MiB is 201.3 MB. What the decoder builds, not what the header says: a grey PNG
		// with a tRNS chunk is read as NRGBA (4 bytes a pixel) or NRGBA64 (8).
		{"PNG 8-bit grey with tRNS, 40 MP: 160 MB is 153 MiB", ihdrOf(40_000, 1000, 8, 0, 0, pngChunk("tRNS", []byte{0, 1})), false},
		{"PNG 8-bit grey with tRNS interlaced, 30 MP: 240 MB is 229 MiB", ihdrOf(30_000, 1000, 8, 0, 1, pngChunk("tRNS", []byte{0, 1})), true},
		{"PNG 16-bit grey with tRNS, 20 MP: 160 MB is 153 MiB", ihdrOf(20_000, 1000, 16, 0, 0, pngChunk("tRNS", []byte{0, 1})), false},
		{"PNG 16-bit grey with tRNS, 30 MP: 240 MB is 229 MiB", ihdrOf(30_000, 1000, 16, 0, 0, pngChunk("tRNS", []byte{0, 1})), true},
		// An RGB JPEG makes an RGBA of 4 bytes a pixel besides its planes: 7 bytes a pixel at 4:4:4.
		{"JPEG RGB by ids, 28 MP: 196 MB is 187 MiB", rgbJPEG(baseline, 28_000, 1000, "RGB", false, 0x11, 0x11, 0x11), false},
		{"JPEG RGB by ids, 30 MP: 210 MB is 200.3 MiB", rgbJPEG(baseline, 30_000, 1000, "RGB", false, 0x11, 0x11, 0x11), true},
		{"JPEG RGB by Adobe transform 0, 30 MP: 210 MB is 200.3 MiB", rgbJPEG(baseline, 30_000, 1000, "\x01\x02\x03", true, 0x11, 0x11, 0x11), true},
		{"JPEG YCbCr 4:4:4 (JFIF), 30 MP: 90 MB is 86 MiB", sofOnly(baseline, 30_000, 1000, 0x11, 0x11, 0x11), false},
		// Any file with a VP8X header reports YCbCr, so its body is read: a lossless body or
		// VP8L-compressed alpha is NRGBA, counted at 8 bytes a pixel.
		{"WebP VP8X with a VP8L body, 20 MP: 160 MB is 153 MiB", vp8xWith(20_000, 1000, 0, [2]string{"VP8L", "\x2f\x00\x00\x00\x00"}), false},
		{"WebP VP8X with a VP8L body, 30 MP: 240 MB is 229 MiB", vp8xWith(30_000, 1000, 0, [2]string{"VP8L", "\x2f\x00\x00\x00\x00"}), true},
		{"WebP VP8X with compressed alpha, 20 MP: 160 MB is 153 MiB", vp8xWith(20_000, 1000, 1<<4, [2]string{"ALPH", "\x01\x00"}, [2]string{"VP8 ", "\x00"}), false},
		{"WebP VP8X with compressed alpha, 30 MP: 240 MB is 229 MiB", vp8xWith(30_000, 1000, 1<<4, [2]string{"ALPH", "\x01\x00"}, [2]string{"VP8 ", "\x00"}), true},
		{"WebP VP8X lossy with plain alpha, 40 MP: 100 MB is 95 MiB", vp8xWith(40_000, 1000, 1<<4, [2]string{"ALPH", "\x00\x00"}, [2]string{"VP8 ", "\x00"}), false},
		{"WebP VP8X lossy, 40 MP: 60 MB is 57 MiB", vp8xWith(40_000, 1000, 0, [2]string{"VP8 ", "\x00"}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, process := range both {
				_, err := process(t.Context(), tc.in)
				if !errors.Is(err, imageproc.ErrUnreadable) {
					t.Fatalf("%s: %v, want ErrUnreadable either way (a header alone has no pixels)", name, err)
				}
				if got := strings.Contains(err.Error(), "to decode"); got != tc.refused {
					t.Errorf("%s: %v: refused for its memory is %v, want %v", name, err, got, tc.refused)
				}
			}
		})
	}
}

// What a real encoder wrote, not what this package's tests made: Pillow's progressive JPEG
// (ten scans), its CMYK JPEG (Adobe marker), and a phone-style JPEG whose EXIF carries
// orientation 6 among other tags. Each is 160x96 in red, green, blue and yellow quadrants.
func TestJPEGsFromARealEncoder(t *testing.T) {
	for _, name := range []string{"progressive.jpg", "cmyk.jpg"} {
		out := mustPageImage(t, fixture(t, name))
		img := decodeJPEG(t, out)
		if out.Width != 160 || out.Height != 96 {
			t.Errorf("%s: %dx%d, want 160x96", name, out.Width, out.Height)
		}
		want := upright[1]
		expectColor(t, img, 40, 24, want[0], name+" top left")
		expectColor(t, img, 120, 24, want[1], name+" top right")
		expectColor(t, img, 40, 72, want[2], name+" bottom left")
		expectColor(t, img, 120, 72, want[3], name+" bottom right")
	}

	out := mustPageImage(t, fixture(t, "phone_orientation6.jpg"))
	img := decodeJPEG(t, out)
	if out.Width != 96 || out.Height != 160 {
		t.Fatalf("with orientation 6: %dx%d, want 96x160", out.Width, out.Height)
	}
	want := upright[6]
	expectColor(t, img, 24, 40, want[0], "orientation 6 top left")
	expectColor(t, img, 72, 40, want[1], "orientation 6 top right")
	expectColor(t, img, 24, 120, want[2], "orientation 6 bottom left")
	expectColor(t, img, 72, 120, want[3], "orientation 6 bottom right")
}

// peakHeap runs f and returns the most heap the process held in use while it ran, sampled
// every 2 ms. Garbage the collector has not freed counts, as it does for the instance.
func peakHeap(f func()) uint64 {
	var peak uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			peak = max(peak, m.HeapInuse)
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	f()
	close(stop)
	<-done
	return peak
}

// stripes is a w by h image whose rows are all the same, so its PNG is a few KB however
// large it is, and which holds no pixels: At makes them, so the test does not itself hold
// the hundreds of MB it describes. It reports itself opaque, so the PNG is RGB.
type stripes struct {
	w, h int
	grey bool
}

func (s stripes) Bounds() image.Rectangle { return image.Rect(0, 0, s.w, s.h) }
func (s stripes) Opaque() bool            { return true }
func (s stripes) ColorModel() color.Model {
	if s.grey {
		return color.GrayModel
	}
	return color.RGBAModel
}

func (s stripes) At(x, _ int) color.Color {
	if s.grey {
		return color.Gray{Y: uint8(x / 3)} //nolint:gosec // G115: wraps on purpose.
	}
	return color.RGBA{R: uint8(x / 3), G: uint8(x / 5), B: uint8(x / 7), A: 255} //nolint:gosec // G115: wraps on purpose.
}

// The most memory a 40 megapixel upload makes the process hold, measured, with the bound each
// case is held to. The page image of the 8000x5000 RGB PNG is the large photo: 160 MB decoded
// and a 1600 by 5000 scaler temporary of 256 MB that scale.go cuts to bands of 32 MB. The
// 2530x15810 grey PNG is the tall one, whose temporary would be 809 MB in one call.
func TestPeakMemoryOfA40MegapixelUpload(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates hundreds of MB and takes seconds")
	}
	for _, tc := range []struct {
		name    string
		w, h    int
		grey    bool
		process func(context.Context, []byte) (imageproc.Image, error)
		wantMB  uint64
	}{
		{"8000x5000 RGB PNG as a page image", 8000, 5000, false, imageproc.PageImage, 400},
		{"8000x5000 RGB PNG as a headshot", 8000, 5000, false, imageproc.Headshot, 300},
		{"2530x15810 grey PNG as a page image", 2530, 15_810, true, imageproc.PageImage, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			enc := png.Encoder{CompressionLevel: png.BestSpeed}
			if err := enc.Encode(&buf, stripes{tc.w, tc.h, tc.grey}); err != nil {
				t.Fatal(err)
			}
			in := buf.Bytes()
			if len(in) > imageproc.MaxUploadBytes {
				t.Fatalf("the test's PNG is %d bytes, over the upload limit", len(in))
			}
			runtime.GC()
			var base runtime.MemStats
			runtime.ReadMemStats(&base)

			var out imageproc.Image
			var err error
			start := time.Now()
			peak := peakHeap(func() { out, err = tc.process(t.Context(), in) })
			if err != nil {
				t.Fatal(err)
			}
			used := (peak - base.HeapInuse) >> 20
			t.Logf("%s: %d KB in, %dx%d out, %v, peak %d MB over a %d MB base", tc.name, len(in)>>10, out.Width, out.Height, time.Since(start).Round(100*time.Millisecond), used, base.HeapInuse>>20)
			if used > tc.wantMB {
				t.Errorf("peak %d MB, want at most %d MB", used, tc.wantMB)
			}
		})
	}
}
