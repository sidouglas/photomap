#!/bin/sh
# PhotoMap launcher for Synology DSM.
# Run this from Task Scheduler as a boot-up Triggered Task (see DEPLOY.md).
set -eu

APPDIR="$(cd "$(dirname "$0")" && pwd)"

# Optional overrides: copy config.env.example to config.env and edit.
if [ -f "$APPDIR/config.env" ]; then
	# shellcheck disable=SC1091
	. "$APPDIR/config.env"
fi

LIBRARY="${LIBRARY:-/volume1/photo}"   # read-only photo/video library
CACHE="${CACHE:-$APPDIR/data}"         # writable: SQLite DB + thumbnail cache
ADDR="${ADDR:-:8080}"                  # listen address

# Find a bundled ffmpeg/ffprobe sitting next to this script before the system PATH.
export PATH="$APPDIR:$PATH"

mkdir -p "$CACHE"

echo "$(date '+%F %T') starting photomap: library=$LIBRARY cache=$CACHE addr=$ADDR" \
	>> "$APPDIR/photomap.log"

exec "$APPDIR/photomap" \
	-library "$LIBRARY" \
	-cache "$CACHE" \
	-addr "$ADDR" \
	>> "$APPDIR/photomap.log" 2>&1
