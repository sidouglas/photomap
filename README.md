# PhotoMap

A lean, self-hosted photo/video browser — a Google-Photos-style **timeline + map** you
can run on a low-powered NAS. Built because Synology Photos won't geotag or map **video**,
and Immich needs far more RAM than a value-tier NAS has.

**Target:** Synology **DS220j** (Realtek RTD1296, ARM64, 512 MB RAM) — so no Docker, no
container stack. Just one native binary that sips memory.

## Design

- **Single Go binary**, cross-compiled to `linux/arm64`, with the web UI embedded.
- **Pure-Go SQLite** (`modernc.org/sqlite`) — no cgo, no C toolchain to cross-compile.
- **Read-only** on your library. Geotags are stored in the DB only; originals are never
  modified. A `geo_source` flag (`file` | `manual`) means a rescan never clobbers a manual
  location you set.
- **Photo thumbnails in pure Go** (orientation-corrected, memory-bounded); **ffmpeg** is
  used only for video.
- **Manual scan**, **LAN only** — no background watcher, light on the box.

## Status

Early. Milestones:

- [x] **M1** — read-only scan, SQLite index, EXIF (date/GPS/camera/orientation),
  lazy disk-cached thumbnails, timeline + Leaflet map UI, range-streamed originals.
- [x] **M2** — video metadata (`ffprobe`), video thumbnails (ffmpeg / GoPro `.THM`),
  HEVC playback with `.LRV` proxy fallback, Android-video GPS on the map, marker
  clustering, infinite-scroll timeline.
- [ ] **M3** — **GoPro GPMF GPS** extraction (the headline: GoPro footage on the map).
- [ ] **M4** — albums + search.
- [ ] **M5** — package + DSM Task Scheduler deploy.

## Run (development)

```sh
go build -o photomap .
./photomap -library /path/to/photos -cache ./data -addr :8080
# open http://localhost:8080
```

Flags (or `PHOTOMAP_LIBRARY` / `PHOTOMAP_CACHE` / `PHOTOMAP_ADDR` / `PHOTOMAP_DB`):

| Flag | Default | Meaning |
|---|---|---|
| `-library` | `./sample` | read-only photo/video root to scan |
| `-cache` | `./data` | writable dir for the SQLite DB + thumbnail cache |
| `-addr` | `:8080` | listen address |
| `-db` | `<cache>/photomap.db` | SQLite file path |
