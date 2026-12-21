#!/bin/sh
# Builds the install/upgrade wizard (shipped as both install_uifile.sh and
# upgrade_uifile.sh). DSM reads the JSON written to $SYNOPKG_TEMP_LOGFILE.
#
# The shared folder is picked from this NAS's real shares rather than typed:
# conf/resource grants the photomap user read-only access to it, and DSM would
# create a new, empty share for a mistyped name.

CONFIG=/var/packages/photomap/var/config.env

json() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'; }

# Shared folders across all volumes (skipping DSM's @system and #recycle dirs).
shares=$(
	for d in /volume*/*/; do
		[ -d "$d" ] || continue
		n=$(basename "$d")
		case "$n" in
		@* | \#* | lost+found) ;;
		*) printf '%s\n' "$n" ;;
		esac
	done | sort -u
)

# Defaults: the previous answers on upgrade/reinstall; otherwise a "photo"
# share if there is one, else the installing user's Synology Photos folder.
share="" subpath=""
if [ -f "$CONFIG" ]; then
	share=$(. "$CONFIG"; printf '%s' "${SHARE:-}")
	subpath=$(. "$CONFIG"; printf '%s' "${SUBPATH:-}")
elif printf '%s\n' "$shares" | grep -qx photo; then
	share=photo
else
	share=homes
	[ -n "${SYNOPKG_USERNAME:-}" ] && subpath="$SYNOPKG_USERNAME/Photos"
fi

data=$(printf '%s\n' "$shares" | while IFS= read -r n; do
	[ -n "$n" ] && printf '["%s"],' "$(json "$n")"
done)
data=${data%,}

have_ffmpeg=false
[ -x /var/packages/photomap/var/ffmpeg ] && have_ffmpeg=true

{
	cat <<EOF
[{
	"step_title": "Photo library",
	"items": [{
		"type": "combobox",
		"desc": "PhotoMap only reads your photos and videos. It never changes, moves or deletes them. Choose the shared folder that holds them, and PhotoMap will be given read-only access to it.",
		"subitems": [{
			"key": "wizard_share",
			"desc": "Shared folder",
			"displayField": "name",
			"valueField": "name",
			"editable": false,
			"mode": "local",
			"store": {"xtype": "arraystore", "fields": ["name"], "data": [$data]},
			"defaultValue": "$(json "$share")",
			"validator": {"allowBlank": false}
		}]
	}, {
		"type": "textfield",
		"desc": "The folder of photos inside that shared folder. This is what PhotoMap shows, not where it's installed. Leave this blank to show the whole shared folder. For a personal Synology Photos library, choose homes and enter your-username/Photos.",
		"subitems": [{
			"key": "wizard_subpath",
			"desc": "Photos folder",
			"defaultValue": "$(json "$subpath")",
			"emptyText": "e.g. $(json "${SYNOPKG_USERNAME:-me}")/Photos"
		}]
	}]
}
EOF
	if [ "$have_ffmpeg" = false ]; then
		cat <<'EOF'
, {
	"step_title": "Video thumbnails (optional)",
	"items": [{
		"type": "multiselect",
		"desc": "PhotoMap needs ffmpeg to make thumbnails for phone videos and for HEIC photos that Synology hasn't thumbnailed. DSM's own ffmpeg can't decode them. GPS, the map and GoPro thumbnails work without it. If you tick this, PhotoMap downloads a static build (about 50 MB) from github.com/BtbN/FFmpeg-Builds, which is GPL-licensed. If the download fails, the install still finishes.",
		"subitems": [{
			"key": "wizard_ffmpeg",
			"desc": "Download ffmpeg",
			"defaultValue": true
		}]
	}]
}
EOF
	fi
	echo "]"
} > "$SYNOPKG_TEMP_LOGFILE"
exit 0
