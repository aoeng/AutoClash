# macOS 独立桌面版

[GitHub Actions](https://github.com/aoeng/AutoClash/actions/workflows/macos-free.yml) 生成一个适用于 Intel x86_64 与 Apple 芯片 arm64 的通用包，最低 macOS 13。它使用本机临时签名，开发和使用都不依赖付费的 Apple 开发者账号。安装时可能出现系统安全提示，当前没有 Developer ID 签名或 Apple 公证。请核对包的来源和校验值，不要关闭系统安全保护。

## 使用

1. 在 [Releases](https://github.com/aoeng/AutoClash/releases) 下载文件名以 `macos-universal.zip` 结尾的压缩包和对应的校验文件。核对 SHA-256 后解压，将 `AutoClash.app` 放入应用程序文件夹。首次使用先退出其他代理及 VPN。客户端不会关掉其他代理来腾出网络。
2. 选择要使用的订阅。公开来源默认关闭，无可用节点时规则回退到直连。
3. 在设置中选择连接模式。默认系统代理使用仅监听回环地址的 HTTP、HTTPS 和 SOCKS 代理，遵循系统代理设置的应用会使用它。开启「全流量 TUN」后使用虚拟网卡接管 IP 流量，支持 UDP 和 DNS。两种模式都按规则分流，接管不表示所有连接都会经过代理节点。
4. 首次连接时通过 macOS 系统对话框授权修改网络配置。两种模式都需要管理权限，客户端不读取管理员密码。助手可在应用会话中复用，长时间闲置或重新启动后可能再次请求授权。先断开再切换模式。
5. 关闭窗口仅收起界面，通过菜单栏可随时断开。退出应用会关闭网络会话。订阅和规则由登录钥匙串保存，读取失败时仅在当前会话使用修改。登录启动、静默启动和自动连接需用户主动启用。

## 权限与恢复

- [Flutter 与 Swift 桥接](../apps/client/macos/Runner/EnginePipe.swift) 使用子进程的输入输出管道。配置不进入命令行，控制接口不对外监听。普通用户身份的 [Go 引擎](../apps/desktop/mobile/cmd/autoclash-mac/main_darwin.go) 管理订阅、测速、规则和节点切换。
- [网络助手](../apps/client/macos/NetworkHelper/main.m) 只接受固定操作和回环端口，不能执行调用方指定的脚本。授权时复制到受保护的临时目录并核对构建时固定的 SHA-256，双方通过本机 Unix 套接字核验对方身份。助手不接收订阅、节点或控制凭据，不安装常驻启动项。
- 助手检查当前主网络和代理冲突，持有互斥锁。系统代理在监听和配置都确认后才显示已开启。TUN 的文件描述符通过本机套接字传给普通用户引擎，出站套接字绑定物理接口。引擎确认后再添加指向本次虚拟网卡的路由，保留原默认路由。
- 系统代理和 DNS 的变更限于网络动态存储，恢复时仅撤销仍与本会话写入值匹配的内容。正常断开、管道断开或助手心跳超时会触发清理。接口变化时废弃原测量并尝试重新连接。助手被强制终止或系统网络管理器并发改写设置的情况仍需实机验证。

## 云端验收

[Mac desktop 工作流](../.github/workflows/macos-free.yml) 支持手动运行。两种原生 CPU 分别编译助手并运行 [系统网络测试](../apps/desktop/mobile/cmd/autoclash-mac/main_darwin_test.go)。只在一次性的 GitHub 托管机器中使用预授权的 sudo，验证临时系统代理、HTTP 转发、utun、DNS 和断开后的恢复。Flutter 测试模拟平台接口，验证模式锁定、记忆和状态展示。[打包流程](../scripts/package-macos-desktop.sh) 核对五个二进制文件的双架构切片、临时签名和助手摘要，启动应用并检查窗口。

云端先在原网络解析 GitHub 的 IPv4 地址。在启用前、启用后与断开恢复后分别进行 HTTPS 请求并验证证书。启用期间检查目标路由使用 utun，断开后检查目标路由恢复到原接口。这个测试隔离了上游 DNS 和第三方代理节点的影响。

手动验收还需覆盖真实管理员对话框、拒绝与取消、钥匙串提示、睡眠唤醒、Wi-Fi 切换、第三方 VPN 共存、真实订阅、游戏 UDP 及长时间连接。双模式独立包不包含 `PacketTunnel.appex`。保留的 [Apple 扩展版](11-apple.md) 有独立的构建与签名要求。
