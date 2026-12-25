<p align="center">
  <img src="apps/client/assets/autoclash.png" width="96" height="96" alt="AutoClash">
</p>
<h1 align="center">AutoClash</h1>
<p align="center">默认直连，按规则为浏览、游戏和下载选择出口。</p>
<p align="center">
  <a href="https://github.com/aoeng/AutoClash/actions/workflows/packages.yml"><img src="https://github.com/aoeng/AutoClash/actions/workflows/packages.yml/badge.svg?branch=main" alt="桌面构建"></a>
</p>
<p align="center">
  <a href="https://github.com/aoeng/AutoClash/releases">下载与版本记录</a> ·
  <a href="docs/14-tray-and-subscriptions.md">使用指南</a> ·
  <a href="DISCLAIMER.md">免责声明</a> ·
  <a href="https://github.com/aoeng/AutoClash/issues">反馈问题</a>
</p>

AutoClash 是一个以 Windows 为主的跨平台代理客户端。你可以让日常流量直连，只把指定应用或域名交给选定的节点组。Windows 支持 TUN 和系统代理两种模式，黑白界面与托盘菜单可切换深浅主题。

> [!IMPORTANT]
> **当某组没有可用节点时，该组流量会直连。** 如果你的网络要求断开代理后阻断流量，请勿依赖 AutoClash 实现这一要求。项目不运营节点，公开来源默认关闭。使用前请阅读[免责声明](DISCLAIMER.md)。

## 在 Windows 上开始

1. 在 [Releases](https://github.com/aoeng/AutoClash/releases) 选择版本，下载 `windows-x64.exe` 结尾的安装包与对应的 `.sha256`。标有 **Pre-release** 的版本供手动试用。请先核对发布说明、签名状态和文件摘要。
2. 安装并打开客户端。选择 TUN 时，在「设置 → Windows TUN 服务」安装或升级服务，按系统提示授权。也可以改用系统代理，只有遵循系统代理设置的应用会生效。
3. 在「订阅」添加可信的 HTTPS 订阅，或主动启用已了解的公开来源。首次打开会自动准备已有配置，添加来源后自动测速。
4. 点击首页开关，在「当前节点」查看候选或手选节点。进入「规则」指定哪些流量走代理。仅开启 TUN 不会让全部流量都经过代理。

关闭窗口后连接可在托盘继续运行。需要断开并结束程序时，右键托盘图标选择「退出 AutoClash」。升级、换机或卸载前请查看[服务与设置迁移说明](docs/15-windows-release.md)。

## 在 Android 和 Linux 上开始

在 [Releases](https://github.com/aoeng/AutoClash/releases) 下载已签名的 APK 或 Linux x64 压缩包，核对同名 SHA-256 文件。Android 只需下载一个 APK。常见 64 位 ARM 手机选 `arm64-v8a`，32 位 ARM 系统选 `armeabi-v7a`，x86-64 设备或模拟器选 `x86_64`。[Android 安装说明](docs/10-android.md) · [Linux 服务安装与启动](docs/09-linux.md)

两端支持普通代理组、首个可用节点快速接入、后台测速和手选节点。节点页可搜索名称和地区、筛选 100 ms 以内的候选。尚未接入 Windows 的多组分流和跨重启配置恢复。

## Windows 日常使用

| 想做什么 | 从哪里操作 |
| --- | --- |
| 尽快连上 | 启用时优先复用当前网络的有效缓存。先筛延迟，后台继续验证节点能力并调整选择 |
| 给不同流量选出口 | 在设置中分别指定普通、游戏和视频下载组的地区偏好。在节点页搜索、收藏、排除或手选节点 |
| 临时处理打不开的网站 | 查看首页的重复直连失败建议，自行决定添加 30 分钟临时规则或长期规则 |
| 减少前台打扰 | 在「设置 → 启动」分别控制开机启动、静默启动和启动时自动连接 |
| 换机或检查版本 | 在「设置 → 备份与更新」导出加密备份、检查更新或开启自动更新 |

## 版本更新

[GitHub Actions](https://github.com/aoeng/AutoClash/actions/workflows/packages.yml) 构建桌面和 Android 候选包。[GitHub Releases](https://github.com/aoeng/AutoClash/releases) 提供手动下载。Windows 更新通道仅接收正式版，预览版不会推送到此通道。

**Android** 从 0.4.3+11 起，在「设置 → 软件更新」检查更新。旧版需先手动覆盖安装一次。开启「自动更新」后，客户端会按系统支持的 CPU 架构下载并校验 APK，安装由你确认。默认只检查正式版，试用后续预览版需另开「接收预览版」。[更新说明](docs/10-android.md#软件更新)

**Windows** 首次使用旧版或未内置更新通道的版本时，需手动安装一次带通道的安装包。开启自动更新后，客户端在启动时和每隔 24 小时检查更新。通过清单签名、有效期、构建号、大小与 SHA-256 校验后，才会在你明确退出并释放连接时安装。清单签名和 Windows 安装包的发布者签名分别验证。

## 平台进度

| 平台 | 当前范围 |
| --- | --- |
| [Windows 11 x64](docs/07-windows-system-proxy.md) | 主要开发平台，支持 TUN 服务、系统代理、三组分流和托盘。预览版仍需真机安装与网络恢复验收 |
| [Linux x64](docs/09-linux.md) | 自 0.4.1+9 起包含 Mihomo 和服务安装脚本，需 systemd、GTK 3 和 TUN |
| [Android](docs/10-android.md) | Android 7.0 起，支持 VPN 授权和分架构更新，真机验收待完成 |
| [macOS 13+](docs/17-macos-desktop.md) | Intel 和 Apple 芯片通用。默认系统代理，可切换全流量 TUN。首次连接需要管理员授权。[独立桌面版](https://github.com/aoeng/AutoClash/actions/workflows/macos-free.yml) 使用本机临时签名，未公证 |
| [iOS](docs/11-apple.md) | 已接入平台宿主，签名、系统授权和真机验收待完成 |

## 开发与构建

界面使用 [Flutter / Dart](apps/client)，连接与选点逻辑使用 [Go](apps/desktop)。Windows 运行包配套 Mihomo `v1.19.34` 和 Wintun `0.14.1`。内置的[公开来源目录](data/sources/catalog.json)随版本更新，客户端不搜索 GitHub，不执行订阅提供的脚本或路由设置。

工具链版本见[构建工作流](.github/workflows/packages.yml)和 [go.mod](apps/desktop/go.mod)。Windows 打包需要 PowerShell 7、Flutter、Go 和 Visual Studio 桌面 C++ 工具链。

```powershell
go -C apps/desktop test ./...
go -C apps/desktop vet ./...
Push-Location apps/client
flutter pub get --enforce-lockfile
flutter analyze
flutter test
Pop-Location
pwsh -File ./scripts/build-windows.ps1 -Installer
```

安装包输出到 `artifacts/windows/installer`。自行构建默认不接入官方更新通道。

[项目结构](docs/05-project-structure.md) · [界面设计稿](docs/design/02-monochrome.md) · [架构决策](docs/adr/README.md) · [云端构建与发布](docs/16-cloud-release.md)

反馈问题时请注明版本、系统和复现步骤，先移除订阅链接、凭证、个人配置和目标域名。
