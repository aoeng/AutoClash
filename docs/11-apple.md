# macOS 和 iOS 的 Packet Tunnel 接入

本文针对 Apple 扩展版。通过 GitHub 获取系统代理和 TUN 双模式客户端，请使用 [macOS 独立桌面版](17-macos-desktop.md)。

阶段 7A 和 7D 共用 Swift 宿主和 Go 数据包引擎。macOS 在 GitHub Actions 上构建包含 Intel x86_64 与 Apple arm64 的通用应用。未链接引擎的版本会拒绝启用 VPN。Apple 签名、系统授权、实际路由和真机联网仍待验证。 [总开发计划](06-development-plan.md) · [平台技术边界](02-architecture.md)

## Mac 客户端

- 菜单栏显示当前连接状态，可以连接、断开、打开节点或显示主窗口。点窗口关闭按钮收起窗口，菜单中的「退出客户端」会等待设置写入。VPN 由系统扩展会话管理，需要停止转发时先点「断开」。
- [主程序](../apps/client/macos/Runner/MacDesktop.swift) 在当前用户钥匙串中保存主题、公开来源的启用 ID、手动 HTTPS 订阅、规则、静默启动和自动连接选项。默认不启用公开来源。钥匙串读取失败时保留原记录，本次修改仅在当前会话有效。
- macOS 13 及以上通过 [SMAppService](https://developer.apple.com/documentation/servicemanagement/smappservice) 管理登录项，系统可能要求用户在设置中批准。静默启动与登录项相互独立。启动时先查询扩展，只有用户主动开启自动连接且系统明确返回已停止才尝试连接。
- 在设置中确认「移除 VPN 配置」会关闭启动时自动连接，请求停用并移除当前应用的 VPN 配置。主题、订阅、规则保留，下次连接需要再次授权。

## GitHub 云端验证

进入 [macOS universal](https://github.com/aoeng/AutoClash/actions/workflows/macos.yml)，选择分支后手动运行。此流程独立于 iOS，无需在 Windows 上构建或调整代理。

1. 分别在两种 CPU 的 macOS 上核对原生架构，执行 Go 引擎测试和静态检查。使用 Unix 数据报套接字传递 IPv4 和 IPv6 查询，验证规则替换、两次启停和句柄释放。
2. 在 Mac 上执行 Flutter 分析、界面和控制器测试。测试替身模拟系统命令和钥匙串，覆盖设置恢复、连接开关、节点入口、启动选项及撤销确认。
3. 构建双架构引擎，用 [Swift 集成测试](../scripts/ci-macos-tunnel.swift) 驱动数据包适配器。测试包含配置校验、休眠和唤醒回调及 DNS 应答，使用合成流量，不修改系统路由。
4. Xcode 构建包含扩展的应用。[检查脚本](../scripts/verify-macos.sh) 核对主程序、Flutter、Dart、扩展和引擎的双架构切片、版本及扩展标识。云端对临时副本做本机临时签名并检查窗口。候选文件仍未签名，保留 14 天，仅供开发检查。

云端测试不代表 Apple 授权通过。签名设备还需验证实际钥匙串访问、系统登录项、用户拒绝和撤销、系统休眠、物理网络切换、真实的 IPv4/IPv6、DNS 与停用后恢复。

## 系统配置和生命周期

两个 Xcode 工程共用 `apps/client/ios/AppleVPN` 下的 Swift 代码。Runner 只编译 `VPNHost.swift` 和 `TunnelWire.swift`。独立的 `PacketTunnel.appex` 编译 `PacketTunnelProvider.swift` 和 `TunnelWire.swift`，随 Runner 嵌入，扩展内不启动 Flutter。macOS 使用 App Extension 形式，面向 Mac App Store 的签名路径。Developer ID 独立分发所需的 System Extension 另行评估。

| 项目 | 当前约定 |
| --- | --- |
| 最低系统 | iOS 15、macOS 13，Mac 最低版本与 [Go 1.27](https://go.dev/doc/go1.27#darwin) 一致 |
| 主程序和扩展 | `dev.autoclash.autoclash`、`dev.autoclash.autoclash.PacketTunnel` |
| App Group | `group.dev.autoclash.autoclash`，两个进程启动前检查共享容器可访问性 |
| Network Extension | 主程序与扩展声明 `packet-tunnel-provider`，macOS 开启沙箱和扩展出站网络能力 |
| 会话 | 显式启动时创建 UUID，订阅与规则经系统启动参数传入。系统配置只存扩展标识、展示名和启用选项。关闭按需启动，缺少本次参数的启动请求返回失败 |

在 Apple Developer 团队中为主程序和扩展分别配置 App ID、Network Extensions 和共同的 App Group，并为两个目标选择同一签名团队。更改 Bundle ID 时同步调整两个工程、macOS 的 `Runner/Configs/AppInfo.xcconfig` 及两端所有相关 entitlements。共享容器当前只用于能力检查，订阅与规则通过会话参数传递。

## Flutter 控制协议

`autoclash/vpn` 使用 `command` 和 `status` 两个方法。`command` 参数为 UTF-8 JSON 字符串，`status` 无参数。两者都返回 Windows 状态格式的 JSON 字符串。消息在应用层限制为 1 MiB，系统实际可承载的大小待真机确认。状态轮询读取系统配置并核对 `providerBundleIdentifier`，只管理本应用的隧道。

| 指令 | 行为 |
| --- | --- |
| `start` | 检查引擎和共享容器，调用 `NETunnelProviderManager.saveToPreferences` 请求系统授权，重新加载后开始会话并返回 `connecting` |
| `status` | 系统连接成功后，通过 `sendProviderMessage` 询问扩展。仅当扩展确认 `tunnel=true` 时返回 `running` 或 `direct`。扩展超时或响应无效会请求停用并返回 `failed` |
| `stop` | 取消正在授权的启用请求，停用现有连接并保留系统配置。关闭期间继续轮询至 `stopped` |
| `revoke` | 停用并从系统偏好移除本应用的配置。下次启用重新申请授权 |
| `rules`、`select`、`auto`、`initialize`、`cancel`、`clear_failures` | 转发给已连接的扩展，要求引擎返回当前脱敏状态。未连接时单独初始化仍待接入 |

## 构建数据包引擎

在已配置 Xcode、Go、gomobile、gobind 和 Python 3 的 macOS 上，从仓库根目录执行以下命令。若还未生成 Flutter 平台配置，先在 `apps/client` 执行 `flutter pub get`。

```sh
# 只构建 macOS 双架构，省略 macos 参数则同时生成 iOS 和模拟器切片
bash apps/client/ios/AppleVPN/build-engine.sh macos
```

脚本对 `apps/desktop/mobile` 执行 `gomobile bind`，在 `apps/client/ios/AppleVPN` 下生成 `Mobile.xcframework` 和 `Engine.generated.xcconfig`，按 Xcode 目标 SDK 选择 iOS、iOS 模拟器或 macOS 对应的架构。仅 PacketTunnel 目标启用 `AUTOCLASH_PACKET_ENGINE` 并链接静态框架。Runner 读取已嵌入扩展的 `AutoClashEngine` 标志决定是否可发起系统授权。生成的二进制和本地配置均已由 Git 忽略。

## 数据包引擎接口

两端的 `AutoClashPacketEngine` 使用 `socketpair(AF_UNIX, SOCK_DGRAM)` 传递 IP 数据报。每个数据报以大端序 32 位地址族开头，Darwin IPv4 为 2、IPv6 为 30。Go 的 `Start` 在返回前复制传入的描述符，Swift 关闭借出的原始描述符，另一端由扩展的读取源负责关闭。Apple 端 `Protector` 传 `nil`。`sing-tun` 配置应关闭 `recvmsgx` 和 `sendmsgx`，避免在 Unix 数据报套接字上请求 utun 专用选项。系统路由和 DNS 由 `NEPacketTunnelProvider` 管理。

MTU 1500，IPv4 地址 `172.19.0.1/30`，DNS `172.19.0.2`，IPv6 地址 `fdfe:dcba:9876::1/126`。两种协议均使用默认路由。Go 引擎需使用匹配的地址和 MTU，劫持虚拟 DNS 地址，禁用自动路由及依赖真实 utun 接口名的操作。

1. `start` 接受完整启动命令和 UUID，校验来源、规则与节点字段，准备内存驱动的 IPv4/IPv6 转发并返回 `NEPacketTunnelNetworkSettings`。设置包含隧道地址、路由例外、DNS 和 MTU。未准备好接收 IP 包时抛出错误。扩展请求系统应用设置，成功后开始单批读取，启动超时为 20 秒。
2. `receive` 接收 `NEPacket` 批次，适配器保留 IPv4/IPv6 协议族。Go 引擎执行直接连接或选组转发，回包经 `output` 交还 `packetFlow`。发送缓冲区满时暂停下一批读取，当前批次发完后恢复。引擎致命错误调用 `failed` 终止本次隧道。
3. `command` 接收脱敏控制协议中的请求，按当前会话处理，返回完整的脱敏状态。网络探测、订阅刷新和耗时的连接工作在引擎工作线程执行。扩展消息超时为 5 秒。
4. `networkChanged` 在物理网络可用且稳定 300 毫秒后重启 Go 引擎并应用当前规则，旧连接需要重连。`setSleeping` 暂停网络重建和状态轮询，唤醒后处理待重建请求。`stop` 释放连接、计时器和敏感数据。扩展丢弃会话结束后到达的回包。

绑定实现和离线验证范围见[跨平台接入记录](12-portable-engine.md)。构建前在 `apps/desktop/mobile` 运行 `go list -m golang.org/x/mobile`，用相同版本安装 gomobile 和 gobind。

## 集中验收

在 macOS 主机上用 Xcode 分别打开 `apps/client/macos/Runner.xcworkspace` 和 `apps/client/ios/Runner.xcworkspace`。核对 Release 与 Debug 归档中的扩展路径、签名、版本号和 App Group。验收记录包括设备及系统版本、签名渠道、引擎版本、实际结果和脱敏失败信息。

- 缺少引擎、授权拒绝、授权期间点击关闭、重复启停、系统撤销、应用重启后重新查询状态、扩展异常退出和停用恢复。
- 实测 IPv4/IPv6、DNS、默认直连、名单命中、未命中、无节点直连、TCP/UDP、手动选组、订阅失效和出站回环保护。
- macOS 休眠唤醒及多网卡切换，iOS 真机切换 Wi-Fi 和蜂窝网络、应用挂起、锁屏与内存压力。验证网络切换时丢弃旧测量并正确回落。
- 核实 App Store 上架资质、隐私声明、依赖许可证和各渠道适用范围。 [Apple Packet Tunnel](https://developer.apple.com/documentation/networkextension/nepackettunnelprovider) · [Apple VPN 配置管理](https://developer.apple.com/documentation/networkextension/netunnelprovidermanager)
