package media

import (
	"regexp"
	"strconv"
	"time"
)

// fnDate matches a YYYYMMDD (optionally separated) date with an optional
// HHMMSS time, as embedded in common phone/camera/app filenames:
//
//	IMG-20260910-WA0026.jpg      -> 2026-09-10
//	PXL_20260910_124608828.jpg   -> 2026-09-10 12:46:08
//	VID-20261031-WA0011.mp4      -> 2026-10-31
//	Screenshot_2026-09-10-12-46  -> 2026-09-10 12:46:00
//
// The year must start 19 or 20 to avoid matching arbitrary digit runs.
var fnDate = regexp.MustCompile(`((?:19|20)\d{2})[-_.]?(\d{2})[-_.]?(\d{2})(?:[-_ tT]?(\d{2})[-:.]?(\d{2})[-:.]?(\d{2}))?`)

// DateFromFilename extracts a capture time embedded in a filename, as a
// wall-clock time in UTC. It's a fallback for files whose EXIF/container date
// was stripped (e.g. WhatsApp). ok is false if no plausible date is present.
func DateFromFilename(name string) (time.Time, bool) {
	m := fnDate.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	year := atoi(m[1])
	month := atoi(m[2])
	day := atoi(m[3])
	if month < 1 || month > 12 || day < 1 || day > 31 || year < 1990 || year > 2100 {
		return time.Time{}, false
	}
	hour, minute, sec := atoi(m[4]), atoi(m[5]), atoi(m[6])
	if hour > 23 || minute > 59 || sec > 59 { // bad time → keep the date only
		hour, minute, sec = 0, 0, 0
	}
	t := time.Date(year, time.Month(month), day, hour, minute, sec, 0, time.UTC)
	// Reject rolled-over dates (e.g. month=02 day=31 → March): the day must survive.
	if t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
