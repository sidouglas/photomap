package thumb

import (
	"fmt"
	"strconv"
	"time"
)

// videoThumbTimeout bounds a single ffmpeg thumbnail run (video poster frame
// or HEIF still). One frame, even at high resolution, should finish well
// within this; longer means trouble.
const videoThumbTimeout = 60 * time.Second

// GenerateVideo extracts a single poster frame from a video with ffmpeg and
// writes a JPEG thumbnail fitting within maxDim. Input seeking (-ss before -i)
// keeps it fast and low-memory: ffmpeg decodes only around the seek point
// rather than the whole clip — important on a 512 MB box with 5K HEVC.
func GenerateVideo(ffmpeg, srcPath, dstPath string, maxDim int, seekSec float64) error {
	// scale=w=min(maxDim,iw):h=-2 downsizes only if larger, keeps aspect, even height.
	vf := fmt.Sprintf("scale=w=min(%d\\,iw):h=-2", maxDim)
	return runFFmpegFrame(ffmpeg, []string{
		"-nostdin", "-y",
		"-threads", "1", // bound CPU/RAM on the quad-A53 NAS
		"-ss", strconv.FormatFloat(seekSec, 'f', 3, 64),
		"-i", srcPath,
		"-frames:v", "1",
		"-vf", vf,
		"-q:v", "4",
	}, srcPath, dstPath)
}

func tail(b []byte) string {
	const n = 300
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(b)
}
