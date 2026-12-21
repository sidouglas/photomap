package ffbin

import (
	"reflect"
	"testing"
)

// Trimmed from DSM 7.4's stock /usr/bin/ffmpeg (no H.264/HEVC) and a full build.
const dsmDecoders = `Decoders:
 V..... = Video
 A..... = Audio
 ------
 V....D bmp                  BMP (Windows and OS/2 bitmap)
 VFS..D mjpeg                MJPEG (Motion JPEG)
 V....D png                  PNG (Portable Network Graphics) image
 A....D mp3                  MP3 (MPEG audio layer 3)
`

const fullDecoders = dsmDecoders + ` VFS..D h264                 H.264 / AVC / MPEG-4 AVC / MPEG-4 part 10
 VFS..D hevc                 HEVC (High Efficiency Video Coding)
`

func TestMissingFrom(t *testing.T) {
	if got := missingFrom(dsmDecoders, []string{"h264", "hevc"}); !reflect.DeepEqual(got, []string{"h264", "hevc"}) {
		t.Errorf("DSM build: got %v", got)
	}
	if got := missingFrom(fullDecoders, []string{"h264", "hevc"}); got != nil {
		t.Errorf("full build: got %v", got)
	}
	// The legend line "V..... = Video" must not count as a decoder named "=".
	if got := missingFrom(dsmDecoders, []string{"="}); !reflect.DeepEqual(got, []string{"="}) {
		t.Errorf("legend parsed as decoder: %v", got)
	}
}
