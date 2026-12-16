# IPv4 网络分类

使用 [OpenASN](https://github.com/openasn/openasn) 2026-07-04 发布的 openasn.csv.gz。原始数据及授权说明见 ATTRIBUTION.md。程序只保留 IPv4 区间、ASN 及分类，离线查询，不会在启动或定时任务中下载数据。

更新时从同一发行版下载 openasn.csv.gz 和 ATTRIBUTION.md，核对发行版校验值，更新 generate.py 中固定的 SHA-256、归属声明和界面日期，然后运行以下命令。

```sh
python3 internal/netclass/generate.py /path/to/openasn.csv.gz
go test ./internal/netclass
```

列表使用上次检测的地址和本地分类。IPRoyal 手动检测还会核对 IP2Location 返回的 ASN 及可用的 DCH 标记。分类库有时效性，ISP 只表示运营商网段，不证明属于家庭用户。换会话确认会重新检测，地址变化或未通过初筛均不写入。保存后动态地址仍有可能变化。
