# StudioNet 订阅协议 v1

## 单链接导入

软路由界面只需一个输入框。示意链接为 `https://panel.example.org/private/studionet/v1/nodes#token=EXAMPLE_ONLY`。示例令牌不可用。

1. 使用 URL 解析器，允许 HTTP 或 HTTPS、无用户信息、无查询字符串、路径以 /studionet/v1/nodes 结束。保留面板基础路径。片段必须完整匹配 `^#token=([A-Z2-7]{52})$`。禁止将整条链接写入日志。
2. 提取令牌，清除 URL 片段。向剩余地址发 GET，设置 `Authorization: Bearer <token>`。HTTPS 严格验证证书，HTTP 明文传输密码和令牌，不得自动降级。禁止重定向和 URL 查询参数传密。响应 JSON 禁止缓存。直接在浏览器打开链接不会附带认证头。旧版双字段配置仍按原方式请求。
3. 在「一键中转 → 订阅管理」核对公网地址。首次创建订阅时自动保存识别到的地址，也可手动修改。点击「创建订阅」，填写可区分来源的名称，按使用者分别复制链接。每个订阅只需在软路由粘贴一次。修改订阅名称不改变链接、端口或连接凭据。

## 订阅与撤权

| 订阅范围 | 创建方式 | 新增节点 |
| --- | --- | --- |
| 全部节点（默认） | 填写名称即可，当前没有节点也可以创建 | 自动包含本账号新建的一键中转节点，包括服务器直连 |
| 指定节点 | 只勾选要分配的节点 | 保持原有范围，需要时编辑补选 |

两种范围都使用独立凭据。切换范围保留订阅地址和来源 ID，继续授权的节点保留原凭据。移除节点会立即断开该订阅在此节点的连接。新增节点在软路由下次同步时出现，通常每 30 分钟同步一次，也可以点击「立即同步」。如果服务器使用端口白名单，记得放行新端口。停用节点不会下发连接凭据。

旧版「全选」只保存了当时勾选的节点，无法区分是否逐项选择。升级后按「指定节点」保留原授权。如需自动纳入新节点，编辑订阅并改为「全部节点」。

例如李明 A 勾选 1、2、3，张三 B 勾选 3、4、5。两人共用 3 的出口，但访问端口、VLESS UUID 和短 ID 或 SS 密码各自独立。面板自动分配 TCP 端口，请在安全组和防火墙放通列表所示端口。住宅流量仍经过指定的原节点，个人入口没有备用直连出口。授权跟随凭据，收到同一份链接的人共享权限。

| 操作 | 立即在服务器生效 | 下次拉取 |
| --- | --- | --- |
| 停用节点 3 | 断开所有人的 3 并拒绝重连 | 保留节点 3，不返回 connection |
| 删除节点 3 | 断开该节点的全部连接并撤销其凭据，同名重建不复用 | 全部订阅移除 3 |
| 停用 B | 断开 B 的全部连接，A 不受影响 | B 返回 401，重新启用后原授权可用 |
| 删除 B | 永久撤销 B 的链接和个人节点凭据 | B 返回 401 |
| 从 B 移除 3 | 只断开 B 的 3，再分配时生成新凭据 | B 的完整快照移除 3 |
| 重置 B 的链接 | B 的旧链接和旧节点凭据失效 | 用新链接更新原来源，并核对新端口 |

授权状态持久化在面板数据库中。服务端在提交时断开连接，不等待 30 分钟同步。软路由请使用 StudioNet 手机管理 v1.0.10 或更新版本。旧版全量来源保留原 server_id。每份新订阅的 server_id 为独立 UUID。同一物理节点的 node_id 不变。永远按 (server_id, node_id) 区分凭据、缓存与设备绑定，包括共用节点。收到 401 清除该来源的连接凭据，保持绑定并阻断设备，禁止自动改用另一个来源。

**升级注意**　旧版全量链接保留原订阅地址和绑定，继续包含新增节点。仅改名时沿用原端口和凭据。更改范围或明确选择转换为独立凭据后，按所选范围同步并启用独立端口和凭据。请核对放行端口并在软路由上立即同步。

旧版全量订阅和节点管理中的单独分享链接、二维码使用原节点凭据。停用或删除旧版订阅能阻止后续拉取，但已经下载的原节点凭据无法按人撤回。编辑或重置链接也无法收回这些凭据。若曾外发，请停用旧节点并重建，再分配新订阅。恢复旧数据库可能恢复此前已撤销的授权。

## 独立 Shadowsocks 节点

