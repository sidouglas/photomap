// Package exifmeta extracts metadata from photo files: capture time, GPS,
// dimensions, camera, and orientation. JPEG is the primary path (Android);
// HEIC is handled as a best-effort fallback later.
package exifmeta

import (
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"time"

	"github.com/rwcarlsen/goexif/exif"
)

type Meta struct {
	TakenAt     time.Time
	Lat, Lon    float64
	HasGPS      bool
	Width       int
	Height      int
	Make        string
	Model       string
	Orientation int // EXIF orientation 1..8, 0 if unknown
}

// ReadPhoto reads metadata without decoding full pixel data where possible.
// Dimensions come from the image header (cheap); the rest from EXIF.
func ReadPhoto(path string) (Meta, error) {
	var m Meta

	// Dimensions via header-only decode (no full raster in memory).
	if f, err := os.Open(path); err == nil {
		if cfg, _, err := image.DecodeConfig(f); err == nil {
			m.Width, m.Height = cfg.Width, cfg.Height
		}
		f.Close()
	}

	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()

	x, err := exif.Decode(f)
	if err != nil {
		// No/!broken EXIF is not fatal — fall back to file mtime at the caller.
		return m, nil
	}

	if t, err := x.DateTime(); err == nil {
		m.TakenAt = t
	}
	if lat, lon, err := x.LatLong(); err == nil {
		m.Lat, m.Lon, m.HasGPS = lat, lon, true
	}
	m.Make = tagString(x, exif.Make)
	m.Model = tagString(x, exif.Model)
	if tag, err := x.Get(exif.Orientation); err == nil {
		if o, err := tag.Int(0); err == nil {
			m.Orientation = o
		}
	}
	// Prefer EXIF pixel dimensions if the header gave us nothing.
	if m.Width == 0 {
		m.Width = tagInt(x, exif.PixelXDimension)
		m.Height = tagInt(x, exif.PixelYDimension)
	}
	return m, nil
}

func tagString(x *exif.Exif, name exif.FieldName) string {
	t, err := x.Get(name)
	if err != nil {
		return ""
	}
	s, err := t.StringVal()
	if err != nil {
		return ""
	}
	return s
}

func tagInt(x *exif.Exif, name exif.FieldName) int {
	t, err := x.Get(name)
	if err != nil {
		return 0
	}
	n, err := t.Int(0)
	if err != nil {
		return 0
	}
	return n
}
