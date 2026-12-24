#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
export COPYFILE_DISABLE=1
name=studionet-2026.12.24-rc10-source.tar.gz
mkdir -p build
# Ship exactly the committed tree, regardless of untracked local files.
git archive --format=tar.gz --prefix="studionet-2026.12.24-rc10-source/" -o "build/$name" HEAD
cd build
shasum -a 256 "$name" > "$name.sha256"
shasum -a 256 -c "$name.sha256"
