#!/bin/sh
# Install the OmniGate binaries from source or a release
# archive, create a config copy and data directory, and optionally install a
# systemd user unit.
set -eu

usage() {
	cat <<'EOF'
Usage: install.sh [options]

Options:
  --prefix DIR          Install prefix (binaries go to DIR/bin) [default: ~/.local]
  --config PATH         Config file path [default: ~/.config/omnigate/config.yaml]
  --data-dir DIR        Data directory (created 0700) [default: ~/.local/share/omnigate/data]
  --source-dir DIR      Repository source directory [default: directory above script]
  --systemd-user        Install a systemd --user unit (not started automatically)
  --release-url URL     Download a release archive instead of building from source
  --sha256 HEX          Required with --release-url: expected SHA-256 of the archive
  -h, --help            Show this help

Release archives must contain gateway and gateway-cli (and optionally
companion, relay) at the archive root or under bin/. Checksum verification is
mandatory for release installs. No real secrets are written to disk.
EOF
}

fail() {
	echo "install: $*" >&2
	exit 1
}

need_arg() {
	[ "$#" -ge 2 ] || fail "option $1 requires a value"
}

PREFIX="${HOME}/.local"
CONFIG_PATH="${XDG_CONFIG_HOME:-${HOME}/.config}/omnigate/config.yaml"
DATA_DIR="${XDG_DATA_HOME:-${HOME}/.local/share}/omnigate/data"
RELEASE_URL=""
SHA256=""
SYSTEMD_USER=0
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
SOURCE_DIR=$(dirname -- "$SCRIPT_DIR")

while [ "$#" -gt 0 ]; do
	case "$1" in
		--prefix)
			need_arg "$@"; PREFIX="$2"; shift 2 ;;
		--config)
			need_arg "$@"; CONFIG_PATH="$2"; shift 2 ;;
		--data-dir)
			need_arg "$@"; DATA_DIR="$2"; shift 2 ;;
		--source-dir)
			need_arg "$@"; SOURCE_DIR="$2"; shift 2 ;;
		--release-url)
			need_arg "$@"; RELEASE_URL="$2"; shift 2 ;;
		--sha256)
			need_arg "$@"; SHA256="$2"; shift 2 ;;
		--systemd-user)
			SYSTEMD_USER=1; shift ;;
		-h|--help)
			usage; exit 0 ;;
		*)
			fail "unknown option: $1 (use --help)" ;;
	esac
done

TMP_DIR=""
cleanup() {
	if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
		rm -rf "$TMP_DIR"
	fi
}
trap cleanup EXIT HUP INT TERM

TMP_DIR=$(mktemp -d)
BIN_SRC=""

if [ -n "$RELEASE_URL" ]; then
	[ -n "$SHA256" ] || fail "--release-url requires --sha256 HEX (refusing unverified release)"
	command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required"
	archive="$TMP_DIR/release.tar.gz"
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$RELEASE_URL" -o "$archive" || fail "download failed: $RELEASE_URL"
	elif command -v wget >/dev/null 2>&1; then
		wget -q "$RELEASE_URL" -O "$archive" || fail "download failed: $RELEASE_URL"
	else
		fail "curl or wget is required to download releases"
	fi
	got=$(sha256sum "$archive" | awk '{print $1}')
	want=$(printf '%s' "$SHA256" | tr 'A-F' 'a-f')
	[ "$got" = "$want" ] || fail "checksum mismatch: got $got expected $want"
	extract="$TMP_DIR/extract"
	mkdir -p "$extract"
	tar -xzf "$archive" -C "$extract" || fail "cannot extract release archive"
	if [ -f "$extract/bin/gateway" ]; then
		BIN_SRC="$extract/bin"
	elif [ -f "$extract/gateway" ]; then
		BIN_SRC="$extract"
	else
		fail "release archive does not contain gateway"
	fi
	[ -f "$BIN_SRC/gateway-cli" ] || fail "release archive does not contain gateway-cli"
else
	command -v go >/dev/null 2>&1 || fail "go toolchain is required to build from source"
	command -v make >/dev/null 2>&1 || fail "make is required to build from source"
	[ -f "$SOURCE_DIR/Makefile" ] || fail "cannot find Makefile in $SOURCE_DIR"
	echo "Building binaries from source in $SOURCE_DIR ..."
	make -C "$SOURCE_DIR" build
	BIN_SRC="$SOURCE_DIR/bin"
	[ -f "$BIN_SRC/gateway" ] || fail "build did not produce $BIN_SRC/gateway"
	[ -f "$BIN_SRC/gateway-cli" ] || fail "build did not produce $BIN_SRC/gateway-cli"
fi

install -m 0755 -d "$PREFIX/bin"
for name in gateway gateway-cli companion relay; do
	if [ -f "$BIN_SRC/$name" ]; then
		cp "$BIN_SRC/$name" "$PREFIX/bin/$name"
		chmod 0755 "$PREFIX/bin/$name"
	fi
done

CONFIG_DIR=$(dirname -- "$CONFIG_PATH")
mkdir -p "$CONFIG_DIR"
if [ -f "$CONFIG_PATH" ]; then
	echo "Keeping existing config: $CONFIG_PATH"
else
	[ -f "$SOURCE_DIR/configs/default.yaml" ] || fail "cannot find configs/default.yaml in $SOURCE_DIR"
	cp "$SOURCE_DIR/configs/default.yaml" "$CONFIG_PATH"
	chmod 0600 "$CONFIG_PATH"
	echo "Wrote default config: $CONFIG_PATH"
fi

mkdir -p "$DATA_DIR"
chmod 0700 "$DATA_DIR"

if [ "$SYSTEMD_USER" -eq 1 ]; then
	UNIT_DIR="${XDG_CONFIG_HOME:-${HOME}/.config}/systemd/user"
	mkdir -p "$UNIT_DIR"
	UNIT_FILE="$UNIT_DIR/omnigate.service"
	cat > "$UNIT_FILE" <<EOF
[Unit]
Description=OmniGate
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=$PREFIX/bin/gateway -config $CONFIG_PATH
Environment=GATEWAY_DATA_DIR=$DATA_DIR
Restart=on-failure
RestartSec=5
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths=$DATA_DIR

[Install]
WantedBy=default.target
EOF
	chmod 0644 "$UNIT_FILE"
	echo "Installed systemd user unit: $UNIT_FILE"
	if command -v systemctl >/dev/null 2>&1; then
		systemctl --user daemon-reload || true
		echo "Start it with: systemctl --user enable --now omnigate.service"
		echo "For boot-time startup without an active login: loginctl enable-linger \"\$USER\""
	else
		echo "systemctl not found; start $PREFIX/bin/gateway manually or use another supervisor"
	fi
fi

echo
echo "Installed binaries to $PREFIX/bin"
echo "Config:   $CONFIG_PATH"
echo "Data dir: $DATA_DIR (mode 0700)"
echo
echo "Run locally:"
echo "  GATEWAY_DATA_DIR=\"$DATA_DIR\" $PREFIX/bin/gateway -config \"$CONFIG_PATH\""
echo "Admin UI: http://127.0.0.1:8787 (defaults bind to loopback only)"
echo "Next: open the UI to create the administrator, then configure accounts/clients."
