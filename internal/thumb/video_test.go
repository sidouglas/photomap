package thumb

import (
	"bytes"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// onekey.mp4 is a 2 s, 320×180 H.264 clip whose only keyframe is at 0 s, so a
// keyframe-only decode seeking to 1 s finds nothing: GenerateVideo must fall
// back to a full decode rather than fail or write an empty file.
func TestGenerateVideoFallsBackWithoutKeyframe(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	src := filepath.Join("testdata", "onekey.mp4")
	if err := runFFmpegFrame(ff, videoArgs(src, 320, 1.0, true), src, filepath.Join(t.TempDir(), "k.jpg")); err == nil {
		t.Fatal("keyframe-only decode past the only keyframe unexpectedly produced a frame; fixture no longer exercises the fallback")
	}

	dst := filepath.Join(t.TempDir(), "out.jpg")
	if err := GenerateVideo(ff, src, dst, 160, 1.0); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not a JPEG: %v", err)
	}
	if cfg.Width != 160 || cfg.Height != 90 {
		t.Errorf("got %dx%d, want 160x90", cfg.Width, cfg.Height)
	}
}
