package thumb

import (
	"os"
	"path/filepath"
)

// Synology Photos / Photo Station keep pre-rendered JPEG thumbnails for every
// item in a sibling @eaDir/<filename>/ folder. They are already
// orientation-corrected, and exist for videos and HEIC too, so serving them
// skips decoding entirely on the NAS.
//
// Names by size, smallest to largest: S (120, Photo Station), SM (240),
// M (320), B (640), L (800), XL (1280), PREVIEW.
var (
	synoGridOrder    = []string{"M", "B", "L", "XL", "PREVIEW", "SM", "S"}
	synoPreviewOrder = []string{"XL", "PREVIEW", "L", "B"}
)

// SynologyThumb returns the path of an existing Synology thumbnail for
// srcPath, choosing the closest size for a grid cell (~320px) or, when
// preview is set, a large view (~1280px). It returns "" when none exists, or
// when the thumbnail predates the source file (edited since Synology indexed
// it) — the caller then generates its own.
func SynologyThumb(srcPath string, preview bool) string {
	src, err := os.Stat(srcPath)
	if err != nil {
		return ""
	}
	dir := filepath.Join(filepath.Dir(srcPath), "@eaDir", filepath.Base(srcPath))
	order := synoGridOrder
	if preview {
		order = synoPreviewOrder
	}
	for _, size := range order {
		cand := filepath.Join(dir, "SYNOPHOTO_THUMB_"+size+".jpg")
		fi, err := os.Stat(cand)
		if err != nil || fi.IsDir() || fi.Size() == 0 {
			continue
		}
		if fi.ModTime().Before(src.ModTime()) {
			return "" // stale: the whole set predates the current file
		}
		return cand
	}
	return ""
}
