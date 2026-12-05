// Package videometa extracts video metadata with ffprobe: dimensions, duration,
// codec, capture time, and a GPS location when the file carries the standard
// ISO-6709 tag (covers most Android video). GoPro GPMF GPS is handled later
// in the scan/gpmf path, not here.
package videometa

import (
	"context"
	"encoding/json"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// probeTimeout bounds a single ffprobe call so one pathological file can't
// stall a scan.
const probeTimeout = 30 * time.Second

type Meta struct {
	Width    int
	Height   int
	Duration float64 // seconds
	Codec    string  // video stream codec, e.g. "h264", "hevc"
	TakenAt  time.Time
	Lat, Lon float64
	HasGPS   bool
}

type ffprobeOut struct {
	Streams []struct {
		CodecType string            `json:"codec_type"`
		CodecName string            `json:"codec_name"`
		Width     int               `json:"width"`
		Height    int               `json:"height"`
		Tags      map[string]string `json:"tags"`
	} `json:"streams"`
	Format struct {
		Duration string            `json:"duration"`
		Tags     map[string]string `json:"tags"`
	} `json:"format"`
}

// Probe runs ffprobe on path. A non-nil error means ffprobe failed to run or
// returned unparseable output; the caller should fall back to file stat.
func Probe(ffprobe, path string) (Meta, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffprobe,
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		path)
	out, err := cmd.Output()
	if err != nil {
		return Meta{}, err
	}
	var p ffprobeOut
	if err := json.Unmarshal(out, &p); err != nil {
		return Meta{}, err
	}

	var m Meta
	for _, s := range p.Streams {
		if s.CodecType == "video" && m.Codec == "" {
			m.Width, m.Height, m.Codec = s.Width, s.Height, s.CodecName
			if !m.HasGPS {
				if lat, lon, ok := locationFromTags(s.Tags); ok {
					m.Lat, m.Lon, m.HasGPS = lat, lon, true
				}
			}
		}
	}
	if d, err := strconv.ParseFloat(p.Format.Duration, 64); err == nil {
		m.Duration = d
	}
	m.TakenAt = creationTime(p.Format.Tags)
	if !m.HasGPS {
		if lat, lon, ok := locationFromTags(p.Format.Tags); ok {
			m.Lat, m.Lon, m.HasGPS = lat, lon, true
		}
	}
	return m, nil
}

func creationTime(tags map[string]string) time.Time {
	for _, k := range []string{"creation_time", "com.apple.quicktime.creationdate"} {
		if v := tags[k]; v != "" {
			for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05.000000Z", "2006-01-02 15:04:05"} {
				if t, err := time.Parse(layout, v); err == nil {
					return t
				}
			}
		}
	}
	return time.Time{}
}

// iso6709 matches e.g. "+51.5074-000.1278/" or "+51.5074-0.1278+010.000/".
var iso6709 = regexp.MustCompile(`([+\-]\d+(?:\.\d+)?)([+\-]\d+(?:\.\d+)?)`)

func locationFromTags(tags map[string]string) (lat, lon float64, ok bool) {
	if tags == nil {
		return 0, 0, false
	}
	for _, k := range []string{"location", "com.apple.quicktime.location.ISO6709", "location-eng"} {
		v := strings.TrimSpace(tags[k])
		if v == "" {
			continue
		}
		mm := iso6709.FindStringSubmatch(v)
		if len(mm) == 3 {
			la, err1 := strconv.ParseFloat(mm[1], 64)
			lo, err2 := strconv.ParseFloat(mm[2], 64)
			if err1 == nil && err2 == nil {
				return la, lo, true
			}
		}
	}
	return 0, 0, false
}
