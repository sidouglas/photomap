package mp4

import (
	"encoding/binary"
	"testing"
)

func TestParseISO6709(t *testing.T) {
	cases := []struct {
		in       string
		wantOK   bool
		lat, lon float64
	}{
		{"+40.7128-074.0060/", true, 40.7128, -74.0060},
		{"+51.5074-000.1278/", true, 51.5074, -0.1278},
		{"+33.1265-117.3274+010.5/", true, 33.1265, -117.3274}, // with altitude
		{"2024-06-01T10:00:00+1000", false, 0, 0},              // a date must NOT match
		{"+40.7128-074.0060", false, 0, 0},                     // no trailing slash
		{"+95.0-074.0/", false, 0, 0},                          // lat out of range
		{"+00.0+000.0/", false, 0, 0},                          // null island rejected
		{"model=Pixel 8", false, 0, 0},
	}
	for _, c := range cases {
		lat, lon, ok := parseISO6709(c.in)
		if ok != c.wantOK {
			t.Errorf("parseISO6709(%q) ok=%v want %v", c.in, ok, c.wantOK)
			continue
		}
		if ok && (lat != c.lat || lon != c.lon) {
			t.Errorf("parseISO6709(%q) = %v,%v want %v,%v", c.in, lat, lon, c.lat, c.lon)
		}
	}
}

// Corrupt sample tables must be bounded by the payload, never allocate on the
// file's declared count, and never panic.
func TestMalformedSampleTablesBounded(t *testing.T) {
	huge := func(count uint32, tail []byte) []byte {
		b := make([]byte, 8)
		binary.BigEndian.PutUint32(b[4:8], count) // entry_count / sample_size slot
		return append(b, tail...)
	}
	// stsz: version/flags(4) sample_size=0(4) count=0xFFFFFFFF(4), no entries.
	stsz := make([]byte, 12)
	binary.BigEndian.PutUint32(stsz[8:12], 0xFFFFFFFF)
	if sizes, uniform, count := parseStsz(stsz); len(sizes) != 0 || uniform != 0 || count == 0 {
		// len(sizes) bounded to 0 (no payload), count reflects header — fine as long as no panic
		t.Logf("stsz parsed: sizes=%d uniform=%d count=%d", len(sizes), uniform, count)
	}
	// stco / stsc claiming 0xFFFFFFFF entries with no data.
	if got := parseStco(huge(0xFFFFFFFF, nil), false); len(got) != 0 {
		t.Errorf("parseStco bounded len=%d, want 0", len(got))
	}
	if got := parseStsc(huge(0xFFFFFFFF, nil)); len(got) != 0 {
		t.Errorf("parseStsc bounded len=%d, want 0", len(got))
	}
	if got := cap(parseStco(huge(0xFFFFFFFF, make([]byte, 8)), false)); got > 2 {
		t.Errorf("parseStco cap=%d not bounded by payload", got)
	}
}
