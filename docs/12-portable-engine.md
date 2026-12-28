# 跨平台接入记录

[开发计划](06-development-plan.md) · [Linux](09-linux.md) · [Android](10-android.md) · [macOS 与 iOS](11-apple.md)

## 当前可用范围

Flutter 正式入口只读取平台返回的状态。Linux 通过同目录助手与服务交换逐行 JSON。Android、macOS 和 iOS 通过 `autoclash/vpn` 发送命令，启动时查询现有会话，连接期间每 1.5 秒轮询。只有 `running` 或 `direct` 且 `tunnel=true` 才显示 VPN 已开启。[macOS 独立桌面版](17-macos-desktop.md) 在系统代理模式下要求 `system_proxy=true` 且 `tunnel=false`。授权、服务或引擎异常时显示失败，仍需通过系统确认网络状态。

| 操作 | Linux | Android、macOS、iOS |
| --- | --- | --- |
| 开启 | 归集订阅后先建立直连隧道，后台测速 | 原生宿主授权后先建立直连隧道，后台导入和测速 |
| 分流 | 普通代理组的域名、IP、网段 | 同左，更新规则时保留数据接口和节点选择 |
| 节点 | 节点页可搜索、筛选低延迟和手选节点，可恢复自动 | 同左 |
| 重新测速 | 开启后可重新获取订阅并测速，清单未变时跳过引擎配置重载 | 开启后可重新获取订阅并测速，原出口在检测期间继续工作 |
| 关闭 | 停用或助手退出后释放会话 | 系统撤销、通知停止或界面关闭后由宿主释放隧道 |
| 网络改变 | 服务检测网络身份变化并停止原会话 | 宿主重建引擎，新会话使用独立的网络标识、测速历史和轮次 |

同一连接内最多并发请求 8 个来源，每个来源独立限时 60 秒。每份结果返回时更新已获取的列表。下载失败时保留本次会话内该来源上次成功的结果。按指纹合并后最多展示 4,096 个不同节点。排队、检测中和失败的节点可查看，通过验证的节点才进入选点组。分页刷新先保留已浏览的内容，读齐新版本的对应页面后一起更新。断开连接会丢弃会话内的节点缓存。

首次自动检测按来源抽取最多 30 个去重配置，用 HTTPS 验证可用率。低于 5% 时暂缓该来源的其余配置。有其他正常来源共享的配置可以继续验证。已获得 8 个可用节点后，剩余自动测速并发降至 4。手动刷新仍全量检测。连续低可用次数只在当前连接内记录，断开即清除。这些平台沿用连接时检测和用户主动刷新，不常驻定时复测。订阅页展示已测可用率、平均延迟和最近成功时间。

Android、macOS 和 Linux 首次选点时，首个通过 HTTPS 验证的节点可先用于匹配的规则，后台完成本轮测速后再择优。若本轮手选仍有效，保留用户选择。macOS 的原生测试和双架构构建见 [Mac 验证说明](11-apple.md)。

这些平台尚未接入 Windows 的游戏和下载能力选点、异常域名归集、跨重启测速快照及空闲同步。macOS 使用钥匙串恢复用户订阅与规则，其他平台的编辑只在当前应用会话内保存。重新打开界面时可以查询移动端或 Apple 宿主仍在运行的连接。操作入口见 [Flutter 控制器](../apps/client/lib/features/home/application/native_vpn_controller.dart) 和[平台通信](../apps/client/lib/features/home/application/native_vpn_transport.dart)。

## 来源和数据边界