每个节点仅有一个入站协议。服务器端新建中转时，入站参数 `inbound` 可选 `vless`（默认）或 `shadowsocks`。节点列表中的 `inbound` 与出站字段 `protocol` 分开。软路由不需要第二个链接。

- StudioNet 手机管理 v1.0.9 起，在订阅 GET 请求中附带 `X-StudioNet-Protocols: vless,ss`。服务器在原授权范围内额外返回独立 SS 节点。旧版不发该头或未声明 `ss`，只收到 VLESS。反向代理须透传此头和 Authorization，并禁用订阅缓存。
- 旧版 VLESS 节点不带顶层 `protocol`。SS 节点始终带顶层 `"protocol":"ss"`。两种节点均保留相同的名称、国家、类型、健康状态、DNS 和绑定字段。仅在启用且 `health=ready` 时发送连接凭据。禁用、暂停和异常时省略整个 `connection`，保留原绑定，禁止自动切换其他出口。
- SS 的 `connection` 包含 `server`、`port`、`protocol="ss"`、`transport="tcp"`、`cipher="aes-128-gcm"`、`password`（26 位大写 Base32，字符为 A–Z 和 2–7）和 `udp=false`。其中 password 只用于 SS 入站。不下发上游代理凭据、UUID、REALITY 参数或 flow。禁止将完整快照、密码和订阅链接写入日志。
- 管理员预览同时展示两种节点，省略所有连接凭据。每次按实际返回的节点计算 revision。旧版插件在仅有 SS 节点时收到完整空数组。

## 实时变更通知（可选，配合手机管理 v1.3.0）

每份订阅只开一个连接。移除原链接的 `#token=...`，保留面板基础路径，再追加 `/events`。HTTP 对应 ws，HTTPS 对应 wss。使用原 Bearer 和与 GET 相同的两个协商头，不需要面板 Cookie、另一个授权或新的端口。明文 ws 与 HTTP 都无法保护令牌，公网建议用 wss 并校验证书。

```http
GET /<面板基础路径>/studionet/v1/nodes/events HTTP/1.1
Authorization: Bearer <订阅令牌>
X-StudioNet-Protocols: vless,ss
X-StudioNet-Features: dynamic-ip-v1
```

- 使用标准 WebSocket 握手。不带查询参数，不将令牌写进地址或日志。若经反向代理，应透传 Upgrade、Connection、Authorization 和上述协商头；空闲超时须大于 60 秒，建议 150 秒。
- 握手成功后的第一帧是 `{"type":"ready","server_id":"<授权UUID>","revision":"<64位小写十六进制>"}`。同一订阅及协商头的 revision 与 GET 完整快照一致。首次连接、重连时没有有效快照或版本不一致就拉取 GET；来源 ID 变化须人工确认。
- 发生影响该订阅的变更后发送 `{"type":"changed","server_id":"<授权UUID>","revision":"<新版本>"}`。短时间多次变化可合并为最新版本。消息仅用于触发原 GET，不含节点、凭据或诊断明细。拉取期间若又收到不同的版本，完成后再对齐一次。
- 停用、删除订阅或重置链接，旧连接收到 `{"type":"revoked","server_id":"<授权UUID>"}` 后关闭；旧令牌失效时握手返回 401。客户端立即阻断该订阅，保留设备绑定，不影响其他订阅。普通断连不等于撤权；429（每份授权最多 16 个连接、单进程最多 256 个）、503 或网络错误时退避重连。旧服务端无此路由时保留原定时和手动同步。
- 服务端每 60 秒发一次 WebSocket Ping，客户端自动 Pong，不发应用层心跳或命令。空闲无数据库轮询，不发起后台线路检测；质量结果到期仅触发本地一次性重算。通知不能续期，仍按原 30 分钟有效期提前拉取，过期仍阻断。
- 通知覆盖本进程处理的已提交变更和已知状态，不监视外部数据库写入或供应商静默换 IP。程序重启后由重新握手和 GET 对齐。

## 软路由展示约定

面板直接下发订阅名称，不再拼接服务器名称。StudioNet 手机管理 v1.0.11 起优先读取顶层 `subscription_name`，缺失时读取 `server_name`，再回退到本地来源名或域名。服务端将这两个字段设为相同的订阅名称，以兼容 v1.0.10。

在订阅列表、节点列表、手机绑定和换线窗口同时展示来源订阅和节点名（`nodes[].name`），例如「香港中转01-李明 → MY-01」和「香港中转01-张三 → MY-01」。按 server_id 去重，按 (server_id, node_id) 绑定。重名不合并，改名只更新显示。新增或删除节点仅影响对应来源。链接片段不包含显示名，刷新快照获取最新名称。

