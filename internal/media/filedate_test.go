package media

import "testing"

func TestDateFromFilename(t *testing.T) {
	cases := []struct {
		name            string
		ok              bool
		y, mo, d        int
		h, mi, s        int
	}{
		{"IMG-20260910-WA0026.jpg", true, 2026, 9, 10, 0, 0, 0},
		{"VID-20261031-WA0011.mp4", true, 2026, 10, 31, 0, 0, 0},
		{"PXL_20260910_124608828.TS.mp4", true, 2026, 9, 10, 12, 46, 8},
		{"PXL_20261101_061157777.MP.jpg", true, 2026, 11, 1, 6, 11, 57},
		{"Screenshot_2026-09-10-12-46-08.png", true, 2026, 9, 10, 12, 46, 8},
		{"signal-2026-09-10-124608.jpeg", true, 2026, 9, 10, 12, 46, 8},
		{"random_photo.jpg", false, 0, 0, 0, 0, 0, 0},
		{"IMG_1234567890.jpg", false, 0, 0, 0, 0, 0, 0}, // not a 19/20 year
		{"bad-20261340.jpg", false, 0, 0, 0, 0, 0, 0},   // month 13, day 40
	}
	for _, c := range cases {
		got, ok := DateFromFilename(c.name)
		if ok != c.ok {
			t.Errorf("%s: ok=%v want %v", c.name, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if got.Year() != c.y || int(got.Month()) != c.mo || got.Day() != c.d ||
			got.Hour() != c.h || got.Minute() != c.mi || got.Second() != c.s {
			t.Errorf("%s: got %v want %04d-%02d-%02d %02d:%02d:%02d",
				c.name, got, c.y, c.mo, c.d, c.h, c.mi, c.s)
		}
	}
}
