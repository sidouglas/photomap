// Package gopro extracts a representative GPS fix from a GoPro clip's GPMF
// telemetry stream. ffmpeg demuxes the raw gpmd data stream; package gpmf
// parses it. Used only when standard metadata carries no location.
package gopro

import (
	"context"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"photomap/internal/gpmf"
)

const (
	extractTimeout = 45 * time.Second
	// windowSeconds bounds how much of the clip we demux for a GPS lock.
	windowSeconds = 120
)

// ExtractFix returns the first locked GPS fix from path's GPMF telemetry.
// ok is false (nil error) when the file has no GoPro gpmd stream or no lock —
// both are normal, not failures.
func ExtractFix(ffmpeg, ffprobe, path string) (gpmf.Fix, bool, error) {
	idx, ok, err := gpmdStreamIndex(ffprobe, path)
	if err != nil || !ok {
		return gpmf.Fix{}, false, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), extractTimeout)
	defer cancel()
	// Read only the first window of the clip: a GPS lock arrives within
	// seconds, and this caps both the read time and the buffered blob so a
	// multi-GB chapter can't exhaust RAM on the NAS (-t before -i limits input).
	cmd := exec.CommandContext(ctx, ffmpeg,
		"-nostdin",
		"-t", strconv.Itoa(windowSeconds),
		"-i", path,
		"-map", "0:"+strconv.Itoa(idx),
		"-c", "copy",
		"-f", "data",
		"pipe:1")
	blob, err := cmd.Output()
	if err != nil {
		return gpmf.Fix{}, false, err
	}
	fix, found := gpmf.ExtractFirstFix(blob)
	return fix, found, nil
}

type probeStreams struct {
	Streams []struct {
		Index          int               `json:"index"`
		CodecType      string            `json:"codec_type"`
		CodecTagString string            `json:"codec_tag_string"`
		Tags           map[string]string `json:"tags"`
	} `json:"streams"`
}

// gpmdStreamIndex finds the index of the GoPro telemetry stream, identified by
// its 'gpmd' codec tag or "GoPro MET" handler name.
func gpmdStreamIndex(ffprobe, path string) (int, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffprobe,
		"-v", "quiet", "-print_format", "json", "-show_streams", path).Output()
	if err != nil {
		return 0, false, err
	}
	var p probeStreams
	if err := json.Unmarshal(out, &p); err != nil {
		return 0, false, err
	}
	for _, s := range p.Streams {
		if s.CodecTagString == "gpmd" || strings.Contains(s.Tags["handler_name"], "GoPro MET") {
			return s.Index, true, nil
		}
	}
	return 0, false, nil
}
