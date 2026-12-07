package geo

import "testing"

func TestLookup(t *testing.T) {
	cases := []struct {
		lat, lon float64
		want     string // substring expected
	}{
		{-33.8688, 151.2093, "Sydney"},
		{48.8566, 2.3522, "Paris"},
		{35.0116, 135.7681, "Kyoto"},
		{7.8804, 98.3923, "Thailand"},
		{-16.5, -179.9, "Fiji"}, // near the date line: nearest city is just across +180
		{0, 0, ""},              // null island / open ocean -> unknown
	}
	for _, c := range cases {
		got := Lookup(c.lat, c.lon)
		if c.want == "" {
			if got != "" {
				t.Errorf("Lookup(%.4f,%.4f)=%q, want empty", c.lat, c.lon, got)
			}
			continue
		}
		if !contains(got, c.want) {
			t.Errorf("Lookup(%.4f,%.4f)=%q, want to contain %q", c.lat, c.lon, got, c.want)
		}
	}
}
func contains(s, sub string) bool { return len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0) }
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
