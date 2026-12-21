<p align="center">
  <img src="assets/logo.png" width="104" alt="PhotoMap logo">
</p>

<h1 align="center">PhotoMap</h1>

<p align="center"><b>A better way to view the photo library you already keep on your Synology NAS.</b></p>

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
  phone ──(upload/backup)──▶  Synology Photos  ──▶  /volume1/…/Photos  ◀──(read-only)── PhotoMap
                                                     (your files, as-is)                 (the viewer)
```

**PhotoMap is a viewer, not a photo manager — it does not replace Synology Photos.**
Synology Photos keeps doing all the gruntwork; PhotoMap just presents what's already there.

| Synology Photos does the work | PhotoMap just views it |
|---|---|
| Upload & backup from your phone | Reads the same files, **read-only** |
| Stores your files & folder structure | A Google-Photos-style timeline + map |
| Generates thumbnails (in `@eaDir`) | Albums, search, tags, metadata panel |
| De-dupe, mobile apps, sharing | Puts your **videos** on the map (GPS) |

- It **rides Synology's structure** — a recursive, read-only scan of the folder tree
  Synology already maintains (`/volume1/photo`, or a user's `Photos`), skipping Synology's
  own system folders (`@eaDir`, `#recycle`, …) so your library isn't polluted with junk.
- **Your originals are never modified or moved.** The only things PhotoMap stores are its
  own index and any geotags you add by hand (`geo_source=manual`, never clobbered by a rescan).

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
  is used **only** to make thumbnails for non-GoPro videos and for HEIC/HEIF photos (ffmpeg 7.1+
  for iPhone tile grids) that Synology hasn't already thumbnailed; without it, everything
  else (including GPS and the map) still works.
- **Reuses Synology's thumbnails.** If Synology Photos has already rendered
  `@eaDir/<file>/SYNOPHOTO_THUMB_*.jpg`, that's served directly — no decode on the NAS, and
  videos/HEIC get thumbnails without ffmpeg. Missing or stale ones fall back to our own.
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

## Screenshots

> Shown with a neutral demo library (placeholder images in cities worldwide).

| Timeline | Map |
|---|---|
| [![Timeline](assets/screenshots/timeline.jpg)](assets/screenshots/timeline.jpg) | [![Map](assets/screenshots/map.jpg)](assets/screenshots/map.jpg) |

Viewer with the Synology-style info panel (camera settings, location, Open-in-OpenStreetMap):

[![Viewer with info panel](assets/screenshots/viewer.jpg)](assets/screenshots/viewer.jpg)

## Notes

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
- **Place names are offline.** Reverse-geocoding uses an embedded
  [GeoNames](https://www.geonames.org/) cities15000 dataset ([CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)) —
  no network calls, nothing about your library leaves the NAS.

## Run (development)

```sh
go build -o photomap .
./photomap -library /path/to/photos -cache ./data -addr :4321
# open http://localhost:4321
```

Flags (or `PHOTOMAP_LIBRARY` / `PHOTOMAP_CACHE` / `PHOTOMAP_ADDR` / `PHOTOMAP_DB`):

| Flag | Default | Meaning |
|---|---|---|
| `-library` | `./sample` | read-only photo/video root to scan |
| `-cache` | `./data` | writable dir for the SQLite DB + thumbnail cache |
| `-addr` | `:4321` | listen address |
| `-db` | `<cache>/photomap.db` | SQLite file path |

## Tests

```sh
make test   # Go unit tests
make e2e    # headless browser tests of the viewer (Playwright; needs Node)
```

The e2e suite ([e2e/](e2e/)) builds the binary, and each test boots its own copy
on an ephemeral port against a temp copy of `e2e/library` and a throwaway cache —
never your real library or `./data`. It drives the UI in headless Chromium and
injects network failures to check every mutation reports errors and recovers.
See [e2e/README.md](e2e/README.md) for running single tests, debugging, and traces.

## Deploy to a Synology NAS (no Docker)

`make spk` builds a DSM 7 package for ARM64 models. Install it with **Package Center →
Manual Install**. A short wizard asks which folder holds your photos and offers to download
ffmpeg. PhotoMap then runs at boot, with Run/Stop and a log in Package Center. For other
models there's a manual route: `make bundle` builds a tarball that runs from DSM Task
Scheduler. Both are covered in [deploy/DEPLOY.md](deploy/DEPLOY.md).
