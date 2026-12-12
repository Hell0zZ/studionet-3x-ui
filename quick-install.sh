#!/bin/sh
set -eu
umask 077
repo=Hell0zZ/studionet-3x-ui
version=2026.12.12-rc7
[ "$(uname -s)" = Linux ] && [ "$(id -u)" = 0 ] || { echo '请在目标 Linux 主机上以 root 运行'; exit 1; }
. /etc/os-release
case "$ID:$VERSION_ID" in debian:12|ubuntu:24.04) ;; *) echo '此版本仅验证 Debian 12 / Ubuntu 24.04 部署条件'; exit 1;; esac
case "$(uname -m)" in
 x86_64) arch=amd64; sha=2aaaf09ced15646730b7b6084eab20ddd3893e6666f1010a58cff6222f955325;;
 aarch64) arch=arm64; sha=b1100494e6d6d11671907579323f7cbf67770959c60aaeec2210cce4f2a82b21;;
 *) echo 'CPU 架构不支持'; exit 1;;
esac
[ ! -e /opt/studionet ] && [ ! -L /opt/studionet ] || { echo '已有 StudioNet 目录，未覆盖'; exit 1; }
if systemctl is-active --quiet x-ui.service; then echo '旧 x-ui 服务正在运行，请先备份并停止'; exit 1; fi
if command -v docker >/dev/null && docker info >/dev/null 2>&1; then
 if docker ps --format '{{.Image}} {{.Names}}' | grep -Ei '3x-ui|x-ui|studionet-panel' >/dev/null; then echo '检测到运行中的旧面板容器，请先确认并停止'; exit 1; fi
fi
ports=$(ss -H -ltn 'sport = :56630')
[ -z "$ports" ] || { echo '56630 端口已占用，未安装'; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
name="studionet-$version-$arch"
curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 -o package.tar.gz "https://github.com/$repo/releases/download/v$version/$name.tar.gz"
printf '%s  package.tar.gz\n' "$sha" | sha256sum -c -
tar xzf package.tar.gz
cd "$name"
sh install-studionet.sh
