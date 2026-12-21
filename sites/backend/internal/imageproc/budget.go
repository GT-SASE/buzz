package imageproc

import (
	"bytes"
	"image"
	"image/color"
)

// What a request may cost. A few hundred KB of file can describe an image that takes a
// gigabyte to decode, so the header is read first and the image refused when it would.
const (
	// maxDecodeBytes is the most memory a decode may be expected to hold at once, from the
	// size in the header and what the decoder keeps per pixel (decodeBytesPerPixel). A
	// 40 megapixel 8-bit image is 160 MB or less; 16-bit PNG, CMYK and progressive JPEG
	// of that size are over, which is 320 MB and up.
	maxDecodeBytes = 192 << 20

	// maxConcurrent is how many images are decoded and scaled at once; the rest wait. With
	// maxDecodeBytes and the dozen MB the banded scaler holds (scaleTempBudget) it bounds the
	// memory uploads can take at about 2 x 216 MB (192 MiB and the scaler's 12 MB, then
	// the output) however many arrive together, on an instance that serves other requests.
	maxConcurrent = 2

	// scaleTempBudget is the most the scaler's float temporary may take in one call; past it
	// the scaling is done in bands of that many source rows (scale.go), which hold an eighth
	// of it as 8-bit pixels.
	scaleTempBudget = 32 << 20

	// maxJPEGScans is the most scans (SOS markers) a JPEG may have. A progressive JPEG has
	// about 10, and the decoder walks every block once per scan, so a file that is all scans
	// of a large image costs hours of CPU. FF DA never occurs in entropy-coded data.
	maxJPEGScans = 100
)

var (
	// slots is a semaphore: a send takes a place, a receive gives it back.
	slots = make(chan struct{}, maxConcurrent)

	startOfScan = []byte{0xff, 0xda}
)

// worstBytesPerPixel is the estimate for a header that cannot be read closely: CMYK,
// progressive, no subsampling.
const worstBytesPerPixel = 24

// decodeBytesPerPixel is what the decoder for the file will hold per pixel of the image,
// worked out from the header (cfg) alone. For a JPEG that is jpegBytesPerPixel, from its
// SOF, and more for RGB; the others come from the colour model.
func decodeBytesPerPixel(kind string, b []byte, cfg image.Config, jpegBytesPerPixel float64) float64 {
	switch kind {
	case "jpeg":
		// DecodeConfig reports RGBA for a three-component frame the decoder takes for RGB
		// (isRGB: no JFIF, and Adobe transform 0 or the ids R, G, B), which convertToRGB
		// turns into an RGBA, 4 bytes a pixel on top of the planes.
		if cfg.ColorModel == color.RGBAModel {
			return jpegBytesPerPixel + 4
		}
		return jpegBytesPerPixel
	case "png":
		// The decoder makes the image in its own model, and an interlaced PNG also makes
		// each pass (together, another image) before it copies them over. The interlace
		// method is the last byte of the IHDR, which DecodeConfig has read.
		bpp := 4.0
		switch cfg.ColorModel.(type) {
		case color.Palette:
			bpp = 1
		default:
			switch cfg.ColorModel {
			// DecodeConfig stops at the IHDR and reports grey, but a tRNS chunk, which
			// comes later, makes the reader build NRGBA (4) or NRGBA64 (8) instead. So
			// grey counts as that, with a tRNS chunk or without.
			case color.GrayModel:
				bpp = 4
			case color.Gray16Model:
				bpp = 8
			case color.RGBA64Model, color.NRGBA64Model:
				bpp = 8
			}
		}
		if len(b) > 28 && b[28] == 1 {
			bpp *= 2
		}
		return bpp
	}
	// WebP: lossy is 4:2:0 YCbCr (and an alpha plane); lossless is NRGBA and a working copy.
	if cfg.ColorModel == color.NRGBAModel {
		return 8
	}
	return webpBytesPerPixel(b, cfg)
}

// jpegScans is how many scans the JPEG has.
func jpegScans(b []byte) int { return bytes.Count(b, startOfScan) }
