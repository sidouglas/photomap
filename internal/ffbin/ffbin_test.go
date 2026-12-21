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

// Each part of the fingerprint changes it on its own, so any of them
// triggers the failed-thumbnail retry at startup.
func TestFingerprintDistinguishesEachPart(t *testing.T) {
	base := Fingerprint("/usr/bin/ffmpeg", "ffmpeg version 4.1.9", []string{"h264", "hevc"})
	for name, other := range map[string]string{
		"path":     Fingerprint("/var/packages/CodecPack/target/bin/ffmpeg41", "ffmpeg version 4.1.9", []string{"h264", "hevc"}),
		"version":  Fingerprint("/usr/bin/ffmpeg", "ffmpeg version 8.1", []string{"h264", "hevc"}),
		"decoders": Fingerprint("/usr/bin/ffmpeg", "ffmpeg version 4.1.9", nil),
	} {
		if other == base {
			t.Errorf("changing the %s left the fingerprint unchanged", name)
		}
	}
	if again := Fingerprint("/usr/bin/ffmpeg", "ffmpeg version 4.1.9", []string{"h264", "hevc"}); again != base {
		t.Error("fingerprint is not stable for identical input")
	}
}
