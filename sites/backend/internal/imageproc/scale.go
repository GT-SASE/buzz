package imageproc

import (
	"image"
	"math"

	"golang.org/x/image/draw"
)

// tempBytesPerElement is what draw's kernel scaler keeps per element of its temporary:
// four float64s.
const tempBytesPerElement = 32

// stripRows is how many source rows draw scales at a time in the banded path, so its
// temporary is stripRows by the output width elements, not the source height.
const stripRows = 16

// scale draws sr of src onto all of dst with CatmullRom. The scaler makes a temporary of
// dst width times source height elements (draw's scale.go), which for a tall source is
// most of a gigabyte: 1600 by 15810 rows is 809 MB. When it would pass budget the work is
// done in two passes over bands: draw scales the width of a window of source rows into an
// 8-bit intermediate (its own height unchanged), and scaleRow scales the height of that
// with draw's weights from the one global mapping of output row to source row. The window
// is the rows whose temporary would fit the budget, and the same size for every band. draw
// fills it stripRows rows at a time, whose weights down the strip are the identity (its
// output rows sit on its input rows), so the scaler's temporary is a few hundred KB, made
// again at no cost whenever its pool is emptied (a garbage collection, or the race
// detector's random drops), and no large buffer is ever dropped and left to the collector.
// A band's source rows are not rounded to whole rows, which is what moved rows off where
// one call puts them when each band was drawn by draw alone (checked in
// TestBandedScaleMatchesOneCall).
func scale(dst *image.RGBA, src image.Image, sr image.Rectangle, budget int) {
	dw, dh, sh := dst.Rect.Dx(), dst.Rect.Dy(), sr.Dy()
	if dw*sh*tempBytesPerElement <= budget {
		draw.CatmullRom.Scale(dst, dst.Rect, src, sr, draw.Src, nil)
		return
	}
	k := draw.CatmullRom
	ratio := float64(sh) / float64(dh)
	kernelScale := math.Max(ratio, 1)
	reach := k.Support * kernelScale
	// The source rows whose float temporary would fit the budget.
	window := min(max(budget/(dw*tempBytesPerElement), 1), sh)
	// The output rows whose kernel reach fits the window.
	rows := max(int((float64(window)-2*reach-3)/ratio), 1)

	var inter *image.RGBA
	var scaler draw.Scaler
	acc := make([]float64, dw*4)
	for y := 0; y < dh; y += rows {
		end := min(y+rows, dh)
		lo, _ := reachOf(y, ratio, reach, sh)
		_, hi := reachOf(end-1, ratio, reach, sh)
		if hi-lo > window || inter == nil {
			window = max(window, hi-lo)
			inter = image.NewRGBA(image.Rect(0, 0, dw, window))
			scaler = nil
		}
		start := min(lo, sh-window)
		strip := min(stripRows, window)
		if scaler == nil {
			scaler = k.NewScaler(dw, strip, sr.Dx(), strip)
		}
		for r := 0; r < window; r += strip {
			// The last strip is moved back over the one before it when the window is not a
			// whole number of them; it writes the same rows again.
			r0 := min(r, window-strip)
			to := image.Rect(0, r0, dw, r0+strip)
			from := image.Rect(sr.Min.X, sr.Min.Y+start+r0, sr.Max.X, sr.Min.Y+start+r0+strip)
			scaler.Scale(inter, to, src, from, draw.Src, nil)
		}
		for oy := y; oy < end; oy++ {
			scaleRow(dst.Pix[dst.PixOffset(0, oy):][:dw*4], inter, start, oy, sh, ratio, kernelScale, acc)
		}
	}
}

// reachOf is the source rows [i, j) that output row y draws on, as draw's kernel scaler
// counts them.
func reachOf(y int, ratio, reach float64, sh int) (i, j int) {
	center := (float64(y)+0.5)*ratio - 0.5
	return max(int(math.Floor(center-reach)), 0), min(int(math.Ceil(center+reach)), sh)
}

// scaleRow writes output row y: the kernel's weighted sum of the intermediate's rows, which
// start at source row start, normalised by the weights' total, as draw's scaler does.
func scaleRow(out []byte, inter *image.RGBA, start, y, sh int, ratio, kernelScale float64, acc []float64) {
	k := draw.CatmullRom
	i, j := reachOf(y, ratio, k.Support*kernelScale, sh)
	center := (float64(y)+0.5)*ratio - 0.5
	clear(acc)
	total := 0.0
	for coord := i; coord < j; coord++ {
		t := math.Abs((center - float64(coord)) / kernelScale)
		if t >= k.Support {
			continue
		}
		w := k.At(t)
		if w == 0 {
			continue
		}
		total += w
		for p, v := range inter.Pix[(coord-start)*inter.Stride:][:len(acc)] {
			acc[p] += w * float64(v)
		}
	}
	for p := range out {
		out[p] = uint8(min(max(int(acc[p]/total+0.5), 0), 255)) //nolint:gosec // G115: clamped to 0 to 255.
	}
	// The kernel's negative lobes can push a colour past its alpha at a transparent edge,
	// which is not a premultiplied colour: draw caps it there, and so does this.
	for p := 0; p < len(out); p += 4 {
		a := out[p+3]
		out[p], out[p+1], out[p+2] = min(out[p], a), min(out[p+1], a), min(out[p+2], a)
	}
}
