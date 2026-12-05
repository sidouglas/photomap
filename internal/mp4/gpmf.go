package mp4

import (
	"encoding/binary"
	"errors"
	"os"
)

// DefaultGPMFBudget bounds how many GPMF bytes we read while hunting for a GPS
// lock, so a multi-GB clip can't exhaust RAM. A lock arrives within the first
// few seconds; GoPro emits roughly one gpmd sample per second.
const DefaultGPMFBudget = 8 << 20 // 8 MiB

// ExtractGPMF returns the GoPro telemetry (gpmd) samples concatenated, up to
// maxBytes. ok is false (nil error) when the file has no gpmd track — normal,
// not a failure. Pass maxBytes<=0 for DefaultGPMFBudget.
func ExtractGPMF(path string, maxBytes int) ([]byte, bool, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultGPMFBudget
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	r := &reader{ra: f, size: fi.Size()}

	ms, me, ok := r.findMoov()
	if !ok {
		// Not an ISO-BMFF container (e.g. .mkv/.avi) — no telemetry, not an error.
		return nil, false, nil
	}

	var gpmd track
	found := false
	r.iter(ms, me, func(typ string, ps, pe int64) bool {
		if typ != "trak" {
			return true
		}
		t := r.parseTrack(ps, pe)
		if t.format == "gpmd" {
			gpmd, found = t, true
			return false
		}
		return true
	})
	if !found {
		return nil, false, nil
	}

	samples, err := r.sampleRanges(gpmd.stblStart, gpmd.stblEnd, maxBytes)
	if err != nil {
		return nil, false, err
	}
	blob := make([]byte, 0, maxBytes)
	for _, s := range samples {
		b, err := r.bytes(s.off, s.size)
		if err != nil {
			break
		}
		blob = append(blob, b...)
		if len(blob) >= maxBytes {
			break
		}
	}
	return blob, true, nil
}

type sampleRange struct{ off, size int64 }

// boundCap returns a slice pre-allocation size that trusts the payload, not the
// file's declared count — so a corrupt count can't trigger a huge allocation.
func boundCap(declared, payloadBytes, entrySize int) int {
	max := 0
	if payloadBytes > 0 && entrySize > 0 {
		max = payloadBytes / entrySize
	}
	if declared < 0 || declared > max {
		return max
	}
	return declared
}

// sampleRanges resolves a track's sample table (stsz + stsc + stco/co64) into
// absolute (offset,size) byte ranges, stopping once the total reaches budget.
func (r *reader) sampleRanges(stblStart, stblEnd int64, budget int) ([]sampleRange, error) {
	var stsz, stsc, stco []byte
	co64 := false
	r.iter(stblStart, stblEnd, func(typ string, ps, pe int64) bool {
		switch typ {
		case "stsz":
			stsz, _ = r.bytes(ps, pe-ps)
		case "stsc":
			stsc, _ = r.bytes(ps, pe-ps)
		case "stco":
			stco, _ = r.bytes(ps, pe-ps)
		case "co64":
			stco, _ = r.bytes(ps, pe-ps)
			co64 = true
		}
		return true
	})
	if stsz == nil || stsc == nil || stco == nil {
		return nil, errors.New("mp4: incomplete sample table")
	}

	sizes, uniform, count := parseStsz(stsz)
	chunkOffsets := parseStco(stco, co64)
	stscRuns := parseStsc(stsc)
	if count == 0 || len(chunkOffsets) == 0 || len(stscRuns) == 0 {
		return nil, errors.New("mp4: empty sample table")
	}

	out := make([]sampleRange, 0, 256)
	total := 0
	sampleIdx := 0
	for c := 0; c < len(chunkOffsets) && sampleIdx < count; c++ {
		spc := samplesPerChunk(stscRuns, c+1) // chunks are 1-based in stsc
		off := chunkOffsets[c]
		for s := 0; s < spc && sampleIdx < count; s++ {
			sz := uniform
			if uniform == 0 {
				if sampleIdx >= len(sizes) { // stsz shorter than its declared count
					return out, nil
				}
				sz = int64(sizes[sampleIdx])
			}
			if sz < 0 || sz > int64(budget) { // reject an implausible sample size
				return out, nil
			}
			out = append(out, sampleRange{off: off, size: sz})
			off += sz
			total += int(sz)
			sampleIdx++
			if total >= budget {
				return out, nil
			}
		}
	}
	return out, nil
}

func parseStsz(b []byte) (sizes []uint32, uniform int64, count int) {
	if len(b) < 12 {
		return nil, 0, 0
	}
	uniform = int64(binary.BigEndian.Uint32(b[4:8]))
	count = int(binary.BigEndian.Uint32(b[8:12]))
	if uniform != 0 {
		return nil, uniform, count
	}
	sizes = make([]uint32, 0, boundCap(count, len(b)-12, 4))
	p := 12
	for i := 0; i < count && p+4 <= len(b); i++ {
		sizes = append(sizes, binary.BigEndian.Uint32(b[p:p+4]))
		p += 4
	}
	return sizes, 0, count
}

func parseStco(b []byte, co64 bool) []int64 {
	if len(b) < 8 {
		return nil
	}
	n := int(binary.BigEndian.Uint32(b[4:8]))
	entry := 4
	if co64 {
		entry = 8
	}
	out := make([]int64, 0, boundCap(n, len(b)-8, entry))
	p := 8
	for i := 0; i < n; i++ {
		if co64 {
			if p+8 > len(b) {
				break
			}
			out = append(out, int64(binary.BigEndian.Uint64(b[p:p+8])))
			p += 8
		} else {
			if p+4 > len(b) {
				break
			}
			out = append(out, int64(binary.BigEndian.Uint32(b[p:p+4])))
			p += 4
		}
	}
	return out
}

type stscRun struct{ firstChunk, samplesPerChunk int }

func parseStsc(b []byte) []stscRun {
	if len(b) < 8 {
		return nil
	}
	n := int(binary.BigEndian.Uint32(b[4:8]))
	out := make([]stscRun, 0, boundCap(n, len(b)-8, 12))
	p := 8
	for i := 0; i < n && p+12 <= len(b); i++ {
		out = append(out, stscRun{
			firstChunk:      int(binary.BigEndian.Uint32(b[p : p+4])),
			samplesPerChunk: int(binary.BigEndian.Uint32(b[p+4 : p+8])),
		})
		p += 12
	}
	return out
}

// samplesPerChunk returns how many samples chunk c (1-based) holds, per the
// stsc run table (a run applies until the next run's firstChunk).
func samplesPerChunk(runs []stscRun, c int) int {
	spc := runs[0].samplesPerChunk
	for _, run := range runs {
		if run.firstChunk <= c {
			spc = run.samplesPerChunk
		} else {
			break
		}
	}
	return spc
}
