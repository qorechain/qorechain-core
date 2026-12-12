#!/usr/bin/env bash
# build-pqc.sh: build libqorepqc from pqc/ and install it where the Go build
# links it, lib/<os>_<arch>/. The library carries the SHA-256 of its source and
# the node refuses to start with one built from any other source, so run this
# after every change under pqc/ (and write-go, see native-fingerprint.py).
set -euo pipefail
cd "$(dirname "$0")/.."
FP="python3 scripts/native-fingerprint.py"
$FP check-go pqc x/pqc/ffi/fingerprint_expected.go ExpectedSourceDigest
(cd pqc && cargo build --release --locked)
os="$(uname -s | tr 'A-Z' 'a-z')"
arch="$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
ext=so
if [ "$os" = darwin ]; then ext=dylib; fi
dst="lib/${os}_${arch}"
mkdir -p "$dst"
# A new file, then a rename: a running node may have the old one mapped.
cp "pqc/target/release/libqorepqc.$ext" "$dst/libqorepqc.$ext.new"
if [ "$os" = darwin ]; then codesign -f -s - "$dst/libqorepqc.$ext.new"; fi
mv "$dst/libqorepqc.$ext.new" "$dst/libqorepqc.$ext"
$FP check-lib pqc "$dst/libqorepqc.$ext" qorepqc
