#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
export COPYFILE_DISABLE=1
version=2026.12.12-rc8
arch=${1:?arm64 or amd64}
case "$arch" in arm64|amd64) ;; *) exit 1;; esac
image="studionet:$version-$arch"
test "$(docker image inspect --format '{{.Architecture}}' "$image")" = "$arch"
name="studionet-$version-$arch"
mkdir -p "build/$name"
cp install-studionet.sh STUDIONET-DEPLOY.zh-CN.md STUDIONET-DNS-GUARD.zh-CN.md STUDIONET-SUBSCRIPTION.zh-CN.md LICENSE "build/$name/"
cd build
docker save -o "$name/studionet-image.tar" "$image"
(cd "$name"; shasum -a 256 studionet-image.tar > studionet-image.tar.sha256)
tar czf "$name.tar.gz" "$name"
shasum -a 256 "$name.tar.gz" > "$name.tar.gz.sha256"
shasum -a 256 -c "$name.tar.gz.sha256"
