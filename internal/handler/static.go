package handler

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

// indexFileName is the entry page of the generated static website.
const indexFileName = "index.html"

// placeholderPage is served at / when no static website has been generated
// yet.
const placeholderPage = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>fedimatch</title>
</head>
<body>
<h1>fedimatch</h1>
<p>No static website has been generated yet.</p>
<p>Run <code>fedimatch sitegen</code> (or the full <code>fedimatch run</code>
pipeline) to generate it from the markdown data files.</p>
</body>
</html>
`

// RegisterStatic serves the generated static website from siteDir at the
// root path. Other registered patterns (health, status) keep precedence.
// When no site has been generated yet, a placeholder page is returned
// instead of a 404.
func RegisterStatic(mux *http.ServeMux, siteDir string) {
	fileServer := http.FileServer(http.Dir(siteDir))
	mux.HandleFunc("/", func(writer http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/" {
			if _, err := os.Stat(filepath.Join(siteDir, indexFileName)); err != nil {
				writePlaceholder(writer)
				return
			}
		}
		fileServer.ServeHTTP(writer, req)
	})
}

// writePlaceholder writes the "no site yet" page.
func writePlaceholder(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(writer, placeholderPage)
}
