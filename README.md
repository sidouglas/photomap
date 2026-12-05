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
- **Pure-Go throughout, ffmpeg optional.** Photo EXIF, photo thumbnails, **video
  metadata** (MP4 container parse), and **GoPro GPS** (GPMF telemetry, read straight from
  the `gpmd` track) are all pure Go — no external tools. `ffmpeg` is used **only** to
  generate thumbnail frames for non-GoPro videos; without it, everything else still works.
- **Manual scan**, **LAN only** — no background watcher, light on the box.

## Status

Early. Milestones:

- [x] **M1** — read-only scan, SQLite index, EXIF (date/GPS/camera/orientation),
  lazy disk-cached thumbnails, timeline + Leaflet map UI, range-streamed originals.
- [x] **M2** — video metadata (`ffprobe`), video thumbnails (ffmpeg / GoPro `.THM`),
  HEVC playback with `.LRV` proxy fallback, Android-video GPS on the map, marker
  clustering, infinite-scroll timeline.
- [x] **M3** — **GoPro GPMF GPS** extraction (the headline: GoPro footage on the map).
  GPS5 validated end-to-end against GoPro's real hero5 sample (matches exiftool).
  GPS9 (Hero11+) is parsed and unit-tested, but **not yet verified on a real clip**.
- [x] **M4** — manual albums (create / add / remove / delete), search + filters
  (text, photo/video, located-only), deleted-file pruning, timezone-stable dates.
- [x] **M5** — packaging: static ARM64/AMD64 cross-build, DSM launcher + Task
  Scheduler guide ([deploy/DEPLOY.md](deploy/DEPLOY.md)), `make bundle`. Validated by
  running the real linux/arm64 binary in a container (boots, serves, indexes photos
  with no ffmpeg). On-device ffmpeg + first real-library run still pending NAS access.

### Notes

- **Capture times are timezone-naive.** EXIF has no zone and GoPro writes *local*
  time into the MP4 `creation_time` (fake-UTC), so PhotoMap pins each recorded
  wall-clock to UTC and renders it without conversion — a photo taken at 10:00
  always shows 10:00, in any viewer's timezone.
- **Pruning is guarded.** Missing files are removed from the index only after a
  clean walk of a readable library root (so a transient unmount can't wipe it),
  and manual geotags are never pruned.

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
