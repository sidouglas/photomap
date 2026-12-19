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

	"photomap/internal/exifmeta"
	"photomap/internal/geo"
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
	mux.HandleFunc("GET /api/media/months", s.handleMonths)
	mux.HandleFunc("GET /api/media/{id}", s.handleItem)
	mux.HandleFunc("GET /api/media/{id}/meta", s.handleItemMeta)
	mux.HandleFunc("PUT /api/media/{id}/location", s.handleSetLocation)
	mux.HandleFunc("DELETE /api/media/{id}/location", s.handleClearLocation)
	mux.HandleFunc("GET /api/map", s.handleMap)
	mux.HandleFunc("GET /api/thumb/{id}", s.handleThumb)
	mux.HandleFunc("GET /api/file/{id}", s.handleFile)
	mux.HandleFunc("POST /api/scan", s.handleScanStart)
	mux.HandleFunc("GET /api/scan/status", s.handleScanStatus)

	mux.HandleFunc("GET /api/tags", s.handleTagList)
	mux.HandleFunc("POST /api/media/{id}/tags", s.handleAddTags)
	mux.HandleFunc("DELETE /api/media/{id}/tags", s.handleRemoveTag)

	mux.HandleFunc("GET /api/albums", s.handleAlbumList)
	mux.HandleFunc("POST /api/albums", s.handleAlbumCreate)
	mux.HandleFunc("GET /api/albums/{id}", s.handleAlbumGet)
	mux.HandleFunc("DELETE /api/albums/{id}", s.handleAlbumDelete)
	mux.HandleFunc("POST /api/albums/{id}/items", s.handleAlbumAddItems)
	mux.HandleFunc("DELETE /api/albums/{id}/items/{mediaId}", s.handleAlbumRemoveItem)

	// SPA + static assets from the embedded web dir.
	mux.Handle("/", http.FileServer(http.FS(s.webFS)))
	return mux
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	items, err := s.db.List(listFilter(r))
	if err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, items)
}

// handleMonths returns per-month counts for the same filters as handleList,
// for the timeline date scrubber.
func (s *Server) handleMonths(w http.ResponseWriter, r *http.Request) {
	months, err := s.db.Months(listFilter(r))
	if err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, months)
}

