# AutoClash 设计文档

AutoClash 是一个跨平台的 VPN 客户端。首页聚焦连接开关、当前节点和待用户确认的网络异常域名。默认启用的内置常用代理域名规则与用户规则命中后使用当前最优可用节点，其余流量直连。可用节点为空时全部直连。

| 文档 | 内容 |
| --- | --- |
| [仓库结构](05-project-structure.md) | 实际初始化目录、模块边界和后续目标目录 |
| [产品需求](01-product.md) | 一键启用、订阅管理、直连失败列表、泛域名匹配和降级行为 |
| [架构与技术选型](02-architecture.md) | Flutter、Go、Mihomo、系统 VPN 接入、DNS 分流及跨平台发布 |
| [静态来源目录与节点测速](03-subscriptions-and-probing.md) | AI 初始整理的免费来源、初始化、节点能力验证、组内选点和后台维护 |
| [实施路线与验收](04-roadmap.md) | Windows 首发、平台接入顺序和端到端验收用例 |
| [AI 驱动开发计划](06-development-plan.md) | 阶段关卡、AI 协作循环、GLM 界面设计交接和发布审查 |
| [Windows TUN 与系统代理](07-windows-system-proxy.md) | 构建、一次性服务安装、普通用户启停和本机实测结果 |
| [Windows 服务升级与连接恢复](13-windows-stability.md) | 握手、规则确认、停用、切网、唤醒和内核退出验收 |
| [托盘、状态传输与订阅调度](14-tray-and-subscriptions.md) | 轻量模式、节点分页、来源评分和故障诊断 |
| [安装、备份与发布验收](15-windows-release.md) | Windows x64 安装包、备份恢复、签名更新和渠道验收记录 |
| [Windows 分组分流与后台测速计划](08-windows-adaptive-routing-plan.md) | DPAPI 用户快照、三组分流、初始化、快启和后台健康调度 |
| [Linux TUN](09-linux.md) | systemd 服务、普通用户助手和路由恢复 |
| [Android VPN](10-android.md) | VpnService、套接字保护和 AAR 构建 |
| [Apple Packet Tunnel](11-apple.md) | macOS 和 iOS 扩展、签名与数据包传输 |
| [跨平台接入记录](12-portable-engine.md) | Flutter 开关、普通代理组、共享 Go 引擎和验证边界 |
| [客户端界面概念设计](design/01-interface-concept.md) | 极简连接首页、桌面暗色/亮色与移动端设计、节点切换、异常域名和设置层级 |

建议先完成 Windows 版本和真实 TUN 验收，随后验证 macOS、Linux 与 Android，最后完成 iOS 的真机和分发验证。架构覆盖 Windows、macOS、Linux、Android、iOS 五个平台。

重要架构取舍见 [ADR 决策记录](adr/README.md)，其中记录服务边界、订阅来源和 Windows 分组快照决策。
