// Package mp4 reads what PhotoMap needs out of an MP4/MOV container in pure Go:
// capture time, duration, dimensions, codec, the ISO-6709 location atom, and —
// crucially — the GoPro GPMF (gpmd) telemetry samples. This replaces the
// ffprobe/ffmpeg dependency for video metadata and GoPro GPS; the bytes we need
// are just boxes in the container, not something that requires a decoder.
//
// ISO base media file format (ISO/IEC 14496-12): a tree of boxes, each
// [uint32 size][4-char type][payload], big-endian. size==1 means a 64-bit size
// follows; size==0 runs to EOF.
package mp4

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Meta struct {
	Width, Height int
	Duration      float64 // seconds
	Codec         string  // normalised: h264, hevc, mpeg4, … (else the raw 4cc)
	TakenAt       time.Time
	Lat, Lon      float64
	HasGPS        bool
}

// epoch1904 is the offset between the MP4 epoch (1904-01-01) and Unix.
const epoch1904 = 2082844800

type reader struct {
	ra   io.ReaderAt
	size int64
}

// iter walks the child boxes in [start,end), calling fn(type, payloadStart,
// payloadEnd). fn returns false to stop.
func (r *reader) iter(start, end int64, fn func(typ string, ps, pe int64) bool) {
	off := start
	for off+8 <= end {
		var h [8]byte
		if _, err := r.ra.ReadAt(h[:], off); err != nil {
			return
		}
		size := int64(binary.BigEndian.Uint32(h[0:4]))
		typ := string(h[4:8])
		hdr := int64(8)
		switch size {
		case 1:
			var e [8]byte
			if _, err := r.ra.ReadAt(e[:], off+8); err != nil {
				return
			}
			size = int64(binary.BigEndian.Uint64(e[:]))
			hdr = 16
		case 0:
			size = end - off
		}
		if size < hdr || off+size > end {
			return
		}
		if !fn(typ, off+hdr, off+size) {
			return
		}
		off += size
	}
}

func (r *reader) bytes(off, n int64) ([]byte, error) {
	if n < 0 || off < 0 || off+n > r.size {
		return nil, errors.New("mp4: read out of range")
	}
	b := make([]byte, n)
	_, err := r.ra.ReadAt(b, off)
	return b, err
}

func (r *reader) findMoov() (start, end int64, ok bool) {
	r.iter(0, r.size, func(typ string, ps, pe int64) bool {
		if typ == "moov" {
			start, end, ok = ps, pe, true
			return false
		}
		return true
	})
	return
}

// track is the parsed shape of a trak we care about.
type track struct {
	handler        string // 'vide', 'soun', 'meta', …
	format         string // sample-entry 4cc: avc1, hvc1, gpmd, …
	width, height  int
	stblStart      int64
	stblEnd        int64
}

func (r *reader) parseTrack(start, end int64) track {
	var t track
	r.iter(start, end, func(typ string, ps, pe int64) bool {
		if typ == "mdia" {
			r.iter(ps, pe, func(t2 string, ps2, pe2 int64) bool {
				switch t2 {
				case "hdlr":
					if b, err := r.bytes(ps2, min64(pe2-ps2, 24)); err == nil && len(b) >= 12 {
						t.handler = string(b[8:12]) // after version/flags + predefined
					}
				case "minf":
					r.iter(ps2, pe2, func(t3 string, ps3, pe3 int64) bool {
						if t3 == "stbl" {
							t.stblStart, t.stblEnd = ps3, pe3
							r.parseStsd(ps3, pe3, &t)
						}
						return true
					})
				}
				return true
			})
		}
		return true
	})
	return t
}

func (r *reader) parseStsd(stblStart, stblEnd int64, t *track) {
	r.iter(stblStart, stblEnd, func(typ string, ps, pe int64) bool {
		if typ != "stsd" {
			return true
		}
		// stsd: fullbox(4) + entry_count(4), then the first sample entry.
		b, err := r.bytes(ps, min64(pe-ps, 64))
		if err != nil || len(b) < 16 {
			return false
		}
		entry := b[8:] // sample entry: size(4) format(4) reserved(6) dref(2) …
		if len(entry) >= 8 {
			t.format = string(entry[4:8])
		}
		// Visual sample entry carries width/height at a fixed offset.
		if len(entry) >= 36 {
			t.width = int(binary.BigEndian.Uint16(entry[32:34]))
			t.height = int(binary.BigEndian.Uint16(entry[34:36]))
		}
		return false
	})
}

