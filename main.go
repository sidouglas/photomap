// Command photomap is a lean, self-hosted photo/video browser (timeline + map)
// designed to run natively on a RAM-constrained Synology NAS. See the plan.
package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
	"runtime/debug"

	"photomap/internal/config"
	"photomap/internal/ffbin"
	"photomap/internal/scan"
	"photomap/internal/server"
	"photomap/internal/store"
)

//go:embed all:web
var webEmbed embed.FS

func main() {
	// Soft memory ceiling for the 512 MB box; respects an explicit GOMEMLIMIT.
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(300 << 20) // 300 MiB
	}

	cfg := config.Load()
	if err := os.MkdirAll(cfg.CachePath, 0o755); err != nil {
		log.Fatalf("cache dir: %v", err)
	}

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer db.Close()

	webFS, err := fs.Sub(webEmbed, "web")
	if err != nil {
		log.Fatalf("web fs: %v", err)
	}

	ffmpeg := ffbin.Resolve(cfg.FFmpeg, "ffmpeg")
	ffprobe := ffbin.Resolve(cfg.FFprobe, "ffprobe")
	log.Printf("photomap: ffmpeg=%s (%s) ffprobe=%s (%s)",
		ffmpeg, okText(ffbin.Available(ffmpeg)), ffprobe, okText(ffbin.Available(ffprobe)))

	sc := scan.New(db, cfg.LibraryPath, ffmpeg, ffprobe)
	srv := server.New(db, sc, cfg.CachePath, ffmpeg, webFS)

	log.Printf("photomap: library=%s cache=%s listening on %s", cfg.LibraryPath, cfg.CachePath, cfg.Addr)
	if err := http.ListenAndServe(cfg.Addr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}

func okText(ok bool) string {
	if ok {
		return "ok"
	}
	return "MISSING"
}
