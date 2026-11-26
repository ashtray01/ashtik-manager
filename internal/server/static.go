package server

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/webassets"
)

// handleStatic serves the embedded SPA or the dev server directory. Unknown
// extensionless paths fall back to index.html so client-side routing works.
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/healthz" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var fsys http.FileSystem
	if dir := s.deps.Config.DevWebDir; dir != "" {
		fsys = http.Dir(dir)
	} else {
		sub, err := fs.Sub(webassets.Dist, "dist")
		if err != nil {
			http.Error(w, "frontend not available", http.StatusInternalServerError)
			return
		}
		fsys = http.FS(sub)
	}

	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	if !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}

	f, err := fsys.Open(name)
	if err != nil {
		if path.Ext(name) == "" {
			s.serveIndex(w, r, fsys)
			return
		}
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		s.serveIndex(w, r, fsys)
		return
	}

	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	seeker, ok := f.(interface {
		Seek(int64, int) (int64, error)
	})
	if ok {
		_, _ = seeker.Seek(0, 0)
	}
	http.ServeContent(w, r, name, time.Time{}, f)
}

func (s *Server) serveIndex(w http.ResponseWriter, r *http.Request, fsys http.FileSystem) {
	f, err := fsys.Open("index.html")
	if err != nil {
		http.Error(w, "frontend not built", http.StatusNotFound)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "index.html", time.Time{}, f)
}
