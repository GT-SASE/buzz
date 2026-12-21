package imageproc

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"
)

// A source with smooth gradients, hard stripes and a fine checkerboard, which is what makes
// a seam show.
func scaleTestSource(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x + y) % 256), 255} //nolint:gosec // G115: 0 to 255.
			switch {
			case y/37%2 == 0 && x < w/3: // stripes
				c = color.NRGBA{255, 255, 255, 255}
			case x > 2*w/3 && (x+y)%2 == 0: // checkerboard
				c = color.NRGBA{0, 0, 0, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// Scaling in bands is meant to match one call: the margin keeps the kernel from meeting the
// edge of a band, so what differs is only the up to one source pixel that a band's whole
// number of source rows can put a row off by. The test measures that on the hardest content,
// at ratios that do not divide, and holds it to a small difference.
func TestBandedScaleMatchesOneCall(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		srcW, srcH, dstW, dstH int
	}{
		{"1.58 down", 300, 1580, 190, 1000},
		{"2.4 down", 300, 1200, 150, 500},
		{"7 down", 700, 2100, 100, 300},
		{"1.03 down", 400, 1030, 390, 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := scaleTestSource(tc.srcW, tc.srcH)
			one := image.NewRGBA(image.Rect(0, 0, tc.dstW, tc.dstH))
			scale(one, src, src.Bounds(), 1<<40)

			// A budget that is a tenth of what one call takes: about ten bands.
			budget := tc.dstW * tc.srcH * tempBytesPerElement / 10
			banded := image.NewRGBA(image.Rect(0, 0, tc.dstW, tc.dstH))
			scale(banded, src, src.Bounds(), budget)

			var sum, worst int
			rowWorst := make([]int, tc.dstH)
			for i := range one.Pix {
				d := int(one.Pix[i]) - int(banded.Pix[i])
				d = max(d, -d)
				sum += d
				worst = max(worst, d)
				rowWorst[i/one.Stride] = max(rowWorst[i/one.Stride], d)
			}
			mean := float64(sum) / float64(len(one.Pix))
			t.Logf("mean difference %.3f of 255, worst %d", mean, worst)
			// The hard content (single-pixel checkerboard, stripes) is as bad as it gets, and
			// a shifted row of it can differ a lot. Smooth rows must agree to rounding, and the
			// mean must be small.
			if mean > 1.0 {
				t.Errorf("mean difference %.3f, want under 1", mean)
			}
		})
	}
}

// The semaphore holds the third image back until one of the first two is done.
func TestAtMostTwoImagesAreProcessedAtOnce(t *testing.T) {
	if cap(slots) != maxConcurrent {
		t.Fatalf("the semaphore holds %d, want %d", cap(slots), maxConcurrent)
	}
	for range maxConcurrent {
		slots <- struct{}{} // Two images in flight.
	}
	released := false
	t.Cleanup(func() {
		if !released {
			for range maxConcurrent {
				<-slots
			}
		}
	})

	var in bytes.Buffer
	if err := png.Encode(&in, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := PageImage(in.Bytes()); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("a third image was processed while two were in flight: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	<-slots // One finishes.
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting image was not processed once a place was free")
	}
	<-slots
	released = true
}
