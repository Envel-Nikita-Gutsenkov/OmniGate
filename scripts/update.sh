#!/bin/sh
# Update the gateway: back up data, build or pull new images/binaries,
# restart, and verify the health endpoint.
#
# Modes:
#   (default)       Build from source with make and install binaries to prefix
#   --docker        Rebuild the compose image and recreate the service
#   --pull          Pull the compose image from a registry and recreate
#
# Options:
#   --compose-file FILE   Compose file to use in docker modes [default: compose.yaml]
#   --source-dir DIR      Repository source directory [default: parent of script dir]
#   --data-dir DIR        Host data directory for backups [default: ./data]
#   --backup-dir DIR      Backup output directory [default: ./backups]
#   --prefix DIR          Install prefix for source mode [default: ~/.local]
#   --health-url URL      Gateway base URL for health check [default: http://127.0.0.1:8787]
#
# If the health check fails, this script exits non-zero and prints rollback
# instructions. It does not automatically restore backups or old binaries.
set -eu

usage() {
	cat <<'EOF'
Usage: update.sh [options]

Modes: (default source build) | --docker | --pull
Options: --compose-file FILE --source-dir DIR --data-dir DIR --backup-dir DIR
         --prefix DIR --health-url URL -h --help

Environment fallbacks: DATA_DIR, BACKUP_DIR, HEALTH_URL, GATEWAY_CONFIG_URL
EOF
}

fail() {
	echo "update: $*" >&2
	exit 1
}

MODE="source"
COMPOSE_FILE="compose.yaml"
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
SOURCE_DIR=$(dirname -- "$SCRIPT_DIR")
DATA_DIR="${DATA_DIR:-./data}"
BACKUP_DIR="${BACKUP_DIR:-./backups}"
PREFIX="${PREFIX:-${HOME}/.local}"
HEALTH_URL="${HEALTH_URL:-http://127.0.0.1:8787}"

while [ "$#" -gt 0 ]; do
	case "$1" in
		--docker)
			MODE="docker"; shift ;;
		--pull)
			MODE="pull"; shift ;;
		--compose-file)
			[ "$#" -ge 2 ] || fail "--compose-file requires a value"
			COMPOSE_FILE="$2"; shift 2 ;;
		--source-dir)
			[ "$#" -ge 2 ] || fail "--source-dir requires a value"
			SOURCE_DIR="$2"; shift 2 ;;
		--data-dir)
			[ "$#" -ge 2 ] || fail "--data-dir requires a value"
			DATA_DIR="$2"; shift 2 ;;
		--backup-dir)
			[ "$#" -ge 2 ] || fail "--backup-dir requires a value"
			BACKUP_DIR="$2"; shift 2 ;;
		--prefix)
			[ "$#" -ge 2 ] || fail "--prefix requires a value"
			PREFIX="$2"; shift 2 ;;
		--health-url)
			[ "$#" -ge 2 ] || fail "--health-url requires a value"
			HEALTH_URL="$2"; shift 2 ;;
		-h|--help)
			usage; exit 0 ;;
		*)
			fail "unknown option: $1 (use --help)" ;;
	esac
done

BACKUP_SCRIPT="$SOURCE_DIR/scripts/backup.sh"
RESTORE_SCRIPT="$SOURCE_DIR/scripts/restore.sh"
SERVICE="omnigate.service"

do_backup() {
	if [ -f "$DATA_DIR/gateway.db" ] && [ -x "$BACKUP_SCRIPT" ]; then
		echo "Backing up data before update ..."
		DATA_DIR="$DATA_DIR" BACKUP_DIR="$BACKUP_DIR" "$BACKUP_SCRIPT"
	elif [ -f "$DATA_DIR/gateway.db" ]; then
		echo "update: warning: backup script not executable at $BACKUP_SCRIPT; skipping backup" >&2
	else
		echo "update: warning: no gateway.db found in $DATA_DIR; skipping backup" >&2
	fi
}

health_check() {
	i=0
	while [ "$i" -lt 20 ]; do
		if command -v gateway-cli >/dev/null 2>&1; then
			if gateway-cli health -url "$HEALTH_URL" >/dev/null 2>&1; then
				return 0
			fi
		elif [ -x "$PREFIX/bin/gateway-cli" ]; then
			if "$PREFIX/bin/gateway-cli" health -url "$HEALTH_URL" >/dev/null 2>&1; then
				return 0
			fi
		elif command -v curl >/dev/null 2>&1; then
			if curl -fsS "$HEALTH_URL/api/health" >/dev/null 2>&1; then
				return 0
			fi
		elif command -v wget >/dev/null 2>&1; then
			if wget -qO- "$HEALTH_URL/api/health" >/dev/null 2>&1; then
				return 0
			fi
		fi
		i=$((i + 1))
		sleep 1
	done
	return 1
}

restart_source_service() {
	if command -v systemctl >/dev/null 2>&1 && systemctl --user cat "$SERVICE" >/dev/null 2>&1; then
		systemctl --user restart "$SERVICE"
		echo "Restarted systemd user unit: $SERVICE"
	else
		echo "update: no systemd user unit '$SERVICE' found; restart the gateway process manually."
	fi
}

do_backup

case "$MODE" in
	source)
		command -v make >/dev/null 2>&1 || fail "make is required for source updates"
		[ -f "$SOURCE_DIR/Makefile" ] || fail "cannot find Makefile in $SOURCE_DIR"
		echo "Building from source in $SOURCE_DIR ..."
		make -C "$SOURCE_DIR" build
		install -m 0755 -d "$PREFIX/bin"
		for name in gateway gateway-cli companion relay; do
			if [ -f "$SOURCE_DIR/bin/$name" ]; then
				cp "$SOURCE_DIR/bin/$name" "$PREFIX/bin/.$name.new"
				chmod 0755 "$PREFIX/bin/.$name.new"
				mv "$PREFIX/bin/.$name.new" "$PREFIX/bin/$name"
			fi
		done
		restart_source_service
		;;
	docker)
		command -v docker >/dev/null 2>&1 || fail "docker is required"
		docker compose -f "$COMPOSE_FILE" build || fail "docker compose build failed"
		docker compose -f "$COMPOSE_FILE" up -d || fail "docker compose up failed"
		;;
	pull)
		command -v docker >/dev/null 2>&1 || fail "docker is required"
		docker compose -f "$COMPOSE_FILE" pull || fail "docker compose pull failed"
		docker compose -f "$COMPOSE_FILE" up -d || fail "docker compose up failed"
		;;
	*)
		fail "unsupported mode: $MODE" ;;
esac

if health_check; then
	echo "update: health check OK at $HEALTH_URL"
	echo "update: complete"
	exit 0
fi

echo "update: health check FAILED at $HEALTH_URL" >&2
echo "Rollback instructions:" >&2
echo "  1. Inspect logs (journalctl --user -u $SERVICE -n 100, or docker compose logs)." >&2
echo "  2. Stop the gateway/service." >&2
echo "  3. Restore the pre-update backup from $BACKUP_DIR:" >&2
echo "     DATA_DIR=\"$DATA_DIR\" $RESTORE_SCRIPT --force --data-dir \"$DATA_DIR\" <backup.tar.gz>" >&2
echo "  4. For source installs: revert the repository to the previous revision and re-run" >&2
echo "     make build and copy the previous binaries (they are not kept automatically)." >&2
echo "  5. For docker installs: check out the previous compose/image tag and run up -d." >&2
exit 1
