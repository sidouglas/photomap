// Package thumb generates photo thumbnails in pure Go (no ffmpeg dependency),
// with EXIF-orientation correction and a guard against decoding
// extreme-resolution stills on a RAM-constrained device.
package thumb

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"

	"github.com/rwcarlsen/goexif/exif"
	xdraw "golang.org/x/image/draw"
)

// maxFullDecodePixels caps in-memory decode. Above this we try the embedded
// EXIF preview instead of rasterising the whole image (e.g. 108 MP phones).
const maxFullDecodePixels = 40_000_000 // ~40 MP

// Generate writes a JPEG thumbnail of srcPath to dstPath, fitting within
// maxDim on the long edge, corrected for EXIF orientation. Write is atomic.
func Generate(srcPath, dstPath string, maxDim int) error {
	img, err := loadSource(srcPath)
	if err != nil {
		return err
	}
	img = resizeFit(img, maxDim)
	img = applyOrientation(img, readOrientation(srcPath))

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	tmp := dstPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 82}); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dstPath)
}

// loadSource decodes the image, preferring an embedded EXIF preview for
// very large files to avoid a huge allocation.
func loadSource(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err == nil && cfg.Width*cfg.Height > maxFullDecodePixels {
		if thumbBytes := embeddedThumb(path); thumbBytes != nil {
			if img, err := jpeg.Decode(bytes.NewReader(thumbBytes)); err == nil {
				return img, nil
			}
		}
		// Fall through: no usable preview — decode anyway (rare path).
	}

	if _, err := f.Seek(0, 0); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return img, nil
}

func readOrientation(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	x, err := exif.Decode(f)
	if err != nil {
		return 0
	}
	t, err := x.Get(exif.Orientation)
	if err != nil {
		return 0
	}
	o, err := t.Int(0)
	if err != nil {
		return 0
	}
	return o
}

func embeddedThumb(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	x, err := exif.Decode(f)
	if err != nil {
		return nil
	}
	b, err := x.JpegThumbnail()
	if err != nil {
		return nil
	}
	return b
}

func resizeFit(src image.Image, maxDim int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxDim && h <= maxDim {
		return src
	}
	var nw, nh int
	if w >= h {
		nw = maxDim
		nh = h * maxDim / w
	} else {
		nh = maxDim
		nw = w * maxDim / h
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Over, nil)
	return dst
}

// applyOrientation returns src transformed per the EXIF orientation value
// (1..8). 0 or 1 is a no-op.
func applyOrientation(src image.Image, o int) image.Image {
	if o <= 1 || o > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	swap := o >= 5 // 5..8 swap width/height
	var dst *image.RGBA
	if swap {
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
	} else {
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch o {
			case 2: // flip H
				nx, ny = w-1-x, y
			case 3: // rotate 180
				nx, ny = w-1-x, h-1-y
			case 4: // flip V
				nx, ny = x, h-1-y
			case 5: // transpose
				nx, ny = y, x
			case 6: // rotate 90 CW
				nx, ny = h-1-y, x
			case 7: // transverse
				nx, ny = h-1-y, w-1-x
			case 8: // rotate 90 CCW
				nx, ny = y, w-1-x
			}
			dst.Set(nx, ny, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}
