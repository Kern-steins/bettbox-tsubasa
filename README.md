# Bettbox Tsubasa

在 [Bettbox 1.20.7](https://github.com/appshubcc/Bettbox/tree/fcc1df4ec1de218a6ab9f0bda739e683fa289b50) 随附的 Mihomo 中加入原生 Tsubasa 出站。适用于 [tsubasa-tun 310 / 312](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/CHANGELOG.md) 服务端，使用 UDP 外层传输。

## 选择安装包

| 系统 | 设备 | 文件 |
| --- | --- | --- |
| Android | 64 位 ARM 手机和平板、32 位 ARM、x86_64 | `arm64-v8a.apk`、`armeabi-v7a.apk`、`x86_64.apk`，不确定时选 `universal.apk` |
| Windows | Intel / AMD 64 位、ARM64 | `amd64` 或 `arm64` 的 `setup.exe`，x64 轻量版另有 `portable.zip` |
| macOS | Apple 芯片、Intel | `arm64.dmg` 或 `amd64.dmg` |
| Linux | x86_64、ARM64 | x86_64 提供 DEB、RPM、AppImage，ARM64 提供 DEB |

所有版本都支持 Tsubasa。日常使用可选轻量版（文件名不带 `standard`），需要 gVisor、Tailscale 等功能时选 `standard`。Windows 和 Linux 的 x64 默认内核使用 GOAMD64 v3，老处理器或不确定时选 `compatible`（v1）。

Android 优先使用同签名的普通包覆盖升级（`com.appshub.bettbox.tsubasa`）。如果系统提示与现有应用冲突，请保留原应用并备份配置。文件名含 `mobile` 的独立包（`com.appshub.bettbox.tsubasa.mobile`）可与普通包共存，需单独导入配置。两者都可与官方版共存，使用时只启动一个 VPN。

桌面版沿用上游安装标识和服务名，安装前请退出原版并备份配置。Windows 包未做发布者签名，macOS 包未经 Apple 公证。更新请使用本仓库的构建。

## 添加节点

打开应用后任选一种方式。

- 把服务端生成的直连 UDP `tsubasa://` 链接粘贴到节点导入页面，也可以导入 Base64 编码的节点列表。
- 保留原订阅时，下载 [JavaScript 覆写模板](examples/tsubasa-override.js)，在本地填写 `link` 或节点参数。通过 **覆写脚本 → ＋ → 通过文件导入** 保存，再从右上角的设置为订阅选择脚本。已有覆写脚本时，按模板末尾的注释合并。
- 下载 [示例配置](examples/profile.yaml) 到私人目录，修改 `server`、`port`、`password` 和 `tun-addr`，用本地文件导入。不要把修改后的配置、订阅或截图提交到公开仓库。

使用示例配置时选择 `Proxy → Tsubasa`，使用覆写模板时在手选组中选择 `Tsubasa-01`。启动代理后可测试节点延迟。

| 参数 | 行为 |
| --- | --- |
| `type` | `tsubasa` 和 `tsubasa-tun` 进入同一个适配器 |
| `tun-addr` | 客户端隧道内 IPv4 CIDR，默认 `10.9.0.2/24`。可再用逗号追加 IPv6 CIDR。不要与服务端或其他客户端重复 |
| `streams` | 默认启用。服务端支持 `-streams` 时 TCP 使用原生流，否则使用隧道内 TCP。设为 `false` 可强制走 IP 层 |
| `preconnect` | 默认关闭。设为 `true` 后，Android VPN 就绪时可预连接全局或 MATCH 对应的手选节点，也会跟随手动切换。不会遍历订阅或自动测速组。搭配 `streams` 和 `look: quic` 时可让空闲会话休眠，最多保留 5 分钟 |
| `udp` | 默认启用。UDP 走隧道内 IP，服务端访问外网时需要配置好网关、转发和回程路由 |
| `fec` | 默认关闭。示例开启了 FEC，请按服务端设置调整。官方分享链接不携带此开关 |
| `paths`、`tun-mtu` | 默认一条路径，隧道内 MTU 默认 1380 |
| `obfs`、`look`、`sni` | 按官方链接导入。使用 YAML 时，`obfs` 可填 `none` 或 `tls`，`look: quic` 需同时配置 `sni`，不可与 `obfs: tls` 合用 |

用 `-multi` 共享子网时，若分享链接只含 IPv4 网段，导入时会在网段内随机选一个地址，无法判断其他设备是否已占用。多设备建议按设备分配固定地址，使用 `-peers` 时按服务端授权填写。

支持外层 UDP 直连。Android 使用 VPN 套接字保护，桌面端跟随 Mihomo 全局出口网卡和 Linux 路由标记。暂未接入 fake-TCP、`via`、`also`、`dialer-proxy` 或节点级网卡和路由标记。服务端应为 `tsubasa-tun`，300/301 和仅做 UDP 端口转发的 `tsubasa-server` 不适用。

## 排查网页首次访问慢

预连接会提前与服务端握手，单客户端服务请避免多台设备同时启用。预连接不会修改订阅规则、DNS 或浏览器使用的 HTTP 协议。持续浏览时仅新域名慢，可先检查以下计时。

1. 在 **工具箱 → 规则匹配** 输入一个新域名，查看 DNS 解析耗时、触发解析的规则和最终出站。
2. 临时把 **日志等级** 调到 `Info`，重新连接并搜索 `[Tsubasa]`。`session ready` 仅在建立新隧道时出现，`handshake` 是其中的握手时间。`TCP=streams` 表示 TCP 走原生流，`TCP=ip` 表示走隧道内 TCP。
3. 需要进一步排查时选 `Debug`。`destination lookup` 记录适配器内的目标解析，`dial` 记录打开连接的时间，`first-reply` 记录首个写入到首次收到数据的时间。HTTPS 的首次回包通常属于 TLS 握手。排查后恢复原日志等级。其他模块的日志可能包含访问域名或节点信息，请勿直接公开完整日志。

## 使用 GitHub Actions

Fork 本仓库并启用 Actions，在 **Actions → Bettbox Tsubasa → Run workflow** 中选择系统、架构、功能版本和 CPU 版本。全部选 `all` 可一次构建 34 个文件。只需要安卓 ARM64 轻量版时，可直接运行 **Bettbox Android ARM64**。

Android 安装方式默认 `update`，独立包选 `parallel`。文件名中的 `rN` 对应提交沿第一父链的数量，Android 的 `versionCode` 为 `2026122401 + N`。同一提交不同架构和功能版的版本号一致。升级须沿用原签名并保持提交历史连续。

构建成功后登录 GitHub，从运行摘要或 **Artifacts** 直接下载安装包。文件和 `sha256sums.txt` 保留 3 天。本地无需安装编译工具。Mac 任务排队过久时可以切换编译机，目标架构仍由 `arch` 决定。

## 上游项目与许可

- [Bettbox](https://github.com/appshubcc/Bettbox) · [GPL-3.0](https://github.com/appshubcc/Bettbox/blob/main/LICENSE)
- [Tsubasa](https://github.com/AFK-in-RL/tsubasa) · [PolyForm Noncommercial 1.0.0](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/LICENSE)

> Required Notice: Copyright 2026 AFK-in-RL (https://github.com/AFK-in-RL)
