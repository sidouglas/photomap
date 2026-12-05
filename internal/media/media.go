// Package media defines the core item types and file classification.
package media

import (
	"path/filepath"
	"strings"
	"time"
)

type Kind string

const (
	KindPhoto Kind = "photo"
	KindVideo Kind = "video"
)

// GeoSource records where a location came from, so a rescan never clobbers a
// manual edit (see plan: geo_source file|manual).
type GeoSource string

const (
	GeoNone   GeoSource = ""
	GeoFile   GeoSource = "file"
	GeoManual GeoSource = "manual"
)

// Item is one row in the media table.
type Item struct {
	ID          int64      `json:"id"`
	Path        string     `json:"path"`
	Kind        Kind       `json:"kind"`
	TakenAt     time.Time  `json:"taken_at"`
	Lat         *float64   `json:"lat,omitempty"`
	Lon         *float64   `json:"lon,omitempty"`
	GeoSource   GeoSource  `json:"geo_source,omitempty"`
	Width       int        `json:"width"`
	Height      int        `json:"height"`
	Duration    float64    `json:"duration,omitempty"` // seconds, video only
	Codec       string     `json:"codec,omitempty"`    // video codec, e.g. h264/hevc
	Playable    bool       `json:"playable"`           // browser can likely play the original
	CameraMake  string     `json:"camera_make,omitempty"`
	CameraModel string     `json:"camera_model,omitempty"`
	Size        int64      `json:"size"`
	ThumbStatus string     `json:"-"` // pending | ready | failed
	MTime       time.Time  `json:"-"`
}

var photoExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true,
	".webp": true, ".heic": true, ".heif": true, ".tif": true, ".tiff": true,
}

var videoExts = map[string]bool{
	".mp4": true, ".mov": true, ".m4v": true, ".avi": true,
	".mkv": true, ".webm": true, ".mpg": true, ".mpeg": true,
}

// sidecarExts are GoPro companion files: low-res proxy and thumbnail. They are
// valid media containers but must not appear as separate timeline items.
var sidecarExts = map[string]bool{
	".lrv": true, ".thm": true,
}

// Classify returns the Kind for a path. ok is false for files we ignore
// (including GoPro .LRV/.THM sidecars and anything unrecognised).
func Classify(path string) (kind Kind, ok bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if sidecarExts[ext] {
		return "", false
	}
	switch {
	case photoExts[ext]:
		return KindPhoto, true
	case videoExts[ext]:
		return KindVideo, true
	default:
		return "", false
	}
}

// IsSidecar reports whether a path is a GoPro .LRV/.THM companion file.
func IsSidecar(path string) bool {
	return sidecarExts[strings.ToLower(filepath.Ext(path))]
}

// skipDirs are directories to prune from a recursive scan. @eaDir holds
// Synology's own thumbnail/metadata caches (scattered throughout a photo tree);
// the rest are system/bin folders on DSM. Scanning into them would index
// thousands of junk thumbnails as if they were the user's photos.
var skipDirs = map[string]bool{
	"@eaDir":    true,
	"#recycle":  true,
	"#snapshot": true,
	"@tmp":      true,
	".git":      true,
}

// SkipDir reports whether a directory (by base name) should be pruned from the
// scan.
func SkipDir(name string) bool {
	return skipDirs[name]
}

// playableCodecs are video codecs mainstream browsers decode in an MP4/WebM.
// HEVC/h265 is deliberately excluded (no reliable browser support); such clips
// fall back to a proxy or download. Empty codec (photos) is treated playable.
var playableCodecs = map[string]bool{
	"": true, "h264": true, "avc1": true, "vp8": true, "vp9": true, "av1": true,
}

// BrowserPlayable reports whether a <video> is likely to play the original.
func BrowserPlayable(codec string) bool {
	return playableCodecs[strings.ToLower(codec)]
}

// WallClockUTC reinterprets t's wall-clock components as UTC, discarding the
// zone. Capture timestamps are timezone-naive in practice — EXIF has no zone,
// and GoPro writes *local* time into the MP4 "UTC" field — so we pin the
// recorded numbers to UTC and render them without conversion. That way a photo
// taken at 10:00 always shows 10:00, whatever timezone the viewer is in.
func WallClockUTC(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}
