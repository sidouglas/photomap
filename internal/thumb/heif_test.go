package thumb

import (
	"bytes"
	"encoding/binary"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// mkBox builds an ISOBMFF box; full boxes get a version byte + 3 flag bytes.
func mkBox(typ string, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	out := binary.BigEndian.AppendUint32(nil, uint32(8+len(b)))
	return append(append(out, typ...), b...)
}

func fullHdr(v byte) []byte { return []byte{v, 0, 0, 0} }

func u16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

func infe(id uint16, typ string) []byte {
	return mkBox("infe", fullHdr(2), u16(id), u16(0), []byte(typ), []byte{0})
}

// iPhoneLike mirrors an iPhone 15 Pro HEIC item graph: tile grid primary (49)
// with an hvc1 thumbnail (50), plus a second grid (63, the HDR gain map) that
// has its own thumbnail-style reference, and an Exif item.
func iPhoneLike() []byte {
	meta := mkBox("meta", fullHdr(0),
		mkBox("hdlr", fullHdr(0), u32(0), []byte("pict"), make([]byte, 13)),
		mkBox("pitm", fullHdr(0), u16(49)),
		mkBox("iinf", fullHdr(0), u16(5),
			infe(1, "hvc1"),
			infe(49, "grid"),
			infe(50, "hvc1"),
			infe(51, "Exif"),
			infe(63, "grid"),
		),
		mkBox("iref", fullHdr(0),
			mkBox("dimg", u16(49), u16(1), u16(1)),
			mkBox("dimg", u16(63), u16(1), u16(1)),
			mkBox("thmb", u16(50), u16(1), u16(49)),
			mkBox("cdsc", u16(51), u16(1), u16(49)),
			mkBox("thmb", u16(1), u16(1), u16(63)), // thumbnail of something else
		),
	)
	ftyp := mkBox("ftyp", []byte("heic"), u32(0), []byte("mif1heic"))
	return append(append(ftyp, meta...), mkBox("mdat", make([]byte, 32))...)
}

func TestReadHEIFIPhoneLayout(t *testing.T) {
	info, err := readHEIF(bytes.NewReader(iPhoneLike()))
	if err != nil {
		t.Fatal(err)
	}
	want := heifInfo{primaryID: 49, primaryType: "grid", thumbID: 50, gridIndex: 0}
	if info != want {
		t.Errorf("got %+v, want %+v", info, want)
	}
}

func TestReadHEIFGridIndexFollowsDimgOrder(t *testing.T) {
	// ffmpeg numbers stream groups in 'dimg' reference order, not item-info
	// order. Here iinf lists the primary grid (4) first, but the gain-map grid
	// (9) is referenced first — and an iovl derivation between them also gets
	// a group — so the primary is group 2. Uses 32-bit (v1/v3) IDs.
	ref := func(from uint32) []byte { return mkBox("dimg", u32(from), u16(1), u32(1)) }
	meta := mkBox("meta", fullHdr(0),
		mkBox("pitm", fullHdr(1), u32(4)),
		mkBox("iref", fullHdr(1), ref(9), ref(9), ref(7), ref(5), ref(4)), // iref before iinf
		mkBox("iinf", fullHdr(1), u32(5),
			mkBox("infe", fullHdr(3), u32(1), u16(0), []byte("hvc1"), []byte{0}),
			mkBox("infe", fullHdr(3), u32(4), u16(0), []byte("grid"), []byte{0}),
			mkBox("infe", fullHdr(3), u32(5), u16(0), []byte("iden"), []byte{0}),
			mkBox("infe", fullHdr(3), u32(7), u16(0), []byte("iovl"), []byte{0}),
			mkBox("infe", fullHdr(3), u32(9), u16(0), []byte("grid"), []byte{0}),
		),
	)
	info, err := readHEIF(bytes.NewReader(append(mkBox("ftyp", []byte("heic")), meta...)))
	if err != nil {
		t.Fatal(err)
	}
	if info.primaryID != 4 || info.primaryType != "grid" || info.gridIndex != 2 || info.thumbID != 0 {
		t.Errorf("got %+v", info)
	}
}

func TestReadHEIFRejectsJunk(t *testing.T) {
	for name, b := range map[string][]byte{
		"empty":     nil,
		"no meta":   mkBox("ftyp", []byte("heic")),
		"bad size":  {0, 0, 0, 4, 'm', 'e', 't', 'a'},
		"truncated": iPhoneLike()[:40],
		"no pitm":   mkBox("meta", fullHdr(0), mkBox("iinf", fullHdr(0), u16(0))),
		// 64-bit sizes with the high bit set must not wrap negative.
		"huge meta": append(append(u32(1), "meta"...), binary.BigEndian.AppendUint64(nil, 1<<63|16)...),
		"huge skip": append(append(u32(1), "free"...), binary.BigEndian.AppendUint64(nil, 1<<63|16)...),
	} {
		if _, err := readHEIF(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

// grid.heic is a 1100×600 test pattern encoded by macOS (sips), which tiles it
// into a 512×512 grid like an iPhone does.
func TestReadHEIFFixture(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "grid.heic"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := readHEIF(f)
	if err != nil {
		t.Fatal(err)
	}
	if info.primaryType != "grid" || info.gridIndex != 0 {
		t.Errorf("got %+v", info)
	}
}

// TestGenerateHEIFFixture runs the real ffmpeg; it needs 7.1+ for tile grids.
func TestGenerateHEIFFixture(t *testing.T) {
	ff := modernFFmpeg(t)
	for _, tc := range []struct {
		maxDim, w, h int
	}{
		{320, 320, 174},
		{1280, 1100, 600}, // never upscaled
	} {
		dst := filepath.Join(t.TempDir(), "out.jpg")
		if err := GenerateHEIF(ff, filepath.Join("testdata", "grid.heic"), dst, tc.maxDim, tc.maxDim <= 320); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(dst)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		// A lone 512×512 tile here would mean the grid wasn't assembled.
		if cfg.Width != tc.w || cfg.Height < tc.h-1 || cfg.Height > tc.h+1 {
			t.Errorf("maxDim %d: got %dx%d, want ~%dx%d", tc.maxDim, cfg.Width, cfg.Height, tc.w, tc.h)
		}
	}
}

func modernFFmpeg(t *testing.T) string {
	t.Helper()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	out, _ := exec.Command(ff, "-version").Output()
	if m := regexp.MustCompile(`ffmpeg version n?(\d+)\.(\d+)`).FindSubmatch(out); m != nil {
		major, _ := strconv.Atoi(string(m[1]))
		minor, _ := strconv.Atoi(string(m[2]))
		if major < 7 || (major == 7 && minor < 1) {
			t.Skipf("ffmpeg %d.%d lacks HEIF tile-grid support", major, minor)
		}
	}
	return ff
}
