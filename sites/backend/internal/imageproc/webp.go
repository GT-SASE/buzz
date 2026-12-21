package imageproc

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
)

// webpStill is a WebP as a single still image. An animated WebP is cut down to its first
// frame, which is what sharp did with `animated: false`; the standard decoder reads
// stills only. Any other file, and an animation it cannot cut (no frame, or a first
// frame that does not fill the canvas), comes back as it was, and the decoder says
// whether it can read that.
func webpStill(b []byte) []byte {
	// "RIFF", the size, "WEBP", then the VP8X chunk first: "VP8X", 10, then flags (1 byte),
	// reserved (3), canvas width-1 and height-1 (3 bytes each, little endian).
	const (
		vp8xAt    = 12
		canvasAt  = vp8xAt + 8 + 4
		chunksAt  = vp8xAt + 8 + 10
		animation = 1 << 1
		hasAlpha  = 1 << 4
	)
	if len(b) < chunksAt || string(b[vp8xAt:vp8xAt+4]) != "VP8X" || binary.LittleEndian.Uint32(b[vp8xAt+4:]) != 10 || b[vp8xAt+8]&animation == 0 {
		return b // a still: the decoder reads it as it is.
	}
	canvas := b[canvasAt:chunksAt]

	// An ANMF chunk is the frame's x, y, width-1, height-1 and duration (3 bytes each), a
	// flags byte, and then the frame's own chunks: ALPH then VP8, or VP8L.
	const anmfHeader = 16
	var frame []byte
	for at := chunksAt; at+8 <= len(b); {
		size := int(binary.LittleEndian.Uint32(b[at+4:]))
		if size < 0 || size > len(b)-at-8 {
			return b
		}
		if string(b[at:at+4]) == "ANMF" {
			frame = b[at+8 : at+8+size]
			break
		}
		at += 8 + size + size&1
	}
	if len(frame) <= anmfHeader || !bytes.Equal(frame[:6], make([]byte, 6)) || !bytes.Equal(frame[6:12], canvas) {
		return b
	}

	flags := byte(0)
	if bytes.HasPrefix(frame[anmfHeader:], []byte("ALPH")) {
		flags = hasAlpha
	}
	body := append([]byte("WEBPVP8X\x0a\x00\x00\x00"), flags, 0, 0, 0)
	body = append(append(body, canvas...), frame[anmfHeader:]...)
	out := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))) //nolint:gosec // G115: the file is at most MaxUploadBytes.
	return append(out, body...)
}

// webpBytesPerPixel is what the decoder holds per pixel of a WebP whose config says YCbCr or
// NYCbCrA, which is what it says for any file with a VP8X header, whatever its body is (a
// plain VP8L file reports NRGBA, which the caller counts). A lossless body (VP8L) builds an
// NRGBA image of 4 bytes a pixel with working memory, and so does VP8L-compressed alpha (ALPH
// compression 1), which is decoded to NRGBA to take its green: 4.5 to 6.5 in use, so 8.
// Otherwise it is 4:2:0 planes (1.5), and one more for an uncompressed alpha plane.
func webpBytesPerPixel(b []byte, cfg image.Config) float64 {
	const riffHeader = 12
	for at := riffHeader; at+8 <= len(b); {
		size := int(binary.LittleEndian.Uint32(b[at+4:]))
		if size < 0 || size > len(b)-at-8 {
			break
		}
		switch string(b[at : at+4]) {
		case "VP8L":
			return 8
		case "ALPH":
			if size >= 1 && b[at+8]&3 == 1 {
				return 8
			}
		}
		at += 8 + size + size&1
	}
	if cfg.ColorModel == color.NYCbCrAModel {
		return 2.5
	}
	return 1.5
}
