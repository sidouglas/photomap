package gopro

import (
	"os"
	"testing"
)

// TestExtractFixReal runs the full ffmpeg-demux + GPMF-parse pipeline against a
// real GoPro clip. Opt-in: set PHOTOMAP_GOPRO_SAMPLE to a .mp4 path (and have
// ffmpeg/ffprobe on PATH). Skipped otherwise so the suite stays hermetic.
func TestExtractFixReal(t *testing.T) {
	path := os.Getenv("PHOTOMAP_GOPRO_SAMPLE")
	if path == "" {
		t.Skip("set PHOTOMAP_GOPRO_SAMPLE to a GoPro clip to run")
	}
	fix, found, err := ExtractFix("ffmpeg", "ffprobe", path)
	if err != nil {
		t.Fatalf("ExtractFix: %v", err)
	}
	if !found {
		t.Fatal("no GPS fix found")
	}
	if fix.Lat < -90 || fix.Lat > 90 || fix.Lon < -180 || fix.Lon > 180 ||
		(fix.Lat == 0 && fix.Lon == 0) {
		t.Fatalf("implausible coordinates: %.6f, %.6f", fix.Lat, fix.Lon)
	}
	t.Logf("first fix: lat=%.6f lon=%.6f alt=%.1f fix=%d dop=%.2f time=%v",
		fix.Lat, fix.Lon, fix.Alt, fix.Fix, fix.DOP, fix.Time)
}
