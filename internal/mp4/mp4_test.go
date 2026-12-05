package mp4

import (
	"math"
	"os"
	"testing"

	"photomap/internal/gpmf"
)

// TestRealGoPro exercises the full pure-Go path on a real GoPro clip:
// container metadata + GPMF telemetry extraction. Opt-in via
// PHOTOMAP_GOPRO_SAMPLE (a .mp4 path); skipped otherwise.
func TestRealGoPro(t *testing.T) {
	path := os.Getenv("PHOTOMAP_GOPRO_SAMPLE")
	if path == "" {
		t.Skip("set PHOTOMAP_GOPRO_SAMPLE to a GoPro clip to run")
	}

	m, err := Probe(path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	t.Logf("meta: %dx%d %.1fs codec=%s taken=%v gps=%v (%.5f,%.5f)",
		m.Width, m.Height, m.Duration, m.Codec, m.TakenAt, m.HasGPS, m.Lat, m.Lon)
	if m.Width == 0 || m.Height == 0 || m.Codec == "" {
		t.Errorf("missing basic metadata: %+v", m)
	}
	// hero5 carries a ©xyz location atom — oracle ~33.1265, -117.3274.
	if !m.HasGPS || math.Abs(m.Lat-33.1265) > 0.01 || math.Abs(m.Lon-(-117.3274)) > 0.01 {
		t.Errorf("Probe location = %v (%.5f,%.5f), want ~33.1265,-117.3274", m.HasGPS, m.Lat, m.Lon)
	}

	// GPMF telemetry → first GPS fix (works even when there's no location atom).
	blob, ok, err := ExtractGPMF(path, 0)
	if err != nil {
		t.Fatalf("ExtractGPMF: %v", err)
	}
	if !ok {
		t.Fatal("no gpmd track found")
	}
	fix, found := gpmf.ExtractFirstFix(blob)
	if !found {
		t.Fatal("no GPS fix parsed from GPMF")
	}
	t.Logf("gpmf fix: lat=%.6f lon=%.6f fix=%d dop=%.2f (blob=%d bytes)",
		fix.Lat, fix.Lon, fix.Fix, fix.DOP, len(blob))
	if math.Abs(fix.Lat-33.1265) > 0.01 || math.Abs(fix.Lon-(-117.3274)) > 0.01 {
		t.Fatalf("GPMF GPS = %.6f,%.6f, want ~33.1265,-117.3274", fix.Lat, fix.Lon)
	}
}
