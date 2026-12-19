// Package store is the SQLite index: schema, migrations, and queries.
// Uses modernc.org/sqlite (pure Go, no cgo) so the binary cross-compiles to
// linux/arm64 with no C toolchain.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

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
  last_seen    INTEGER NOT NULL DEFAULT 0,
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
-- The PRIMARY KEY leads with album_id, so the media(id) ON DELETE CASCADE has
-- no index on media_id: each media row the scan prunes would otherwise scan
-- the whole album_items table.
CREATE INDEX IF NOT EXISTS idx_album_items_media ON album_items(media_id);
CREATE TABLE IF NOT EXISTS tags (
  id      INTEGER PRIMARY KEY AUTOINCREMENT,
  name    TEXT NOT NULL,
  name_ci TEXT NOT NULL DEFAULT ''   -- Unicode case-folded key (see foldTag)
);
CREATE TABLE IF NOT EXISTS media_tags (
  media_id INTEGER NOT NULL REFERENCES media(id) ON DELETE CASCADE,
  tag_id   INTEGER NOT NULL REFERENCES tags(id)  ON DELETE CASCADE,
  PRIMARY KEY (media_id, tag_id)
);
-- The PRIMARY KEY leads with media_id, so it can't serve a tag_id-first lookup.
-- Without this index, ListTags' "JOIN media_tags ON tag_id=?" (run on every
-- tag-panel open) makes SQLite rebuild a transient index over the whole join
-- table per call. (tag_id, media_id) also covers COUNT(media_id) and the tags
-- ON DELETE CASCADE. IF NOT EXISTS + schema-on-open means existing DBs pick it
-- up on next launch with no separate migration.
CREATE INDEX IF NOT EXISTS idx_media_tags_tag ON media_tags(tag_id, media_id);

CREATE TABLE IF NOT EXISTS scan_runs (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  started_at  INTEGER NOT NULL,
  finished_at INTEGER,
  added       INTEGER NOT NULL DEFAULT 0,
  updated     INTEGER NOT NULL DEFAULT 0,
  errors      INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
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
	if err := migrate(sdb); err != nil {
		sdb.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &DB{sql: sdb}, nil
}

// migrate applies additive column changes for DBs created by an earlier
// version. A duplicate-column error just means the column is already there.
func migrate(sdb *sql.DB) error {
	for _, stmt := range []string{
		`ALTER TABLE media ADD COLUMN codec TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE media ADD COLUMN last_seen INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE tags ADD COLUMN name_ci TEXT NOT NULL DEFAULT ''`,
	} {
		_, _ = sdb.Exec(stmt) // ignore "duplicate column name" / no-ops
	}
	// (Re)compute name_ci with foldTag and enforce Unicode-folded uniqueness.
	// Older DBs populated name_ci with SQLite lower() or Go strings.ToLower,
	// neither of which matches foldTag for non-ASCII letters, so we recompute
	// every key and merge any tags that now collide.
	return refoldTags(sdb)
}

// refoldTags recomputes every tag's name_ci with foldTag, merges tags whose
// keys now collide (keeping the lowest id and unioning their associations),
// then rebuilds the unique index. It is idempotent.
func refoldTags(sdb *sql.DB) error {
	tx, err := sdb.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Drop uniqueness first so interim duplicate keys don't abort the update.
	if _, err := tx.Exec(`DROP INDEX IF EXISTS idx_tags_ci`); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT id, name FROM tags`)
	if err != nil {
		return err
	}
	type tag struct {
		id   int64
		name string
	}
	var all []tag
	for rows.Next() {
		var t tag
		if err := rows.Scan(&t.id, &t.name); err != nil {
			rows.Close()
			return err
		}
		all = append(all, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	// Canonical (surviving) tag id per folded key: the lowest id.
	keep := map[string]int64{}
	for _, t := range all {
		k := foldTag(t.name)
		if cur, ok := keep[k]; !ok || t.id < cur {
			keep[k] = t.id
		}
	}
	for _, t := range all {
		k := foldTag(t.name)
		if t.id == keep[k] {
			if _, err := tx.Exec(`UPDATE tags SET name_ci=? WHERE id=?`, k, t.id); err != nil {
				return err
			}
			continue
		}
		// Duplicate spelling: move its associations onto the survivor (a media
		// item may already carry both), then drop the loser.
		if _, err := tx.Exec(`INSERT OR IGNORE INTO media_tags(media_id, tag_id)
			SELECT media_id, ? FROM media_tags WHERE tag_id=?`, keep[k], t.id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM tags WHERE id=?`, t.id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE UNIQUE INDEX idx_tags_ci ON tags(name_ci)`); err != nil {
		return err
	}
	return tx.Commit()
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
func (d *DB) Upsert(it media.Item, seen int64) error {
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
   camera_make, camera_model, size, mtime, thumb_status, last_seen, created_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?, 'pending', ?, ?)
ON CONFLICT(path) DO UPDATE SET
  kind=excluded.kind,
  taken_at=excluded.taken_at,
  lat=CASE WHEN media.geo_source='manual' THEN media.lat ELSE excluded.lat END,
  lon=CASE WHEN media.geo_source='manual' THEN media.lon ELSE excluded.lon END,
  geo_source=CASE WHEN media.geo_source='manual' THEN 'manual' ELSE excluded.geo_source END,
  width=excluded.width, height=excluded.height, duration=excluded.duration,
  codec=excluded.codec,
  camera_make=excluded.camera_make, camera_model=excluded.camera_model,
  size=excluded.size, mtime=excluded.mtime, last_seen=excluded.last_seen`,
		it.Path, string(it.Kind), it.TakenAt.Unix(), lat, lon, string(it.GeoSource),
		it.Width, it.Height, it.Duration, it.Codec, it.CameraMake, it.CameraModel,
		it.Size, it.MTime.Unix(), seen, time.Now().Unix())
	return err
}

