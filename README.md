# StudioNet · 3x-ui 修改版

基于 [MHSanaei/3x-ui](https://github.com/MHSanaei/3x-ui/tree/88852ef6fada727768176ea6d7a83e796f4d983d) 3.12.0 修改，遵循 [GPL-3.0](LICENSE)。2026-12-09 修改内容包括一键中转、节点管理、出口国家、手动检测和 StudioNet 软路由订阅。此仓库为独立修改版。上游说明保留在 [README.upstream.md](README.upstream.md)，上游安装命令会安装原版。

## 住宅节点的出口保护

每个住宅节点只走指定的 SOCKS5 或 HTTP 代理。上游断开时请求失败，面板不会将流量切换到服务器直连。专属路由缺失、被抢占或出站与绑定不符时，受影响的入站停止监听或配置变更被拒绝。独立的「服务器直连」节点仍然可选。不要把它或本地 DIRECT 放进住宅节点的客户端自动切换组。上游服务商实际分配的 IP 仍需单独确认。

RC8 检测到中国大陆 DNS 后立即暂停对应节点，断开已有转发并拒绝新业务。详见[检测、暂停与恢复](STUDIONET-DNS-GUARD.zh-CN.md)。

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
