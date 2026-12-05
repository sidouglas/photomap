package gpmf

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"testing"
)

// TestRealHero5Blob parses a small excerpt of GoPro's own public hero5 sample
// telemetry (GPS5). Keeps the real-data check hermetic (no network, no personal
// footage). Oracle from exiftool: ~33.1265, -117.3274.
func TestRealHero5Blob(t *testing.T) {
	blob, err := os.ReadFile("testdata/hero5_gpmd.bin")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	fix, ok := ExtractFirstFix(blob)
	if !ok {
		t.Fatal("expected a fix from hero5 telemetry")
	}
	if math.Abs(fix.Lat-33.1265) > 0.01 || math.Abs(fix.Lon-(-117.3274)) > 0.01 {
		t.Fatalf("got %.5f, %.5f; want ~33.1265, -117.3274", fix.Lat, fix.Lon)
	}
	if fix.Fix < 2 {
		t.Fatalf("expected a lock, got fix=%d", fix.Fix)
	}
	t.Logf("hero5 fix: lat=%.6f lon=%.6f fix=%d dop=%.2f", fix.Lat, fix.Lon, fix.Fix, fix.DOP)
}

// --- minimal GPMF encoder for tests (matches GoPro's KLV layout) ---

func pad4(b []byte) []byte {
	if r := len(b) % 4; r != 0 {
		b = append(b, make([]byte, 4-r)...)
	}
	return b
}

func klv(key string, typ byte, elemSize, count int, data []byte) []byte {
	var h bytes.Buffer
	h.WriteString(key)
	h.WriteByte(typ)
	h.WriteByte(byte(elemSize))
	binary.Write(&h, binary.BigEndian, uint16(count))
	h.Write(pad4(data))
	return h.Bytes()
}

// container encodes a nested item the way GoPro does: type 0, size 1, count=len.
func container(key string, children []byte) []byte {
	children = pad4(children)
	var h bytes.Buffer
	h.WriteString(key)
	h.WriteByte(0)
	h.WriteByte(1)
	binary.Write(&h, binary.BigEndian, uint16(len(children)))
	h.Write(children)
	return h.Bytes()
}

func i32s(vals ...int32) []byte {
	b := make([]byte, 0, len(vals)*4)
	for _, v := range vals {
		var t [4]byte
		binary.BigEndian.PutUint32(t[:], uint32(v))
		b = append(b, t[:]...)
	}
	return b
}

func i16s(vals ...int16) []byte {
	b := make([]byte, 0, len(vals)*2)
	for _, v := range vals {
		var t [2]byte
		binary.BigEndian.PutUint16(t[:], uint16(v))
		b = append(b, t[:]...)
	}
	return b
}

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-4 }

func TestGPS5Lock(t *testing.T) {
	// SCAL: lat/lon 1e7, alt 1000, speeds 1000/100
	scal := klv("SCAL", 'l', 4, 5, i32s(10_000_000, 10_000_000, 1000, 1000, 100))
	gpsf := klv("GPSF", 'L', 4, 1, i32s(3))                 // 3D lock
	gpsp := klv("GPSP", 'S', 2, 1, i16s(150))               // DOP 1.5
	gpsu := klv("GPSU", 'U', 1, 16, []byte("180515123456.000"))
	// two samples: London, then a second point
	gps5 := klv("GPS5", 'l', 20, 2, i32s(
		515_074_000, -1_278_000, 100_000, 0, 0,
		515_075_000, -1_279_000, 100_000, 0, 0))
	strm := container("STRM", concat(scal, gpsf, gpsp, gpsu, gps5))
	devc := container("DEVC", strm)

	fix, ok := ExtractFirstFix(devc)
	if !ok {
		t.Fatal("expected a fix")
	}
	if !approx(fix.Lat, 51.5074) || !approx(fix.Lon, -0.1278) {
		t.Fatalf("got lat=%.5f lon=%.5f, want 51.5074 / -0.1278", fix.Lat, fix.Lon)
	}
	if fix.Fix != 3 {
		t.Fatalf("got fix=%d, want 3", fix.Fix)
	}
	if !approx(fix.DOP, 1.5) {
		t.Fatalf("got DOP=%.2f, want 1.5", fix.DOP)
	}
}

func TestGPS5NoLockSkipped(t *testing.T) {
	scal := klv("SCAL", 'l', 4, 5, i32s(10_000_000, 10_000_000, 1000, 1000, 100))
	gpsf := klv("GPSF", 'L', 4, 1, i32s(0)) // no lock
	gps5 := klv("GPS5", 'l', 20, 1, i32s(515_074_000, -1_278_000, 0, 0, 0))
	devc := container("DEVC", container("STRM", concat(scal, gpsf, gps5)))

	if _, ok := ExtractFirstFix(devc); ok {
		t.Fatal("expected no fix when GPSF=0")
	}
}

func TestGPS5FirstLockedAcrossDevc(t *testing.T) {
	// First DEVC has no lock; second does. Expect the second's point.
	scal := klv("SCAL", 'l', 4, 5, i32s(10_000_000, 10_000_000, 1000, 1000, 100))
	noLock := container("DEVC", container("STRM", concat(
		scal, klv("GPSF", 'L', 4, 1, i32s(0)),
		klv("GPS5", 'l', 20, 1, i32s(1, 1, 0, 0, 0)))))
	locked := container("DEVC", container("STRM", concat(
		scal, klv("GPSF", 'L', 4, 1, i32s(3)),
		klv("GPS5", 'l', 20, 1, i32s(487_564_000, 23_522_000, 0, 0, 0))))) // Paris-ish

	fix, ok := ExtractFirstFix(concat(noLock, locked))
	if !ok {
		t.Fatal("expected a fix from the second DEVC")
	}
	if !approx(fix.Lat, 48.7564) || !approx(fix.Lon, 2.3522) {
		t.Fatalf("got lat=%.5f lon=%.5f", fix.Lat, fix.Lon)
	}
}

func TestGPS9Lock(t *testing.T) {
	// TYPE "lllllllSS": lat,lon,alt,2d,3d,days,secs (l); dop,fix (S)
	typ := klv("TYPE", 'c', 1, 9, []byte("lllllllSS"))
	scal := klv("SCAL", 'l', 4, 9, i32s(10_000_000, 10_000_000, 1000, 1000, 100, 1, 1000, 100, 1))
	// one 32-byte sample: 7 int32 + 2 int16
	sample := concat(
		i32s(515_074_000, -1_278_000, 100_000, 0, 0, 6700, 45_000_000),
		i16s(150, 3)) // dop=1.5, fix=3
	gps9 := klv("GPS9", '?', 32, 1, sample)
	devc := container("DEVC", container("STRM", concat(typ, scal, gps9)))

	fix, ok := ExtractFirstFix(devc)
	if !ok {
		t.Fatal("expected a GPS9 fix")
	}
	if !approx(fix.Lat, 51.5074) || !approx(fix.Lon, -0.1278) {
		t.Fatalf("got lat=%.5f lon=%.5f", fix.Lat, fix.Lon)
	}
	if fix.Fix != 3 {
		t.Fatalf("got fix=%d, want 3", fix.Fix)
	}
}

func concat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}
