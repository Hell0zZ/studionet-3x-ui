#!/bin/sh
# StudioNet 2026.12.10-rc6, Debian/Ubuntu, root. Never replace an existing installation.
set -eu
umask 077
cd "$(dirname "$0")"
image=studionet:2026.12.10-rc6
name=studionet-panel
dir=/opt/studionet
[ "$(id -u)" = 0 ] && [ "$(uname)" = Linux ] || { echo "需要 Linux root"; exit 1; }
case "$(uname -m)" in x86_64) image="$image-amd64";; aarch64) image="$image-arm64";; *) exit 1;; esac
if [ -e "$dir" ] || [ -L "$dir" ]; then echo "已有数据，安装已停止。请按升级或恢复文档操作。"; exit 1; fi
if ! command -v curl >/dev/null || ! command -v docker >/dev/null || ! command -v openssl >/dev/null; then
  apt-get update
  DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io openssl ca-certificates curl
fi
docker info >/dev/null 2>&1 || systemctl start docker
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
  echo "面板已就绪。HTTP 明文传输，请仅在可信网络使用。登录信息保存在 /opt/studionet/first-login"
  grep '^url=' "$dir/first-login"
  if [ -t 1 ]; then grep -E '^(user|password)=' "$dir/first-login"; fi
  exit 0
 fi
 sleep 1
done
echo "启动检查未通过，已保留数据，请检查容器状态。"
exit 1
