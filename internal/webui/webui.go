// Package webui serves the embedded management shell. API authentication is
// independent of the page switch; the shell never embeds credentials.
package webui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// dist contains the Vite-built Vue 3 + TypeScript + Tailwind CSS v4 bundle.
//
//go:embed dist
var embedded embed.FS

type Service struct {
	enabled atomic.Bool
	files   fs.FS
}

type State struct {
	Enabled bool `json:"enabled"`
}

func New(enabled bool) *Service {
	files, _ := fs.Sub(embedded, "dist")
	s := &Service{files: files}
	s.enabled.Store(enabled)
	return s
}

func (s *Service) SetEnabled(enabled bool) { s.enabled.Store(enabled) }
func (s *Service) Status() State           { return State{Enabled: s.enabled.Load()} }

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	if !s.enabled.Load() {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	if !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	info, err := fs.Stat(s.files, name)
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.files, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}
