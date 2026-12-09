# StudioNet · 3x-ui 修改版

基于 [MHSanaei/3x-ui](https://github.com/MHSanaei/3x-ui/tree/88852ef6fada727768176ea6d7a83e796f4d983d) 3.12.0 修改，遵循 [GPL-3.0](LICENSE)。2026-12-09 修改内容包括一键中转、节点管理、出口国家、手动检测和 StudioNet 软路由订阅。此仓库为独立修改版。上游说明保留在 [README.upstream.md](README.upstream.md)，上游安装命令会安装原版。

## 全新安装 RC2

面向 Debian 12 或 Ubuntu 24.04，Linux x86_64 / ARM64，需 root、systemd、curl、ss、可用的 Docker 环境或可安装 Docker 的软件源。先备份并停止旧面板，确认 2053、2096 端口空闲。防火墙保留 SSH，初始禁止外部访问 2053、2096。安装会使用主机网络，创建独立数据库，无旧节点和模拟节点。不会自动卸载旧面板。

在 root shell 运行以下命令，脚本按 CPU 架构下载固定版本镜像包并校验 SHA256。

```sh
curl -fsSL https://raw.githubusercontent.com/Hell0zZ/studionet-3x-ui/v2026.12.09-rc2/quick-install.sh -o /root/studionet-rc2-install.sh && sh /root/studionet-rc2-install.sh
```

初始面板仅监听服务器回环地址。用管理电脑建立 SSH 隧道，在服务器本地读取 /opt/studionet/first-login，切勿公开。配置可信 TLS 证书并更改初始密码后再开放给管理端和软路由。不要使用官方面板自更新覆盖此版本。

- [安装与回退](STUDIONET-DEPLOY.zh-CN.md)
- [软路由订阅接口](STUDIONET-SUBSCRIPTION.zh-CN.md)
- 使用 Dockerfile.studionet 构建。自建镜像包时应更新 quick-install.sh 中的摘要。