- 唯一维护入口是 [catalog.json](../data/sources/catalog.json)。更新后把文件同步到 [Flutter 打包副本](../apps/client/assets/source-catalog.json)。客户端测试比较两个 JSON 的内容。目录默认关闭，客户端只向引擎发送用户启用的来源。
- 有效来源集合改变时，先等旧会话确认停止，再按最新启用项启动。只有名称或未启用来源发生编辑时无需重启。启动期间的规则编辑在隧道就绪后补发。
- [共享导入器](../apps/desktop/internal/portable/session.go) 复用 HTTPS 限制、重定向检查、允许字段和节点指纹。跨来源归集保留来源 ID，最多接受 4096 个唯一节点。实际出站固定到校验过的公开地址。部分来源失败或超过上限会在状态中提示。
- [移动 Go 子模块](../apps/desktop/mobile/go.mod) 固定 Mihomo v1.19.34，单独管理引擎依赖。外部控制器、系统自动路由、进程查找、选点落盘和 Fake-IP 落盘均关闭。移动端引擎和订阅解析器使用 `223.5.5.5` 解析域名，测速目标为 `https://www.gstatic.com/generate_204`。这两项外部依赖需要在发布前纳入可达性和隐私审查。
- Android 出站套接字必须经过宿主的保护和物理网络绑定。Apple 由扩展提供出站路径。引擎复制借用的文件描述符，使用 MTU 1500 和双栈地址。停止时先取消本轮任务，关闭旧监听和连接，再清空引擎引用。订阅、节点参数和异常原文不送入 Flutter 状态。
- 每个指纹最多做一次本轮 HTTPS 探测，并发上限 6，单次超时 4.5 秒。仅接受 HTTP 204。未通过的节点不会进入移动端选点组。无合格节点时走直连。状态 JSON 上限为 1 MiB。移动引擎轮询只返回当前出口、节点总数与版本，节点页按需发送 `nodes`，以 `nodes_version` 和 `offset` 每次读取最多 128 个节点。旧游标只得到新摘要。详见[状态传输与验收](14-tray-and-subscriptions.md)。

## 验证入口

```sh
cd apps/desktop
go test ./...
go vet ./...
cd mobile
go test -tags=with_gvisor ./...
go vet -tags=with_gvisor ./...
cd ../../client
flutter analyze
flutter test
```

在 Linux 和 macOS 上，带 `with_gvisor` 的测试通过独立的 Unix 数据报套接字运行实际 Mihomo 引擎。[数据包测试](../apps/desktop/mobile/packet_unix_test.go) 关闭宿主借出的句柄后发送 DNS 查询，更新规则并重新查询，连续两轮核验返回的 Fake-IP 和停用后的描述符释放。macOS 还验证 Darwin 四字节地址族头。测试不创建系统网卡或替换系统 DNS。

移动子模块通过 `replace autoclash/apps/desktop => ..` 引用本地代码。Go 1.27.4 在单独检查子模块时会为这个本地路径查找不存在的 ziphash。本次将 `apps/desktop` 和 `apps/desktop/mobile` 都声明为临时 Go 工作区的主模块，在该工作区执行 `go mod verify` 通过。临时工作区不随项目发布。

## 2026-12-23 本地验证

| 环境 | 结果 |
| --- | --- |
| Flutter | 静态分析无问题，26 项测试通过，覆盖真实入口使用的控制协议、取消、过期回调、来源切换和节点操作。通道测试使用受控响应 |
| Windows Go | 桌面主模块和移动子模块分别运行测试与静态检查。移动端引擎通过配置、保护回调、停止、选点和消息长度测试 |
| Windows Release | 构建成功，已核对普通用户助手和两份打包目录。已安装的 AutoClashTun 服务未更新，未启停本机 TUN |
| Linux 助手 | AMD64 交叉编译通过。Ubuntu 子系统缺少服务时，实际助手返回 `failed` 和 `tunnel=false` |
| Ubuntu 24.04 子系统 | 7 项测试通过。IPv4 和 IPv6 分别承载 DNS A 查询，验证收到合成 IPv4 地址。未测试公网 IPv6 和 AAAA 解析 |
| Android | ARM64 Go 包交叉编译通过。gobind 生成 Java 方法签名，已与 Kotlin 调用核对 |
| Apple | macOS 独立流程覆盖原生 Go、Swift 适配、Flutter 控制器和通用包。iOS 未在此流程构建 |

代码入口见 [Go 控制和测速轮次](../apps/desktop/mobile/mobile.go)、[Mihomo 适配器](../apps/desktop/mobile/engine.go) 和[物理网络保护](../apps/desktop/mobile/socket.go)。

## 原生验收

各宿主应单独记录系统版本、构建产物、授权结果、实际出口和停用前后路由。先使用无订阅配置核对默认直连和 DNS，再使用受控订阅测试规则内外出口、全部测速失败、手动选点、停用来源和取消的迟到回调。切换网络、休眠恢复、撤销授权和退出后核查隧道与套接字清理。

Android 还需真机授权、安装升级和切网验收。Apple 还需共享容器、签名授权和实际系统隧道验收。Linux 桌面仍需 systemd、实际 TUN、DNS 与防火墙检查。跨平台发布前还需核对嵌入引擎时的许可证义务与分发要求。
