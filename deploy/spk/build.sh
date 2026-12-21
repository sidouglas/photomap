#!/bin/sh
# Assembles the PhotoMap Synology package (.spk) around a linux/arm64 binary.
#   usage: build.sh <photomap-linux-arm64> <version, e.g. 0.1.0-0123> <out-dir>
# An .spk is a plain tar of INFO, package.tgz (unpacked to the package's
# target/), scripts/, conf/, WIZARD_UIFILES/ and the icons.
set -eu

BIN=$1
VERSION=$2
SRC=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$3"
OUT=$(cd "$3" && pwd)
WORK="$OUT/spk-build"
SPK="$OUT/photomap-$VERSION-armv8.spk"

# Keep macOS ._* metadata files out of both tarballs.
export COPYFILE_DISABLE=1

rm -rf "$WORK"
mkdir -p "$WORK/target/bin" "$WORK/spk/WIZARD_UIFILES"

cp "$BIN" "$WORK/target/bin/photomap"
chmod 755 "$WORK/target/bin/photomap"
cp -R "$SRC/ui" "$WORK/target/ui"
(cd "$WORK/target" && tar --no-xattrs -czf "$WORK/spk/package.tgz" bin ui)

cd "$WORK/spk"
grep -v "^#" "$SRC/INFO.in" | sed "s/@VERSION@/$VERSION/" > INFO
cp -R "$SRC/conf" "$SRC/scripts" .
cp "$SRC/WIZARD_UIFILES/install_uifile.sh" WIZARD_UIFILES/install_uifile.sh
cp "$SRC/WIZARD_UIFILES/install_uifile.sh" WIZARD_UIFILES/upgrade_uifile.sh
cp "$SRC/WIZARD_UIFILES/uninstall_uifile" WIZARD_UIFILES/uninstall_uifile
cp "$SRC/PACKAGE_ICON.PNG" "$SRC/PACKAGE_ICON_256.PNG" .
chmod 755 scripts/* WIZARD_UIFILES/*.sh
chmod 644 scripts/common

tar --no-xattrs -cf "$SPK" INFO package.tgz conf scripts WIZARD_UIFILES PACKAGE_ICON.PNG PACKAGE_ICON_256.PNG
rm -rf "$WORK"
echo "spk: $SPK"
