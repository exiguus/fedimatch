// Site icons, generated deterministically at sitegen time: an accent square
// with a white three-node network glyph, matching the fediverse map theme.
// Generating instead of committing binary files keeps every change a
// reviewable git diff and the output reproducible.
package sitegen

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

const (
	faviconFileName    = "favicon.ico"
	faviconPNGFileName = "favicon.png"
	appleTouchFileName = "apple-touch-icon.png"

	faviconPNGSize = 48
	appleTouchSize = 180

	icoSmallSize  = 16
	icoMediumSize = 32
	icoLargeSize  = 48

	// Geometry, relative to the icon size.
	cornerDivisor     = 6
	nodeRadiusDivisor = 9
	lineWidthDivisor  = 16
	halfDivisor       = 2
	minLineWidth      = 1

	// Node positions as fractions of the icon size.
	nodeLeftX   = 0.28
	nodeLeftY   = 0.32
	nodeRightX  = 0.72
	nodeRightY  = 0.32
	nodeBottomX = 0.50
	nodeBottomY = 0.72

	// Accent background (#2b6cb0) and white foreground channels.
	bgRed     = 0x2b
	bgGreen   = 0x6c
	bgBlue    = 0xb0
	fgChannel = 0xff

	// ICO container fields.
	icoType      = 1
	icoPlanes    = 1
	icoBitCount  = 32
	icoHeaderLen = 6
	icoEntryLen  = 16
)

// writeIcons generates favicon.ico, favicon.png and apple-touch-icon.png in
// the site root; every page's head links them.
func (g *Generator) writeIcons() error {
	ico, err := buildICO()
	if err != nil {
		return fmt.Errorf("build favicon: %w", err)
	}
	pngIcon, err := renderPNG(faviconPNGSize, true)
	if err != nil {
		return fmt.Errorf("render favicon png: %w", err)
	}
	touchIcon, err := renderPNG(appleTouchSize, false)
	if err != nil {
		return fmt.Errorf("render apple touch icon: %w", err)
	}
	files := []struct {
		name string
		data []byte
	}{
		{name: faviconFileName, data: ico},
		{name: faviconPNGFileName, data: pngIcon},
		{name: appleTouchFileName, data: touchIcon},
	}
	for _, file := range files {
		path := filepath.Join(g.store.SiteDir(), file.name)
		if werr := os.WriteFile(path, file.data, filePerm); werr != nil {
			return fmt.Errorf("write %s: %w", path, werr)
		}
	}
	return nil
}

// renderPNG draws the icon at size pixels and PNG-encodes it. Browser icons
// get rounded corners; the apple touch icon stays a full square.
func renderPNG(size int, rounded bool) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, drawIcon(size, rounded)); err != nil {
		return nil, fmt.Errorf("encode icon: %w", err)
	}
	return buf.Bytes(), nil
}

// drawIcon renders the accent background and the white network glyph.
func drawIcon(size int, rounded bool) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	background := color.RGBA{R: bgRed, G: bgGreen, B: bgBlue, A: fgChannel}
	foreground := color.RGBA{R: fgChannel, G: fgChannel, B: fgChannel, A: fgChannel}
	fillBackground(img, background, rounded)

	scale := float64(size)
	leftX, leftY := nodeLeftX*scale, nodeLeftY*scale
	rightX, rightY := nodeRightX*scale, nodeRightY*scale
	bottomX, bottomY := nodeBottomX*scale, nodeBottomY*scale
	lineWidth := math.Max(minLineWidth, scale/lineWidthDivisor)
	drawLine(img, leftX, leftY, rightX, rightY, lineWidth, foreground)
	drawLine(img, leftX, leftY, bottomX, bottomY, lineWidth, foreground)
	drawLine(img, rightX, rightY, bottomX, bottomY, lineWidth, foreground)
	radius := scale / nodeRadiusDivisor
	fillCircle(img, leftX, leftY, radius, foreground)
	fillCircle(img, rightX, rightY, radius, foreground)
	fillCircle(img, bottomX, bottomY, radius, foreground)
	return img
}

// fillBackground fills the icon with col, optionally rounding the corners.
func fillBackground(img *image.RGBA, col color.RGBA, rounded bool) {
	side := float64(img.Bounds().Dx())
	radius := side / cornerDivisor
	forEachPixel(img, func(pointX, pointY float64) {
		if rounded && !insideRoundedSquare(pointX, pointY, side, radius) {
			return
		}
		img.SetRGBA(int(pointX), int(pointY), col)
	})
}

