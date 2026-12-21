# Deploying PhotoMap on a Synology DS220j (no Docker)

## The easy way: install the package

On your Mac, from the repo:

```sh
make spk             # produces dist/photomap-<version>-armv8.spk
```

In DSM: **Package Center → Manual Install → Browse** → pick the `.spk` → Next. You'll get
a warning that it's an unsigned third-party package; accept it. Then the wizard asks:

1. **Photo library**: pick the shared folder that holds your photos, and the folder
   inside it. For a personal Synology Photos library that's `homes` +
   `<you>/Photos` (or the subfolder you keep them in). PhotoMap gets
   **read-only** access to that shared folder.
2. **Video thumbnails (optional)**: tick to download ffmpeg (~50 MB, BtbN's static
   build, verified on a DS220j). If the download fails, the install still finishes.

PhotoMap then starts, and starts again at every boot. Use **Open** in Package Center
(or browse to `http://<nas-ip>:4321`) and click **Scan**.

- **Upgrade:** `make spk` again and Manual Install the new `.spk`. The wizard is pre-filled
  with your settings. Your index, albums, tags and thumbnails are kept.
- **Settings:** `/var/packages/photomap/var/config.env` (`SHARE`, `SUBPATH`, `ADDR`, or
  `LIBRARY` for a path outside one share). After editing it, Stop and then Run the package.
- **Log:** Package Center → PhotoMap → **Log**, or `/var/packages/photomap/var/photomap.log`.
- **Scan finds nothing?** The `photomap` user can't read the library. The install message
  and the Log name the folder that blocks it, and how to fix it:
  - **A home folder** (`homes/<you>/…`) is often plain `drwx------`. The package's
    read access to `homes` doesn't reach inside it. Run `chmod 711 /volume1/homes/<you>`
    as yourself. That lets other users pass through the folder but not list it.
  - **Any other shared folder:** Control Panel → Shared Folder → (your share) → Edit →
    Permissions → **System internal user** → `photomap` → Read only.

  Then click **Scan**. There's no need to restart the package.
- **Firewall on?** Allow TCP 4321.
- **Uninstall** keeps PhotoMap's data unless you tick the box to delete it. Your photos are
  never touched either way.

The rest of this guide is the **manual install**, which runs the binary from DSM's Task
Scheduler. You only need it on models the package doesn't cover.

## Manual install

The DS220j can't practically run Docker (512 MB RAM), so PhotoMap ships as a single
static binary you run via DSM's **Task Scheduler**. The binary has **no glibc
dependency**, so it runs on any DSM 7 ARM64 model as-is, with **no external tools
required**: photos, video metadata, and GoPro/Android GPS are all handled in pure Go.
`ffmpeg` is **optional** — it's used only to render thumbnails for non-GoPro videos and
for HEIC/HEIF photos that Synology Photos hasn't already thumbnailed. You can skip it entirely and everything else (including the map) still works.

### 0. Prerequisites

- SSH enabled: **Control Panel → Terminal & SNMP → Enable SSH service**.
- Know your NAS IP and an admin login.

### 1. Copy the files to the NAS

On your Mac, from the repo, build the bundle:

```sh
make bundle          # produces dist/photomap-ds220j.tar.gz
```

Copy it over and unpack into a shared folder (create one, e.g. `apps`):

```sh
scp dist/photomap-ds220j.tar.gz <you>@<nas-ip>:/volume1/apps/
ssh <you>@<nas-ip>
cd /volume1/apps && tar xzf photomap-ds220j.tar.gz && cd photomap-ds220j
```

You now have: `photomap` (the binary), `run.sh`, `config.env.example`, this guide.

### 2. (Optional) Get ffmpeg onto the NAS — only for video and HEIC thumbnails

**You can skip this whole step.** Without ffmpeg, photos and videos still index, the
map still works (GoPro + Android GPS are read in pure Go), and GoPro videos even get a
thumbnail from their `.THM` sidecar. ffmpeg only adds poster-frame thumbnails for other
videos, and thumbnails for HEIC/HEIF photos with no Synology `@eaDir` thumbnail (iPhone
HEICs are tiled, which needs **ffmpeg 7.1 or newer**; older builds leave them on the
fallback glyph). If you want those: PhotoMap looks for `ffmpeg` **next to the binary first**, then
on `PATH`. Check what the box is:

```sh
uname -m            # expect: aarch64
uname -r            # kernel version
ldd --version | head -1
```

Then choose one:

