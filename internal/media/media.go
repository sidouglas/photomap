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
	CameraMake  string     `json:"camera_make,omitempty"`
	CameraModel string     `json:"camera_model,omitempty"`
	Size        int64      `json:"size"`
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
