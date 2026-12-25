# 架构决策记录

| 编号 | 决策 | 状态 |
| --- | --- | --- |
| [ADR-0001](0001-cross-platform-client-and-proxy-engine.md) | Flutter 客户端、Go 服务、Mihomo 数据面 | 有待平台验证 |
| [ADR-0002](0002-per-session-node-selection.md) | 原版每次启用完整测速策略，已由 ADR-0006 修订 | 被替代 |
| [ADR-0003](0003-static-ai-curated-source-catalog.md) | 免费来源由 AI 人工整理为静态清单 | 已采纳 |
| [ADR-0004](0004-default-proxy-domain-rules.md) | 内置常用代理域名规则默认启用且可由用户控制 | 已采纳 |
| [ADR-0005](0005-runtime-credential-transport.md) | 预览节点与运行期凭证载体分离，凭证仅内存/密钥库流转 | 已采纳 |
| [ADR-0006](0006-grouped-routing-and-user-cache.md) | 初始化、快速开启、三个节点组和 Windows DPAPI 用户快照 | 已采纳，待实现 |
| [ADR-0007](0007-portable-settings-and-updates.md) | 可迁移设置、受信更新源与当前用户安装边界 | 已采纳 |
| [ADR-0008](0008-android-updates.md) | Android 分架构更新和用户确认安装 | 已采纳，待真机验证 |

改变明确的产品约束或关键技术边界时，建立新的编号记录并说明迁移影响。不要覆盖历史决策。
