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
	"photomap/internal/gpmf"
	"photomap/internal/media"
	"photomap/internal/mp4"
	"photomap/internal/store"
)

type Status struct {
	Running   bool      `json:"running"`
	StartedAt time.Time `json:"started_at,omitempty"`
	Seen      int       `json:"seen"`
	Added     int       `json:"added"`
	Updated   int       `json:"updated"`
	Skipped   int       `json:"skipped"`
	Removed   int       `json:"removed"`
	Errors    int       `json:"errors"`
	Current   string    `json:"current,omitempty"`
}

type Scanner struct {
	db      *store.DB
	library string

	mu     sync.Mutex
	status Status
}

func New(db *store.DB, library string) *Scanner {
	return &Scanner{db: db, library: library}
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

	// Guard against pruning on a vanished/unmounted library: confirm the root
	// is a readable directory before trusting "not seen" to mean "deleted".
	rootOK := false
	if fi, err := os.Stat(s.library); err == nil && fi.IsDir() {
		rootOK = true
	} else {
		log.Printf("scan: library root not readable (%s): %v", s.library, err)
		s.bump(func(st *Status) { st.Errors++ })
	}

	var rootErr bool
	if rootOK {
		err = filepath.WalkDir(s.library, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if path == s.library { // couldn't read the root itself
					rootErr = true
				}
				s.bump(func(st *Status) { st.Errors++ })
				return nil // keep going past unreadable entries
			}
			if d.IsDir() {
				// Prune Synology system folders (@eaDir thumbnail caches, #recycle, …).
				if path != s.library && media.SkipDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			kind, ok := media.Classify(path)
			if !ok {
				return nil
			}
			s.bump(func(st *Status) { st.Seen++; st.Current = path })
			s.index(path, kind, runID)
			return nil
		})
		if err != nil {
			log.Printf("scan: walk: %v", err)
		}
	}

	// Prune rows for files that have disappeared — only after a clean walk of a
	// readable root, so a transient unmount can't wipe the index.
	if rootOK && !rootErr && err == nil {
		if n, perr := s.db.PruneMissing(runID); perr != nil {
			log.Printf("scan: prune: %v", perr)
		} else if n > 0 {
			log.Printf("scan: pruned %d missing file(s)", n)
			s.bump(func(st *Status) { st.Removed += n })
		}
	}

	st := s.Status()
	if runID != 0 {
		_ = s.db.FinishScan(runID, st.Added, st.Updated, st.Errors)
	}
	s.bump(func(st *Status) { st.Running = false; st.Current = "" })
	log.Printf("scan: done seen=%d added=%d updated=%d skipped=%d errors=%d",
		st.Seen, st.Added, st.Updated, st.Skipped, st.Errors)
}

func (s *Scanner) index(path string, kind media.Kind, runID int64) {
	// A corrupt/hostile file must never crash the scan (and thus the service):
	// recover, record it, and move on so indexing can still finish.
	defer func() {
		if r := recover(); r != nil {
			log.Printf("scan: recovered from panic on %s: %v", path, r)
			s.bump(func(st *Status) { st.Errors++ })
		}
	}()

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
			_ = s.db.Touch(path, runID) // mark seen so it isn't pruned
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
		// Pure-Go MP4 container parse — no ffmpeg/ffprobe dependency.
		if m, err := mp4.Probe(path); err == nil {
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
		// No standard location atom? Read GoPro GPMF telemetry (the gpmd track).
		if it.Lat == nil {
			blob, ok, err := mp4.ExtractGPMF(path, 0)
			switch {
			case err != nil:
				log.Printf("scan: gpmf %s: %v", path, err)
				s.bump(func(st *Status) { st.Errors++ })
			case ok:
				if fix, found := gpmf.ExtractFirstFix(blob); found {
					lat, lon := fix.Lat, fix.Lon
					it.Lat, it.Lon = &lat, &lon
					it.GeoSource = media.GeoFile
					if it.TakenAt.IsZero() && !fix.Time.IsZero() {
						it.TakenAt = fix.Time
					}
				}
			}
		}
	}

	if it.TakenAt.IsZero() {
		// No EXIF/container date (e.g. WhatsApp strips it) — try the date in the
		// filename before falling back to the file's mtime.
		if t, ok := media.DateFromFilename(filepath.Base(path)); ok {
			it.TakenAt = t
		}
	}
	if it.TakenAt.IsZero() {
		it.TakenAt = mtime // last resort: file time
	}
	// Pin the recorded wall-clock to UTC so it displays identically everywhere
	// (EXIF is zoneless; GoPro writes local time into the "UTC" field).
	it.TakenAt = media.WallClockUTC(it.TakenAt)

	_, _, found, _ := s.db.StatOf(path)
	if err := s.db.Upsert(it, runID); err != nil {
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