// insideRoundedSquare reports whether the point lies inside the square of
// the given side length with the given corner radius.
func insideRoundedSquare(pointX, pointY, side, radius float64) bool {
	half := side / halfDivisor
	deltaX := math.Abs(pointX-half) - (half - radius)
	deltaY := math.Abs(pointY-half) - (half - radius)
	if deltaX <= 0 || deltaY <= 0 {
		return true
	}
	return deltaX*deltaX+deltaY*deltaY <= radius*radius
}

// forEachPixel calls fn with the coordinates of every pixel of img.
func forEachPixel(img *image.RGBA, fn func(pointX, pointY float64)) {
	bounds := img.Bounds()
	for posY := bounds.Min.Y; posY < bounds.Max.Y; posY++ {
		for posX := bounds.Min.X; posX < bounds.Max.X; posX++ {
			fn(float64(posX), float64(posY))
		}
	}
}

// fillCircle sets every pixel within radius of the center to col.
func fillCircle(img *image.RGBA, centerX, centerY, radius float64, col color.RGBA) {
	forEachPixel(img, func(pointX, pointY float64) {
		deltaX := pointX - centerX
		deltaY := pointY - centerY
		if deltaX*deltaX+deltaY*deltaY <= radius*radius {
			img.SetRGBA(int(pointX), int(pointY), col)
		}
	})
}

// drawLine draws a segment of the given width between two points.
func drawLine(img *image.RGBA, startX, startY, endX, endY, width float64, col color.RGBA) {
	halfWidth := width / halfDivisor
	forEachPixel(img, func(pointX, pointY float64) {
		if distanceToSegment(pointX, pointY, startX, startY, endX, endY) <= halfWidth {
			img.SetRGBA(int(pointX), int(pointY), col)
		}
	})
}

// distanceToSegment returns the distance from the point to the segment.
func distanceToSegment(pointX, pointY, startX, startY, endX, endY float64) float64 {
	deltaX := endX - startX
	deltaY := endY - startY
	lengthSquared := deltaX*deltaX + deltaY*deltaY
	if lengthSquared == 0 {
		return math.Hypot(pointX-startX, pointY-startY)
	}
	fraction := ((pointX-startX)*deltaX + (pointY-startY)*deltaY) / lengthSquared
	fraction = math.Max(0, math.Min(1, fraction))
	return math.Hypot(pointX-(startX+fraction*deltaX), pointY-(startY+fraction*deltaY))
}

// buildICO packs the icon rendered at the ICO sizes into a PNG-in-ICO
// container, which all modern browsers accept.
//
//nolint:gosec // G115: ICO fields are fixed-width by format; the image count is bounded by construction.
func buildICO() ([]byte, error) {
	sizes := []int{icoSmallSize, icoMediumSize, icoLargeSize}
	images := make([][]byte, 0, len(sizes))
	for _, size := range sizes {
		data, err := renderPNG(size, true)
		if err != nil {
			return nil, fmt.Errorf("render ico size %d: %w", size, err)
		}
		images = append(images, data)
	}

	var buf bytes.Buffer
	header := make([]byte, icoHeaderLen)
	binary.LittleEndian.PutUint16(header[2:4], icoType)
	binary.LittleEndian.PutUint16(header[4:6], uint16(len(images)))
	buf.Write(header)

	offset := icoHeaderLen + icoEntryLen*len(images)
	for idx, data := range images {
		buf.Write(icoEntry(sizes[idx], len(data), offset))
		offset += len(data)
	}
	for _, data := range images {
		buf.Write(data)
	}
	return buf.Bytes(), nil
}

// icoEntry builds one ICO directory entry for a PNG image of the given size.
//
//nolint:gosec // G115: ICO fields are fixed-width by format; sizes and offsets are bounded by construction (< 4MB).
func icoEntry(size, dataLen, offset int) []byte {
	entry := make([]byte, icoEntryLen)
	entry[0] = byte(size)
	entry[1] = byte(size)
	binary.LittleEndian.PutUint16(entry[4:6], icoPlanes)
	binary.LittleEndian.PutUint16(entry[6:8], icoBitCount)
	binary.LittleEndian.PutUint32(entry[8:12], uint32(dataLen))
	binary.LittleEndian.PutUint32(entry[12:16], uint32(offset))
	return entry
}
