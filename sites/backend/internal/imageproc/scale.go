package imageproc

import (
	"image"

	"golang.org/x/image/draw"
)

// tempBytesPerElement is what draw's kernel scaler keeps per element of its temporary:
// four float64s.
const tempBytesPerElement = 32

// bandMargin is how many output rows a band recomputes on each side so that the rows it
// keeps have the kernel's whole reach. CatmullRom reaches 2 output pixels when it scales
// down, which is the only time a band is needed.
const bandMargin = 4

// scale draws sr of src onto all of dst with CatmullRom. The scaler makes a temporary of
// dst width times source height elements (draw's scale.go), which for a tall source is
// most of a gigabyte: 1600 by 15810 rows is 809 MB. When it would pass budget the work is
// done in bands of output rows, each from just the source rows it needs, so the temporary
// is the budget at most. Each band is drawn with a margin and only its own rows are kept,
// so the kernel never meets the edge of a band; what is left is that a band's source rows
// are whole, which puts its rows up to one source pixel off where one call would have put
// them (checked in TestBandedScaleMatchesOneCall).
func scale(dst *image.RGBA, src image.Image, sr image.Rectangle, budget int) {
	dw, dh, sh := dst.Rect.Dx(), dst.Rect.Dy(), sr.Dy()
	if dw*sh*tempBytesPerElement <= budget {
		draw.CatmullRom.Scale(dst, dst.Rect, src, sr, draw.Src, nil)
		return
	}
	// The output rows whose source rows fit the budget.
	rows := max(budget/(dw*tempBytesPerElement)*dh/sh, 1)
	scratch := image.NewRGBA(image.Rect(0, 0, dw, rows+2*bandMargin))
	for y := 0; y < dh; y += rows {
		end := min(y+rows, dh)
		from, to := max(y-bandMargin, 0), min(end+bandMargin, dh)
		s0 := sr.Min.Y + from*sh/dh
		s1 := max(sr.Min.Y+to*sh/dh, s0+1)
		band := scratch.SubImage(image.Rect(0, 0, dw, to-from)).(*image.RGBA)
		draw.CatmullRom.Scale(band, band.Rect, src, image.Rect(sr.Min.X, s0, sr.Max.X, s1), draw.Src, nil)
		copy(dst.Pix[dst.PixOffset(0, y):dst.PixOffset(0, end)], band.Pix[band.PixOffset(0, y-from):band.PixOffset(0, end-from)])
	}
}
