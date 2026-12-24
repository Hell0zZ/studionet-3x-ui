#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
export COPYFILE_DISABLE=1
version=2026.12.24-rc10
arch=${1:?arm64 or amd64}
case "$arch" in arm64|amd64) ;; *) exit 1;; esac
image="studionet:$version-$arch"
test "$(docker image inspect --format '{{.Architecture}}' "$image")" = "$arch"
name="studionet-$version-$arch"
mkdir -p build
stage=$(mktemp -d "$PWD/build/studionet-package.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
mkdir "$stage/$name"
cp install-studionet.sh STUDIONET-DEPLOY.zh-CN.md STUDIONET-DNS-GUARD.zh-CN.md STUDIONET-SUBSCRIPTION.zh-CN.md LICENSE "$stage/$name/"
cd "$stage"
docker save -o "$name/studionet-image.tar" "$image"
(cd "$name"; shasum -a 256 studionet-image.tar > studionet-image.tar.sha256)
tar czf "$name.tar.gz" "$name"
mv "$name.tar.gz" ../
cd ..
shasum -a 256 "$name.tar.gz" > "$name.tar.gz.sha256"
shasum -a 256 -c "$name.tar.gz.sha256"
