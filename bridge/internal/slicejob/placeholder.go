package slicejob

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"
)

// The placeholder cover for sliced files that came without thumbnails (Bambu Studio CLI output): own drawing,
// a flat panel with a diagonal band, no third-party artwork.

var (
	placeholderMu    sync.Mutex
	placeholderCache = map[int][]byte{}
)

// placeholderPNG returns a square PNG of the given side length.
func placeholderPNG(side int) []byte {
	placeholderMu.Lock()
	defer placeholderMu.Unlock()
	if b, ok := placeholderCache[side]; ok {
		return b
	}
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	bg, band := color.NRGBA{R: 0x2b, G: 0x2f, B: 0x36, A: 0xff}, color.NRGBA{R: 0x3d, G: 0xa5, B: 0x6b, A: 0xff}
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			c := bg
			if d := x + y - side; d > -side/10 && d < side/10 {
				c = band
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	placeholderCache[side] = buf.Bytes()
	return placeholderCache[side]
}
