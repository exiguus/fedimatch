// Vendored third-party browser assets, embedded into the binary and copied
// into the generated site so it is fully self-contained: map charts load
// mermaid from the site's own origin instead of a CDN, which keeps the
// strict Content-Security-Policy (script-src 'self') working and avoids
// third-party requests. Update deliberately with `make vendor-mermaid`.
package sitegen

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
)

// vendorDirName is the site-relative directory holding vendored assets.
const vendorDirName = "vendor"

// vendorFS holds the vendored browser assets below vendor/.
//
//go:embed vendor
var vendorFS embed.FS

// writeVendor copies the vendored browser assets into the site. The
// license file ships with the bundle so the generated site carries the
// mermaid MIT attribution.
func (g *Generator) writeVendor() error {
	for _, name := range []string{"mermaid.min.js", "LICENSE-mermaid.txt"} {
		rel := vendorDirName + "/" + name
		data, err := vendorFS.ReadFile(rel)
		if err != nil {
			return fmt.Errorf("read embedded %s: %w", rel, err)
		}
		path := filepath.Join(g.store.SiteDir(), rel)
		if merr := os.MkdirAll(filepath.Dir(path), dirPerm); merr != nil {
			return fmt.Errorf("create directory for %s: %w", path, merr)
		}
		if werr := os.WriteFile(path, data, filePerm); werr != nil {
			return fmt.Errorf("write %s: %w", path, werr)
		}
	}
	return nil
}
