// Package scan walks the library read-only and indexes it into the store.
// Manual trigger only (no background watcher) — see plan.
package scan

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"photomap/internal/exifmeta"
	"photomap/internal/gopro"
	"photomap/internal/media"
	"photomap/internal/store"
	"photomap/internal/videometa"
)

type Status struct {
	Running   bool      `json:"running"`
	StartedAt time.Time `json:"started_at,omitempty"`
	Seen      int       `json:"seen"`
	Added     int       `json:"added"`
	Updated   int       `json:"updated"`
	Skipped   int       `json:"skipped"`
	Errors    int       `json:"errors"`
	Current   string    `json:"current,omitempty"`
}

type Scanner struct {
	db      *store.DB
	library string
	ffmpeg  string
	ffprobe string

	mu     sync.Mutex
	status Status
}

func New(db *store.DB, library, ffmpeg, ffprobe string) *Scanner {
	return &Scanner{db: db, library: library, ffmpeg: ffmpeg, ffprobe: ffprobe}
}

func (s *Scanner) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Start kicks off a scan in the background. It is a no-op if one is running.
// Returns true if a new scan was started.
func (s *Scanner) Start() bool {
	s.mu.Lock()
	if s.status.Running {
		s.mu.Unlock()
		return false
	}
	s.status = Status{Running: true, StartedAt: time.Now()}
	s.mu.Unlock()

	go s.run()
	return true
}

func (s *Scanner) run() {
	runID, err := s.db.StartScan()
	if err != nil {
		log.Printf("scan: start row: %v", err)
	}

	err = filepath.WalkDir(s.library, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			s.bump(func(st *Status) { st.Errors++ })
			return nil // keep going past unreadable entries
		}
		if d.IsDir() {
			return nil
		}
		kind, ok := media.Classify(path)
		if !ok {
			return nil
		}
		s.bump(func(st *Status) { st.Seen++; st.Current = path })
		s.index(path, kind)
		return nil
	})
	if err != nil {
		log.Printf("scan: walk: %v", err)
	}

	st := s.Status()
	if runID != 0 {
		_ = s.db.FinishScan(runID, st.Added, st.Updated, st.Errors)
	}
	s.bump(func(st *Status) { st.Running = false; st.Current = "" })
	log.Printf("scan: done seen=%d added=%d updated=%d skipped=%d errors=%d",
		st.Seen, st.Added, st.Updated, st.Skipped, st.Errors)
}

func (s *Scanner) index(path string, kind media.Kind) {
	info, err := os.Stat(path)
	if err != nil {
		s.bump(func(st *Status) { st.Errors++ })
		return
	}
	mtime := info.ModTime()
	size := info.Size()

	// Incremental: skip unchanged files. Compare at second resolution because
	// the stored mtime is persisted as unix seconds.
	if prevMT, prevSize, found, err := s.db.StatOf(path); err == nil && found {
		if prevSize == size && prevMT.Unix() == mtime.Unix() {
			s.bump(func(st *Status) { st.Skipped++ })
			return
		}
	}

	it := media.Item{
		Path:  path,
		Kind:  kind,
		Size:  size,
		MTime: mtime,
	}

	switch kind {
	case media.KindPhoto:
		if m, err := exifmeta.ReadPhoto(path); err == nil {
			it.Width, it.Height = m.Width, m.Height
			it.CameraMake, it.CameraModel = m.Make, m.Model
			if !m.TakenAt.IsZero() {
				it.TakenAt = m.TakenAt
			}
			if m.HasGPS {
				lat, lon := m.Lat, m.Lon
				it.Lat, it.Lon = &lat, &lon
				it.GeoSource = media.GeoFile
			}
		}
	case media.KindVideo:
		if m, err := videometa.Probe(s.ffprobe, path); err == nil {
			it.Width, it.Height = m.Width, m.Height
			it.Duration, it.Codec = m.Duration, m.Codec
			if !m.TakenAt.IsZero() {
				it.TakenAt = m.TakenAt
			}
			if m.HasGPS {
				lat, lon := m.Lat, m.Lon
				it.Lat, it.Lon = &lat, &lon
				it.GeoSource = media.GeoFile
			}
		}
		// No standard location tag? Try GoPro GPMF telemetry (the gpmd stream).
		if it.Lat == nil {
			fix, found, err := gopro.ExtractFix(s.ffmpeg, s.ffprobe, path)
			switch {
			case err != nil:
				// Don't let a failed extraction masquerade as "no GPS": log it
				// and count it, so an incremental rescan can be forced later.
				log.Printf("scan: gpmf %s: %v", path, err)
				s.bump(func(st *Status) { st.Errors++ })
			case found:
				lat, lon := fix.Lat, fix.Lon
				it.Lat, it.Lon = &lat, &lon
				it.GeoSource = media.GeoFile
				if it.TakenAt.IsZero() && !fix.Time.IsZero() {
					it.TakenAt = fix.Time
				}
			}
		}
	}

	if it.TakenAt.IsZero() {
		it.TakenAt = mtime // fall back to file time
	}

	_, _, found, _ := s.db.StatOf(path)
	if err := s.db.Upsert(it); err != nil {
		s.bump(func(st *Status) { st.Errors++ })
		return
	}
	if found {
		s.bump(func(st *Status) { st.Updated++ })
	} else {
		s.bump(func(st *Status) { st.Added++ })
	}
}

func (s *Scanner) bump(f func(*Status)) {
	s.mu.Lock()
	f(&s.status)
	s.mu.Unlock()
}
