# StudioNet 2026.12.12-rc8 安装、恢复与验收

这个候选版基于 3x-ui 3.12.0，提交 88852ef6fada727768176ea6d7a83e796f4d983d 加当前工作区修改。仅支持本机 SQLite、单面板进程、Xray 26.11.9。部署目标为有 systemd 的 Debian 12 或 Ubuntu 24.04，Linux x86_64 或 ARM64。未覆盖其他协议所用的可选 MTProto 等组件。不要用官方安装命令或面板自更新覆盖定制版。

> RC8 包含[服务器独立暂停节点](STUDIONET-DNS-GUARD.zh-CN.md)。受管节点改经本机套接字转发，请核对依赖客户端源 IP 的日志和策略。

## 住宅节点的出口保护

每个住宅节点只走指定的 SOCKS5 或 HTTP 代理。上游断开时请求失败，面板不会将流量切换到服务器直连。专属路由缺失、被抢占或出站与绑定不符时，受影响的入站停止监听或配置变更被拒绝。独立的「服务器直连」节点仍然可选。不要把它或本地 DIRECT 放进住宅节点的客户端自动切换组。上游服务商实际分配的 IP 仍需单独确认。

## 首次安装

在全新主机上使用 root 执行，确认 56630 空闲，建议通过防火墙限制访问来源。按服务器架构选择安装包。

```sh
sha256sum -c studionet-2026.12.12-rc8-arm64.tar.gz.sha256 && tar xzf studionet-2026.12.12-rc8-arm64.tar.gz && cd studionet-2026.12.12-rc8-arm64 && sh install-studionet.sh
```

已解压的源码目录也可直接执行 `sudo sh install-studionet.sh`。没有内附镜像时需 Docker BuildKit 和外网下载依赖。优先使用预构建包。固定基础镜像摘要、Go 模块校验和、npm 锁文件和 Xray 压缩包摘要见 Dockerfile.studionet。系统包镜像源会变化，源码重建不保证字节级一致。安装脚本检测已有目录或同名容器并停止，失败保留现场，不自动覆盖。查看启动日志前确认无敏感信息，不把原始日志发到聊天中。

1. 打开安装后输出的 http://服务器IP:56630/随机路径/，用生成的用户名和密码登录。若服务器位于 NAT 后，替换为可达地址。初始信息保存在 /opt/studionet/first-login。
2. HTTP 会明文传输凭据。可选用 HTTPS，将证书与私钥放入 /opt/studionet/cert，在面板指定 /cert 下对应路径，重启后重新复制订阅地址。
3. 在「一键中转 → 新建中转」选择 VLESS 或 Shadowsocks（SS），每个节点有一个原始 TCP 端口，每份新订阅每分配一个节点另有一个独立 TCP 端口。SS 使用 AES-128-GCM，仅支持 TCP。老版 PassWall2 可从「复制链接 → PassWall2」导入 SS，使用 ss-local。StudioNet 手机管理 v1.0.9 起支持两种节点，旧版只同步 VLESS。旧版附加 SS 入口已移除，如曾开启，请新建独立 SS 节点并重新分享。创建 SOCKS5 或 HTTP 中转时，按供应商信息选择出口国家。服务器直连免选。历史线路可在「节点管理 → 编辑」补录。系统按节点所选国家自动匹配已有 DNS 策略，无需再设置。未配置时默认 Quad9。公共 DNS 的实际解析地点由服务商路由决定。打开「一键中转 → 订阅管理」，首次设置会从面板系统状态自动识别服务器公网 IP，优先 IPv4，其次 IPv6。确认地址正确后直接创建订阅，首次创建时自动保存识别到的地址。若识别失败请刷新或手动填写。已有地址不会自动替换。多公网 IP、反向代理、NAT 环境需核对实际入口。使用软路由可访问的 HTTP 或 HTTPS 面板地址复制链接。它与订阅地址、实测出口是三个不同字段。新建线路，按需为客户端放行 TCP 端口。在「节点管理 → 编辑」中修改名称或出口国家，普通静态代理和服务器直连可在节点列表点击「删除节点」后确认「停用并删除」，IPRoyal 动态节点需先停用。通用入站页禁止改写或删除受管入站。启停或路由变更可能重启 Xray，其他连接也可能短暂中断。
4. 在「订阅管理」点击「创建订阅」，填写订阅名称，例如「香港中转01-李明」。软路由用此名称标识来源。默认的「全部节点」会自动纳入新节点，包含服务器直连。需要限制范围时选「指定节点」。请放行列表所示 TCP 端口，新增节点或重置链接后核对新端口。停用或删除新建的订阅会立即断开该订阅的现有连接，其他订阅不受影响。旧版全量订阅或单独分享的节点凭据已发给他人时，需停用旧节点并重建才能收回这些凭据。详见[订阅协议](STUDIONET-SUBSCRIPTION.zh-CN.md)。
5. 首次启用和配置变化后检测一次。也可在「一键中转 → 节点管理」点击「实测 DNS 地区」单独复检或点击「批量检测」。IPRoyal 单独复检直接执行。普通线路与批量任务在下一轮调度开始，每 30 秒处理队列，每次尝试最长 22 秒，最多四条线路并发。失败后间隔 1 秒重试，最多重试 2 次，成功即停止。普通错误连续 3 次失败才显示异常。明确的中国大陆 DNS 结果会立即停止重试并暂停节点。检查 1.1.1.1 的 HTTPS trace 以及指定 DoH 下的随机 TXT 查询，两者都经节点所选的 VLESS 或 SS 入站和对应出站。观察来源为 [dnscheck.tools](https://dnscheck.tools/help) 的 FROM 记录。外部服务可见出口或递归解析器地址，Anycast 和定位误差需人工核对。检测只供排障，不核对出口 IP 归属，不锁定出口 IP。其他地区与手选国家不符时只提醒。服务端封锁受管线路普通 53 和 UDP，客户端须按协议转发 DoH，不能对每个应用的自带 DNS 作保证。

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
