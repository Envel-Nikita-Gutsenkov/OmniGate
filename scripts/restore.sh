#!/bin/sh
# Restore a gateway backup archive created by scripts/backup.sh.
#
# Usage: restore.sh [--data-dir DIR] [--force] ARCHIVE
#
# Stop the gateway before restoring. Refuses to overwrite a non-empty data
# directory unless --force is given; with --force the previous directory is
# moved aside to <data-dir>.bak.<timestamp> instead of being deleted.
set -eu

usage() {
	cat <<'EOF'
Usage: restore.sh [--data-dir DIR] [--force] ARCHIVE

Options:
  --data-dir DIR   Target data directory [default: DATA_DIR/GATEWAY_DATA_DIR or ./data]
  --force          Allow replacing an existing non-empty data directory
                   (previous contents are renamed to DIR.bak.<timestamp>)
  -h, --help       Show this help

The archive is verified against ARCHIVE.sha256 when present, tar entries are
checked for unsafe paths, and restored permissions are tightened (data dir
0700, keys 0700, master.key and database 0600, exports not group/world readable).
EOF
}

fail() {
	echo "restore: $*" >&2
	exit 1
}

DATA_DIR="${DATA_DIR:-${GATEWAY_DATA_DIR:-./data}}"
FORCE=0
ARCHIVE=""

while [ "$#" -gt 0 ]; do
	case "$1" in
		--data-dir)
			[ "$#" -ge 2 ] || fail "--data-dir requires a value"
			DATA_DIR="$2"; shift 2 ;;
		--force)
			FORCE=1; shift ;;
		-h|--help)
			usage; exit 0 ;;
		--*)
			fail "unknown option: $1 (use --help)" ;;
		*)
			[ -z "$ARCHIVE" ] || fail "only one archive may be specified"
			ARCHIVE="$1"; shift ;;
	esac
done

[ -n "$ARCHIVE" ] || { usage >&2; exit 2; }
[ -f "$ARCHIVE" ] || fail "archive not found: $ARCHIVE"
command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required"

if [ -f "$ARCHIVE.sha256" ]; then
	archive_dir=$(dirname -- "$ARCHIVE")
	archive_base=$(basename -- "$ARCHIVE")
	(cd "$archive_dir" && sha256sum -c "$archive_base.sha256") || fail "checksum verification failed"
else
	echo "restore: warning: no $ARCHIVE.sha256 sidecar; skipping checksum verification" >&2
fi

if [ -e "$DATA_DIR" ] && [ -n "$(ls -A "$DATA_DIR" 2>/dev/null || true)" ] && [ "$FORCE" -ne 1 ]; then
	fail "target $DATA_DIR is not empty; stop the gateway and re-run with --force"
fi

TMP_DIR=$(mktemp -d)
NEW_DIR=""
cleanup() {
	if [ -n "$NEW_DIR" ] && [ -e "$NEW_DIR" ]; then
		rm -rf "$NEW_DIR"
	fi
	if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
		rm -rf "$TMP_DIR"
	fi
}
trap cleanup EXIT HUP INT TERM

tar -tzf "$ARCHIVE" > "$TMP_DIR/list" || fail "cannot read archive"
while IFS= read -r entry; do
	case "$entry" in
		/*|..|../*|*/..|*/../*)
			fail "unsafe path in archive: $entry" ;;
	esac
done < "$TMP_DIR/list"

mkdir -p "$TMP_DIR/extract"
tar -xzf "$ARCHIVE" -C "$TMP_DIR/extract" || fail "cannot extract archive"
[ -d "$TMP_DIR/extract/payload" ] || fail "archive missing payload/ directory"
[ -f "$TMP_DIR/extract/payload/gateway.db" ] || fail "archive missing payload/gateway.db"

PARENT=$(dirname -- "$DATA_DIR")
BASE=$(basename -- "$DATA_DIR")
mkdir -p "$PARENT"
NEW_DIR="$PARENT/.${BASE}.restore.$$"
rm -rf "$NEW_DIR"
mkdir -p "$NEW_DIR"
chmod 0700 "$NEW_DIR"

cp -R "$TMP_DIR/extract/payload/." "$NEW_DIR/"
chmod 0700 "$NEW_DIR"

if [ -d "$NEW_DIR/keys" ]; then
	chmod 0700 "$NEW_DIR/keys"
fi
if [ -f "$NEW_DIR/keys/master.key" ]; then
	chmod 0600 "$NEW_DIR/keys/master.key"
fi
for f in "$NEW_DIR"/gateway.db "$NEW_DIR"/gateway.db-wal "$NEW_DIR"/gateway.db-shm; do
	[ -f "$f" ] && chmod 0600 "$f"
done
if [ -d "$NEW_DIR/exports" ]; then
	chmod -R go-rwx "$NEW_DIR/exports" 2>/dev/null || true
fi

if [ -e "$DATA_DIR" ]; then
	STAMP=$(date -u +%Y%m%d-%H%M%S)
	OLD="${DATA_DIR}.bak.$STAMP"
	if [ -e "$OLD" ]; then
		OLD="$OLD.$$"
	fi
	mv "$DATA_DIR" "$OLD"
	mv "$NEW_DIR" "$DATA_DIR"
	NEW_DIR=""
	echo "Previous data directory moved to: $OLD"
else
	mv "$NEW_DIR" "$DATA_DIR"
	NEW_DIR=""
fi

if [ -f "$TMP_DIR/extract/manifest.txt" ]; then
	echo
	echo "Backup manifest:"
	sed 's/^/  /' "$TMP_DIR/extract/manifest.txt"
	echo
fi
echo "Restore complete: $DATA_DIR"
echo "Start the gateway and verify health before deleting any previous backup."
