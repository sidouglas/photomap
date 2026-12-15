package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCacheFresh(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.jpg")
	cache := filepath.Join(dir, "1.jpg")
	touch := func(p string, mt time.Time) {
		t.Helper()
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()

	touch(src, now.Add(-time.Hour))
	if cacheFresh(cache, src) {
		t.Error("missing cache reported fresh")
	}
	touch(cache, now)
	if !cacheFresh(cache, src) {
		t.Error("cache newer than source reported stale")
	}
	touch(src, now.Add(time.Hour)) // source edited after the thumb was built
	if cacheFresh(cache, src) {
		t.Error("cache older than source reported fresh")
	}
	os.Remove(src)
	if !cacheFresh(cache, src) {
		t.Error("unreadable source should keep serving the existing cache")
	}
}
