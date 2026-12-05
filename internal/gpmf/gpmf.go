// Package gpmf parses GoPro's GPMF telemetry (the gpmd stream) far enough to
// pull a representative GPS fix for a clip. GoPro does not write the standard
// MP4 location atom, so this is the only way GoPro footage gets onto the map.
//
// GPMF is a nested KLV format, big-endian:
//
//	FourCC key | 1-byte type | 1-byte sample size | uint16 sample count | payload
//
// payload length = size*count, padded to a 4-byte boundary. type 0x00 marks a
// nested container (DEVC, STRM). GPS lives in a STRM as GPS5 (older cameras) or
// GPS9 (Hero11+), scaled by a sibling SCAL, with lock quality in GPSF/GPSP
// (GPS5) or in the sample itself (GPS9).
//
// Reference: github.com/gopro/gpmf-parser (format spec).
package gpmf

import (
	"encoding/binary"
	"math"
	"strings"
	"time"
)

// Fix is one GPS point extracted from the telemetry.
type Fix struct {
	Lat, Lon, Alt float64
	Fix           int       // 0 none, 2 = 2D, 3 = 3D lock
	DOP           float64    // dilution of precision (lower is better)
	Time          time.Time // UTC, zero if unknown
}

var gpsEpoch2000 = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// dopCutoff: a fix at or below this dilution-of-precision is "good enough" to
// stop on. The first sample right after lock is the least accurate, so we skip
// ahead to a confident one, falling back to the best lock seen.
const dopCutoff = 5.0

// ExtractFirstFix walks the telemetry and returns a representative GPS fix: the
// first locked sample (fix >= 2) with good precision (DOP <= dopCutoff, or DOP
// unknown), otherwise the lowest-DOP locked sample seen. GoPros emit
// zero/garbage fixes before acquiring signal, so unlocked samples are skipped.
// ok is false if no locked fix is present at all.
func ExtractFirstFix(data []byte) (Fix, bool) {
	var out, best Fix
	found, haveBest := false, false
	walkContainer(data, func(f Fix) bool {
		if f.DOP <= 0 || f.DOP <= dopCutoff { // unknown precision or good enough
			out, found = f, true
			return true // stop
		}
		if !haveBest || f.DOP < best.DOP {
			best, haveBest = f, true
		}
		return false // keep looking for a better one
	})
	if found {
		return out, true
	}
	if haveBest {
		return best, true
	}
	return Fix{}, false
}

type streamState struct {
	scal    []float64
	gpsf    int    // -1 unknown
	gpsp    float64 // DOP*100
	gpsu    time.Time
	typeStr string // complex-type format for GPS9, e.g. "lllllllSS"
}

// walkContainer iterates KLV items. Within a container it gathers the stream's
// metadata (SCAL/GPSF/GPSP/GPSU/TYPE) then decodes its GPS payload; nested
// containers (DEVC/STRM) recurse. emit is called for each locked fix and
// returns true to stop the whole walk.
func walkContainer(b []byte, emit func(Fix) bool) bool {
	st := &streamState{gpsf: -1}
	var gpsKey string
	var gpsType byte
	var gpsSize, gpsCount int
	var gpsPayload []byte

	stop := false
	iterate(b, func(key string, typ byte, size, count int, payload []byte) bool {
		if typ == 0 { // nested container (DEVC, STRM, …)
			if walkContainer(payload, emit) {
				stop = true
				return false
			}
			return true
		}
		switch key {
		case "SCAL":
			st.scal = readScal(typ, size, count, payload)
		case "GPSF":
			st.gpsf = int(readUint(payload, size))
		case "GPSP":
			st.gpsp = float64(readUint(payload, size))
		case "GPSU":
			st.gpsu = parseGPSU(payload)
		case "TYPE":
			st.typeStr = strings.TrimRight(string(payload), "\x00")
		case "GPS5", "GPS9":
			gpsKey, gpsType, gpsSize, gpsCount, gpsPayload = key, typ, size, count, payload
		}
		return true
	})
	if stop {
		return true
	}

	// Decode the GPS payload now that sibling metadata is known.
	if gpsPayload != nil {
		if f, ok := decodeGPS(gpsKey, gpsType, gpsSize, gpsCount, gpsPayload, st); ok {
			return emit(f)
		}
	}
	return false
}

// iterate is the low-level KLV walker. visit returns false to stop early.
func iterate(b []byte, visit func(key string, typ byte, size, count int, payload []byte) bool) {
	i := 0
	for i+8 <= len(b) {
		key := string(b[i : i+4])
		typ := b[i+4]
		size := int(b[i+5])
		count := int(binary.BigEndian.Uint16(b[i+6 : i+8]))
		i += 8
		length := size * count
		if length < 0 || i+length > len(b) {
			return
		}
		payload := b[i : i+length]
		if isFourCC(key) {
			if !visit(key, typ, size, count, payload) {
				return
			}
		}
		i += length
		if pad := length % 4; pad != 0 { // 4-byte alignment
			i += 4 - pad
		}
	}
}

func decodeGPS(key string, typ byte, size, count int, payload []byte, st *streamState) (Fix, bool) {
	if key == "GPS5" {
		return decodeGPS5(size, count, payload, st)
	}
	return decodeGPS9(size, count, payload, st)
}

