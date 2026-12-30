<p align="center">
  <a href="https://github.com/aoeng/AutoClash/releases/tag/v0.4.5%2B13"><img src="docs/design/routing.svg" alt="AutoClash · 默认直连，按规则分配普通代理、游戏和视频下载流量" width="100%"></a>
</p>

<p align="center">
  <strong>日常上网默认直连。哪些应用和网站走代理，由你决定，AutoClash 自动选节点。</strong><br>
  A cross-platform Mihomo proxy client with rule-based routing and automatic node selection.
</p>

<p align="center">
  <a href="https://github.com/aoeng/AutoClash/releases/tag/v0.4.5%2B13"><img alt="下载 0.4.5 Beta 2" src="https://img.shields.io/badge/Beta_2-0.4.5_%2B_13-155fe8?style=flat-square"></a>
  <a href="https://github.com/aoeng/AutoClash/actions/workflows/packages.yml"><img alt="主分支构建" src="https://img.shields.io/github/actions/workflow/status/aoeng/AutoClash/packages.yml?branch=main&amp;label=build&amp;style=flat-square"></a>
  <a href="https://github.com/aoeng/AutoClash/releases"><img alt="GitHub Releases 总下载量" src="https://img.shields.io/github/downloads/aoeng/AutoClash/total?color=555555&amp;style=flat-square"></a>
  <a href="https://github.com/MetaCubeX/mihomo/tree/v1.19.34"><img alt="Mihomo v1.19.34" src="https://img.shields.io/badge/Mihomo-v1.19.34-222222?style=flat-square"></a>
  <a href="LICENSE"><img alt="许可证 GPL-3.0-only" src="https://img.shields.io/badge/license-GPL--3.0--only-555555?style=flat-square"></a>
</p>

<p align="center">
  <strong><a href="https://github.com/aoeng/AutoClash/releases/tag/v0.4.5%2B13">下载 Beta 2</a></strong>　·　<a href="#start">首次连接</a>　·　<a href="#features">功能亮点</a>　·　<a href="https://github.com/aoeng/AutoClash/issues">问题反馈</a>　·　<a href="DISCLAIMER.md">免责声明</a>　·　<a href="README.en.md">English</a>
</p>

## 选择你的设备

**AutoClash 0.4.5+13** · 点击下表直接下载。Android 只需一个 APK，大多数新手机选第一款。

**Windows 升级提示**　安装 Beta 2 后，请在「设置 → Windows TUN 服务」升级至 2.13。保留托盘进程可以加快下次连接。

