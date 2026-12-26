# Bettbox Tsubasa

在 [Bettbox 1.20.7](https://github.com/appshubcc/Bettbox/tree/fcc1df4ec1de218a6ab9f0bda739e683fa289b50) 随附的 Mihomo 中加入原生 Tsubasa 出站。适用于 [tsubasa-tun 310 / 312](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/CHANGELOG.md) 服务端，使用 UDP 外层传输。仅构建 Android ARM64。

本仓库存放增量代码、测试和构建脚本。GitHub Actions 在标准 Ubuntu 运行器上检出固定提交、应用补丁、测试、打包并加密。构建前需要在仓库变量 `APK_RECIPIENT` 设置接收者公开证书的 Base64，私钥始终留在本机。运行 **Actions → Bettbox Android ARM64 → Run workflow**。只上传加密的 APK 和校验值，保留三天。

在手机上导入 [示例配置](examples/profile.yaml) 的私人副本或粘贴 `tsubasa://` 节点。服务端地址、密码和隧道内地址请按实际情况填写。不要把节点、私钥或订阅地址提交到公开仓库。

上游 [Bettbox](https://github.com/appshubcc/Bettbox/blob/main/LICENSE) 使用 GPL-3.0，[Tsubasa](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/LICENSE) 使用 PolyForm Noncommercial 1.0.0。本项目用于个人非商业构建，不提供公开的预编译客户端。再分发前请自行核对所有依赖的授权。

Tsubasa 的 [NOTICE](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/NOTICE) 要求保留以下声明。

> Required Notice: Copyright 2026 AFK-in-RL (https://github.com/AFK-in-RL)
