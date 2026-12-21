package imageproc

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"testing"
)

// A real headshot cannot reach HeadshotMaxBytes (400x400 at q82 tops out near 125 KB even
// for random noise), so the check that refuses an output over the cap is held to a small
// one.
func TestOutputOverTheCapIsRefused(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 400, 400))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7919 % 251)
	}
	var in bytes.Buffer
	if err := png.Encode(&in, img); err != nil {
		t.Fatal(err)
	}

	big := spec{quality: headshotQuality, maxBytes: HeadshotMaxBytes, plan: headshotPlan}
	if out, err := process(t.Context(), in.Bytes(), big); err != nil || len(out.Bytes) == 0 {
		t.Fatalf("with the real cap: %v", err)
	}
	small := big
	small.maxBytes = 1000
	if _, err := process(t.Context(), in.Bytes(), small); !errors.Is(err, ErrTooDetailed) {
		t.Errorf("with a 1000 byte cap: %v, want ErrTooDetailed", err)
	}
}

// The same for a PNG, which is written to the capped buffer too: a page image with
// transparency stops being encoded once it is over.
func TestPNGOverTheCapIsRefused(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7919 % 251)
		if i%4 == 3 {
			img.Pix[i] = 128
		}
	}
	var in bytes.Buffer
	if err := png.Encode(&in, img); err != nil {
		t.Fatal(err)
	}
	s := spec{quality: pageQuality, maxBytes: PageImageMaxBytes, plan: pagePlan, keepAlpha: true}
	if out, err := process(t.Context(), in.Bytes(), s); err != nil || out.ContentType != "image/png" {
		t.Fatalf("with the real cap: %v, %q", err, out.ContentType)
	}
	s.maxBytes = 1000
	if _, err := process(t.Context(), in.Bytes(), s); !errors.Is(err, ErrTooDetailed) {
		t.Errorf("with a 1000 byte cap: %v, want ErrTooDetailed", err)
	}
}
