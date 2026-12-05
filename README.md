# PhotoMap

**A better way to *view* the photo library you already keep on your Synology NAS.**

Keep using **Synology Photos** for what it's good at — uploading and backing up photos and
videos from your phone. Point **PhotoMap** at the exact same folders to get the experience
Synology Photos doesn't: a Google-Photos-style **timeline**, a **map with your videos on
it**, albums, search, and a rich metadata view. PhotoMap never touches your files — it's a
read-only companion viewer, not another library to migrate into.

It's built to run on a **low-powered NAS** (developed for a Synology **DS220j** — Realtek
RTD1296, ARM64, 512 MB RAM), where Immich is far too heavy. No Docker, no container stack:
just one native binary that sips memory.

## How it fits with Synology Photos

```
  phone ──(upload/backup)──▶  Synology Photos  ──▶  /volume1/photo  ◀──(read-only)── PhotoMap
                                                     (your files, as-is)              (the viewer)
```

- **Synology Photos stays your uploader/manager.** PhotoMap just **deep-scans the folder
  tree it already maintains** (`/volume1/photo`, or a user's `Photos`), however it's nested.
- It **rides Synology's structure** — recursive scan, read-only, and it knows to skip
  Synology's own system folders (`@eaDir` thumbnail caches, `#recycle`, …) so your library
  isn't polluted with junk.
- **Your originals are never modified or moved.** Geotags you add by hand live in PhotoMap's
  own DB (a `geo_source` flag keeps a rescan from ever clobbering them).

## The headline: video on the map

Synology Photos won't geotag or map **video**. PhotoMap reads the GPS out of your clips —
**GoPro** (the GPMF telemetry track) and **Android/phone** video (the MP4 location atom) —
so your footage lands on the map alongside your photos. All in pure Go, no external tools.

## Design

- **Single Go binary**, cross-compiled to `linux/arm64`, web UI embedded.
- **Pure-Go SQLite** (`modernc.org/sqlite`) — no cgo, no C toolchain to cross-compile.
- **Read-only** on your library; geotags are DB-only.
- **Pure-Go throughout, ffmpeg optional.** Photo EXIF, photo thumbnails, **video metadata**
  (MP4 container parse) and **GoPro/phone GPS** are all pure Go — no external tools. `ffmpeg`
  is used **only** to make thumbnail frames for non-GoPro videos; without it, everything
  else (including GPS and the map) still works.
- **Manual scan**, **LAN only** — no background watcher, light on the box.

## What you get

- **Timeline** — date-grouped, infinite-scroll grid; stable timezone-independent dates
  (even for metadata-stripped files like WhatsApp, where the date is read from the filename).
- **Map** — clustered pins for photos **and** videos; click through to the item.
- **Viewer** — full photo / HEVC-aware video playback, prev/next (arrows + ←/→), and a
  Synology-style **info panel** (date, dimensions, camera, aperture/shutter/ISO/lens,
  location) that stays pinned as you browse.
- **Albums** — create, add/remove, delete.
- **Search & filters** — filename/camera text, photo/video, located-only.
- **Shareable URLs** — every view and open item is linkable (`#/map`, `#/album/5`,
  `#/photo/123`).

## Status

Working and validated on a real phone/GoPro library; the remaining step is the on-NAS
deploy. Milestones:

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
- **Synology-aware scanning.** The recursive scan skips `@eaDir`, `#recycle`,
  `#snapshot`, `@tmp` and `.git`, so pointing at a Synology photo tree indexes your
  photos, not Synology's thumbnail caches.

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
