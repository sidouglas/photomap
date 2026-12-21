// Package ffbin resolves the ffmpeg/ffprobe executables. On the NAS these ship
// bundled next to the photomap binary; in development they come from PATH.
package ffbin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Tools struct {
	FFmpeg  string
	FFprobe string
}

// synologyCandidates are codec-capable builds a Synology NAS may carry. DSM's
// own /usr/bin/ffmpeg has no H.264/HEVC decoders; Advanced Media Extensions
// (the CodecPack package) installs a full ffmpeg once its codecs are enabled.
var synologyCandidates = map[string][]string{
	"ffmpeg": {"/var/packages/CodecPack/target/bin/ffmpeg41"},
}

// Resolve picks a path for the named tool in priority order:
// explicit override → a binary sitting next to this executable → a
// Synology Advanced Media Extensions build → PATH → the bare name (so exec
// fails later with a clear message).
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
	for _, cand := range synologyCandidates[name] {
		// Stat follows symlinks: CodecPack's links dangle until its codecs
		// are installed, and are skipped until then.
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return cand
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return name
}

// Version returns the first line of `<tool> -version` (e.g. "ffmpeg version
// 7.1 ..."), or "" if the tool doesn't run. Both streams are read: builds
// differ in whether the banner goes to stdout or stderr.
func Version(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "-version").CombinedOutput()
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line)
}

// MissingDecoders returns which of the named video decoders ffmpeg lacks
// (all of them if it doesn't run). Synology's stock ffmpeg runs fine but has
// no H.264/HEVC decoders, so "it runs" isn't enough to call it usable.
func MissingDecoders(ffmpeg string, codecs ...string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-decoders").CombinedOutput()
	if err != nil {
		return codecs
	}
	return missingFrom(string(out), codecs)
}

// missingFrom parses `ffmpeg -decoders` output: lines like
// " V....D h264                 H.264 / AVC ...", name in the second field.
func missingFrom(list string, codecs []string) []string {
	have := map[string]bool{}
	for _, line := range strings.Split(list, "\n") {
		f := strings.Fields(line)
		// Skip the legend (" V..... = Video") that precedes the list.
		if len(f) >= 2 && len(f[0]) == 6 && f[0][0] == 'V' && f[1] != "=" {
			have[f[1]] = true
		}
	}
	var missing []string
	for _, c := range codecs {
		if !have[c] {
			missing = append(missing, c)
		}
	}
	return missing
}

// Fingerprint identifies the ffmpeg in use well enough to tell when thumbnail
// builds that failed under it deserve a retry: its path, its version line,
// and which of the decoders we need it lacks. Any of these can change on its
// own — Advanced Media Extensions' ffmpeg 4.1 can replace DSM's stock 4.1.9
// at a different path, or a build can gain decoders at the same version.
func Fingerprint(path, version string, missingDecoders []string) string {
	return path + "\n" + version + "\nmissing=" + strings.Join(missingDecoders, ",")
}
