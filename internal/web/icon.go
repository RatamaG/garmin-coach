package web

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

// iconSet holds the PNG icons generated at startup. Keeping them in code means
// the repo has no binary image assets to manage, and the same pixel moon is
// used everywhere.
type iconSet struct {
	favicon []byte
	apple   []byte
	small   []byte
	large   []byte
}

func newIconSet() *iconSet {
	return &iconSet{
		favicon: renderIcon(32),
		apple:   renderIcon(180),
		small:   renderIcon(192),
		large:   renderIcon(512),
	}
}

// A 16x16 pixel moon. '#' is the moon, '+' is its inner highlight, '*' is a
// star. The background uses the dashboard's night colour.
var iconPixels = []string{
	".............*..",
	"................",
	"......#####.....",
	"....##+++++.....",
	"...##+++........",
	"..##+++.........",
	"..##++..........",
	"..##++..........",
	"..##++..........",
	"..##+++.........",
	"...##+++........",
	"....##+++++.....",
	"......#####.....",
	"................",
	"...*............",
	"................",
}

var (
	iconBackground = color.RGBA{R: 0x21, G: 0x17, B: 0x26, A: 0xff}
	iconGold       = color.RGBA{R: 0xf0, G: 0xc0, B: 0x5a, A: 0xff}
	iconGoldLight  = color.RGBA{R: 0xf7, G: 0xd9, B: 0x8a, A: 0xff}
	iconStar       = color.RGBA{R: 0xf8, G: 0xea, B: 0xd4, A: 0xff}
)

func renderIcon(size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: iconBackground}, image.Point{}, draw.Src)

	cell := size / 16
	offset := (size - cell*16) / 2

	for y, row := range iconPixels {
		for x, char := range row {
			var c color.RGBA
			switch char {
			case '#':
				c = iconGold
			case '+':
				c = iconGoldLight
			case '*':
				c = iconStar
			default:
				continue
			}
			x0 := offset + x*cell
			y0 := offset + y*cell
			draw.Draw(img, image.Rect(x0, y0, x0+cell, y0+cell), &image.Uniform{C: c}, image.Point{}, draw.Src)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}
