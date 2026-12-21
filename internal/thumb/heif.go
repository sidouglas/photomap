package thumb

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// HEIC/HEIF stills are HEVC-coded, which Go can't decode without cgo. We hand
// them to ffmpeg (7.1+ understands HEIF items and tile grids) but first read
// the container ourselves so we can tell ffmpeg exactly which item to decode:
//
//   - iPhones store the photo as a grid of 512×512 tiles plus a small (~416px)
//     HEVC thumbnail item. For grid cells we decode only that thumbnail —
//     ~20 MB and a fraction of the CPU, versus ~120 MB to stitch 48 tiles.
//   - For a grid primary we address the tile-grid stream group explicitly, so
//     an ffmpeg too old to assemble grids fails cleanly instead of silently
//     emitting one tile as "the photo". Groups are selected by index
//     ([0:g:N]) because selecting by group id (g:i:ID) binds to the first
//     tile instead (ffmpeg 9.0). ffmpeg creates one group per derived image
//     (grid or iovl) in the order their 'dimg' references appear in 'iref',
//     so N is the primary's position in that order. iPhones carry a second
//     grid — the HDR gain map — so N matters.
//
// ffmpeg applies the irot/imir rotation itself, so output is upright.

// IsHEIF reports whether path has a HEIC/HEIF extension.
func IsHEIF(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".heic", ".heif":
		return true
	}
	return false
}

// heifInfo is the subset of the HEIF item graph we need.
type heifInfo struct {
	primaryID   uint32
	primaryType string // "hvc1" (single coded image) or "grid" (tiled)
	thumbID     uint32 // hvc1 thumbnail of the primary item, 0 if none
	gridIndex   int    // primary's position among derived images (ffmpeg stream group index)
}

// maxMetaBox bounds how much of the 'meta' box we read; real ones are a few KB.
const maxMetaBox = 4 << 20

// readHEIF walks the top-level boxes of r to the 'meta' box and extracts the
// primary item, its coding type and its thumbnail.
func readHEIF(r io.ReadSeeker) (heifInfo, error) {
	for {
		typ, size, hdr, err := readBoxHeader(r)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return heifInfo{}, errors.New("heif: no meta box")
			}
			return heifInfo{}, err
		}
		if typ != "meta" {
			if size == 0 {
				return heifInfo{}, errors.New("heif: no meta box")
			}
			if _, err := r.Seek(size-hdr, io.SeekCurrent); err != nil {
				return heifInfo{}, err
			}
			continue
		}
		if size == 0 || size-hdr > maxMetaBox {
			return heifInfo{}, errors.New("heif: meta box size unsupported")
		}
		body := make([]byte, size-hdr)
		if _, err := io.ReadFull(r, body); err != nil {
			return heifInfo{}, err
		}
		return parseMeta(body)
	}
}

// readBoxHeader returns the box type, total size (0 = extends to EOF) and
// header length.
func readBoxHeader(r io.Reader) (typ string, size, hdr int64, err error) {
	var b [8]byte
	if _, err = io.ReadFull(r, b[:]); err != nil {
		return
	}
	usize, typ, hdr := uint64(binary.BigEndian.Uint32(b[:4])), string(b[4:8]), int64(8)
	if usize == 1 {
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return
		}
		usize, hdr = binary.BigEndian.Uint64(b[:]), 16
	}
	// Validate while unsigned: a 64-bit size with the high bit set must not
	// become a negative int64 that later reaches make() or Seek().
	if usize != 0 && (usize < uint64(hdr) || usize > math.MaxInt64) {
		return typ, 0, hdr, fmt.Errorf("heif: bad %q box size %d", typ, usize)
	}
	return typ, int64(usize), hdr, nil
}

// box is one child box inside an in-memory buffer.
type box struct {
	typ  string
	body []byte
}

// children splits b into consecutive boxes.
func children(b []byte) ([]box, error) {
	var out []box
	for len(b) > 0 {
		if len(b) < 8 {
			return nil, errors.New("heif: truncated box")
		}
		size, typ, hdr := uint64(binary.BigEndian.Uint32(b[:4])), string(b[4:8]), uint64(8)
		switch size {
		case 0:
			size = uint64(len(b))
		case 1:
			if len(b) < 16 {
				return nil, errors.New("heif: truncated box")
			}
			size, hdr = binary.BigEndian.Uint64(b[8:16]), 16
		}
		if size < hdr || size > uint64(len(b)) {
			return nil, fmt.Errorf("heif: bad %q box size", typ)
		}
		out = append(out, box{typ, b[hdr:size]})
		b = b[size:]
	}
	return out, nil
}

// cursor reads big-endian fields from a box body, latching the first error.
type cursor struct {
	b   []byte
	err error
}

func (c *cursor) take(n int) []byte {
	if c.err != nil || len(c.b) < n {
		c.err = errors.New("heif: truncated field")
		return make([]byte, n)
	}
	v := c.b[:n]
	c.b = c.b[n:]
	return v
}
func (c *cursor) u8() uint8   { return c.take(1)[0] }
func (c *cursor) u16() uint16 { return binary.BigEndian.Uint16(c.take(2)) }
func (c *cursor) u32() uint32 { return binary.BigEndian.Uint32(c.take(4)) }
func (c *cursor) id(wide bool) uint32 {
	if wide {
		return c.u32()
	}
	return uint32(c.u16())
}

// fullBox splits a FullBox body into version and payload (flags dropped).
func fullBox(b []byte) (uint8, []byte, error) {
	if len(b) < 4 {
		return 0, nil, errors.New("heif: truncated full box")
	}
	return b[0], b[4:], nil
}

