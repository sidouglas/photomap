// Package server exposes the HTTP API and serves the embedded SPA.
package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"photomap/internal/media"
	"photomap/internal/scan"
	"photomap/internal/store"
	"photomap/internal/thumb"
)

type Server struct {
	db        *store.DB
	scanner   *scan.Scanner
	cacheDir  string
	ffmpeg    string
	webFS     fs.FS
	thumbGate chan struct{} // bounds concurrent thumbnail decodes (RAM guard)
}

func New(db *store.DB, scanner *scan.Scanner, cacheDir, ffmpeg string, webFS fs.FS) *Server {
	return &Server{
		db:        db,
		scanner:   scanner,
		cacheDir:  cacheDir,
		ffmpeg:    ffmpeg,
		webFS:     webFS,
		thumbGate: make(chan struct{}, 1), // concurrency 1 on a 512 MB box
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/media", s.handleList)
	mux.HandleFunc("GET /api/media/{id}", s.handleItem)
	mux.HandleFunc("GET /api/map", s.handleMap)
	mux.HandleFunc("GET /api/thumb/{id}", s.handleThumb)
	mux.HandleFunc("GET /api/file/{id}", s.handleFile)
	mux.HandleFunc("POST /api/scan", s.handleScanStart)
	mux.HandleFunc("GET /api/scan/status", s.handleScanStatus)

	// SPA + static assets from the embedded web dir.
	mux.Handle("/", http.FileServer(http.FS(s.webFS)))
	return mux
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.ListFilter{
		Query:  q.Get("q"),
		HasGeo: q.Get("geo") == "1",
		Limit:  atoiDefault(q.Get("limit"), 200),
		Offset: atoiDefault(q.Get("offset"), 0),
	}
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.From = t
		}
	}
	if v := q.Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.To = t
		}
	}
	items, err := s.db.List(f)
	if err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, items)
}

func (s *Server) handleItem(w http.ResponseWriter, r *http.Request) {
	it, err := s.lookup(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, it)
}

func (s *Server) handleMap(w http.ResponseWriter, r *http.Request) {
	// All geotagged items as lightweight points for the map layer.
	items, err := s.db.List(store.ListFilter{HasGeo: true})
	if err != nil {
		httpError(w, err)
		return
	}
	type pt struct {
		ID   int64      `json:"id"`
		Lat  float64    `json:"lat"`
		Lon  float64    `json:"lon"`
		Kind media.Kind `json:"kind"`
	}
	pts := make([]pt, 0, len(items))
	for _, it := range items {
		if it.Lat != nil && it.Lon != nil {
			pts = append(pts, pt{it.ID, *it.Lat, *it.Lon, it.Kind})
		}
	}
	writeJSON(w, pts)
}

func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
	it, err := s.lookup(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Don't keep retrying a file whose grid thumbnail already failed to build.
	if it.ThumbStatus == "failed" {
		http.Error(w, "thumbnail unavailable", http.StatusNotFound)
		return
	}
	maxDim := 320
	grid := true
	if r.URL.Query().Get("size") == "preview" {
		maxDim, grid = 1280, false
	}
	cachePath := filepath.Join(s.cacheDir, "thumbs", strconv.Itoa(maxDim), strconv.FormatInt(it.ID, 10)+".jpg")

	if _, statErr := os.Stat(cachePath); statErr != nil {
		// Acquire the RAM-guard gate, but give up if the client disconnects so
		// one slow/wedged build can't block every later request forever.
		select {
		case s.thumbGate <- struct{}{}:
		case <-r.Context().Done():
			http.Error(w, "cancelled", 499)
			return
		}
		var gerr error
		if _, statErr := os.Stat(cachePath); statErr != nil {
			gerr = s.buildThumb(it, cachePath, maxDim)
		}
		<-s.thumbGate
		if gerr != nil {
			if grid {
				_ = s.db.MarkThumb(it.ID, "failed")
			}
			http.Error(w, "thumbnail unavailable", http.StatusNotFound)
			return
		}
		if grid {
			_ = s.db.MarkThumb(it.ID, "ready")
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=604800")
	http.ServeFile(w, r, cachePath)
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	it, err := s.lookup(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	path := it.Path
	// ?proxy=1 serves the GoPro .LRV low-res H.264 proxy for HEVC clips the
	// browser can't play natively.
	if r.URL.Query().Get("proxy") == "1" {
		lrv := siblingWithExt(it.Path, ".lrv")
		if lrv == "" {
			http.NotFound(w, r)
			return
		}
		path = lrv
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		httpError(w, err)
		return
	}
	// ServeContent handles Range requests (seeking/scrubbing video).
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}

func (s *Server) handleScanStart(w http.ResponseWriter, r *http.Request) {
	started := s.scanner.Start()
	writeJSON(w, map[string]any{"started": started, "status": s.scanner.Status()})
}

func (s *Server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.scanner.Status())
}

// buildThumb writes a thumbnail for it into dst. Photos decode in pure Go;
// videos prefer a GoPro .THM sidecar (a JPEG — cheap) and otherwise grab a
// poster frame with ffmpeg.
func (s *Server) buildThumb(it media.Item, dst string, maxDim int) error {
	if it.Kind == media.KindPhoto {
		return thumb.Generate(it.Path, dst, maxDim)
	}
	if thm := siblingWithExt(it.Path, ".thm"); thm != "" {
		if err := thumb.Generate(thm, dst, maxDim); err == nil {
			return nil
		}
	}
	seek := 1.0
	if it.Duration > 0 && it.Duration < 2 {
		seek = it.Duration / 2
	}
	return thumb.GenerateVideo(s.ffmpeg, it.Path, dst, maxDim, seek)
}

// siblingWithExt returns the path of a companion file with the given extension
// (same basename), trying lower- and upper-case, or "" if none exists.
func siblingWithExt(path, ext string) string {
	base := strings.TrimSuffix(path, filepath.Ext(path))
	for _, e := range []string{ext, strings.ToUpper(ext)} {
		cand := base + e
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return cand
		}
	}
	return ""
}

// --- helpers ---

func (s *Server) lookup(r *http.Request) (media.Item, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return media.Item{}, err
	}
	return s.db.Get(id)
}

func atoiDefault(s string, def int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, err error) {
	http.Error(w, err.Error(), http.StatusInternalServerError)
}
