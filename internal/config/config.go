// Package config holds runtime configuration, loaded from flags with env fallback.
package config

import (
	"flag"
	"os"
	"path/filepath"
)

type Config struct {
	LibraryPath string // read-only root to scan
	CachePath   string // writable dir for DB + thumbnails
	DBPath      string // sqlite file (derived from CachePath unless overridden)
	Addr        string // listen address, e.g. ":8080"
	FFmpeg      string // ffmpeg path override ("" = auto-resolve)
	FFprobe     string // ffprobe path override ("" = auto-resolve)
}

// Load reads configuration from command-line flags, falling back to environment
// variables (PHOTOMAP_*) and then sensible defaults.
func Load() Config {
	var c Config
	flag.StringVar(&c.LibraryPath, "library", env("PHOTOMAP_LIBRARY", "./sample"), "read-only photo/video library root")
	flag.StringVar(&c.CachePath, "cache", env("PHOTOMAP_CACHE", "./data"), "writable cache dir (db + thumbnails)")
	flag.StringVar(&c.Addr, "addr", env("PHOTOMAP_ADDR", ":8080"), "listen address")
	flag.StringVar(&c.DBPath, "db", env("PHOTOMAP_DB", ""), "sqlite path (default: <cache>/photomap.db)")
	flag.StringVar(&c.FFmpeg, "ffmpeg", env("PHOTOMAP_FFMPEG", ""), "ffmpeg path (default: bundled next to binary, else PATH)")
	flag.StringVar(&c.FFprobe, "ffprobe", env("PHOTOMAP_FFPROBE", ""), "ffprobe path (default: bundled next to binary, else PATH)")
	flag.Parse()

	if c.DBPath == "" {
		c.DBPath = filepath.Join(c.CachePath, "photomap.db")
	}
	return c
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