func parseMeta(body []byte) (heifInfo, error) {
	_, payload, err := fullBox(body)
	if err != nil {
		return heifInfo{}, err
	}
	kids, err := children(payload)
	if err != nil {
		return heifInfo{}, err
	}
	var (
		info    heifInfo
		types   = map[uint32]string{}
		dimgs   []uint32                // 'dimg' from-items, in iref order, deduplicated
		thumbOf = map[uint32][]uint32{} // to-item → thumbnail from-items
	)

	for _, k := range kids {
		switch k.typ {
		case "pitm":
			v, p, err := fullBox(k.body)
			if err != nil {
				return heifInfo{}, err
			}
			c := cursor{b: p}
			info.primaryID = c.id(v != 0)
			if c.err != nil {
				return heifInfo{}, c.err
			}
		case "iinf":
			v, p, err := fullBox(k.body)
			if err != nil {
				return heifInfo{}, err
			}
			c := cursor{b: p}
			c.id(v != 0) // entry_count; we just walk the children
			if c.err != nil {
				return heifInfo{}, c.err
			}
			entries, err := children(c.b)
			if err != nil {
				return heifInfo{}, err
			}
			for _, e := range entries {
				if e.typ != "infe" {
					continue
				}
				ev, ep, err := fullBox(e.body)
				if err != nil || ev < 2 {
					continue // v0/v1 entries carry no item_type
				}
				ec := cursor{b: ep}
				id := ec.id(ev >= 3)
				ec.u16() // item_protection_index
				typ := string(ec.take(4))
				if ec.err == nil {
					types[id] = typ
				}
			}
		case "iref":
			v, p, err := fullBox(k.body)
			if err != nil {
				return heifInfo{}, err
			}
			refs, err := children(p)
			if err != nil {
				return heifInfo{}, err
			}
			for _, ref := range refs {
				c := cursor{b: ref.body}
				from := c.id(v != 0)
				if ref.typ == "dimg" && c.err == nil && !slices.Contains(dimgs, from) {
					dimgs = append(dimgs, from)
				}
				if ref.typ != "thmb" {
					continue
				}
				n := c.u16()
				for i := 0; i < int(n) && c.err == nil; i++ {
					to := c.id(v != 0)
					if c.err == nil {
						thumbOf[to] = append(thumbOf[to], from)
					}
				}
			}
		}
	}
	if info.primaryID == 0 {
		return heifInfo{}, errors.New("heif: no primary item")
	}
	info.primaryType = types[info.primaryID]
	// Types are known only now (iinf may follow iref), so filter here.
	groups := 0
	for _, id := range dimgs {
		if t := types[id]; t != "grid" && t != "iovl" {
			continue
		}
		if id == info.primaryID {
			info.gridIndex = groups
		}
		groups++
	}
	for _, t := range thumbOf[info.primaryID] {
		if types[t] == "hvc1" {
			info.thumbID = t
			break
		}
	}
	return info, nil
}

// GenerateHEIF writes a JPEG thumbnail of a HEIC/HEIF still using ffmpeg,
// fitting within maxDim on both edges. When small is set (grid cells) the
// embedded thumbnail item is used if present.
func GenerateHEIF(ffmpeg, srcPath, dstPath string, maxDim int, small bool) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	info, err := readHEIF(f)
	f.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(srcPath), err)
	}

	fit := fmt.Sprintf("scale=w='min(%d,iw)':h='min(%d,ih)':force_original_aspect_ratio=decrease", maxDim, maxDim)
	args := []string{"-nostdin", "-y", "-threads", "1", "-filter_complex_threads", "1"}
	switch {
	case small && info.thumbID != 0:
		args = append(args, "-i", srcPath, "-map", "0:i:"+strconv.FormatUint(uint64(info.thumbID), 10), "-vf", fit)
	case info.primaryType == "hvc1":
		args = append(args, "-i", srcPath, "-map", "0:i:"+strconv.FormatUint(uint64(info.primaryID), 10), "-vf", fit)
	case info.primaryType == "grid":
		// The grid is a stream group; it can only feed a complex filtergraph.
		fc := fmt.Sprintf("[0:g:%d]%s[out]", info.gridIndex, fit)
		args = append(args, "-i", srcPath, "-filter_complex", fc, "-map", "[out]")
	default:
		return fmt.Errorf("%s: unsupported HEIF primary item %q", filepath.Base(srcPath), info.primaryType)
	}
	return runFFmpegFrame(ffmpeg, append(args, "-frames:v", "1", "-q:v", "4"), srcPath, dstPath)
}

// runFFmpegFrame runs ffmpeg with args (output path appended) and atomically
// moves the produced JPEG to dstPath. The output is written with the raw
// mjpeg muxer rather than image2: a single MJPEG frame is a plain JPEG, and
// Synology's trimmed ffmpeg builds ship the mjpeg muxer but not image2.
func runFFmpegFrame(ffmpeg string, args []string, srcPath, dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	tmp := dstPath + ".tmp.jpg"
	ctx, cancel := context.WithTimeout(context.Background(), videoThumbTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffmpeg, append(args, "-f", "mjpeg", tmp)...).CombinedOutput()
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("ffmpeg thumb %s: %w: %s", filepath.Base(srcPath), err, tail(out))
	}
	// ffmpeg can exit 0 having encoded nothing (e.g. no frame after the seek
	// point), leaving an empty file: that's a failure, not a thumbnail.
	if fi, err := os.Stat(tmp); err != nil || fi.Size() == 0 {
		os.Remove(tmp)
		return fmt.Errorf("ffmpeg produced no frame for %s", filepath.Base(srcPath))
	}
	return os.Rename(tmp, dstPath)
}
