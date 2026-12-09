# StudioNet 2026.12.09-rc2 安装、恢复与验收

这个候选版基于 3x-ui 3.12.0，提交 88852ef6fada727768176ea6d7a83e796f4d983d 加当前工作区修改。仅支持本机 SQLite、单面板进程、Xray 26.11.9。部署目标为有 systemd 的 Debian 12 或 Ubuntu 24.04，Linux x86_64 或 ARM64。未覆盖其他协议所用的可选 MTProto 等组件。不要用官方安装命令或面板自更新覆盖定制版。

## 首次安装

仅在获准的空白主机上操作。先配置主机防火墙，只允许管理来源的 SSH。使用主机网络，默认 3x-ui 还可能启动普通订阅端口 2096，保持对公网关闭。先在本机确认 CPU 架构，选择对应发行包。将包和随附 SHA256 文件放在同一目录，对照独立可信渠道的摘要。以 root 执行以下命令，文件名按架构替换。

```sh
sha256sum -c studionet-2026.12.09-rc2-arm64.tar.gz.sha256 && tar xzf studionet-2026.12.09-rc2-arm64.tar.gz && cd studionet-2026.12.09-rc2-arm64 && sh install-studionet.sh
```

已解压的源码目录也可直接执行 `sudo sh install-studionet.sh`。没有内附镜像时需 Docker BuildKit 和外网下载依赖。优先使用预构建包。固定基础镜像摘要、Go 模块校验和、npm 锁文件和 Xray 压缩包摘要见 Dockerfile.studionet。系统包镜像源会变化，源码重建不保证字节级一致。安装脚本检测已有目录或同名容器并停止，失败保留现场，不自动覆盖。查看启动日志前确认无敏感信息，不把原始日志发到聊天中。