### 节点名称和出口国家自动同步

软路由首次导入和每次定时拉取成功后，用同一个 (server_id, node_id) 更新已有记录的 name、country 和 dns。只修改名称或只修改国家也会改变 revision，即使 connection 完全不变也要更新。保留原手机绑定，同时刷新节点列表、手机分配下拉框及已绑定线路的显示。无需重新粘贴链接。

例如，节点「住宅-01」的 country 从 MY 改成 TH 后，软路由应显示「住宅-01 · 泰国 · TH」。不要从节点名称、服务器位置或检测结果推断国家。server_direct 的国家为空时显示「服务器直连」，历史住宅节点国家为空时标记「待选择」。订阅失败时不要用空值覆盖上次有效数据。

## 首次检测与手动复检（RC8）

health=ready 表示已启用且入站、出站、运行配置满足发布条件，不保证网络可达。首次运行和配置变化后按需检测，保留手动复检。已有相同配置的有效记录时不定时重测。未检测时 exit_ip、checked_at 可以为空，软路由仍应按 server_id 与 node_id 接收线路。住宅节点的 SOCKS5 或 HTTP 上游故障时，连接失败，不切换至服务器直连、本地直连或其他节点。不得因检测历史为空、时间较旧或出口 IP 变化自行切换线路。快照 expires_at 仍用于识别订阅拉取中断，与手动检测时间无关。

## 软路由查看质量及手动换 IP

原订阅链接不变。插件在订阅 GET 请求中额外发送 `X-StudioNet-Features: dynamic-ip-v1`。旧客户端不发送此头，快照不增加字段。支持 IPRoyal 或 ipdunar 会话的住宅节点提供 `dynamic_ip`，仅包含 `can_check`、`can_rotate`、`version`、`lifetime_minutes`、`expires_at`、`quality_result` 和 `quality_expires_at`。普通静态节点、服务器直连、其他服务商和没有可更换会话号的节点没有此字段。旧全量订阅中其他面板账号的节点也不提供此操作。

原版 RC10 不为 ipdunar 下发动态操作能力。服务端升级至 RC11 后，请手动同步一次订阅或等待原定同步。插件只按 `dynamic_ip.can_check` 和 `dynamic_ip.can_rotate` 显示可用操作，未下发时不开放；不判断服务商、不生成会话号。换 IP 只更新所选节点，所有共享该节点的订阅同时受影响。

操作使用订阅 URL 去掉片段后追加 `/ip`，即 `POST /studionet/v1/nodes/ip`，保留面板的随机路径前缀。发送同一订阅的 `Authorization: Bearer …` 和 `Content-Type: application/json`。禁止重定向，URL、日志、浏览器和请求体不得携带订阅令牌。HTTP 传输会暴露令牌，建议使用 HTTPS。反向代理需透传授权和功能请求头并禁用缓存。

| JSON 字段 | 值 |
| --- | --- |
| `server_id` | 当前订阅快照的 server_id |
| `node_id` | 同一快照内该节点的 node_id |
| `action` | `status` 只读最新结果，`check` 实测当前出口，`rotate` 生成新会话并实测后应用 |
| `version` | 最新 dynamic_ip.version，64 位小写十六进制。仅 status 可省略 |

只在用户点击时操作。换 IP 前先取最新状态并确认一次，提醒可能消耗流量、连接短暂中断、新 IP 可能相同，所有共用这个节点的人都会同时切换。每个持有有效链接的人都可以直接请求本订阅中的已启用节点，确认框是客户端提示。不要自动重试。服务器在提交前重新检查授权和版本，停用或撤销授权、移出节点、停用节点或 DNS 暂停均禁止换 IP 和检测。

成功返回 `server_id`、`node_id`、`exit_ip`、`server_time` 和与快照相同的 `dynamic_ip`。用响应时间校准倒计时。时间戳均为 Unix 毫秒，0 表示未提供到期时间。只更新该订阅节点的出口信息，保持凭据、绑定、同步周期和快照有效期不变。其他订阅可手动刷新状态或等待正常同步。

质量字段仅有结论 `quality_result` 和结论到期时间 `quality_expires_at`。结论可为 `passed`（通过）、`failed`（未通过）、`unavailable`（检测失败）、`expired`（已过期）、`unchecked`（未检测）或 `disabled`（已关闭）。结论和会话均有效时才可显示通过。字段缺失或格式异常时不显示通过。插件应忽略并清理旧版缓存中的原始报告，禁止向浏览器转发未知字段或原始错误。请升级至 v1.0.13 或更新版本并同步原订阅。

