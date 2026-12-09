#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
export COPYFILE_DISABLE=1
name=studionet-2026.12.10-rc4-source.tar.gz
mkdir -p build
git ls-files -z --cached --others --exclude-standard -- . ':!build' ':!frontend/node_modules' ':!internal/web/dist' > build/studionet-files.list
tar -czf "build/$name" --null -T build/studionet-files.list
cd build
shasum -a 256 "$name" > "$name.sha256"
shasum -a 256 -c "$name.sha256"
