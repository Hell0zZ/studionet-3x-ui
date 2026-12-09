#!/bin/sh
# StudioNet 2026.12.09-rc2, Debian/Ubuntu, root. Never replace an existing installation.
set -eu
umask 077
cd "$(dirname "$0")"
image=studionet:2026.12.09-rc2
name=studionet-panel
dir=/opt/studionet
[ "$(id -u)" = 0 ] && [ "$(uname)" = Linux ] || { echo "需要 Linux root"; exit 1; }
case "$(uname -m)" in x86_64) image="$image-amd64";; aarch64) image="$image-arm64";; *) exit 1;; esac
if [ -e "$dir" ] || [ -L "$dir" ]; then echo "已有数据，安装已停止。请按升级或恢复文档操作。"; exit 1; fi
if ! command -v docker >/dev/null || ! command -v openssl >/dev/null; then
  apt-get update
  DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io openssl ca-certificates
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
printf 'user=%s\npassword=%s\nurl=https://localhost:2053%s\n' "$user" "$password" "$path" > "$dir/first-login"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 30 -subj /CN=localhost -addext 'subjectAltName=DNS:localhost,IP:127.0.0.1' -out "$dir/cert/fullchain.pem" -keyout "$dir/cert/key.pem"
docker run --rm --network none -v "$dir/db:/etc/x-ui" -v "$dir/cert:/cert:ro" --entrypoint sh -i "$image" -ec '
 read -r pass
 /app/x-ui setting -username "$1" -password "$pass" -webBasePath "$2" -listenIP 127.0.0.1 -port 2053 -webCert /cert/fullchain.pem -webCertKey /cert/key.pem
' init "$user" "$path" <<END
$password
END
docker run -d --restart unless-stopped --name "$name" --network host -v "$dir/db:/etc/x-ui" -v "$dir/cert:/cert:ro" "$image"
for i in $(seq 1 30); do
 if openssl s_client -connect 127.0.0.1:2053 -CAfile "$dir/cert/fullchain.pem" -verify_return_error </dev/null >/dev/null 2>&1; then
  echo "本地 HTTPS 已就绪。登录信息保存在 /opt/studionet/first-login，请通过 SSH 隧道初始化。"
  exit 0
 fi
 sleep 1
done
echo "启动检查未通过，已保留数据，请检查容器状态。"
exit 1