每次检测或换 IP 结束后均可立即再次操作，包括上次失败的情况。同一节点有检测或换 IP 正在执行时，不重复提交。错误响应仅含 error 代码。401 按原撤权流程处理，403 无操作权限，409 表示节点正在处理其他请求（busy）或确认已失效（stale），先刷新状态再重新确认。502 表示测量失败，503 表示服务暂不可用。超时仅刷新状态核对结果，避免重复换 IP。

## 完整快照

见 [正常](examples/studionet/ok.json)、[停用](examples/studionet/disabled.json)、[清空](examples/studionet/empty.json)。示例均为虚构数据，时间固定。除节点顶层 protocol、connection、resolver_country、paused_at、block_reason 外下列字段必填，不使用 null。

- schema_version 为整数 1，complete 必须为布尔 true。server_id 和 node_id 为 UUID 字符串，用二者联合绑定。revision 为 [subscription_name, nodes] 紧凑 JSON 的 SHA256 十六进制字符串，仅判等。generated_at 和 expires_at 为 UTC RFC3339 字符串，有效期 30 分钟。nodes 为数组，ID 不得重复。
- name、type（residential 或 server_direct）、country（两位大写国家代码）、exit_ip、checked_at、health 均为字符串。未知国家、出口或未测时间用空串。enabled 为管理开关布尔值。仅 enabled 且 health 为 ready 才允许连接。其他状态如 applying、pending、disabled、offline、failed、changed、unknown、stale 均须阻断且无 connection。
- 新建住宅线路必须指定 country，支持 US、ID、GB、VN、TH、MY、PH、ES、MX、DE、FR、IT、BR、JP、SG、AT、BE、NL、PL、PT。直连和未补录的历史线路允许为空。不要通过出口 IP 推断或覆盖 country。已选国家的节点自动使用该国家策略，忽略旧的线路级覆盖设置，未配置时采用 Quad9。修改国家后按最新订阅更新节点 DNS 和缓存。
- 可选的 resolver_country 表示最近一次检测到的 DNS 解析器国家，缺失表示未知。不要用它覆盖 country。公共 DNS 的实际服务地点可能不同。有效的 CN 结果会立即暂停该节点，其他地区不符仅提醒。
- RC8 增加 health=paused、block_reason=dns_cn 和 UTC 时间 paused_at。保持原 node_id 和 enabled，不下发 connection。过期、未知及检测失败不会清除已有暂停标记。其他不可用状态优先于 paused。服务端独立阻断，恢复后软路由要等下一次成功同步才会收到连接。
- dns 为对象，provider 为 quad9、google 或 cloudflare，strict 为布尔值。客户端为每个节点独立建立 DoH 和缓存，分别指定 dns.quad9.net/9.9.9.9、dns.google/8.8.8.8、cloudflare-dns.com/1.1.1.1。使用 HTTPS 443 /dns-query，经同一节点 TCP 连接指定 IP，以域名校验证书，禁止系统解析和其他线路兜底。接管设备 TCP/UDP 53 后转换为 DoH。禁用未接管 IPv6 和 UDP，应用自带加密 DNS 需客户端策略另行限制。服务端无法单独保证手机 DNS。
- connection 对象仅 ready 时必填。server 为公网入口主机名或裸 IP，port 为整数 1–65535。SS 使用上文规定的字段。VLESS 的 uuid、sni、public_key、short_id、protocol、transport、security、flow、fingerprint 均为非空字符串，固定值见示例。udp 为 false。server_direct 仍需连接远端，绝不映射本地 DIRECT。

## 同步约定

当前配套软路由通常在快照到期前 30 秒续订（30 分钟有效期下约 29 分 30 秒），也可手动刷新。拒绝过期、倒序、来源变化和不完整数据。未知版本拒收，v1 允许附加字段。200 验证通过后原子替换该来源，缺失、停用、移出范围或完整空数组均阻断并保留原绑定。来源 ID 变化须人工确认。401（缺失、轮换、停用、撤销或无效令牌，[示例](examples/studionet/revoked.json)）立即阻断。旧版返回 403 https_required 时提示使用 HTTPS。503 [示例](examples/studionet/error.json)、超时、证书错误、解析错误及其他异常保留上次有效配置，告警并以 30 秒至 5 分钟退避，过期阻断。服务器和软路由需校时。
