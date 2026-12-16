# StudioNet · 3x-ui 修改版

基于 [MHSanaei/3x-ui](https://github.com/MHSanaei/3x-ui/tree/88852ef6fada727768176ea6d7a83e796f4d983d) 3.12.0 修改，遵循 [GPL-3.0](LICENSE)。2026-12-09 修改内容包括一键中转、节点管理、出口国家、手动检测和 StudioNet 软路由订阅。此仓库为独立修改版。上游说明保留在 [README.upstream.md](README.upstream.md)，上游安装命令会安装原版。

## 住宅节点的出口保护

每个住宅节点只走指定的 SOCKS5 或 HTTP 代理。上游断开时请求失败，面板不会将流量切换到服务器直连。专属路由缺失、被抢占或出站与绑定不符时，受影响的入站停止监听或配置变更被拒绝。独立的「服务器直连」节点仍然可选。不要把它或本地 DIRECT 放进住宅节点的客户端自动切换组。上游服务商实际分配的 IP 仍需单独确认。

RC8 检测到中国大陆 DNS 后立即暂停对应节点，断开已有转发并拒绝新业务。详见[检测、暂停与恢复](STUDIONET-DNS-GUARD.zh-CN.md)。

## IPRoyal 出口 IP 质量

本分支在「一键中转 → 节点管理」和新建中转的 IPRoyal 区域提供「自动查 IP 质量」。两处共用当前面板账号的设置，默认开启。点击测 IP 或换 IP 后，Go 后端用实测出口 IPv4 查询 [IP2Location](https://www.ip2location.com/)。点击「详情」查看查询时间、判断原因、地理位置、网络及代理标记。未测过的节点需要手动测一次。普通线路检测、订阅同步、打开详情和倒计时到期都不会自动查询。

- 绿勾要求指定国家与实测一致，IP 与自治系统均为固定宽带 ISP，欺诈评分为 0，所有已检查的风险标记均为否，两张表和结构化数据完整一致。该结果仅反映数据源在查询时提供的信息，不能证明真实住户身份。
- 红叉表示未通过或无法确认。住宅代理标记、机房、移动或混合用途、缺项、超时、限流和过期均不予通过。质量不参与路由、会话选择、DNS 暂停与恢复或订阅授权。
- 查询使用服务器独立的 HTTPS 请求，仅向官网提交实测出口 IP，网站还可看到发起请求的服务器地址。不会发送节点名称、代理凭据或会话号。当前实现读取公开查询页，无需 API Key。使用前请确认符合网站使用条件。页面结构或访问策略改变可能导致查询不可用。
- 同一 IP 的数据最多缓存 10 分钟。质量结果不超过已知会话的预计截止时间。每个节点只在本地配置中保留最近测量的报告，不同步给软路由。关闭开关会清除当前账号的节点质量报告并停止后续自动查询，仍可测 IP、换 IP、手动打开官网。重新开启后需再次测量。
- 查询串行执行，间隔至少 1 秒。遇到访问限制时暂停查询，收到 429 后至少等待 15 分钟，并尊重更长的 Retry-After。没有后台轮询或自动换 IP。

## 全新安装 RC8

面向 Debian 12 或 Ubuntu 24.04，Linux x86_64 / ARM64，需 root、systemd、curl、ss、可用的 Docker 环境或可安装 Docker 的软件源。先备份并停止旧面板，确认 56630 端口空闲。防火墙保留 SSH，建议限制 56630 的来源地址。安装会使用主机网络，创建独立数据库，无旧节点和模拟节点。不会自动卸载旧面板。

在 root shell 运行以下命令，脚本按 CPU 架构下载固定版本镜像包并校验 SHA256。

```sh
curl -fsSL https://raw.githubusercontent.com/Hell0zZ/studionet-3x-ui/v2026.12.12-rc8/quick-install.sh -o /root/studionet-rc8-install.sh && sh /root/studionet-rc8-install.sh
```

安装完成后直接打开显示的 HTTP 链接，用生成的用户名和密码登录。HTTP 会明文传输密码、授权和节点信息，建议在可信网络使用或启用 HTTPS。可在服务器执行 `cat /opt/studionet/first-login` 查看初始信息。请勿公开。

- [安装与回退](STUDIONET-DEPLOY.zh-CN.md)
- [软路由订阅接口](STUDIONET-SUBSCRIPTION.zh-CN.md)
- 使用 Dockerfile.studionet 构建。自建镜像包时应更新 quick-install.sh 中的摘要。
