// Avatars are displayed at 6rem (~96px) on profile pages. This file
// converts source images to lossy WebP (via deepteams/webp, pure Go) and
// downscales larger images to maxAvatarDimension pixels on the longest
// side, preserving aspect ratio. Source files in the data directory are
// never modified. Animated GIFs are reduced to their first frame.
// Undecodable data is returned unchanged so it never breaks sitegen.

package sitegen

import (
	"bytes"
	"image"
	_ "image/gif"  // Registers GIF decoding.
	_ "image/jpeg" // Registers JPEG decoding.
	_ "image/png"  // Registers PNG decoding.
	"path/filepath"
	"strings"

	"github.com/deepteams/webp"
	"golang.org/x/image/draw"
)

// maxAvatarDimension is the maximum width or height in pixels for avatars
// copied into the generated site. The CSS displays avatars at 6rem (~96px);
// 256px gives headroom for high-DPI screens without excessive file sizes.
const maxAvatarDimension = 256

// avatarWebPQuality is the lossy WebP encoding quality for avatars.
// 80 balances file size and visual quality for small profile pictures.
const avatarWebPQuality = 80

// avatarWebPMethod is the WebP encoding effort (0-6). 4 is the default
// trade-off between encoding speed and compression efficiency.
const avatarWebPMethod = 4

// avatarWebPName returns the WebP file name for a source avatar name,
// replacing the extension with .webp.
func avatarWebPName(name string) string {
	ext := filepath.Ext(name)
	return strings.TrimSuffix(name, ext) + ".webp"
}

// processAvatar decodes the source image, downscales it if either dimension
// exceeds maxAvatarDimension, and encodes the result as lossy WebP.
// Undecodable data is returned unchanged so a corrupt avatar never breaks
// sitegen.
func processAvatar(data []byte) []byte {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()

	img := src
	if width > maxAvatarDimension || height > maxAvatarDimension {
		var newW, newH int
		if width >= height {
			newW = maxAvatarDimension
			newH = max(1, height*maxAvatarDimension/width)
		} else {
			newH = maxAvatarDimension
			newW = max(1, width*maxAvatarDimension/height)
		}
		dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)
		img = dst
	}

	var buf bytes.Buffer
	opts := webp.DefaultOptions()
	opts.Quality = avatarWebPQuality
	opts.Method = avatarWebPMethod
	if encErr := webp.Encode(&buf, img, opts); encErr != nil {
		return data
	}
	return buf.Bytes()
}
