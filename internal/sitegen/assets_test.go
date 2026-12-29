package sitegen_test

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/exiguus/fedimatch/internal/sitegen"
)

// Asset expectations shared by the tests below.
const (
	testFaviconPNGSize  = 48
	testAppleTouchSize  = 180
	testICOType         = 1
	testICOImageCount   = 3
	testICOHeaderLength = 6
	testRobotsContent   = "User-agent: *\nDisallow: /\n"
)

// generateAssetSite builds the fixture site and returns its directory.
func generateAssetSite(t *testing.T) string {
	t.Helper()
	store := newTestStore(t)
	writeFixtures(t, store)
	generator := sitegen.NewGeneratorWithClock(store, testLogger(), fixedNow, testHighlightMinScore, testBaseURL)
	if err := generator.Generate(goldenScores(), goldenBreakdowns()); err != nil {
		t.Fatalf("generate: %v", err)
	}
	return store.SiteDir()
}

func TestRobotsTXT(t *testing.T) {
	t.Parallel()
	siteDir := generateAssetSite(t)
	data, err := os.ReadFile(filepath.Join(siteDir, "robots.txt"))
	if err != nil {
		t.Fatalf("read robots.txt: %v", err)
	}
	if string(data) != testRobotsContent {
		t.Errorf("robots.txt = %q, want %q", data, testRobotsContent)
	}
}

func TestGeneratedIcons(t *testing.T) {
	t.Parallel()
	siteDir := generateAssetSite(t)

	ico, err := os.ReadFile(filepath.Join(siteDir, "favicon.ico"))
	if err != nil {
		t.Fatalf("read favicon.ico: %v", err)
	}
	if len(ico) < testICOHeaderLength {
		t.Fatalf("favicon.ico too short: %d bytes", len(ico))
	}
	if got := binary.LittleEndian.Uint16(ico[2:4]); got != testICOType {
		t.Errorf("ICO type = %d, want %d", got, testICOType)
	}
	if got := binary.LittleEndian.Uint16(ico[4:6]); got != testICOImageCount {
		t.Errorf("ICO image count = %d, want %d", got, testICOImageCount)
	}

	for name, wantSize := range map[string]int{
		"favicon.png":          testFaviconPNGSize,
		"apple-touch-icon.png": testAppleTouchSize,
	} {
		data, rerr := os.ReadFile(filepath.Join(siteDir, name))
		if rerr != nil {
			t.Fatalf("read %s: %v", name, rerr)
		}
		config, derr := png.DecodeConfig(bytes.NewReader(data))
		if derr != nil {
			t.Fatalf("decode %s: %v", name, derr)
		}
		if config.Width != wantSize || config.Height != wantSize {
			t.Errorf("%s dimensions = %dx%d, want %d", name, config.Width, config.Height, wantSize)
		}
	}
}

// TestNoExternalEmbeddings guards the self-containment invariant: no page may
// load scripts, images, frames or stylesheets from external origins. Plain
// hyperlinks (<a href>) are deliberately not matched — linking out to
// fediverse profiles and tag pages is desired, embedding external resources
// is not.
func TestNoExternalEmbeddings(t *testing.T) {
	t.Parallel()
	siteDir := generateAssetSite(t)
	embedPattern := regexp.MustCompile(`<(script|img|iframe|link|source|video|audio)\b[^>]*(src|href)="https?://`)
	cssPattern := regexp.MustCompile(`url\(\s*['"]?https?://`)

	walkErr := filepath.WalkDir(siteDir, func(path string, entry fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if entry.IsDir() {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		switch {
		case strings.HasSuffix(entry.Name(), ".html"):
			if match := embedPattern.Find(data); match != nil {
				t.Errorf("external embedding in %s: %s", path, match)
			}
		case strings.HasSuffix(entry.Name(), ".css"):
			if match := cssPattern.Find(data); match != nil {
				t.Errorf("external CSS reference in %s: %s", path, match)
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walk site: %v", walkErr)
	}
}
