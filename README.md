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

在自己有管理权限的仓库中运行。[公开仓库的标准运行器计算时间免费](https://docs.github.com/en/billing/concepts/product-billing/github-actions)。[公开仓库产物可被有读取权限的登录用户下载](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/download-workflow-artifacts)，所以只上传加密的 APK 和 SHA-256 校验值，保留三天。工作流没有发布 Release 的步骤。

以下命令在仓库根目录的 PowerShell 中运行，需要 GitHub CLI 和 OpenSSL 3。已经配置过接收证书的仓库跳过第 1 步。

1. 首次配置时，使用 `gh auth login` 登录自己的账号，再运行以下脚本。它只上传公开证书的 Base64 到仓库变量 `APK_RECIPIENT`。请私下备份 `.local/recipient.key` 和 `.local/recipient.pem`，不要提交或共享这两个文件。丢失私钥后，新密钥无法解密旧产物。

   ```powershell
   .\scripts\Initialize-Recipient.ps1
   ```

2. 在 **Actions → Bettbox Android ARM64 → Run workflow** 启动，或用下面的命令。运行器会检查 APK 签名、包名、CPU 架构，以及 `libmeta.so` 中的 Tsubasa 模块版本。

   ```powershell
   gh workflow run android.yml --ref main
   gh run list --workflow android.yml
   ```

3. 等到成功后，运行下面的脚本，下载、解密并校验最近一次成功构建。也可通过 `-RunId` 指定运行编号。安装文件位于 `dist/<运行编号>/Bettbox-Tsubasa-arm64.apk`。

   ```powershell
   .\scripts\Receive-Apk.ps1
   ```

APK 的 Android 签名与下载解密密钥相互独立。工作流使用 Bettbox 未配置发布密钥时的默认调试签名。新运行器可能生成不同的签名，无法覆盖安装时请先导出配置，再卸载旧的自用版。

## 修改和验证内核

[注册脚本](scripts/apply.py) 修改两个 Go 模块、Mihomo 代理注册、Bettbox 节点导入和安卓包标识。实际实现见 [出站适配器](overlay/core/Clash.Meta/adapter/outbound/tsubasa.go) 与 [链接转换](overlay/core/Clash.Meta/common/convert/tsubasa.go)。外层使用官方 Go 库，连接走 Bettbox 的套接字保护钩子。隧道内复用 Mihomo 的用户态 IP 栈，无需第二个系统 TUN 或本地 SOCKS 进程。

只需在本地验证 Go 层时，可以用 Python 3.10+ 和 Go 1.27.5 在一份全新的上游检出上执行以下命令。脚本发现源码位置不符或补丁已应用时会退出。

```powershell
git clone https://github.com/appshubcc/Bettbox.git Bettbox
git -C Bettbox checkout --detach fcc1df4ec1de218a6ab9f0bda739e683fa289b50
python scripts/apply.py Bettbox
Set-Location Bettbox/core
go mod tidy
go mod verify
go test -count=1 -run '^TestTsubasa' '-tags=no_easytier,no_tailscale,no_zerotier,no_fake_tcp,no_naive,with_low_memory,cmfa' github.com/metacubex/mihomo/adapter/outbound github.com/metacubex/mihomo/common/convert core/profile
```

测试使用本机回环和用户态 IP 栈，覆盖握手、TCP 两种模式、UDP 回包、套接字钩子、连接回收、分享链接和示例配置解析。真实 Android VPN、网络切换和服务端路由仍需在设备上验证。

## 上游许可

上游 [Bettbox](https://github.com/appshubcc/Bettbox/blob/main/LICENSE) 使用 GPL-3.0，[Tsubasa](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/LICENSE) 使用 PolyForm Noncommercial 1.0.0。本项目用于个人非商业构建，不提供公开的预编译客户端。再分发前请自行核对所有依赖的授权。

Tsubasa 的 [NOTICE](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/NOTICE) 要求保留以下声明。

> Required Notice: Copyright 2026 AFK-in-RL (https://github.com/AFK-in-RL)