// listFilter parses the shared media-list query parameters.
func listFilter(r *http.Request) store.ListFilter {
	q := r.URL.Query()
	f := store.ListFilter{
		Query:   q.Get("q"),
		HasGeo:  q.Get("geo") == "1",
		Kind:    media.Kind(q.Get("kind")),
		AlbumID: int64(atoiDefault(q.Get("album"), 0)),
		Tag:     q.Get("tag"),
		Limit:   atoiDefault(q.Get("limit"), 200),
		Offset:  atoiDefault(q.Get("offset"), 0),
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
	return f
}

func (s *Server) handleItem(w http.ResponseWriter, r *http.Request) {
	it, err := s.lookup(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, it)
}

// handleItemMeta returns the item plus extended EXIF details (for the info
// panel). Details are read on demand so the index stays small.
func (s *Server) handleItemMeta(w http.ResponseWriter, r *http.Request) {
	it, err := s.lookup(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var details []exifmeta.KV
	if it.Kind == media.KindPhoto {
		details = exifmeta.ReadDetails(it.Path)
	}
	tags, _ := s.db.TagsFor(it.ID)
	place := ""
	if it.Lat != nil && it.Lon != nil {
		place = geo.Lookup(*it.Lat, *it.Lon)
	}
	writeJSON(w, struct {
		media.Item
		Filename string        `json:"filename"`
		Details  []exifmeta.KV `json:"details"`
		Tags     []string      `json:"tags"`
		Place    string        `json:"place,omitempty"`
	}{
		Item:     it,
		Filename: filepath.Base(it.Path),
		Details:  details,
		Tags:     tags,
		Place:    place,
	})
}

// handleSetLocation sets a manual geotag (geo_source=manual), which a rescan
// never overwrites.
func (s *Server) handleSetLocation(w http.ResponseWriter, r *http.Request) {
	it, err := s.lookup(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Pointers so a missing field is rejected rather than defaulting to 0 and
	// silently moving the item to (0,0).
	var body struct {
		Lat *float64 `json:"lat"`
		Lon *float64 `json:"lon"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Lat == nil || body.Lon == nil {
		http.Error(w, "both lat and lon are required", http.StatusBadRequest)
		return
	}
	lat, lon := *body.Lat, *body.Lon
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		http.Error(w, "coordinates out of range", http.StatusBadRequest)
		return
	}
	if err := s.db.SetLocation(it.ID, &lat, &lon, media.GeoManual); err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "lat": lat, "lon": lon, "geo_source": "manual"})
}

// handleClearLocation removes a geotag.
func (s *Server) handleClearLocation(w http.ResponseWriter, r *http.Request) {
	it, err := s.lookup(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.db.SetLocation(it.ID, nil, nil, media.GeoNone); err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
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
	maxDim := 320
	grid := true
	if r.URL.Query().Get("size") == "preview" {
		maxDim, grid = 1280, false
	}
	// Prefer the thumbnail Synology Photos already rendered: no decode, and it
	// covers videos and HEIC without needing ffmpeg.
	if syno := thumb.SynologyThumb(it.Path, !grid); syno != "" {
		if grid && it.ThumbStatus != "ready" {
			_ = s.db.MarkThumb(it.ID, "ready")
		}
		w.Header().Set("Cache-Control", "public, max-age=604800")
		http.ServeFile(w, r, syno)
		return
	}
	// Don't keep retrying a file whose grid thumbnail already failed to build.
	if it.ThumbStatus == "failed" {
		http.Error(w, "thumbnail unavailable", http.StatusNotFound)
		return
	}
	cachePath := filepath.Join(s.cacheDir, "thumbs", strconv.Itoa(maxDim), strconv.FormatInt(it.ID, 10)+".jpg")

	if !cacheFresh(cachePath, it.Path) {
		// Acquire the RAM-guard gate, but give up if the client disconnects so
		// one slow/wedged build can't block every later request forever.
		select {
		case s.thumbGate <- struct{}{}:
		case <-r.Context().Done():
			http.Error(w, "cancelled", 499)
			return
		}
		var gerr error
		if !cacheFresh(cachePath, it.Path) {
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

// --- tags ---

func (s *Server) handleTagList(w http.ResponseWriter, r *http.Request) {
	tags, err := s.db.ListTags()
	if err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, tags)
}

func (s *Server) handleAddTags(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Tags) == 0 {
		http.Error(w, "tags required", http.StatusBadRequest)
		return
	}
	if err := s.db.AddTags(pathInt(r, "id"), body.Tags); err != nil {
		httpError(w, err)
		return
	}
	tags, _ := s.db.TagsFor(pathInt(r, "id"))
	writeJSON(w, map[string]any{"ok": true, "tags": tags})
}

func (s *Server) handleRemoveTag(w http.ResponseWriter, r *http.Request) {
	// Tag name comes via ?name= rather than a path segment, so names like "."
	// or ".." aren't mangled by URL path normalization.
	name := r.URL.Query().Get("name")
	if name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	if err := s.db.RemoveTag(pathInt(r, "id"), name); err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// --- albums ---

func (s *Server) handleAlbumList(w http.ResponseWriter, r *http.Request) {
	albums, err := s.db.ListAlbums()
	if err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, albums)
}

func (s *Server) handleAlbumCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	id, err := s.db.CreateAlbum(strings.TrimSpace(body.Name))
	if err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, map[string]any{"id": id, "name": body.Name})
}

func (s *Server) handleAlbumGet(w http.ResponseWriter, r *http.Request) {
	id := pathInt(r, "id")
	album, err := s.db.GetAlbum(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, album)
}

func (s *Server) handleAlbumDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.db.DeleteAlbum(pathInt(r, "id")); err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAlbumAddItems(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MediaIDs []int64 `json:"media_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.MediaIDs) == 0 {
		http.Error(w, "media_ids required", http.StatusBadRequest)
		return
	}
	if err := s.db.AddToAlbum(pathInt(r, "id"), body.MediaIDs); err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "added": len(body.MediaIDs)})
}

func (s *Server) handleAlbumRemoveItem(w http.ResponseWriter, r *http.Request) {
	if err := s.db.RemoveFromAlbum(pathInt(r, "id"), pathInt(r, "mediaId")); err != nil {
		httpError(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func pathInt(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(r.PathValue(name), 10, 64)
	return n
}

// buildThumb writes a thumbnail for it into dst. Photos decode in pure Go,
// except HEIC/HEIF (HEVC-coded) which go through ffmpeg; videos prefer a GoPro
// .THM sidecar (a JPEG — cheap) and otherwise grab a poster frame with ffmpeg.
func (s *Server) buildThumb(it media.Item, dst string, maxDim int) error {
	if it.Kind == media.KindPhoto {
		if thumb.IsHEIF(it.Path) {
			return thumb.GenerateHEIF(s.ffmpeg, it.Path, dst, maxDim, maxDim <= 320)
		}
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

// cacheFresh reports whether a generated thumbnail exists and is at least as
// new as its source, so an edited original gets a rebuilt thumbnail. If the
// source can't be stat'd, an existing cache file is still served.
func cacheFresh(cachePath, srcPath string) bool {
	c, err := os.Stat(cachePath)
	if err != nil {
		return false
	}
	src, err := os.Stat(srcPath)
	if err != nil {
		return true
	}
	return !c.ModTime().Before(src.ModTime())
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
