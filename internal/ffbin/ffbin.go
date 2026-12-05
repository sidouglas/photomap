// Package ffbin resolves the ffmpeg/ffprobe executables. On the NAS these ship
// bundled next to the photomap binary; in development they come from PATH.
package ffbin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type Tools struct {
	FFmpeg  string
	FFprobe string
}

// Resolve picks a path for the named tool in priority order:
// explicit override → a binary sitting next to this executable → PATH →
// the bare name (so exec fails later with a clear message).
func Resolve(override, name string) string {
	if override != "" {
		return override
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), name)
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return cand
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return name
}

// Available reports whether the tool runs (used for a startup log line).
func Available(path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, path, "-version").Run() == nil
}
