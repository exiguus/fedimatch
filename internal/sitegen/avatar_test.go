package sitegen_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/exiguus/fedimatch/internal/sitegen"
)

// encodeTestPNG renders a solid-color PNG of the given dimensions.
func encodeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test PNG: %v", err)
	}
	return buf.Bytes()
}

func TestProcessAvatarConvertsToWebP(t *testing.T) {
	data := encodeTestPNG(t, 64, 64)
	got := sitegen.ProcessAvatarForTest(data)

	// Result must differ from input (converted to WebP).
	if bytes.Equal(got, data) {
		t.Fatal("expected WebP output, got unchanged PNG data")
	}
	// WebP files start with RIFF....WEBP header.
	if len(got) < 12 || !bytes.Equal(got[0:4], []byte("RIFF")) || !bytes.Equal(got[8:12], []byte("WEBP")) {
		t.Error("output does not have WebP RIFF header")
	}
	// Must be decodable as an image.
	img, format, err := image.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatalf("decode processed avatar: %v", err)
	}
	if format != "webp" {
		t.Errorf("format = %q, want webp", format)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 64 || bounds.Dy() != 64 {
		t.Errorf("dimensions = %dx%d, want 64x64", bounds.Dx(), bounds.Dy())
	}
}

func TestProcessAvatarDownscalesLargeImage(t *testing.T) {
	data := encodeTestPNG(t, 1024, 768)
	got := sitegen.ProcessAvatarForTest(data)

	img, _, err := image.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatalf("decode processed avatar: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != sitegen.MaxAvatarDimensionForTest {
		t.Errorf("width = %d, want %d", bounds.Dx(), sitegen.MaxAvatarDimensionForTest)
	}
	// 768 * 256 / 1024 = 192
	if bounds.Dy() != 192 {
		t.Errorf("height = %d, want 192 (aspect ratio preserved)", bounds.Dy())
	}
}

func TestProcessAvatarTallImage(t *testing.T) {
	data := encodeTestPNG(t, 200, 1000)
	got := sitegen.ProcessAvatarForTest(data)

	img, _, err := image.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatalf("decode processed avatar: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dy() != sitegen.MaxAvatarDimensionForTest {
		t.Errorf("height = %d, want %d", bounds.Dy(), sitegen.MaxAvatarDimensionForTest)
	}
	// 200 * 256 / 1000 = 51.2 → 51
	if bounds.Dx() != 51 {
		t.Errorf("width = %d, want 51 (aspect ratio preserved)", bounds.Dx())
	}
}

func TestProcessAvatarUndecodableData(t *testing.T) {
	data := []byte("not an image at all")
	got := sitegen.ProcessAvatarForTest(data)
	if !bytes.Equal(got, data) {
		t.Error("undecodable data should be returned unchanged")
	}
}

func TestAvatarWebPName(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"user@instance.png", "user@instance.webp"},
		{"user@instance.jpg", "user@instance.webp"},
		{"user@instance.gif", "user@instance.webp"},
		{"user@instance.webp", "user@instance.webp"},
		{"user@instance.avif", "user@instance.webp"},
		{"noext", "noext.webp"},
		{".png", ".webp"},
	}
	for _, tc := range tests {
		got := sitegen.AvatarWebPNameForTest(tc.name)
		if got != tc.want {
			t.Errorf("avatarWebPName(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}
