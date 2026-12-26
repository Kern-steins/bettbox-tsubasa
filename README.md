# Bettbox Tsubasa

在 [Bettbox 1.20.7](https://github.com/appshubcc/Bettbox/tree/fcc1df4ec1de218a6ab9f0bda739e683fa289b50) 随附的 Mihomo 中加入原生 Tsubasa 出站。适用于 [tsubasa-tun 310 / 312](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/CHANGELOG.md) 服务端，使用 UDP 外层传输。仅构建 Android ARM64。

本仓库存放增量代码、测试和构建脚本。GitHub Actions 在标准 Ubuntu 运行器上下载固定版本的上游源码，完成测试、打包、签名验证和加密。电脑无需安装 Flutter、JDK、Android SDK 或 NDK。

## 在手机上使用

安装后打开 **Bettbox Tsubasa**，使用以下一种方式导入。

- 把服务端生成的直连 UDP `tsubasa://` 链接粘贴到节点导入页面，也可以导入 Base64 编码的节点列表。
- 下载 [示例配置](examples/profile.yaml) 到私人目录，修改 `server`、`port`、`password` 和 `tun-addr`，用本地文件导入。不要把修改后的配置、订阅或截图提交到公开仓库。

选择 `Proxy → Tsubasa`，打开 VPN，先测试节点延迟，再测试正常浏览和 UDP 应用。不要同时启动另一个 VPN。Android 应用 ID 是 `com.appshub.bettbox.tsubasa`，可以和官方版共存。请用本仓库重新构建更新，应用内的上游更新不含此补丁。

| 参数 | 行为 |
| --- | --- |
| `type` | `tsubasa` 和 `tsubasa-tun` 进入同一个适配器 |
| `tun-addr` | 客户端隧道内 IPv4 CIDR，默认 `10.9.0.2/24`。可再用逗号追加 IPv6 CIDR。不要与服务端或其他客户端重复 |
| `streams` | 默认启用。服务端支持 `-streams` 时 TCP 使用原生流，否则使用隧道内 TCP。设为 `false` 可强制走 IP 层 |
| `udp` | 默认启用。UDP 走隧道内 IP，服务端访问外网时需要配置好网关、转发和回程路由 |
| `fec` | 默认关闭。示例开启了 FEC，请按服务端设置调整。官方分享链接不携带此开关 |
| `paths`、`tun-mtu` | 默认一条路径，隧道内 MTU 默认 1380 |
| `obfs`、`look`、`sni` | 按官方链接导入。使用 YAML 时，`obfs` 可填 `none` 或 `tls`，`look: quic` 需同时配置 `sni`，不可与 `obfs: tls` 合用 |

用 `-multi` 共享子网时，若分享链接只含 IPv4 网段，导入时会在网段内随机选一个地址，无法判断其他设备是否已占用。多设备建议按设备分配固定地址，使用 `-peers` 时按服务端授权填写。

支持外层 UDP 直连。暂未接入 fake-TCP、`via`、`also`、`dialer-proxy`、自定义接口或路由标记。服务端应为 `tsubasa-tun`，300/301 和仅做 UDP 端口转发的 `tsubasa-server` 不适用。

## 使用 GitHub Actions

Fork 本仓库并启用 Actions。首次构建前，在本地运行[初始化脚本](scripts/Initialize-Recipient.ps1)配置接收证书。

在 **Actions → Bettbox Android ARM64 → Run workflow** 启动构建。完成后，在同一台电脑上运行[下载脚本](scripts/Receive-Apk.ps1)获取 APK。

## 上游项目与许可

- [Bettbox](https://github.com/appshubcc/Bettbox) · [GPL-3.0](https://github.com/appshubcc/Bettbox/blob/main/LICENSE)
- [Tsubasa](https://github.com/AFK-in-RL/tsubasa) · [PolyForm Noncommercial 1.0.0](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/LICENSE)

> Required Notice: Copyright 2026 AFK-in-RL (https://github.com/AFK-in-RL)
