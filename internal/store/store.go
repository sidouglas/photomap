// Package store is the SQLite index: schema, migrations, and queries.
// Uses modernc.org/sqlite (pure Go, no cgo) so the binary cross-compiles to
// linux/arm64 with no C toolchain.
package store

import (
	"database/sql"
	"fmt"
	"time"

	"photomap/internal/media"

	_ "modernc.org/sqlite"
)

type DB struct{ sql *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS media (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  path         TEXT NOT NULL UNIQUE,
  kind         TEXT NOT NULL,
  taken_at     INTEGER NOT NULL,          -- unix seconds
  lat          REAL,
  lon          REAL,
  geo_source   TEXT NOT NULL DEFAULT '',  -- '' | 'file' | 'manual'
  width        INTEGER NOT NULL DEFAULT 0,
  height       INTEGER NOT NULL DEFAULT 0,
  duration     REAL NOT NULL DEFAULT 0,
  codec        TEXT NOT NULL DEFAULT '',
  camera_make  TEXT NOT NULL DEFAULT '',
  camera_model TEXT NOT NULL DEFAULT '',
  size         INTEGER NOT NULL DEFAULT 0,
  mtime        INTEGER NOT NULL DEFAULT 0,
  thumb_status TEXT NOT NULL DEFAULT 'pending',
  created_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_media_taken ON media(taken_at DESC);
CREATE INDEX IF NOT EXISTS idx_media_geo   ON media(lat, lon);

CREATE TABLE IF NOT EXISTS albums (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS album_items (
  album_id INTEGER NOT NULL REFERENCES albums(id) ON DELETE CASCADE,
  media_id INTEGER NOT NULL REFERENCES media(id)  ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (album_id, media_id)
);
CREATE TABLE IF NOT EXISTS scan_runs (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  started_at  INTEGER NOT NULL,
  finished_at INTEGER,
  added       INTEGER NOT NULL DEFAULT 0,
  updated     INTEGER NOT NULL DEFAULT 0,
  errors      INTEGER NOT NULL DEFAULT 0
);
`

func Open(path string) (*DB, error) {
	// _pragma busy_timeout avoids "database is locked" when scan writes while
	// the UI reads; journal=WAL improves read/write concurrency.
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)", path)
	sdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Single writer; SQLite does not benefit from many open connections here,
	// and we are RAM-constrained.
	sdb.SetMaxOpenConns(4)
	if _, err := sdb.Exec(schema); err != nil {
		sdb.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	migrate(sdb)
	return &DB{sql: sdb}, nil
}

// migrate applies additive column changes for DBs created by an earlier
// version. A duplicate-column error just means the column is already there.
func migrate(sdb *sql.DB) {
	for _, stmt := range []string{
		`ALTER TABLE media ADD COLUMN codec TEXT NOT NULL DEFAULT ''`,
	} {
		_, _ = sdb.Exec(stmt) // ignore "duplicate column name"
	}
}

func (d *DB) Close() error { return d.sql.Close() }

// StatOf returns the recorded (mtime, size) for a path, so the scanner can skip
// unchanged files. found is false if the path is not indexed yet.
func (d *DB) StatOf(path string) (mtime time.Time, size int64, found bool, err error) {
	var mt int64
	row := d.sql.QueryRow(`SELECT mtime, size FROM media WHERE path = ?`, path)
	switch err = row.Scan(&mt, &size); err {
	case sql.ErrNoRows:
		return time.Time{}, 0, false, nil
	case nil:
		return time.Unix(mt, 0), size, true, nil
	default:
		return time.Time{}, 0, false, err
	}
}

// Upsert inserts or updates a media row by path. On update it preserves a
// manual geotag: lat/lon/geo_source are only overwritten when the existing
// geo_source is not 'manual'.
func (d *DB) Upsert(it media.Item) error {
	var lat, lon any
	if it.Lat != nil {
		lat = *it.Lat
	}
	if it.Lon != nil {
		lon = *it.Lon
	}
	_, err := d.sql.Exec(`
INSERT INTO media
  (path, kind, taken_at, lat, lon, geo_source, width, height, duration, codec,
   camera_make, camera_model, size, mtime, thumb_status, created_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?, 'pending', ?)
ON CONFLICT(path) DO UPDATE SET
  kind=excluded.kind,
  taken_at=excluded.taken_at,
  lat=CASE WHEN media.geo_source='manual' THEN media.lat ELSE excluded.lat END,
  lon=CASE WHEN media.geo_source='manual' THEN media.lon ELSE excluded.lon END,
  geo_source=CASE WHEN media.geo_source='manual' THEN 'manual' ELSE excluded.geo_source END,
  width=excluded.width, height=excluded.height, duration=excluded.duration,
  codec=excluded.codec,
  camera_make=excluded.camera_make, camera_model=excluded.camera_model,
  size=excluded.size, mtime=excluded.mtime`,
		it.Path, string(it.Kind), it.TakenAt.Unix(), lat, lon, string(it.GeoSource),
		it.Width, it.Height, it.Duration, it.Codec, it.CameraMake, it.CameraModel,
		it.Size, it.MTime.Unix(), time.Now().Unix())
	return err
}

// ListFilter narrows the timeline / map queries.
type ListFilter struct {
	From, To   time.Time // zero = unbounded
	HasGeo     bool      // only geotagged items
	Query      string    // substring match on path/camera
	Limit      int
	Offset     int
}

func (d *DB) List(f ListFilter) ([]media.Item, error) {
	q := `SELECT id, path, kind, taken_at, lat, lon, geo_source, width, height,
	             duration, codec, camera_make, camera_model, size, thumb_status
	      FROM media WHERE 1=1`
	var args []any
	if !f.From.IsZero() {
		q += ` AND taken_at >= ?`
		args = append(args, f.From.Unix())
	}
	if !f.To.IsZero() {
		q += ` AND taken_at <= ?`
		args = append(args, f.To.Unix())
	}
	if f.HasGeo {
		q += ` AND lat IS NOT NULL AND lon IS NOT NULL`
	}
	if f.Query != "" {
		q += ` AND (path LIKE ? OR camera_model LIKE ? OR camera_make LIKE ?)`
		like := "%" + f.Query + "%"
		args = append(args, like, like, like)
	}
	// id DESC breaks ties (burst shots, mtime fallbacks) so offset paging is
	// stable and never skips/duplicates rows.
	q += ` ORDER BY taken_at DESC, id DESC`
	if f.Limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, f.Limit, f.Offset)
	}
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanItems(rows)
}

func (d *DB) Get(id int64) (media.Item, error) {
	row := d.sql.QueryRow(`SELECT id, path, kind, taken_at, lat, lon, geo_source,
	    width, height, duration, codec, camera_make, camera_model, size, thumb_status FROM media WHERE id=?`, id)
	return scanItem(row)
}

type scanner interface{ Scan(dest ...any) error }

func scanItem(r scanner) (media.Item, error) {
	var it media.Item
	var taken int64
	var lat, lon sql.NullFloat64
	var geo string
	if err := r.Scan(&it.ID, &it.Path, &it.Kind, &taken, &lat, &lon, &geo,
		&it.Width, &it.Height, &it.Duration, &it.Codec, &it.CameraMake, &it.CameraModel,
		&it.Size, &it.ThumbStatus); err != nil {
		return it, err
	}
	it.TakenAt = time.Unix(taken, 0)
	it.GeoSource = media.GeoSource(geo)
	it.Playable = it.Kind != media.KindVideo || media.BrowserPlayable(it.Codec)
	if lat.Valid && lon.Valid {
		it.Lat, it.Lon = &lat.Float64, &lon.Float64
	}
	return it, nil
}

func scanItems(rows *sql.Rows) ([]media.Item, error) {
	out := []media.Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// MarkThumb records the outcome of a thumbnail build (ready|failed) so the
// server doesn't re-attempt a known-bad file on every scroll.
func (d *DB) MarkThumb(id int64, status string) error {
	_, err := d.sql.Exec(`UPDATE media SET thumb_status=? WHERE id=?`, status, id)
	return err
}

// --- scan run bookkeeping ---

func (d *DB) StartScan() (int64, error) {
	res, err := d.sql.Exec(`INSERT INTO scan_runs(started_at) VALUES(?)`, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) FinishScan(id int64, added, updated, errs int) error {
	_, err := d.sql.Exec(`UPDATE scan_runs SET finished_at=?, added=?, updated=?, errors=? WHERE id=?`,
		time.Now().Unix(), added, updated, errs, id)
	return err
}
