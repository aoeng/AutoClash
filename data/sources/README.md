# 内置公开订阅

[静态目录](catalog.json)于 2026-12-28 更新。客户端不搜索仓库或自动添加其他来源。三个来源默认关闭，用户按需启用。更新时仍按来源 ID 恢复开关，已退出目录的来源不会自动换成其他订阅，手动添加的订阅保持独立。

| 发布者与使用说明 | 格式 | 下载方式 | 来源 ID |
| --- | --- | --- | --- |
| [735754647/Free-Nodes](https://github.com/735754647/Free-Nodes) | Mihomo YAML | 发布者的 GitHub Pages 原址 | `735754647-free-nodes-mihomo` |
| [Pawdroid/Free-servers](https://github.com/Pawdroid/Free-servers) | 自动识别 | GitHub Raw，可选 CDN | `pawdroid-free-servers-sub` |
| [zhuhaiuk/free-nodes](https://github.com/zhuhaiuk/free-nodes) | Mihomo YAML | GitHub Raw，可选 CDN | `zhuhaiuk-free-nodes-mihomo` |

## 怎样筛选

1. 人工核对发布者说明、使用条件、固定 HTTPS 地址和仓库活跃度。HEAD 200 只代表链接有响应。
2. 通过物理网卡获取公开列表，按客户端支持的协议与字段抽样。不加载订阅中的脚本、路由或 DNS 配置。
3. 用两个不同域名的 HTTPS 204 请求测连通性，再复测第一个目标。优先保留在不同批次中仍有可用配置、规模适中且能补充其他来源的订阅。单次测试受网络、地区和时间影响，不代表长期表现。
4. 发布时只更新目录元数据、[客户端资源](../../apps/client/assets/source-catalog.json)、[来源校验](../../apps/desktop/internal/catalog/catalog.go)和 [CDN 白名单](../../apps/desktop/internal/subscription/delivery.go)。不提交节点、凭证、个人配置或测试日志。

请遵守发布者的使用条件。其中 Free-Nodes 供技术研究、网络测试和学习使用。仓库许可证只说明代码授权，不能据此推断节点的使用许可。公开节点可能随时停用或记录流量，避免通过它们传输敏感信息。
