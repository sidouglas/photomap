// Command photomap is a lean, self-hosted photo/video browser (timeline + map)
// designed to run natively on a RAM-constrained Synology NAS. See the plan.
package main

import (
	"embed"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"runtime/debug"
	"strings"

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

	// ffmpeg is OPTIONAL — used only for non-GoPro video and HEIC thumbnails.
	// All metadata and GoPro GPS come from the pure-Go MP4 reader.
	ffmpeg := ffbin.Resolve(cfg.FFmpeg, "ffmpeg")
	ffVersion := ffbin.Version(ffmpeg)
	ffState := okText(ffVersion != "")
	var missing []string
	if ffVersion != "" {
		if missing = ffbin.MissingDecoders(ffmpeg, "h264", "hevc"); len(missing) > 0 {
			// e.g. DSM's stock /usr/bin/ffmpeg: runs, but can't decode camera video.
			ffState = "NO " + strings.Join(missing, "/") + " DECODER — video thumbnails will fail; see DEPLOY.md"
		}
	}
	log.Printf("photomap: ffmpeg=%s (%s; optional; video + HEIC thumbnails)", ffmpeg, ffState)
	// Thumbnails that failed under a different (or no, or less capable) ffmpeg
	// get another try. Keyed on more than the version: a codec-enabled build
	// can report the same version as the stock one it replaces.
	if n, err := db.RetryFailedThumbsOnChange("ffmpeg_fingerprint", ffbin.Fingerprint(ffmpeg, ffVersion, missing)); err != nil {
		log.Printf("photomap: reset failed thumbnails: %v", err)
	} else if n > 0 {
		log.Printf("photomap: ffmpeg changed; retrying %d failed thumbnails", n)
	}

	sc := scan.New(db, cfg.LibraryPath)
	srv := server.New(db, sc, cfg.CachePath, ffmpeg, webFS)

	// Listen before logging so the real address is reported — with -addr :0
	// (used by the e2e tests) that's the only way to learn the chosen port.
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	log.Printf("photomap: library=%s cache=%s listening on %s", cfg.LibraryPath, cfg.CachePath, ln.Addr())
	if err := http.Serve(ln, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}

func okText(ok bool) string {
	if ok {
		return "ok"
	}
	return "MISSING"
}
