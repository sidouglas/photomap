package thumb

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, path string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestSynologyThumb(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	now := time.Now()

	dir := t.TempDir()
	src := filepath.Join(dir, "IMG_0001.HEIC")
	writeFile(t, src, old)
	ea := filepath.Join(dir, "@eaDir", "IMG_0001.HEIC")

	if got := SynologyThumb(src, false); got != "" {
		t.Fatalf("no @eaDir: got %q, want empty", got)
	}

	writeFile(t, filepath.Join(ea, "SYNOPHOTO_THUMB_SM.jpg"), now)
	if got := SynologyThumb(src, false); got != filepath.Join(ea, "SYNOPHOTO_THUMB_SM.jpg") {
		t.Errorf("grid with only SM: got %q", got)
	}
	if got := SynologyThumb(src, true); got != "" {
		t.Errorf("preview with only SM should fall back, got %q", got)
	}

	writeFile(t, filepath.Join(ea, "SYNOPHOTO_THUMB_M.jpg"), now)
	writeFile(t, filepath.Join(ea, "SYNOPHOTO_THUMB_XL.jpg"), now)
	if got := SynologyThumb(src, false); got != filepath.Join(ea, "SYNOPHOTO_THUMB_M.jpg") {
		t.Errorf("grid: got %q, want M", got)
	}
	if got := SynologyThumb(src, true); got != filepath.Join(ea, "SYNOPHOTO_THUMB_XL.jpg") {
		t.Errorf("preview: got %q, want XL", got)
	}

	// Source edited after Synology rendered its thumbs → ignore them.
	future := now.Add(time.Hour)
	if err := os.Chtimes(src, future, future); err != nil {
		t.Fatal(err)
	}
	if got := SynologyThumb(src, false); got != "" {
		t.Errorf("stale thumb: got %q, want empty", got)
	}

	// Stale preferred M, but Synology has re-rendered B → use B.
	writeFile(t, filepath.Join(ea, "SYNOPHOTO_THUMB_B.jpg"), future.Add(time.Minute))
	if got := SynologyThumb(src, false); got != filepath.Join(ea, "SYNOPHOTO_THUMB_B.jpg") {
		t.Errorf("stale M + fresh B: got %q, want B", got)
	}
}