// decodeGPS5: each sample is 5 int32 (lat, lon, alt, 2Dspeed, 3Dspeed) scaled
// by SCAL. Lock quality is the stream-level GPSF.
func decodeGPS5(size, count int, payload []byte, st *streamState) (Fix, bool) {
	if st.gpsf < 2 || size < 20 || count < 1 || len(payload) < 20 {
		return Fix{}, false
	}
	raw := []int32{
		int32(binary.BigEndian.Uint32(payload[0:4])),
		int32(binary.BigEndian.Uint32(payload[4:8])),
		int32(binary.BigEndian.Uint32(payload[8:12])),
	}
	f := Fix{
		Lat:  float64(raw[0]) / scalAt(st.scal, 0),
		Lon:  float64(raw[1]) / scalAt(st.scal, 1),
		Alt:  float64(raw[2]) / scalAt(st.scal, 2),
		Fix:  st.gpsf,
		DOP:  st.gpsp / 100.0,
		Time: st.gpsu,
	}
	if !validLatLon(f.Lat, f.Lon) {
		return Fix{}, false
	}
	return f, true
}

// decodeGPS9: each sample packs 9 fields per the TYPE string (typically
// "lllllllSS"): lat, lon, alt, 2Dspeed, 3Dspeed, days-since-2000, secs, DOP,
// fix. Lock quality is per-sample (field 8).
func decodeGPS9(size, count int, payload []byte, st *streamState) (Fix, bool) {
	typeStr := st.typeStr
	if typeStr == "" {
		typeStr = "lllllllSS"
	}
	if size <= 0 || count < 1 || len(payload) < size {
		return Fix{}, false
	}
	vals, ok := readComplexSample(payload[:size], typeStr)
	if !ok || len(vals) < 9 {
		return Fix{}, false
	}
	fix := int(vals[8] / scalAt(st.scal, 8))
	if fix < 2 {
		return Fix{}, false
	}
	f := Fix{
		Lat: vals[0] / scalAt(st.scal, 0),
		Lon: vals[1] / scalAt(st.scal, 1),
		Alt: vals[2] / scalAt(st.scal, 2),
		Fix: fix,
		DOP: vals[7] / scalAt(st.scal, 7),
	}
	days := vals[5] / scalAt(st.scal, 5)
	secs := vals[6] / scalAt(st.scal, 6)
	if days > 0 {
		f.Time = gpsEpoch2000.AddDate(0, 0, int(days)).Add(time.Duration(secs * float64(time.Second)))
	}
	if !validLatLon(f.Lat, f.Lon) {
		return Fix{}, false
	}
	return f, true
}

// readComplexSample reads one sample described by a GPMF TYPE format string
// (e.g. "lllllllSS"), returning each field as float64, big-endian.
func readComplexSample(b []byte, typeStr string) ([]float64, bool) {
	out := make([]float64, 0, len(typeStr))
	i := 0
	for _, t := range typeStr {
		w := typeWidth(byte(t))
		if w == 0 || i+w > len(b) {
			return nil, false
		}
		out = append(out, readSignedBE(b[i:i+w], byte(t)))
		i += w
	}
	return out, true
}

func readScal(typ byte, size, count int, payload []byte) []float64 {
	w := typeWidth(typ)
	if w == 0 {
		w = size
	}
	n := len(payload) / w
	if n == 0 {
		return nil
	}
	out := make([]float64, 0, n)
	for i := 0; i+w <= len(payload); i += w {
		out = append(out, readSignedBE(payload[i:i+w], typ))
	}
	return out
}

// scalAt returns the divisor for field i, broadcasting a single-value SCAL and
// defaulting to 1 (never divides by zero).
func scalAt(scal []float64, i int) float64 {
	var v float64
	switch {
	case len(scal) == 0:
		v = 1
	case i < len(scal):
		v = scal[i]
	default:
		v = scal[0]
	}
	if v == 0 {
		return 1
	}
	return v
}

func readSignedBE(b []byte, typ byte) float64 {
	switch typ {
	case 'b':
		return float64(int8(b[0]))
	case 'B':
		return float64(b[0])
	case 's':
		return float64(int16(binary.BigEndian.Uint16(b)))
	case 'S':
		return float64(binary.BigEndian.Uint16(b))
	case 'l':
		return float64(int32(binary.BigEndian.Uint32(b)))
	case 'L':
		return float64(binary.BigEndian.Uint32(b))
	case 'f':
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
	case 'j':
		return float64(int64(binary.BigEndian.Uint64(b)))
	case 'J':
		return float64(binary.BigEndian.Uint64(b))
	default:
		return 0
	}
}

func typeWidth(typ byte) int {
	switch typ {
	case 'b', 'B':
		return 1
	case 's', 'S':
		return 2
	case 'l', 'L', 'f':
		return 4
	case 'j', 'J', 'd':
		return 8
	default:
		return 0
	}
}

func readUint(b []byte, size int) uint64 {
	switch {
	case size >= 4 && len(b) >= 4:
		return uint64(binary.BigEndian.Uint32(b[:4]))
	case size >= 2 && len(b) >= 2:
		return uint64(binary.BigEndian.Uint16(b[:2]))
	case len(b) >= 1:
		return uint64(b[0])
	default:
		return 0
	}
}

// parseGPSU reads the GPMF UTC stamp "yyMMddHHmmss.sss".
func parseGPSU(b []byte) time.Time {
	s := strings.TrimRight(string(b), "\x00 ")
	if t, err := time.Parse("060102150405.000", s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse("060102150405", s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

func validLatLon(lat, lon float64) bool {
	if lat == 0 && lon == 0 {
		return false
	}
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func isFourCC(k string) bool {
	if len(k) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		c := k[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}