> **DSM's own `/usr/bin/ffmpeg` won't do.** It runs, but Synology strips its H.264/HEVC
> decoders, so every video thumbnail fails. PhotoMap's startup log says
> `NO h264/hevc DECODER` when that's the ffmpeg it found.

> **DS220j:** Advanced Media Extensions reports "Your system is not compatible", so use
> **Option B**. BtbN's `ffmpeg-n8.1-latest-linuxarm64-gpl-8.1.tar.xz` is verified working
> on a DS220j (DSM 7.4.1, glibc 2.36, kernel 4.4 — it runs despite declaring 4.18): copy
> just its `bin/ffmpeg` next to `photomap`. A 4K GoPro HEVC grid thumbnail takes ~3.5 s
> and ~80 MB.

**Option A — Advanced Media Extensions (easiest, where supported).**
In **Package Center → Installed → Advanced Media Extensions → Open**, install/enable the
**HEVC** (and AVC) codecs. That puts a full ffmpeg 4.1 at
`/var/packages/CodecPack/target/bin/ffmpeg41`, which PhotoMap finds **automatically** —
nothing to copy or link. Restart PhotoMap afterwards; the log should show that path with
`ok`, and thumbnails that failed before are retried. (ffmpeg 4.1 covers GoPro/phone video
but not iPhone HEIC tile grids — those use Synology's own `@eaDir` thumbnails, or need
Option B.)

**Option A2 — SynoCommunity package.** Add the SynoCommunity package source
(`https://packages.synocommunity.com/`) in **Package Center → Settings → Package
Sources**, install **ffmpeg**, then symlink it next to PhotoMap (a binary next to
`photomap` takes priority):

```sh
ln -sf /var/packages/ffmpeg/target/bin/ffmpeg  /volume1/apps/photomap-ds220j/ffmpeg
```

(the exact path may differ by package version — `find /var/packages -name ffmpeg` to locate it.)

**Option B — a static build.** Download a static ARM64 ffmpeg, put `ffmpeg` and
`ffprobe` next to the `photomap` binary, and `chmod +x` them. If `ldd --version` above
is **2.28 or newer**, a glibc build works (e.g. BtbN's `linuxarm64`); if older, use a
**musl/fully-static** build. Verify it actually runs on *this* box:

```sh
./ffmpeg -version      # must print a version, not "cannot execute" / "not found"
```

> If you skip this step, PhotoMap still runs fully — photos and videos index, GPS and the
> map work, GoPro videos get a `.THM` thumbnail. Only non-GoPro videos and HEIC photos
> without a Synology thumbnail miss one (they show a glyph). The startup log will say `ffmpeg MISSING` — that's expected.

### 3. Configure

```sh
cp config.env.example config.env
vi config.env         # set LIBRARY (e.g. /volume1/photo), ADDR (e.g. :4321)
```

### 4. Test it by hand first

```sh
sh run.sh &
sleep 2
tail -n 5 photomap.log          # should show "listening on :4321" (ffmpeg ok OR MISSING — both fine)
curl -s localhost:4321/api/scan/status
```

Open **http://&lt;nas-ip&gt;:4321** in a browser and click **Scan**. Watch memory while it
scans (`top -d 2`), especially during the first thumbnail pass. When happy, stop the
hand-run: `pkill -f photomap`.

### 5. Start automatically at boot (Task Scheduler)

**Control Panel → Task Scheduler → Create → Triggered Task → User-defined script**

- **Task:** PhotoMap
- **User:** `root` (simplest — reads the library, writes the cache). Or a user with read
  access to `LIBRARY` and write access to the app folder.
- **Event:** Boot-up
- **Task Settings → Run command:**
  ```
  sh /volume1/apps/photomap-ds220j/run.sh
  ```

Save, then select the task and **Run** it once to start now (no reboot needed).

### 6. Verify

- `tail -f /volume1/apps/photomap-ds220j/photomap.log`
- Browse `http://<nas-ip>:4321`, Scan, check the Map for your GoPro/Android clips.

### Updating later

Rebuild the bundle on your Mac, copy the new `photomap` binary over the old one, and
**Run** the task again (or reboot). The SQLite index and thumbnail cache in `data/`
are preserved; a rescan is incremental.

## Notes

- Memory: the binary self-caps at ~300 MB (`GOMEMLIMIT`); thumbnails build one at a time.
- Port 4321 is a suggestion — change `ADDR` if something else uses it.
- Geotags are stored in PhotoMap's DB only; your original files are never modified.
