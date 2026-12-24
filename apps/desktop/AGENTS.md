# Go 服务规则

- Go SDK 版本、节点选择排序与本次启用语义见上级 [AGENTS.md](../../AGENTS.md) 和 [ADR-0002](../../docs/adr/0002-per-session-node-selection.md)。
- `cmd/autoclashd` 回环预览接口必须明确报告 `tunnel: not-connected`。`cmd/autoclash-proxy` 的 TUN 模式通过受限命名管道连接 `AutoClashTun` 服务，实际路由就绪后才报告 `tunnel: true`。
- 会话、订阅快照、网络身份和节点测速结果使用显式 round ID 关联。不得接受跨网络或跨轮次的陈旧结果。
- 节点排序使用纯函数，状态无效或重复 ID 返回可检查错误。
- Windows DPAPI 快照按当前用户保护敏感的可恢复节点配置。服务端命名管道定义快照版本、长度限制、来源授权校验和原子应用。普通测速历史保持脱敏。后台任务区分网络、组和轮次身份。
- 订阅凭证按敏感数据处理。日志和错误不输出完整订阅 URL、节点配置、密钥或 Mihomo 控制凭证。
- Go 源文件执行 `gofmt`、`go test ./...` 和 `go vet ./...`。
