package admin

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"

	"github.com/anthropics/kiro-api-go/internal/platform/logging"
)

//go:embed web
var embeddedWebFS embed.FS

var logger = logging.Logger

func UIRoutes(mux *http.ServeMux) {
	sub, err := fs.Sub(embeddedWebFS, "web")
	if err != nil {
		logger.Fatal("无法加载 Admin UI 静态资源", "err", err)
	}
	fileServer := http.FileServer(http.FS(sub))

	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		serveAdminAsset(w, r, sub, "index.html")
	})
	mux.Handle("/admin/", http.StripPrefix("/admin/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			serveAdminAsset(w, r, sub, "index.html")
			return
		}
		if strings.Contains(path, "..") {
			http.NotFound(w, r)
			return
		}
		if _, err := fs.Stat(sub, path); err != nil {
			serveAdminAsset(w, r, sub, "index.html")
			return
		}
		fileServer.ServeHTTP(w, r)
	})))
}

func serveAdminAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(name, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	}
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}
