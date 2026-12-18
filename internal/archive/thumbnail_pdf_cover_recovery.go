package archive

import (
	"bytes"
	"image"
)

var pngFileSignature = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}

// IsPDFPlaceholder recognizes the deterministic fallback image created
// by generateTextCover("*.pdf", ...). It deliberately checks the PNG signature,
// layout and alpha pattern so normal uploaded/metadata covers are never removed.
func IsPDFPlaceholder(data []byte) bool {
	if len(data) < len(pngFileSignature) || !bytes.Equal(data[:len(pngFileSignature)], pngFileSignature) {
		return false
	}

	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil || format != "png" {
		return false
	}

	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	const (
		iconTop    = 120
		iconWidth  = 160
		iconHeight = 200
		glyphScale = 4
		charWidth  = 24
	)
	if width < iconWidth || height <= iconTop+iconHeight {
		return false
	}

	iconLeft := (width - iconWidth) / 2
	textStartX := width/2 - len("PDF")*charWidth/2
	textStartY := iconTop + iconHeight/2 - (7*glyphScale)/2

	alphaAt := func(x, y int) uint8 {
		_, _, _, alpha := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
		return uint8(alpha >> 8)
	}

	// Generated cover structure: opaque background, translucent icon, thin
	// translucent border, and the single supported "P" glyph (D/F are absent).
	if alphaAt(0, 0) != 255 ||
		alphaAt(iconLeft+1, iconTop+1) != 25 ||
		alphaAt(iconLeft, iconTop+10) != 15 {
		return false
	}

	textPixels := [][2]int{
		{textStartX, textStartY},
		{textStartX + 12, textStartY},
		{textStartX, textStartY + 4},
		{textStartX + 16, textStartY + 4},
		{textStartX, textStartY + 12},
		{textStartX, textStartY + 24},
	}
	for _, point := range textPixels {
		if alphaAt(point[0], point[1]) != 180 {
			return false
		}
	}

	blankPixels := [][2]int{
		{textStartX + 16, textStartY},
		{textStartX + 4, textStartY + 4},
		{textStartX + charWidth, textStartY},
		{textStartX + 2*charWidth, textStartY},
	}
	for _, point := range blankPixels {
		if alphaAt(point[0], point[1]) != 25 {
			return false
		}
	}

	return true
}
