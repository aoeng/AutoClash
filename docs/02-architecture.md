# 架构与技术选型

## 推荐组合

| 层 | 选型 | 理由 |
| --- | --- | --- |
| 客户端 UI | Flutter / Dart | 一套界面覆盖 Windows、macOS、Linux、Android、iOS。通过 Flutter 平台通道调用系统 VPN 生命周期。 |
| 配置、订阅与选优 | Go | 与 Mihomo 同为 Go。规则编译、订阅解析、去重和测速逻辑可供桌面服务与移动桥接共用。 |
| 网络引擎 | Mihomo，以上游稳定发布版为验证基线 | 支持 Clash/Mihomo 节点配置、TUN、DNS 分流、域名规则、控制 API 和节点延迟测试。先锁定版本并验证功能。 |
| Windows 本地持久化 | 用户助手加 DPAPI 用户范围加密快照，非敏感指标单独持久化 | 加密保存节点出站配置、来源关联及必要的手动订阅地址，以支持重启快启。机器级保护关闭。订阅及节点凭证不得进入普通设置或测速历史。 |
| 其他平台持久化 | 后续依据平台密钥存储、沙箱和 VPN 生命周期单独决策 | Android Keystore、Apple Keychain/共享容器及 Linux Secret Service 的身份和生命周期不同，不以 Windows DPAPI 决策代替平台设计。SQLite 仅在结构化查询有实际需要时引入。 |
| 桌面控制通道 | Windows 命名管道，macOS / Linux Unix 域套接字 | 支持按用户授权和单独管理服务权限。桌面服务在本机调用核心控制 API。 |
| 移动控制通道 | Kotlin / Swift + 小型 Go 桥接层 | 由系统 VPN 服务或扩展持有隧道。桥接只传配置、状态和事件，包转发留在 VPN 进程。 |
| 来源目录 | 静态 JSON 清单 | 首版随版本发布由 AI 人工收录的活跃公开来源，用户逐项启用。客户端只拉取用户启用的来源 URL，不内置 GitHub 搜索或来源自动采集程序。 |

Mihomo 与 Clash 生态的订阅和规则直接对应，优先验证它的桌面接入、失败事件和移动桥接。sing-box 可作为备用网络引擎，其原生配置和路由结构需要单独转换并维护兼容矩阵。WireGuard 适合自管 VPN 服务端，作为入口引擎时仍需另建公开订阅解析、多协议代理出站及域名分流，故本项目不把它作为主引擎。

以 `v1.19.34` 作为调研时可复核的 Mihomo 标签，该版本 `LICENSE` 为 GPLv3。sing-box 的 `testing` 分支为 GPL-3.0-or-later。许可证按实际打包的标签和依赖复核。移动内嵌与桌面独立进程的分发方式分别做合规审查，尤其是 App Store 分发条件及对应源代码交付义务。

## 运行结构

```mermaid
flowchart TD
    UI[Flutter 客户端] --> Manager[配置与连接管理]
    Sources[静态初始目录与手动订阅] --> Manager
    Manager --> Store[(本地规则与测速历史)]
    Manager --> Engine[Mihomo]
    OS[系统流量] --> TUN[系统 VPN 与虚拟网卡]
    TUN --> Engine
    Engine -->|默认直连或无可用节点| Direct[直连出口]
    Engine -->|命中内置或用户代理规则且有可用节点| Proxy[已选代理节点]
    Engine -->|可归因的直连失败| Manager
```

桌面首版可将 Mihomo 作为独立子进程，由 Go 服务统一负责配置生成、测速调用、事件订阅和恢复。免费订阅列表为客户端版本内附静态 JSON。后续增补由维护者或 AI 离线查看 GitHub 活跃度与发布者公开订阅说明，再通过源码评审更新目录，不定时扫描上游仓库。移动端验证可嵌入的 Go 构建与系统 VPN 接口，包括 TUN 文件描述符或 Apple `packetFlow` 适配、出站回路保护和系统资源限制。iOS 上的隧道进程与 Flutter 界面分别运行，使用受限共享容器和系统扩展消息传递配置与状态。移动 MVP 以真机结果决定桥接实现。

