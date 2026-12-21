package imageproc

import (
	"bytes"
	"encoding/binary"
	"image"
)

// jpegInfo reads two things from a JPEG's segments that the decoder's header does not give.
// The EXIF orientation (1 to 8) it asks to be shown with, or 1 when it has none or the EXIF
// block is malformed: it reads the first Exif APP1 segment and its tag 0x0112 and nothing
// else. Phones store a portrait photo sideways with orientation 6 or 8, so a decoder that
// ignores it shows the photo lying down. And the bytes per pixel the decoder will hold, from
// the SOF segment's components and their sampling (sofBytesPerPixel), which is
// worstBytesPerPixel when there is no SOF before the scan.
func jpegInfo(b []byte) (orientation int, bytesPerPixel float64) {
	orientation, bytesPerPixel = 1, worstBytesPerPixel
	seenExif := false
	i := 2 // past the SOI marker, which sniff has checked.
	for i+4 <= len(b) {
		if b[i] != 0xff {
			return
		}
		marker := b[i+1]
		switch {
		case marker == 0xff: // fill byte
			i++
			continue
		case marker == 0x01 || marker >= 0xd0 && marker <= 0xd8: // no length
			i += 2
			continue
		case marker == 0x00 || marker == 0xd9 || marker == 0xda: // invalid, EOI, SOS (pixels follow)
			return
		}
		n := int(b[i+2])<<8 | int(b[i+3]) // counts its own two bytes
		if n < 2 || i+2+n > len(b) {
			return
		}
		segment := b[i+4 : i+2+n]
		switch {
		case marker == 0xe1 && !seenExif && bytes.HasPrefix(segment, []byte("Exif\x00\x00")):
			seenExif = true
			orientation = tiffOrientation(segment[6:])
		case marker >= 0xc0 && marker <= 0xc2: // baseline, extended, progressive
			bytesPerPixel = sofBytesPerPixel(segment, marker == 0xc2)
		}
		i += 2 + n
	}
	return
}

// sofBytesPerPixel is what the standard decoder holds per pixel for a frame: each component
// as a plane at its own sampling (1.5 for 4:2:0, 3 for 4:4:4, 1 for grey, 4 for CMYK), a
// progressive one also keeps every coefficient as an int32, 4 bytes a pixel per full-size
// component, until its last scan, and a four-component one makes a 4 byte CMYK image besides.
func sofBytesPerPixel(sof []byte, progressive bool) float64 {
	// The segment is precision (1), height (2), width (2), count (1), then per component its
	// id, sampling (h in the high nibble, v in the low) and quantisation table.
	if len(sof) < 6 || sof[5] < 1 || len(sof) < 6+3*int(sof[5]) {
		return worstBytesPerPixel
	}
	count := int(sof[5])
	hmax, vmax := 1, 1
	for c := range count {
		hmax, vmax = max(hmax, int(sof[7+3*c]>>4)), max(vmax, int(sof[7+3*c]&15))
	}
	planes := 0.0
	for c := range count {
		planes += float64(sof[7+3*c]>>4) * float64(sof[7+3*c]&15)
	}
	planes /= float64(hmax * vmax)
	bpp := planes
	if progressive {
		bpp *= 5
	}
	if count == 4 {
		bpp += 4
	}
	return bpp
}

// tiffOrientation reads tag 0x0112 from the first directory of an EXIF TIFF block.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	if order.Uint16(t[2:]) != 42 {
		return 1
	}
	dir := int(order.Uint32(t[4:]))
	if dir < 0 || dir > len(t)-2 {
		return 1
	}
	count := int(order.Uint16(t[dir:]))
	for entry := dir + 2; count > 0 && entry+12 <= len(t); count, entry = count-1, entry+12 {
		if order.Uint16(t[entry:]) != 0x0112 {
			continue
		}
		const short = 3
		if order.Uint16(t[entry+2:]) != short || order.Uint32(t[entry+4:]) != 1 {
			return 1
		}
		if v := int(order.Uint16(t[entry+8:])); v >= 1 && v <= 8 {
			return v
		}
		return 1
	}
	return 1
}

// storedPixel is where the pixel (x, y) of the upright image sits in the stored one, for
// an image sw by sh as stored. Orientations 1 to 8 are the EXIF ones: 2 mirrors, 3 turns
// 180 degrees, 4 flips, 5 transposes, 6 turns 90 degrees clockwise to show it, 7
// transverses, 8 turns 270 degrees clockwise.
func storedPixel(orientation, x, y, sw, sh int) (int, int) {
	switch orientation {
	case 2:
		return sw - 1 - x, y
	case 3:
		return sw - 1 - x, sh - 1 - y
	case 4:
		return x, sh - 1 - y
	case 5:
		return y, x
	case 6:
		return y, sh - 1 - x
	case 7:
		return sw - 1 - y, sh - 1 - x
	case 8:
		return sw - 1 - y, x
	}
	return x, y
}

// sourceRect is the part of the stored image (sw by sh) that r covers in the upright one.
func sourceRect(orientation int, r image.Rectangle, sw, sh int) image.Rectangle {
	x0, y0 := storedPixel(orientation, r.Min.X, r.Min.Y, sw, sh)
	x1, y1 := storedPixel(orientation, r.Max.X-1, r.Max.Y-1, sw, sh)
	// The two corners are inclusive pixels, in either order: Rect puts them in order, and
	// the far corner's pixel is inside the rectangle, so its edge is one further.
	corners := image.Rect(x0, y0, x1, y1)
	return image.Rectangle{Min: corners.Min, Max: corners.Max.Add(image.Pt(1, 1))}
}

// upright turns an image that was scaled in its stored orientation to the orientation
// it is shown in.
func upright(src *image.RGBA, orientation int) *image.RGBA {
	if orientation == 1 {
		return src
	}
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	w, h := sw, sh
	if orientation >= 5 {
		w, h = sh, sw
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			sx, sy := storedPixel(orientation, x, y, sw, sh)
			copy(dst.Pix[dst.PixOffset(x, y):][:4], src.Pix[src.PixOffset(sx, sy):][:4])
		}
	}
	return dst
}
