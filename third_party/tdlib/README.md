# TDLib native library (personal Telegram)

The optional personal Telegram adapter (`internal/adapters/telegram/tdlib.go`,
build tag `tdlib`) links against TDLib's `libtdjson`.

The compiled library is ~50 MB and therefore **not committed** to git:
place it at `third_party/tdlib/lib/libtdjson.so*` (git-ignored).

Build it on the machine (tested with TDLib `v1.8.71`):

```sh
# Fedora: sudo dnf install git cmake ninja-build gperf openssl-devel zlib-devel gcc-c++
sh scripts/build-tdlib.sh
CGO_ENABLED=1 go build -tags tdlib -o bin/gateway ./cmd/gateway
```

After the library is installed, `make build` detects
`third_party/tdlib/lib/libtdjson.so` and builds the gateway with `-tags tdlib`
automatically (`make build-tdlib` forces it).

The script clones TDLib into `/tmp/tdlib-src`, builds the `tdjson` target in
`/tmp/tdlib-build`, and copies `libtdjson.so*` into `third_party/tdlib/lib/`.
Override paths with `TDLIB_TAG`, `TDLIB_SRC`, and `TDLIB_BUILD`.

The cgo directive in `tdlib.go` adds `-L third_party/tdlib/lib -ltdjson` and an
rpath to the same directory, so the built binary finds the library without
`LD_LIBRARY_PATH`.

TDLib is licensed under the [Boost Software License 1.0](https://www.boost.org/LICENSE_1_0.txt).
Review the licenses of any additional native libraries your TDLib build links
before redistributing binaries.
