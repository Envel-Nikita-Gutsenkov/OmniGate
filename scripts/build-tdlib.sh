#!/bin/sh
# Build native libtdjson for the optional personal Telegram (TDLib) adapter.
# Output: third_party/tdlib/lib/libtdjson.so* (git-ignored, ~50 MB).
set -eu

TAG="${TDLIB_TAG:-v1.8.71}"
SRC="${TDLIB_SRC:-/tmp/tdlib-src}"
BUILD="${TDLIB_BUILD:-/tmp/tdlib-build}"
DEST="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)/third_party/tdlib/lib"

for tool in git cmake ninja gperf openssl; do
	command -v "$tool" >/dev/null 2>&1 || {
		echo "missing build dependency: $tool (install git, cmake, ninja-build, gperf, openssl-devel, zlib-devel)" >&2
		exit 1
	}
done

if [ ! -d "$SRC/.git" ]; then
	git clone --depth 1 --branch "$TAG" https://github.com/tdlib/td.git "$SRC"
fi

cmake -S "$SRC" -B "$BUILD" -G Ninja \
	-DCMAKE_BUILD_TYPE=Release \
	-DTD_ENABLE_LTO=OFF \
	-DTD_ENABLE_DOTNET=OFF \
	-DTD_ENABLE_JNI=OFF \
	-DTD_ENABLE_TESTS=OFF
cmake --build "$BUILD" --target tdjson

mkdir -p "$DEST"
cp -a "$BUILD"/libtdjson.so* "$DEST"/
ls -lh "$DEST"

cat <<'EOF'
libtdjson is installed. Build and run the gateway with TDLib support:

  CGO_ENABLED=1 go build -tags tdlib -o bin/gateway ./cmd/gateway

TDLib is distributed under the Boost Software License 1.0.
EOF
