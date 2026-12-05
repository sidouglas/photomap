package thumb

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// videoThumbTimeout bounds poster-frame extraction. A single frame, even at
// high resolution, should finish well within this; longer means trouble.
const videoThumbTimeout = 60 * time.Second

// GenerateVideo extracts a single poster frame from a video with ffmpeg and
// writes a JPEG thumbnail fitting within maxDim. Input seeking (-ss before -i)
// keeps it fast and low-memory: ffmpeg decodes only around the seek point
// rather than the whole clip — important on a 512 MB box with 5K HEVC.
func GenerateVideo(ffmpeg, srcPath, dstPath string, maxDim int, seekSec float64) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	tmp := dstPath + ".tmp.jpg"
	// scale=w=min(maxDim,iw):h=-2 downsizes only if larger, keeps aspect, even height.
	vf := fmt.Sprintf("scale=w=min(%d\\,iw):h=-2", maxDim)
	ctx, cancel := context.WithTimeout(context.Background(), videoThumbTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg,
		"-nostdin", "-y",
		"-threads", "1", // bound CPU/RAM on the quad-A53 NAS
		"-ss", strconv.FormatFloat(seekSec, 'f', 3, 64),
		"-i", srcPath,
		"-frames:v", "1",
		"-vf", vf,
		"-q:v", "4",
		tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("ffmpeg thumb %s: %w: %s", filepath.Base(srcPath), err, tail(out))
	}
	if _, err := os.Stat(tmp); err != nil {
		return fmt.Errorf("ffmpeg produced no frame for %s", filepath.Base(srcPath))
	}
	return os.Rename(tmp, dstPath)
}

func tail(b []byte) string {
	const n = 300
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(b)
}