// Touch records that an unchanged (skipped) file was seen in this scan, so it
// isn't pruned.
func (d *DB) Touch(path string, seen int64) error {
	_, err := d.sql.Exec(`UPDATE media SET last_seen=? WHERE path=?`, seen, path)
	return err
}

// PruneMissing removes rows not seen in the given scan — i.e. files that have
// disappeared — but keeps manual geotags so hand-placed locations are never
// lost. Caller MUST only invoke this after a fully successful walk of a
// readable root, or a transient unmount would wipe the index.
func (d *DB) PruneMissing(seen int64) (int, error) {
	res, err := d.sql.Exec(
		`DELETE FROM media WHERE last_seen < ? AND geo_source <> 'manual'`, seen)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ListFilter narrows the timeline / map queries.
type ListFilter struct {
	From, To time.Time  // zero = unbounded
	HasGeo   bool       // only geotagged items
	Kind     media.Kind // "" = any
	Query    string     // substring match on path/camera
	AlbumID  int64      // 0 = not filtered by album
	Tag      string     // "" = not filtered by tag
	Limit    int
	Offset   int
}

func (d *DB) List(f ListFilter) ([]media.Item, error) {
	from, where, args := f.sql()
	q := `SELECT m.id, m.path, m.kind, m.taken_at, m.lat, m.lon, m.geo_source, m.width,
	             m.height, m.duration, m.codec, m.camera_make, m.camera_model, m.size,
	             m.thumb_status
	      FROM ` + from + where
	// id DESC breaks ties (burst shots, mtime fallbacks) so offset paging is
	// stable and never skips/duplicates rows.
	q += ` ORDER BY m.taken_at DESC, m.id DESC`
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

// MonthCount is one bucket of the timeline histogram.
type MonthCount struct {
	Month string `json:"month"` // "2024-07" (wall-clock month of taken_at)
	Count int    `json:"count"`
}

// Months returns item counts per month for the items f matches (Limit and
// Offset ignored), newest first — the same order as List, so cumulative
// counts give each month's starting offset. It drives the timeline date
// scrubber without loading every item.
func (d *DB) Months(f ListFilter) ([]MonthCount, error) {
	from, where, args := f.sql()
	rows, err := d.sql.Query(`SELECT strftime('%Y-%m', m.taken_at, 'unixepoch') AS mon, COUNT(*)
	      FROM `+from+where+` GROUP BY mon ORDER BY mon DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonthCount{}
	for rows.Next() {
		var mc MonthCount
		if err := rows.Scan(&mc.Month, &mc.Count); err != nil {
			return nil, err
		}
		out = append(out, mc)
	}
	return out, rows.Err()
}

// sql builds the FROM (with joins) and WHERE clauses for the filter.
func (f ListFilter) sql() (from, where string, args []any) {
	from = `media m`
	if f.AlbumID != 0 {
		from += ` JOIN album_items ai ON ai.media_id = m.id AND ai.album_id = ?`
		args = append(args, f.AlbumID)
	}
	if f.Tag != "" {
		from += ` JOIN media_tags mt ON mt.media_id = m.id
		       JOIN tags t ON t.id = mt.tag_id AND t.name_ci = ?`
		args = append(args, foldTag(f.Tag))
	}
	where = ` WHERE 1=1`
	if !f.From.IsZero() {
		where += ` AND m.taken_at >= ?`
		args = append(args, f.From.Unix())
	}
	if !f.To.IsZero() {
		where += ` AND m.taken_at <= ?`
		args = append(args, f.To.Unix())
	}
	if f.HasGeo {
		where += ` AND m.lat IS NOT NULL AND m.lon IS NOT NULL`
	}
	if f.Kind != "" {
		where += ` AND m.kind = ?`
		args = append(args, string(f.Kind))
	}
	if f.Query != "" {
		where += ` AND (m.path LIKE ? OR m.camera_model LIKE ? OR m.camera_make LIKE ?)`
		like := "%" + f.Query + "%"
		args = append(args, like, like, like)
	}
	return from, where, args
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
	it.TakenAt = time.Unix(taken, 0).UTC()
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

// --- tags ---

type Tag struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// AddTags attaches tags (by name, trimmed; created if new) to a media item.
func (d *DB) AddTags(mediaID int64, names []string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		ci := foldTag(name)
		if _, err := tx.Exec(`INSERT OR IGNORE INTO tags(name, name_ci) VALUES(?,?)`, name, ci); err != nil {
			return err
		}
		var tagID int64
		if err := tx.QueryRow(`SELECT id FROM tags WHERE name_ci=?`, ci).Scan(&tagID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO media_tags(media_id, tag_id) VALUES(?,?)`, mediaID, tagID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RemoveTag detaches a tag (by name, case-insensitive) from a media item.
func (d *DB) RemoveTag(mediaID int64, name string) error {
	_, err := d.sql.Exec(`DELETE FROM media_tags WHERE media_id=? AND tag_id=
		(SELECT id FROM tags WHERE name_ci=?)`, mediaID, foldTag(name))
	return err
}

// foldTag is the canonical, Unicode case-folded key for a tag name. Unlike
// strings.ToLower it is a true case fold: every rune is mapped to the smallest
// member of its Unicode simple-fold orbit, so all case variants of a letter
// collapse together (e.g. Greek Σ, σ and ς, which ToLower keeps apart).
func foldTag(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		b.WriteRune(foldRune(r))
	}
	return b.String()
}

// foldRune returns the smallest rune case-equivalent to r under Unicode simple
// case folding (its SimpleFold orbit), giving one canonical rune per letter.
func foldRune(r rune) rune {
	min := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < min {
			min = f
		}
	}
	return min
}

// TagsFor returns an item's tag names, alphabetical.
func (d *DB) TagsFor(mediaID int64) ([]string, error) {
	rows, err := d.sql.Query(`SELECT t.name FROM tags t
		JOIN media_tags mt ON mt.tag_id=t.id WHERE mt.media_id=? ORDER BY t.name COLLATE NOCASE`, mediaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// listTagsSQL is shared with TestListTagsUsesIndex so the plan check always
// covers the query ListTags actually runs.
const listTagsSQL = `SELECT t.name, COUNT(mt.media_id) c FROM tags t
	LEFT JOIN media_tags mt ON mt.tag_id=t.id
	GROUP BY t.id, t.name ORDER BY c DESC, t.name COLLATE NOCASE`

// ListTags returns all tags with their item counts, most-used first.
func (d *DB) ListTags() ([]Tag, error) {
	rows, err := d.sql.Query(listTagsSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Tag{}
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.Name, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// --- albums ---

type Album struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Count   int    `json:"count"`
	CoverID int64  `json:"cover_id,omitempty"` // a representative media id for the tile
}

func (d *DB) CreateAlbum(name string) (int64, error) {
	res, err := d.sql.Exec(`INSERT INTO albums(name, created_at) VALUES(?, ?)`, name, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) DeleteAlbum(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM albums WHERE id=?`, id)
	return err
}

func (d *DB) RenameAlbum(id int64, name string) error {
	_, err := d.sql.Exec(`UPDATE albums SET name=? WHERE id=?`, name, id)
	return err
}

// ListAlbums returns albums with their item count and a cover (most recent item).
func (d *DB) ListAlbums() ([]Album, error) {
	rows, err := d.sql.Query(`
SELECT a.id, a.name,
       COUNT(ai.media_id),
       COALESCE((SELECT ai2.media_id FROM album_items ai2
                 JOIN media m2 ON m2.id = ai2.media_id
                 WHERE ai2.album_id = a.id
                 ORDER BY m2.taken_at DESC LIMIT 1), 0)
FROM albums a
LEFT JOIN album_items ai ON ai.album_id = a.id
GROUP BY a.id, a.name
ORDER BY a.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Album{}
	for rows.Next() {
		var a Album
		if err := rows.Scan(&a.ID, &a.Name, &a.Count, &a.CoverID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (d *DB) GetAlbum(id int64) (Album, error) {
	var a Album
	row := d.sql.QueryRow(`
SELECT a.id, a.name, COUNT(ai.media_id)
FROM albums a LEFT JOIN album_items ai ON ai.album_id = a.id
WHERE a.id = ? GROUP BY a.id, a.name`, id)
	err := row.Scan(&a.ID, &a.Name, &a.Count)
	return a, err
}

// AddToAlbum inserts media into an album (idempotent via INSERT OR IGNORE).
func (d *DB) AddToAlbum(albumID int64, mediaIDs []int64) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO album_items(album_id, media_id) VALUES(?, ?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, mid := range mediaIDs {
		if _, err := stmt.Exec(albumID, mid); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) RemoveFromAlbum(albumID, mediaID int64) error {
	_, err := d.sql.Exec(`DELETE FROM album_items WHERE album_id=? AND media_id=?`, albumID, mediaID)
	return err
}

// SetLocation overwrites an item's coordinates and geo source. Pass nil
// lat/lon with GeoNone to clear a location.
func (d *DB) SetLocation(id int64, lat, lon *float64, source media.GeoSource) error {
	var la, lo any
	if lat != nil && lon != nil {
		la, lo = *lat, *lon
	}
	_, err := d.sql.Exec(`UPDATE media SET lat=?, lon=?, geo_source=? WHERE id=?`,
		la, lo, string(source), id)
	return err
}

// MarkThumb records the outcome of a thumbnail build (ready|failed) so the
// server doesn't re-attempt a known-bad file on every scroll.
func (d *DB) MarkThumb(id int64, status string) error {
	_, err := d.sql.Exec(`UPDATE media SET thumb_status=? WHERE id=?`, status, id)
	return err
}

// RetryFailedThumbsOnChange stores value under key and, if it differs from
// the value recorded by the previous run, resets every failed thumbnail to
// pending. Used with the ffmpeg version: installing or upgrading ffmpeg makes
// builds that failed for lack of it (videos, HEIC grids) worth another try.
// It returns how many items were reset.
func (d *DB) RetryFailedThumbsOnChange(key, value string) (int64, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var prev string
	err = tx.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if err == nil && prev == value {
		return 0, nil
	}
	// First run with this key counts as a change: a DB from before the key
	// existed may hold failures recorded without (or with an older) ffmpeg.
	res, err := tx.Exec(`UPDATE media SET thumb_status='pending' WHERE thumb_status='failed'`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES(?, ?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
		return 0, err
	}
	return n, tx.Commit()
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
