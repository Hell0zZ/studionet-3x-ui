#!/bin/sh
# StudioNet 2026.12.24-rc11, Debian/Ubuntu, root. Never replace an existing installation.
set -eu
umask 077
cd "$(dirname "$0")"
image=studionet:2026.12.24-rc11
name=studionet-panel
dir=/opt/studionet
[ "$(id -u)" = 0 ] && [ "$(uname)" = Linux ] || { echo "需要 Linux root"; exit 1; }
case "$(uname -m)" in x86_64) image="$image-amd64";; aarch64) image="$image-arm64";; *) exit 1;; esac
if [ -e "$dir" ] || [ -L "$dir" ]; then echo "已有数据，安装已停止。请按升级或恢复文档操作。"; exit 1; fi
# The release package can also be installed without quick-install.sh.
. /etc/os-release
case "$ID:$VERSION_ID" in debian:12|ubuntu:24.04) ;; *) echo '仅支持 Debian 12 或 Ubuntu 24.04'; exit 1;; esac
[ -d /run/systemd/system ] && command -v systemctl >/dev/null || { echo '需要由 systemd 启动的 Linux 主机'; exit 1; }
if systemctl is-active --quiet x-ui.service; then echo '旧 x-ui 服务正在运行，请先备份并停止'; exit 1; fi
if ! command -v ip >/dev/null || ! command -v ss >/dev/null; then
 echo '请先执行 apt-get update && apt-get install -y iproute2'; exit 1
fi
ports=$(ss -H -ltn 'sport = :56630')
[ -z "$ports" ] || { echo '56630 端口已占用，未安装'; exit 1; }
packages=
if ! command -v curl >/dev/null; then packages="$packages curl ca-certificates"; fi
if ! command -v docker >/dev/null; then packages="$packages docker.io"; fi
if ! command -v openssl >/dev/null; then packages="$packages openssl"; fi
if [ -n "$packages" ]; then
  apt-get update
  DEBIAN_FRONTEND=noninteractive apt-get install -y $packages
fi
docker info >/dev/null 2>&1 || systemctl start docker
running=$(docker ps --format '{{.Image}} {{.Names}}')
if printf '%s\n' "$running" | grep -Ei '3x-ui|x-ui|studionet-panel' >/dev/null; then
 echo '检测到运行中的旧面板容器，请先确认并停止'; exit 1
fi
if docker container inspect "$name" >/dev/null 2>&1; then echo "容器名称已占用"; exit 1; fi
if [ -f studionet-image.tar ]; then
 sha256sum -c studionet-image.tar.sha256
 docker load -i studionet-image.tar
else
 DOCKER_BUILDKIT=1 docker build -f Dockerfile.studionet -t "$image" .
fi
actual=$(docker image inspect --format '{{.Architecture}}' "$image")
case "$(uname -m):$actual" in x86_64:amd64|aarch64:arm64) ;; *) echo "架构不符"; exit 1;; esac
mkdir -p /opt
mkdir -m 700 "$dir"
mkdir "$dir/db" "$dir/cert"
user="admin_$(openssl rand -hex 4)"
path="/$(openssl rand -hex 12)/"
password=$(openssl rand -hex 20)
host=${STUDIONET_HOST:-$(ip -4 route get 1.1.1.1 | awk '{for(i=1;i<NF;i++)if($i=="src"){print $(i+1);exit}}')}
host=${host:-127.0.0.1}
printf 'user=%s\npassword=%s\nurl=http://%s:56630%s\n' "$user" "$password" "$host" "$path" > "$dir/first-login"
docker run --rm --network none -v "$dir/db:/etc/x-ui" -v "$dir/cert:/cert:ro" --entrypoint sh -i "$image" -ec '
 read -r pass
 /app/x-ui setting -username "$1" -password "$pass" -webBasePath "$2" -listenIP 0.0.0.0 -port 56630
' init "$user" "$path" <<END
$password
END
docker run -d --restart unless-stopped --name "$name" --network host -v "$dir/db:/etc/x-ui" -v "$dir/cert:/cert:ro" "$image"
for i in $(seq 1 30); do
 if curl --noproxy '*' -fsS --max-time 3 "http://127.0.0.1:56630${path}csrf-token" >/dev/null 2>&1; then
  echo "StudioNet $image 已就绪。HTTP 明文传输，请仅在可信网络使用。登录信息保存在 /opt/studionet/first-login"
  grep '^url=' "$dir/first-login"
  if [ -t 1 ]; then grep -E '^(user|password)=' "$dir/first-login"; fi
  exit 0
 fi
 sleep 1
done
echo "启动检查未通过，已保留数据，请检查容器状态。"
exit 1
