package store

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"photomap/internal/media"
)

func TestFoldTag(t *testing.T) {
	// Case variants must share a key; distinct letters must not.
	eq := func(a, b string) {
		t.Helper()
		if foldTag(a) != foldTag(b) {
			t.Errorf("foldTag(%q)=%q != foldTag(%q)=%q", a, foldTag(a), b, foldTag(b))
		}
	}
	ne := func(a, b string) {
		t.Helper()
		if foldTag(a) == foldTag(b) {
			t.Errorf("foldTag(%q) unexpectedly equals foldTag(%q) (%q)", a, b, foldTag(a))
		}
	}
	eq("Beach", "beach")
	eq("  Beach ", "beach") // trims
	// Greek: ΟΣ lowercases to the medial sigma οσ, while ος uses the final
	// sigma ς. strings.ToLower keeps these apart; a true fold must not.
	eq("ΟΣ", "ος")
	eq("Σίγμα", "σίγμα")
	ne("beach", "mountain")
}

// seedMedia inserts a minimal media row and returns its id.
func seedMedia(t *testing.T, d *DB, path string) int64 {
	t.Helper()
	res, err := d.sql.Exec(`INSERT INTO media(path, kind, taken_at, created_at) VALUES(?, 'photo', 0, 0)`, path)
	if err != nil {
		t.Fatalf("insert media: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestRefoldTagsMerge(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.sql.Close()

	m1 := seedMedia(t, d, "a.jpg")
	m2 := seedMedia(t, d, "b.jpg")
	m3 := seedMedia(t, d, "c.jpg") // carries both spellings

	// Simulate an older DB whose name_ci came from strings.ToLower, which folds
	// ΟΣ and ος to *different* keys so both rows coexist under the unique index.
	up := "ΟΣ"
	lo := "ος"
	var upID, loID int64
	for _, tag := range []struct {
		name, ci string
		dst      *int64
	}{{up, "οσ", &upID}, {lo, "ος", &loID}} {
		res, err := d.sql.Exec(`INSERT INTO tags(name, name_ci) VALUES(?,?)`, tag.name, tag.ci)
		if err != nil {
			t.Fatalf("insert tag %q: %v", tag.name, err)
		}
		*tag.dst, _ = res.LastInsertId()
	}
	link := func(media, tag int64) {
		if _, err := d.sql.Exec(`INSERT INTO media_tags(media_id, tag_id) VALUES(?,?)`, media, tag); err != nil {
			t.Fatalf("link: %v", err)
		}
	}
	link(m1, upID)
	link(m2, loID)
	link(m3, upID)
	link(m3, loID)

	run := func() {
		if err := refoldTags(d.sql); err != nil {
			t.Fatalf("refoldTags: %v", err)
		}
	}
	run()
	run() // idempotent

	// Exactly one tag survives, keyed by the shared fold.
	var nTags int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM tags`).Scan(&nTags); err != nil {
		t.Fatal(err)
	}
	if nTags != 1 {
		t.Fatalf("want 1 merged tag, got %d", nTags)
	}
	var ci string
	if err := d.sql.QueryRow(`SELECT name_ci FROM tags`).Scan(&ci); err != nil {
		t.Fatal(err)
	}
	if ci != foldTag(up) {
		t.Fatalf("merged key = %q, want %q", ci, foldTag(up))
	}

	// The survivor carries the union of both spellings' media (no duplicates).
	rows, err := d.sql.Query(`SELECT media_id FROM media_tags ORDER BY media_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		got = append(got, id)
	}
	want := []int64{m1, m2, m3}
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if len(got) != len(want) {
		t.Fatalf("associations = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("associations = %v, want %v", got, want)
		}
	}
}

// TestListTagsUsesIndex guards idx_media_tags_tag: the tag-list join must use
// the persistent index, not a per-call AUTOMATIC index built by scanning the
// whole media_tags table. Runs on every tag-panel open, so it must stay cheap
// as the join table grows.
func TestListTagsUsesIndex(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.sql.Close()

	rows, err := d.sql.Query("EXPLAIN QUERY PLAN " + listTagsSQL)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	var sawIndex bool
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, "AUTOMATIC") {
			t.Errorf("ListTags builds a transient index (missing idx_media_tags_tag?): %q", detail)
		}
		if strings.Contains(detail, "idx_media_tags_tag") {
			sawIndex = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !sawIndex {
		t.Error("ListTags plan does not use idx_media_tags_tag")
	}
}

// TestAlbumItemsMediaIndex guards idx_album_items_media: the media(id) ON DELETE
// CASCADE looks up album_items by media_id, which the (album_id, media_id)
// PRIMARY KEY can't serve, so without the index every pruned media row scans
// the whole table.
func TestAlbumItemsMediaIndex(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.sql.Close()

	var id, parent, notused int
	var detail string
	err = d.sql.QueryRow("EXPLAIN QUERY PLAN SELECT 1 FROM album_items WHERE media_id=?", 1).
		Scan(&id, &parent, &notused, &detail)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	if !strings.Contains(detail, "idx_album_items_media") {
		t.Errorf("album_items media_id lookup does not use idx_album_items_media: %q", detail)
	}
}

// TestRetryFailedThumbsOnChange: a failed thumbnail stays failed while the
// recorded value (the ffmpeg version) is unchanged, and goes back to pending
// when it changes — e.g. ffmpeg installed or upgraded since the failure.
func TestRetryFailedThumbsOnChange(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.sql.Close()

	if err := d.Upsert(media.Item{Path: "/lib/IMG_0001.HEIC", Kind: media.KindPhoto, TakenAt: time.Now()}, 1); err != nil {
		t.Fatal(err)
	}
	status := func() string {
		t.Helper()
		var s string
		if err := d.sql.QueryRow(`SELECT thumb_status FROM media`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	step := func(value string, wantReset int64, wantStatus string) {
		t.Helper()
		n, err := d.RetryFailedThumbsOnChange("ffmpeg", value)
		if err != nil {
			t.Fatal(err)
		}
		if n != wantReset || status() != wantStatus {
			t.Errorf("value %q: reset %d status %q, want %d %q", value, n, status(), wantReset, wantStatus)
		}
	}

	// No ffmpeg on first run; the build then fails.
	step("", 0, "pending")
	if err := d.MarkThumb(1, "failed"); err != nil {
		t.Fatal(err)
	}
	step("", 0, "failed")                    // same ffmpeg (still none): keep the failure
	step("ffmpeg version 7.1", 1, "pending") // ffmpeg installed: retry
	if err := d.MarkThumb(1, "failed"); err != nil {
		t.Fatal(err)
	}
	step("ffmpeg version 7.1", 0, "failed")
}

// TestMonths: buckets by wall-clock month, newest first, honouring filters,
// and the cumulative counts line up with List offsets.
func TestMonths(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.sql.Close()
	day := func(y int, m time.Month, dd, h int) time.Time { return time.Date(y, m, dd, h, 0, 0, 0, time.UTC) }
	lat, lon := 1.0, 2.0
	for i, it := range []media.Item{
		{TakenAt: day(2024, 7, 31, 23), Kind: media.KindPhoto, Lat: &lat, Lon: &lon},
		{TakenAt: day(2024, 7, 1, 0), Kind: media.KindVideo},
		{TakenAt: day(2024, 8, 1, 0), Kind: media.KindPhoto},
		{TakenAt: day(2021, 1, 15, 12), Kind: media.KindPhoto, Lat: &lat, Lon: &lon},
	} {
		it.Path = filepath.Join("/lib", string(rune('a'+i))+".jpg")
		if err := d.Upsert(it, 1); err != nil {
			t.Fatal(err)
		}
	}
	got, err := d.Months(ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	want := []MonthCount{{"2024-08", 1}, {"2024-07", 2}, {"2021-01", 1}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	offset := 0
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("month %d: got %v, want %v", i, got[i], want[i])
		}
		// The item at this month's starting offset must belong to the month.
		items, err := d.List(ListFilter{Limit: 1, Offset: offset})
		if err != nil || len(items) != 1 || items[0].TakenAt.UTC().Format("2006-01") != want[i].Month {
			t.Errorf("offset %d: List gave %v (err %v), want an item in %s", offset, items, err, want[i].Month)
		}
		offset += want[i].Count
	}

	geo, err := d.Months(ListFilter{HasGeo: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(geo) != 2 || geo[0] != (MonthCount{"2024-07", 1}) || geo[1] != (MonthCount{"2021-01", 1}) {
		t.Errorf("geo filter: got %v", geo)
	}
	vids, _ := d.Months(ListFilter{Kind: media.KindVideo})
	if len(vids) != 1 || vids[0] != (MonthCount{"2024-07", 1}) {
		t.Errorf("kind filter: got %v", vids)
	}
}
