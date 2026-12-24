# StudioNet RC11 安装与维护指南

版本 `2026.12.24-rc11`，基于 3x-ui 3.12.0，内置 Xray 26.11.9。默认使用 Docker 主机网络和本机 SQLite。每台服务器运行一个面板实例。

| 你的情况 | 从哪里开始 |
| --- | --- |
| 新服务器，可以访问 GitHub | [一键安装](#quick) |
| 服务器无法下载 GitHub 文件 | [手动传包](#manual) |
| 装好了，找不到登录地址或打不开 | [首次登录](#login) · [常见问题](#troubleshooting) |
| 需要让软路由使用新节点 | [节点与订阅](#nodes) |
| 已装 StudioNet，想保留节点和订阅 | [升级与回退](#upgrade) |

<a id="quick"></a>
## 1. 新服务器一键安装

适用系统为运行 systemd 的 Debian 12 或 Ubuntu 24.04，CPU 为 x86_64 或 aarch64。脚本直接在目标服务器上运行。无需在软路由或个人电脑安装 Docker。

### 先检查服务器

用 SSH 登录服务器。若已是 root，跳过 `sudo -i`。其余命令在 root 终端逐段执行。

```sh
sudo -i
```

```sh
cat /etc/os-release
uname -m
ps -p 1 -o comm=
df -h /opt /var
```

如果系统缺少基础工具，先运行下面的命令。脚本会按需从系统软件源安装 `docker.io` 和 `openssl`。如果已有 Docker，可用 `docker info` 确认服务正常。

```sh
apt-get update && apt-get install -y ca-certificates curl iproute2 tar gzip openssl
```

确认下面的端口检查没有输出。若已安装原版 3x-ui，先安排迁移并确认已有数据已备份。脚本不会卸载旧面板，也不会把原版数据库导入新面板。若存在 `/opt/studionet`，直接看[升级步骤](#upgrade)，不要删除该目录来绕过检查。

```sh
ss -H -ltn 'sport = :56630'
```

### 执行安装

```sh
curl -fsSL --retry 3 https://raw.githubusercontent.com/Hell0zZ/studionet-3x-ui/v2026.12.24-rc11/quick-install.sh -o /root/studionet-rc11-install.sh && sh /root/studionet-rc11-install.sh
```

脚本识别架构，下载固定版本的压缩包，比对内置 SHA-256 后解压，再校验内含的 Docker 镜像。安装会创建 `studionet-panel` 容器和 `/opt/studionet` 数据目录。看到「已就绪」后转到[首次登录](#login)。下载过程需要访问 GitHub 及其下载域名。校验失败时停止安装，重新下载并核对版本，不要跳过校验。

<a id="manual"></a>
## 2. 服务器无法直接从 GitHub 下载

在能正常访问 GitHub 的电脑打开 [RC11 发布页](https://github.com/Hell0zZ/studionet-3x-ui/releases/tag/v2026.12.24-rc11)。按服务器上 `uname -m` 的结果下载同一行的两个文件。不要选择页面自动生成的 Source code。

| 服务器架构 | 安装包 | 校验文件 |
| --- | --- | --- |
| x86_64 | [AMD64 安装包](https://github.com/Hell0zZ/studionet-3x-ui/releases/download/v2026.12.24-rc11/studionet-2026.12.24-rc11-amd64.tar.gz) | [AMD64 SHA-256](https://github.com/Hell0zZ/studionet-3x-ui/releases/download/v2026.12.24-rc11/studionet-2026.12.24-rc11-amd64.tar.gz.sha256) |
| aarch64 | [ARM64 安装包](https://github.com/Hell0zZ/studionet-3x-ui/releases/download/v2026.12.24-rc11/studionet-2026.12.24-rc11-arm64.tar.gz) | [ARM64 SHA-256](https://github.com/Hell0zZ/studionet-3x-ui/releases/download/v2026.12.24-rc11/studionet-2026.12.24-rc11-arm64.tar.gz.sha256) |

用 SFTP 或 SCP 将两个文件传到服务器的同一个空目录。以下命令在该目录执行。安装包已含镜像，不需要从 Docker Hub 下载镜像。没有系统软件源的服务器要事先装好 Docker 和第 1 节所列工具。

```sh
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  *) echo '不支持的架构' && exit 1 ;;
esac
name=studionet-2026.12.24-rc11-$arch
sha256sum -c "$name.tar.gz.sha256" && tar xzf "$name.tar.gz" && cd "$name"
```

确认校验输出为 `OK`，且当前目录中有 `studionet-image.tar`。新服务器继续执行下方命令。升级已有 StudioNet 时请跳过此命令，保留解压目录供[升级步骤](#upgrade)使用。

```sh
sh install-studionet.sh
```

<a id="login"></a>
## 3. 首次登录与验收

```sh
docker inspect -f '{{.State.Status}} {{.Config.Image}}' studionet-panel
cat /opt/studionet/first-login
```

第一条应显示 `running` 和 `studionet:2026.12.24-rc11-amd64` 或 `studionet:2026.12.24-rc11-arm64`。第二条只在自己的服务器上查看，切勿贴到公开聊天、工单或截图中。

| 字段 | 使用方法 |
| --- | --- |
| `url` | 复制等号后的完整地址，保留随机路径和末尾的斜杠 |
| `user` | 登录用户名 |
| `password` | 初始密码。登录后修改，文件中的初始值不会跟随更新 |

默认入口格式为 `http://服务器地址:56630/随机路径/`。若输出的是私网地址，只将地址部分换成可达的服务器公网 IP 或域名。机器位于 NAT 后时，需在上游做相应的端口映射。面板显示的上游版本 3.12.0 与定制版镜像标签 RC11 可以同时存在。

### 访问和端口

| 用途 | 放行范围 |
| --- | --- |
| SSH | 保留现有 SSH 端口和管理员访问，避免把自己锁在外面 |
| TCP 56630 | 直接访问面板或同步订阅的来源地址。经 HTTPS 反向代理时按实际入口放行 |
| 节点与订阅 TCP 端口 | 根据「节点管理」和「订阅管理」中显示的端口逐个放行。新建或重置订阅后再次核对 |

云厂商安全组和服务器防火墙都需要核对。脚本不替你修改防火墙。HTTP 会明文传输账号、密码和订阅信息。公网使用建议配置 HTTPS，证书可放入 `/opt/studionet/cert`，在面板填写容器内的 `/cert/文件名`。也可用 SSH 隧道管理面板。

例如在电脑上执行下列命令，替换示例用户名、主机名及 SSH 端口，保持该终端打开。浏览器把原 URL 的主机和端口改为 `127.0.0.1:15663`，保留原随机路径。此地址仅供本机登录，不能直接给软路由订阅。

```sh
ssh -N -L 127.0.0.1:15663:127.0.0.1:56630 -p 22 user@server.example.com
```

<a id="nodes"></a>
## 4. 新建中转和订阅

1. 登录后打开「一键中转 → 新建中转」，填写标签。入站选 VLESS 或 Shadowsocks，每个节点使用一种入站协议。SS 使用 AES-128-GCM，仅支持 TCP。
2. 出站选 SOCKS5、SOCKS5H、HTTP 或服务器直连。代理节点可粘贴服务商提供的代理文本或 curl 命令，核对主机、端口、账号、出口国家和 IP 类型。直连节点使用服务器自身的公网出口。
3. 在「节点管理」核对启用状态，按需点「实测 DNS 地区」或「测延迟」。SOCKS5H 显示「代理端解析」，不做独立的 DNS 地区检测。手动检查动态住宅 IP 会产生代理流量。质量显示「未知」时只表示暂未取得有效报告，不能据此判定线路故障。
4. 在「订阅管理」确认公网地址。点击「创建订阅」并命名。默认「全部节点」会包含以后新增的节点和服务器直连。仅分享部分节点时务必选「指定节点」。每个新订阅都会分配独立端口和凭据。
5. 将对应订阅链接粘贴到软路由的「StudioNet 手机管理」，保存并立即同步。订阅入口必须能从软路由访问。建议使用 v1.0.13 或更新的插件以使用动态节点操作。链接同时授予范围内 IPRoyal 和 ipdunar 动态会话的相关操作权限，换 IP 会影响共用该节点的其他订阅。
6. 验收时核对订阅名、节点名、出口国家和实际端口，选一台测试设备确认出口。若需要按人撤销授权，请使用独立订阅。二维码、原始节点分享链接、旧版全量授权的限制见[订阅协议](STUDIONET-SUBSCRIPTION.zh-CN.md)。

### ipdunar 手动更换 IP

**软路由端：** 在「StudioNet 手机管理」同步一次原订阅，打开已启用的 ipdunar 动态节点，点「检测 IP」或点「换 IP」并确认。服务器先检测新会话，成功后再应用，实际出口 IP 可能与原来相同。

**面板端：**

1. 在「一键中转 → 节点管理」找到 ipdunar 动态节点，点击「检测 / 更换 IP」。已停用的节点也能测，操作不会启用节点。
2. 先点「检测当前 IP」，再手输 8 位英文字母或数字，或点「随机生成」。生成本身不切换。确认后点「检测并更换IP」。
3. 面板只替换用户名中唯一的 `-session-XXXXXXXX`，保留密码、地区和 `-sesstime-30` 等参数。先测试新会话；未测通不保存。计时以首次测得的出口为准，不能保证一定分到不同的 IP。
4. 没看到按钮时，请核对服务商为「ipdunar」或自动识别、出口类型为动态、协议为 SOCKS5 或 SOCKS5H、网关为 `as.ipdunar.com:7777` 或 `gate.ipdunar.com:7777`，用户名以 `ipdunar_` 开头且含有效会话。符合条件的旧节点无需重建。

手动检测会用到代理流量。更换会话会影响共用该节点的所有人，应用时 Xray 重启可能短暂中断其他连接。RC11 起，持有相应订阅的用户也能在「StudioNet 手机管理」手动检测或更换已启用的 ipdunar 动态节点出口。SOCKS5H 将域名交给上游代理解析；已是 IP 的目标按 IP 转发。

### 出口与 DNS 保护

每个住宅节点只走指定的 SOCKS5、SOCKS5H 或 HTTP 代理。代理故障时请求失败。需要保持这个约束时，不要在客户端设置直连或其他出口作为故障回退。检测到中国大陆 DNS 后，服务器独立暂停受影响的节点。恢复条件见[检测、暂停与恢复](STUDIONET-DNS-GUARD.zh-CN.md)。

<a id="troubleshooting"></a>
## 5. 常见问题

| 现象 | 处理方法 |
| --- | --- |
| `curl: command not found`、找不到 `ss` | 返回第 1 节安装基础工具 |
| 下载失败或超时 | 核对服务器时间、DNS、访问 GitHub 的网络和剩余磁盘，或用第 2 节手动传包 |
| 提示目录或容器已存在 | 运行 `docker ps -a --filter name=studionet-panel`，保留现有数据，先查原实例 |
| 端口已占用 | 用 `ss -ltnp 'sport = :56630'` 找出占用者，不要直接停止不明服务 |
| 页面打不开或返回 404 | 检查随机路径、容器状态、入口地址、NAT、安全组和防火墙 |
| 已登录但看不到「一键中转」 | 对照第 3 节的镜像标签。上游安装命令或面板自更新可能覆盖定制版 |
| 订阅能同步但节点连不上 | 核对订阅专用端口、启用状态、DNS 暂停状态和上游代理可用性 |
| 启动检查失败 | 查看 `docker logs --tail 80 studionet-panel`，不要公开未经脱敏的日志。保留数据目录排查 |

面板重启命令为 `docker restart studionet-panel`，会中断现有连接。初始登录文件在初始化阶段生成，不代表服务已就绪。若地址或密码已修改，请以当前设置为准。

<a id="upgrade"></a>
## 6. 已有 StudioNet 的升级与回退

> **升级前请确认订阅范围：** 升级后，已有订阅也会获得其范围内可操作的 ipdunar 动态节点的检测和换 IP 权限。共享节点换 IP 会影响所有使用该节点的人。无需重新创建订阅，不改变同步周期；停用、DNS 暂停或静态节点不开放此操作。

以下仅适用于同机、同目录布局的 Docker 版 StudioNet。先按第 2 节下载并解压 RC11，进入对应架构的解压目录。升级期间连接会中断。请确认旧容器名为 `studionet-panel`，没有同名历史备份或 `studionet-previous`、`studionet-failed` 容器。下列代码在 **同一个 root Bash 终端** 中执行，先备份再切换。按架构设置新镜像名。

```bash
case "$(uname -m)" in
  x86_64) NEW_IMAGE=studionet:2026.12.24-rc11-amd64 ;;
  aarch64) NEW_IMAGE=studionet:2026.12.24-rc11-arm64 ;;
  *) echo '不支持的架构' && exit 1 ;;
esac
sha256sum -c studionet-image.tar.sha256 && docker load -i studionet-image.tar
docker image inspect "$NEW_IMAGE" --format '{{.Architecture}}'
```

确认镜像导入成功。备份示例使用 `age`，请先准备好自己的加密公钥 `AGE_RECIPIENT` 和对应私钥文件路径 `AGE_KEY`，不要将私钥发给他人。若缺少这些信息，请先完成备份准备，再停止服务。

备份包含数据库（含凭据）、证书和初始登录信息，确保备份介质受控。检查下面的备份文件路径未被占用。先校验可以解密，再切换容器。若备份命令失败，先运行 `docker start studionet-panel` 恢复原服务并排查，勿继续升级。

```bash
set -euo pipefail
umask 077
: "${AGE_RECIPIENT:?请设置备份公钥}" "${AGE_KEY:?请设置私钥文件路径}"
command -v age
test -r "$AGE_KEY"
test ! -e /root/studionet-before-rc11.tar.gz.age
docker stop studionet-panel
tar -C /opt -czf - studionet | age -r "$AGE_RECIPIENT" -o /root/studionet-before-rc11.tar.gz.age
age -d -i "$AGE_KEY" /root/studionet-before-rc11.tar.gz.age | tar tzf - >/dev/null
```

备份校验成功后，保留旧容器并启动新版本。不要让两个面板同时写入同一数据库。

```bash
docker rename studionet-panel studionet-previous
docker run -d --name studionet-panel --network host --restart unless-stopped \
  -v /opt/studionet/db:/etc/x-ui -v /opt/studionet/cert:/cert:ro "$NEW_IMAGE"
docker inspect -f '{{.State.Status}} {{.Config.Image}}' studionet-panel
```

用原地址和账号登录，核对订阅名称、节点、授权、端口和出口。旧全量授权与独立订阅的区别见[迁移说明](STUDIONET-SUBSCRIPTION.zh-CN.md)。将订阅链接发给别人前请确认分配范围。

### 需要回退时

只在上面的切换已经执行、旧容器确实叫 `studionet-previous` 并已验证加密备份时使用。恢复后，备份时间点之后的修改不会出现在旧库中，先前已撤销的凭据可能重新生效。请先限制外部访问，再核对授权。

```bash
set -euo pipefail
: "${AGE_KEY:?请设置私钥文件路径}"
docker inspect studionet-previous >/dev/null
age -d -i "$AGE_KEY" /root/studionet-before-rc11.tar.gz.age | tar tzf - >/dev/null
if docker container inspect studionet-panel >/dev/null 2>&1; then
  docker stop studionet-panel
  docker rename studionet-panel studionet-failed
fi
mv /opt/studionet "/opt/studionet.failed.$(date +%s)"
age -d -i "$AGE_KEY" /root/studionet-before-rc11.tar.gz.age | tar -xzf - -C /opt
chmod 700 /opt/studionet
docker rename studionet-previous studionet-panel
docker start studionet-panel
```

### 备份与停用

- 创建节点和专用删除前，系统会在 `/opt/studionet/db/studio-backups` 自动备份 SQLite，最近五份仅覆盖数据库。证书、登录记录和软路由绑定还需单独保护。
- 每台新服务器建议独立安装，不要直接复制整机和旧数据库，以免共用身份或泄露订阅。
- 临时停用用 `docker stop studionet-panel`，恢复用 `docker start studionet-panel`。若确定卸载，可在备份并停止后执行 `docker rm studionet-panel`，保留 `/opt/studionet` 中的数据。
- 如需从源码构建，请在本版源码根目录检查 `Dockerfile.studionet`，确保 Docker BuildKit 和外网下载可用。新机可执行 `sh install-studionet.sh`。缺少内附镜像时脚本会在本机编译，所需时间和磁盘通常更多。