1. 在管理电脑运行 `ssh -L 2053:127.0.0.1:2053 管理用户@服务器`。在服务器用 root 查看 `/opt/studionet/first-login`，核对 `openssl x509 -in /opt/studionet/cert/fullchain.pem -noout -fingerprint -sha256`。初始自签证书仅供本地隧道使用，有效期 30 天。核实指纹后按文件内的 localhost URL 登录，改密、启用双因素、妥善移除初始凭据文件。
2. 将可信 CA 签发、匹配实际面板域名的完整证书链和私钥替换到 `/opt/studionet/cert/fullchain.pem` 和 `key.pem`，私钥权限 0600。面板原生 TLS 读取容器内 /cert 下同名文件。在面板设置把监听地址从 127.0.0.1 改为管理网或 VPN 接口 IP，重启容器并核对 HTTPS。仅向管理员和软路由放行该端口。不要用明文反代或跳过证书验证。证书续期后重启使其生效。
3. 创建 SOCKS5 或 HTTP 中转时，按供应商信息选择出口国家。服务器直连免选。历史线路可在「节点管理 → 编辑」补录。系统按节点所选国家自动匹配已有 DNS 策略，无需再设置。未配置时默认 Quad9。公共 DNS 的实际解析地点由服务商路由决定。打开「一键中转 → 订阅管理」，首次设置会从面板系统状态自动识别服务器公网 IP，优先 IPv4，其次 IPv6。填写服务器名称后生成链接即可保存。若识别失败请刷新或手动填写。已有地址不会自动替换。多公网 IP、反向代理、NAT 环境需核对实际入口。使用软路由可访问、证书有效的 HTTPS 面板地址复制链接，localhost 隧道只用于初始化。它与订阅地址、实测出口是三个不同字段。新建线路，按需为客户端放行 TCP 端口。国家策略默认 Quad9，可选 Google 或 Cloudflare。线路检测 → 编辑可改名、设置 DNS 策略所属国家和独立 DNS，停用后可删除。仅用此处删除快捷线路，通用入站页的删除不会代清理专用出站。
4. 从一键中转首页打开「订阅管理」，填写本服务器名称并保存。每台服务器只有一条共享订阅链接，复制到各台软路由即可。按 [订阅协议](STUDIONET-SUBSCRIPTION.zh-CN.md) 接入。首次验证后再分配手机。授权撤销不吊销已下发的 VLESS UUID。需切断旧连接时停用入站并核实已有会话，再重新建线。
5. 仅在「一键中转 → 节点管理」手动点击检测或批量检测时发起外部探测。任务在下一轮调度开始，每 30 秒处理队列，单次总超时 22 秒，最多四条并发。不会自动重测或失败重试。检查 1.1.1.1 的 HTTPS trace 以及指定 DoH 下的随机 TXT 查询，两者都经本机 VLESS 实际入站和对应出站。观察来源为 [dnscheck.tools](https://dnscheck.tools/help) 的 FROM 记录。外部服务可见出口或递归解析器地址，Anycast 和定位误差需人工核对。检测只供排障，不核对出口 IP 归属，不锁定出口 IP。同国检查只比较 DNS 解析器所在国家与手选国家，不暂停订阅。服务端封锁受管线路普通 53 和 UDP，客户端须按协议转发 DoH，不能对每个应用的自带 DNS 作保证。

## 备份与回退

创建、专用删除前自动备份 SQLite 到 db/studio-backups，包含配置、节点身份和授权摘要，目录 0700、文件 0600，保留最近五份。只在本机受限目录保存，离机先加密。证书和手机绑定需另备。回滚前确认备份时间点，恢复旧库有恢复旧令牌的可能，先隔离管理网络并轮换。

升级前执行以下操作，使用可信的 age 公钥，保管对应私钥。命令在 Linux root shell 中运行，需要安装 age。请确保磁盘空间充足，并核验解密结果。
```sh
set -eu
set -o pipefail
umask 077
docker stop studionet-panel
docker inspect --format '{{.Image}}' studionet-panel > /root/studionet-image-id
tar -C /opt -czf - studionet/db studionet/cert | age -r "$AGE_RECIPIENT" -o /root/studionet-before.tar.gz.age
age -d -i "$AGE_KEY" /root/studionet-before.tar.gz.age | tar tzf - >/dev/null
docker rename studionet-panel studionet-previous
```
从新版本解压目录校验并载入镜像。把 NEW_IMAGE 设为该版本标签。旧容器保持停止，不可同时挂载同一数据库。
```sh
sha256sum -c studionet-image.tar.sha256
docker load -i studionet-image.tar
docker run -d --name studionet-panel --network host --restart unless-stopped -v /opt/studionet/db:/etc/x-ui -v /opt/studionet/cert:/cert:ro "$NEW_IMAGE"
```
检查旧 server_id、node_id、授权状态、线路出口和 DNS。失败时停止新容器并改名隔离，移走新数据，恢复旧镜像配套数据。
```sh
docker stop studionet-panel
docker rename studionet-panel studionet-failed
mv /opt/studionet "/opt/studionet.failed.$(date +%s)"
age -d -i "$AGE_KEY" /root/studionet-before.tar.gz.age | tar -xzf - -C /opt
chmod 700 /opt/studionet
docker rename studionet-previous studionet-panel
docker start studionet-panel
```
同机恢复使用相同数据目录与镜像，不设置克隆变量。若改用单个自动备份，务必停机并移走原数据库和对应 WAL、SHM，复制备份为 db/x-ui.db，权限 0600，再启动复核。

新机器推荐全新安装。刻意克隆旧库时，首次 docker run 添加 `-e STUDIONET_CLONE_FROM=原服务器UUID`，先隔离公网。系统重建 server_id，清空所有聚合授权、入口和检测画像，联合身份改变。相同来源重复启动不再次清除。克隆仍包含原面板账户、静态代理和入站凭据，需更换面板密钥、证书与线路凭据后才能开放。不要原样复制整机上线。

卸载时运行 `docker stop studionet-panel && docker rm studionet-panel`，数据目录和加密备份保留。检查无其他程序使用镜像后可单独删除镜像。旧系统迁移前不要停用现有业务，先以两台隔离测试机和两部手机完成联测。