| 平台 | 下载 | 选择与安装 |
| :--- | :--- | :--- |
| **Windows 11** | [↓ x64 安装包](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-windows-x64.exe) | 系统代理或 TUN，含托盘菜单。[服务安装与升级](docs/15-windows-release.md) |
| **macOS 13+** | [↓ 通用 ZIP](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-macos-universal.zip) | Apple 芯片和 Intel 共用一个包。[双模式设置](docs/17-macos-desktop.md) |
| **Linux** | [↓ x64 压缩包](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-linux-x64.tar.gz) | 需要 systemd、GTK 3 和 TUN。[安装命令](docs/09-linux.md#安装预览包) |
| **Android 7.0+** | [↓ ARM64](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-android-arm64-v8a.apk) · [ARM 32 位](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-android-armeabi-v7a.apk) · [x86_64](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-android-x86_64.apk) | 三个包均已签名。[查看架构说明](docs/10-android.md#安装预览包) |

[发布说明](https://github.com/aoeng/AutoClash/releases/tag/v0.4.5%2B13) · [SHA-256 校验总表](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/SHA256SUMS.txt) · [历史版本](https://github.com/aoeng/AutoClash/releases)

本次为公开测试版。Windows 安装包尚无发布者签名，macOS 使用临时签名、未经 Apple 公证，首次打开可能出现系统提示。请核对来源和校验值，保留系统安全保护。

<details>
<summary>iOS 开发者下载 · 无法直接安装到 iPhone</summary>

[iOS arm64 未签名开发包](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-ios-arm64-unsigned.zip) 包含应用和 Packet Tunnel 扩展，仅供开发验证。使用前需要配置 Apple 开发团队、网络扩展权限和签名。详见 [Apple 平台接入](docs/11-apple.md)。

</details>

<a id="features"></a>

## 先连上，再挑更合适的节点

**不用等整份订阅跑完。** 有可用节点就先接入，剩下的节点在后台继续检测。想用某条线路时，可以在节点页手选，之后随时切回自动。

<p align="center">
  <img src="docs/design/desktop-dark.png" width="74%" alt="AutoClash 深色桌面首页，中央是 TUN 开关，下方可管理订阅">
  <img src="docs/design/narrow-light.png" width="23%" alt="浅色窄屏首页，底部快捷进入节点、订阅和规则">
  <br>
  <sub>同一套黑白界面，深色桌面与浅色窄屏。截图来自 Flutter 界面测试，未连接节点。</sub>
</p>

### 让不同应用各走各的线路

在 Windows 上，你可以让浏览器访问工作站点时走普通代理，游戏使用单独的线路，下载更新时再选带宽更合适的节点。其余流量默认直连。

| 用途 | 自动选点看什么 | 可以怎样调 |
| :--- | :--- | :--- |
| 浏览与办公 | HTTPS 连通性、响应延迟 | 为指定域名或应用添加规则，设置首选地区 |
| 游戏联机 | UDP 可用性、延迟和稳定性 | 给游戏单独选区，开局前手选节点 |
| 视频与下载 | 下载测速结果 | 将下载器与游戏分开，分别选择出口 |

**在 Windows 托盘中**，你可以重测、换节点或切换主题。关闭窗口后可进入轻量模式。遇到反复直连失败的域名，可以先加一条 30 分钟临时规则试试。[托盘与后台运行](docs/14-tray-and-subscriptions.md)

**macOS、Linux 和 Android** 支持普通代理组，可按域名、IP 或网段分流。macOS 能用登录钥匙串保存订阅和规则，Linux 与 Android 的编辑仅在本次应用会话内保留。[各平台功能范围](docs/12-portable-engine.md)

<a id="start"></a>

## 首次连接

1. **添加订阅**　打开「订阅」，粘贴可信的 HTTPS 订阅链接。客户端会自动准备节点。项目不提供节点服务，内置公开来源默认关闭。
2. **选择模式**　Windows 和 macOS 可用系统代理或 TUN。只需浏览器等遵循系统代理的应用生效时，先试系统代理。游戏或其他 UDP 应用可选 TUN。Windows 首次使用 TUN 需安装服务，Mac 两种模式首次连接都要管理员授权。
3. **试一条规则**　在「规则」添加想通过代理访问的域名，回到首页打开开关，按系统提示授权。点击「当前节点」查看候选，再访问刚添加的网站。

> [!IMPORTANT]
> **没有可用节点时，对应流量会直连。** 开启 TUN 后仍按规则选择出口，未命中规则的流量默认直连。需要断线时阻断全部流量的用户请留意这一点。[隐私与使用风险](DISCLAIMER.md)

<details>
<summary><strong>升级、迁移与退出</strong></summary>

- **Android** 从 0.4.3+11 起支持「设置 → 软件更新」。开启「接收预览版」后可发现 Beta，客户端按设备架构下载并校验 APK，安装前由你确认。[更新说明](docs/10-android.md#软件更新)
- **Windows** 可在「设置 → 备份与更新」导出加密备份。自动更新只接收正式版，本次 Beta 需手动安装。关闭窗口后连接可以继续运行，彻底退出请右键托盘图标选择「退出 AutoClash」。
- **macOS** 关闭窗口后可在菜单栏断开或退出。更新前请退出应用。**Linux** 更新前请查看[服务安装说明](docs/09-linux.md)。

</details>

<details>
<summary><strong>开发与构建 · Flutter / Dart / Go / Mihomo</strong></summary>

[Flutter 客户端](apps/client) · [Go 引擎与服务](apps/desktop) · [项目结构](docs/05-project-structure.md) · [技术决策](docs/adr/README.md) · [云端构建](docs/16-cloud-release.md)

Windows 配套 Mihomo `v1.19.34` 和 Wintun `0.14.1`。客户端只读取订阅中允许的节点字段，不执行订阅提供的脚本或路由设置。[公开来源目录](data/sources/catalog.json)随版本发布。

Windows 构建需要 PowerShell 7、Flutter、Go 和 Visual Studio 桌面 C++ 工具链。版本见[构建工作流](.github/workflows/packages.yml)和 [go.mod](apps/desktop/go.mod)。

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

</details>

---

[反馈 Beta 使用体验](https://github.com/aoeng/AutoClash/issues/new) 时，请写明系统、架构、客户端版本、连接模式与复现步骤。请先移除订阅地址、凭证、个人配置及目标域名。

## 开源许可证

除另有注明外，AutoClash 的原创代码采用 [GNU 通用公共许可证第 3 版](LICENSE)（仅限此版本，`GPL-3.0-only`）。

第三方组件和规则数据保留各自的许可证。该许可不授予第三方订阅或节点的使用权。详见[免责声明](DISCLAIMER.md#版本许可与责任)。

## 友情链接

- [LINUX DO](https://linux.do/) · 新的理想型社区