阶段 6A 已接入 Windows 当前用户 DPAPI 节点恢复。用户助手加密保存出站字段和来源关联，快照绑定网络及来源集合。启动时由用户助手解密并经受限管道提交结构化快照，服务复验后在内存生成 Mihomo 配置。脱敏测速历史单独保存。后续再接入显式初始化、UDP 与下载能力测试、组选点结果和必要的手动订阅持久化。 [当前缓存行为](07-windows-system-proxy.md#6a-用户级节点恢复) · [ADR-0006](adr/0006-grouped-routing-and-user-cache.md)

目标版本点击「开启」时为连接会话和后续后台测量创建新 ID，恢复当前网络上未过期且来源仍有效的快照。有效选择立即进入对应组并启用 TUN，不等待其余节点测速。缓存缺失、网络不匹配或解密失败时空组指向 `DIRECT`，并后台重新验证。配置依次定义普通代理、游戏和视频下载三个独立 `select` 组，组内候选包含直接出口。普通内置域名规则通过可配置策略关联普通代理组。用户规则可以选择组。游戏规则经验证的进程名、域名、地址和 TCP / UDP 字段匹配游戏组。视频下载规则按明确的应用或站点匹配下载组，无法归因或未指定分组时按产品规则路由。规则按系统安全和 LAN 例外、用户规则、内置域名规则优先级编译，最终固定以 `MATCH,DIRECT` 收尾。Windows 当前单组实现与阶段目标分开跟踪，详见 [开发计划](08-windows-adaptive-routing-plan.md)。

各组维护独立能力门槛和排序。普通代理用 HTTPS 成功率与延迟。游戏按 TCP / UDP 能力及验证过的抖动、丢包和延迟。下载按受控流量上限下的吞吐和稳定性。Mihomo `/proxies/{name}/delay` 对特定节点的探测与后台任务直接绑定，探测出站使用物理接口、避免回流。失败节点按退避计划做快速活性检查。当前会话仍有活动的游戏流时固定游戏组。普通代理和下载组采用最小保持时间、显著性门槛和连续样本确认后才切换新建流使用的节点。

节点健康、会话、订阅快照和任务取消通过网络、订阅、组和轮次标识显式关联。禁用来源、新网络、过期快照和迟到测试结果必须在接受测量结果及应用选择时再次校验。原子发布配置和组选择，若验证或应用失败保留上个有效组或切回 `DIRECT`。域名仍采用规范化、完整标签边界和 Mihomo 规则编译，详见产品规则与 [Windows 开发计划](08-windows-adaptive-routing-plan.md)。

Mihomo 控制 API 在受限套接字或带认证的本地回环地址监听。桌面由服务进程管理核心和路由，服务只接受经授权的命令和受控配置。日志及连接 API 可用于首版观测验证。将失败列表定义为产品事件，至少包含时间、域名、实际出口、失败阶段和原因。验证订阅日志是否能稳定获取这些字段，缺失时在引擎适配层补充结构化事件。`/connections` 用于查看连接，失败事件由实际 DNS 和拨号路径产出。

## DNS 与回路保护

- 让客户端 DNS 按名单分流。直连请求走直连解析路径，名单命中且有节点时可使用通过代理可达的 DNS；降级为全直连后 DNS 同步改用可直达解析路径。节点地址先经独立的引导解析得到，避免用尚未连通的节点解析自身地址。
- 评估 Mihomo Fake-IP 的域名关联，针对局域网域名、系统服务和兼容性问题维护例外。规则变更、网络切换及进出全直连状态时验证客户端 DNS 缓存与关联映射刷新，避免长期沿用旧出口。
- 引擎出站、节点探测及订阅刷新使用平台支持的方式避开 TUN 回路。Windows 现有 TUN 配置开启 Mihomo 物理接口识别，计划新增用户助手对后台订阅与引导 DNS 的物理出口控制。验收覆盖双网卡、切网、IPv6 和应用自带 DoH、DoQ 的可观察范围。探测仍与业务流量共享物理带宽。 [Windows 开发计划](08-windows-adaptive-routing-plan.md)
- 路由、DNS、隧道句柄按平台记录接管状态。启动失败、停用和异常恢复时清理本次创建的资源，系统重启或服务重启后检查遗留接管状态。

## 分平台接入

| 平台 | TUN / 生命周期 | 首个验证点 |
| --- | --- | --- |
| Windows | Mihomo TUN + Wintun；由安装的后台服务处理驱动、路由和恢复 | 管理员安装、普通用户启停、驱动再分发条款、IPv4 / IPv6 与 DNS 恢复 |
| macOS | 用 `NEPacketTunnelProvider` 做正式客户端；桌面原型可另外验证上游 TUN | 签名与 Network Extension 能力、`packetFlow` 适配、睡眠与网络切换 |
| Linux | `/dev/net/tun` 和系统路由；服务管理最小必要网络权限 | TUN 能力、DNS 恢复、不同发行版的解析器与防火墙集成 |
| Android | `VpnService` 启动隧道，把 TUN 交给引擎，通过 `protect()` 等机制绕开自身 VPN | 系统授权、前台服务及通知、出站回路、Wi‑Fi / 蜂窝切换 |
| iOS | `NETunnelProviderManager` 管理配置，`NEPacketTunnelProvider` 处理数据流 | 真机签名、扩展资源上限、`packetFlow` 与出站保护、应用挂起后隧道存活 |

发布前单独验证商店政策。Apple《App Review Guidelines》5.4 要求 VPN 服务使用指定 API、由组织开发者发布，并在使用前披露数据处理。Google Play 对 `VpnService` 的使用有声明和传输加密要求，逐项确认免费来源协议、用户同意流程以及「设备到隧道端点」的加密要求如何适用于产品。根据审核结果确定商店版支持的节点协议和分发范围。

## 上游参考

- [Flutter 支持平台](https://docs.flutter.dev/reference/supported-platforms)
- [Mihomo 稳定标签与许可证](https://github.com/MetaCubeX/mihomo/blob/v1.19.34/LICENSE) · [sing-box 许可证](https://github.com/SagerNet/sing-box/blob/testing/LICENSE)
- [Mihomo TUN](https://wiki.metacubex.one/en/config/inbound/tun/) · [DNS](https://wiki.metacubex.one/en/config/dns/) · [路由规则](https://wiki.metacubex.one/en/config/rules/) · [控制 API](https://wiki.metacubex.one/en/api/)
- [Wintun 驱动与分发](https://www.wintun.net/) · [Android VPN 开发指南](https://developer.android.com/develop/connectivity/vpn) · [Apple Packet Tunnel Provider](https://developer.apple.com/documentation/networkextension/nepackettunnelprovider)
- [Apple 应用审核指南 5.4](https://developer.apple.com/app-store/review/guidelines/#vpn-apps) · [Google Play VpnService 政策](https://support.google.com/googleplay/android-developer/answer/12564964?hl=zh-Hans)