// Probe extracts metadata. A non-nil error means the container couldn't be
// parsed; the caller should fall back to file stat.
func Probe(path string) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Meta{}, err
	}
	r := &reader{ra: f, size: fi.Size()}

	ms, me, ok := r.findMoov()
	if !ok {
		return Meta{}, errors.New("mp4: no moov box")
	}
	var m Meta
	r.iter(ms, me, func(typ string, ps, pe int64) bool {
		switch typ {
		case "mvhd":
			applyMvhd(r, ps, pe, &m)
		case "trak":
			t := r.parseTrack(ps, pe)
			if t.handler == "vide" && m.Codec == "" {
				m.Width, m.Height, m.Codec = t.width, t.height, normCodec(t.format)
			}
		case "udta", "meta":
			// Location lives as an ISO-6709 string in one of several shapes
			// across cameras: classic udta/©xyz, iTunes-style udta/meta/ilst,
			// and iOS moov/meta/keys. The box's internal framing varies (the
			// meta box has a QuickTime-vs-ISO version/flags ambiguity), so we
			// scan its small byte range directly for the coordinate value.
			if !m.HasGPS {
				if lat, lon, ok := r.scanLocation(ps, pe); ok {
					m.Lat, m.Lon, m.HasGPS = lat, lon, true
				}
			}
		}
		return true
	})
	return m, nil
}

// scanLocation reads a (small) box's bytes and returns the first ISO-6709
// coordinate it contains.
func (r *reader) scanLocation(start, end int64) (lat, lon float64, ok bool) {
	b, err := r.bytes(start, min64(end-start, 64<<10))
	if err != nil {
		return 0, 0, false
	}
	return parseISO6709(string(b))
}

func applyMvhd(r *reader, ps, pe int64, m *Meta) {
	b, err := r.bytes(ps, min64(pe-ps, 32))
	if err != nil || len(b) < 20 {
		return
	}
	var created uint64
	var timescale, duration uint64
	if b[0] == 1 { // version 1: 64-bit times
		if len(b) < 32 {
			return
		}
		created = binary.BigEndian.Uint64(b[4:12])
		timescale = uint64(binary.BigEndian.Uint32(b[20:24]))
		duration = binary.BigEndian.Uint64(b[24:32])
	} else { // version 0: 32-bit times
		created = uint64(binary.BigEndian.Uint32(b[4:8]))
		timescale = uint64(binary.BigEndian.Uint32(b[12:16]))
		duration = uint64(binary.BigEndian.Uint32(b[16:20]))
	}
	if created > epoch1904 {
		m.TakenAt = time.Unix(int64(created)-epoch1904, 0).UTC()
	}
	if timescale > 0 {
		m.Duration = float64(duration) / float64(timescale)
	}
}

// iso6709 matches a strict ISO-6709 point: ±lat.frac ±lon.frac [±alt] "/".
// Requiring the decimals and the trailing "/" avoids matching dates like
// "2024-06-01" (which would otherwise look like lat=-6, lon=-1 and wrongly
// suppress the GoPro GPMF fallback).
var iso6709 = regexp.MustCompile(`([+\-]\d{1,2}\.\d+)([+\-]\d{1,3}\.\d+)(?:[+\-]\d+(?:\.\d+)?)?/`)

func parseISO6709(s string) (lat, lon float64, ok bool) {
	mm := iso6709.FindStringSubmatch(s)
	if len(mm) != 3 {
		return 0, 0, false
	}
	la, e1 := strconv.ParseFloat(mm[1], 64)
	lo, e2 := strconv.ParseFloat(mm[2], 64)
	if e1 != nil || e2 != nil {
		return 0, 0, false
	}
	// Range-check and reject the null island, so a stray match is discarded.
	if la < -90 || la > 90 || lo < -180 || lo > 180 || (la == 0 && lo == 0) {
		return 0, 0, false
	}
	return la, lo, true
}

func normCodec(fourcc string) string {
	switch strings.ToLower(fourcc) {
	case "avc1", "avc3":
		return "h264"
	case "hvc1", "hev1":
		return "hevc"
	case "mp4v":
		return "mpeg4"
	case "av01":
		return "av1"
	case "vp09":
		return "vp9"
	default:
		return strings.TrimSpace(fourcc)
	}
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
