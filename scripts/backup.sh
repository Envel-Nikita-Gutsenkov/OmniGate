#!/bin/sh
# Backup the gateway data directory: SQLite database (online via sqlite3
# .backup when available), master key, and exports. Produces a private
# .tar.gz archive with a manifest and SHA-256 sidecar.
#
# Environment:
#   DATA_DIR    data directory [default: GATEWAY_DATA_DIR or ./data]
#   BACKUP_DIR  output directory [default: ./backups]
#
# NOTE: The archive contains the master encryption key (keys/master.key) if
# present. Anyone with the archive and database can decrypt sensitive fields.
# Store archives with mode 0600 on trusted media.
set -eu

umask 077

DATA_DIR="${DATA_DIR:-${GATEWAY_DATA_DIR:-./data}}"
BACKUP_DIR="${BACKUP_DIR:-./backups}"

fail() {
	echo "backup: $*" >&2
	exit 1
}

[ -d "$DATA_DIR" ] || fail "data directory not found: $DATA_DIR"
[ -f "$DATA_DIR/gateway.db" ] || fail "database not found: $DATA_DIR/gateway.db"
command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required"

mkdir -p "$BACKUP_DIR"
chmod 0700 "$BACKUP_DIR" 2>/dev/null || true

TMP_DIR=$(mktemp -d)
cleanup() {
	if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
		rm -rf "$TMP_DIR"
	fi
}
trap cleanup EXIT HUP INT TERM

PAYLOAD="$TMP_DIR/payload"
mkdir -p "$PAYLOAD"

METHOD="file-copy"
if command -v sqlite3 >/dev/null 2>&1; then
	if sqlite3 "$DATA_DIR/gateway.db" ".backup '$PAYLOAD/gateway.db'" 2>/dev/null; then
		METHOD="sqlite3-online-backup"
	else
		cp "$DATA_DIR/gateway.db" "$PAYLOAD/gateway.db"
		[ -f "$DATA_DIR/gateway.db-wal" ] && cp "$DATA_DIR/gateway.db-wal" "$PAYLOAD/gateway.db-wal"
		[ -f "$DATA_DIR/gateway.db-shm" ] && cp "$DATA_DIR/gateway.db-shm" "$PAYLOAD/gateway.db-shm"
		echo "backup: sqlite3 .backup failed; copied database files (stop the gateway for a consistent snapshot)" >&2
	fi
else
	cp "$DATA_DIR/gateway.db" "$PAYLOAD/gateway.db"
	[ -f "$DATA_DIR/gateway.db-wal" ] && cp "$DATA_DIR/gateway.db-wal" "$PAYLOAD/gateway.db-wal"
	[ -f "$DATA_DIR/gateway.db-shm" ] && cp "$DATA_DIR/gateway.db-shm" "$PAYLOAD/gateway.db-shm"
	echo "backup: sqlite3 CLI not found; copied database/WAL files (stop the gateway for a consistent snapshot)" >&2
fi
chmod 0600 "$PAYLOAD/gateway.db"

if [ -f "$DATA_DIR/keys/master.key" ]; then
	mkdir -p "$PAYLOAD/keys"
	cp "$DATA_DIR/keys/master.key" "$PAYLOAD/keys/master.key"
	chmod 0700 "$PAYLOAD/keys"
	chmod 0600 "$PAYLOAD/keys/master.key"
fi

if [ -d "$DATA_DIR/exports" ]; then
	cp -R "$DATA_DIR/exports" "$PAYLOAD/exports"
	chmod -R go-rwx "$PAYLOAD/exports" 2>/dev/null || true
fi

MANIFEST="$TMP_DIR/manifest.txt"
{
	echo "format=omnigate-backup-v1"
	echo "created_utc=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
	echo "source_data_dir=$DATA_DIR"
	echo "method=$METHOD"
	echo "files:"
	(
		cd "$PAYLOAD"
		find . -type f | LC_ALL=C sort | while IFS= read -r f; do
			sha256sum "$f"
		done
	)
} > "$MANIFEST"
chmod 0600 "$MANIFEST"

STAMP=$(date -u +%Y%m%d-%H%M%S)
ARCHIVE="$BACKUP_DIR/gateway-backup-$STAMP.tar.gz"
if [ -e "$ARCHIVE" ]; then
	ARCHIVE="$BACKUP_DIR/gateway-backup-$STAMP-$$.tar.gz"
fi

tar -czf "$ARCHIVE" -C "$TMP_DIR" payload manifest.txt
chmod 0600 "$ARCHIVE"

(
	cd "$BACKUP_DIR"
	sha256sum "$(basename -- "$ARCHIVE")" > "$(basename -- "$ARCHIVE").sha256"
)
chmod 0600 "$ARCHIVE.sha256"

echo "Backup written: $ARCHIVE ($METHOD)"
echo "Checksum file:  $ARCHIVE.sha256"
echo "WARNING: archive contains keys/master.key (if present); protect it as a secret."
