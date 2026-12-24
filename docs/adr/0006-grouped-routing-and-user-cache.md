# ADR-0006 分组分流与 Windows 用户级节点缓存

- 日期 2026-12-10
- 状态 已采纳，待实现与真机验收
- 替代 [ADR-0002](0002-per-session-node-selection.md) 的启动全量阻塞测速。细化 [ADR-0005](0005-runtime-credential-transport.md) 在 Windows 上的持久化与内核交付方式。

## 决策

「初始化」刷新已启用订阅，归集和去重节点，生成当前网络的三组选点快照。「开启」读取快照并启动 TUN。当前网络仍有效的已验证候选可直接复用，缺少候选的组使用 `DIRECT`。后台重新验证、排序和发布组选择，用户手选只作用于当前会话。

Windows 用户权限的 Go 助手使用 DPAPI 当前用户范围保护可恢复的节点配置和手动订阅地址。助手在 `%LOCALAPPDATA%\AutoClash` 保存版本化的加密快照，在同目录写入密文临时文件并原子替换。测速历史继续保存脱敏指标。DPAPI 禁止交互提示，机器级范围禁用。缓存的有效期限、可用的来源关联和导入字段在恢复时重新校验。[Microsoft CryptProtectData 文档](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata)

`AutoClashTun` 以 `LocalSystem` 处理网络接管。用户助手在本账户下完成解密，通过受限命名管道发送有版本、大小受限的结构化快照。服务验证会话、来源、节点字段和实际出站地址，将生成的配置经子进程标准输入交给 Mihomo。明文限于必要进程的内存和受限通道。界面、测速快照、诊断和普通日志使用脱敏数据。

Mihomo 提供普通代理、游戏、视频下载三个 `select` 组。服务将显式规则编译为组名，使用受限控制接口指定探测节点及切换各组出站。规则末尾保持 `MATCH,DIRECT`。游戏对局期间固定表现正常的出口。会话失效后的备选节点只用于重连或新流。[Mihomo 分流规则](https://wiki.metacubex.one/en/config/rules/) · [Mihomo 控制接口](https://wiki.metacubex.one/en/api/)

## 验收与迁移

- 保留现有测速历史可读取。旧数据参与同网排序的历史参考，启动复用需要新快照附带的有效来源和能力验证。空缓存、解密失败或当前网络无法匹配时，先进入可信的全直连状态再继续验证节点。
- 核对本账户重启恢复、其他账户解密失败、缓存破损直连恢复、禁用来源即时剔除，以及旧轮次结果隔离。
- 核对规则命中、物理出口防回环、UDP 真实转发、活动游戏连接回归、后台限流及原子发布。详细行为和顺序见 [Windows 分组分流与后台测速开发计划](../08-windows-adaptive-routing-plan.md)。
