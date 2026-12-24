# 仓库结构

AutoClash 使用应用和领域功能驱动的结构。桌面与移动平台共享 Flutter UI、Go 节点选优、来源元数据和产品规则。平台专属代码通过边界清晰的适配层接入。

```text
.
├── AGENTS.md                           # 仓库主 AI 规则
├── README.md                           # 快速开始与项目当前阶段
├── apps/
│   ├── client/                         # Flutter 五平台客户端
│   │   ├── assets/source-catalog.json  # 静态目录的打包副本，测试核对源文件
│   │   ├── lib/app/                    # 应用壳、主题、路由和依赖注入
│   │   ├── lib/core/                   # 通用结果类型、错误、平台桥接
│   │   ├── lib/features/home/          # 首页状态、连接开关与节点选择
│   │   ├── lib/features/subscriptions/ # 静态来源与手动订阅界面
│   │   ├── lib/features/rules/         # 内置与用户代理域名规则
│   │   ├── lib/features/settings/      # 设置聚合与二级页面入口
│   │   ├── android/ ios/               # 系统 VPN 和前后台平台宿主
│   │   ├── linux/ macos/ windows/      # 桌面入口与系统网络适配宿主
│   │   └── test/                       # UI 和客户端行为测试
│   └── desktop/                        # Go 桌面服务与移动端共享领域代码
│       ├── mobile/                     # 嵌入式 Mihomo、Android 和 Apple 绑定子模块
│       ├── cmd/autoclashd/              # 本机开发预览 API
│       ├── cmd/autoclash-proxy/         # Windows 代理与 TUN 服务、Linux 服务和助手
│       ├── internal/portable/           # 普通代理组控制协议和订阅导入
│       ├── internal/catalog/           # 静态来源清单校验
│       ├── internal/session/           # 连接和测量轮次编排
│       ├── internal/selection/         # 当前单组会话选优；阶段 6 扩展为分组选择
│       ├── internal/subscription/      # 受限订阅解析与节点规范化
│       ├── internal/core/              # Mihomo 生命周期和控制适配器
│       ├── internal/routing/            # 域名规则与 DNS 配置编译
│       └── internal/storage/           # 本地脱敏测速历史与 Windows DPAPI 文件
├── data/sources/
│   ├── catalog.json                    # AI 初始化整理的静态公开来源
│   └── README.md                       # 来源证据与默认启用策略
├── docs/
│   ├── adr/                             # 有日期和状态的架构决策
│   ├── 01–12                             # 产品、架构、验收、计划与平台实测
│   └── design/ adr/                      # 界面规格与架构决策记录
```

## 当前已实现模块

Windows 首页与设置页使用真实运行状态展示节点、规则和异常域名。`cmd/autoclash-proxy` 提供当前用户系统代理入口、`AutoClashTun` 服务，以及 Flutter 子进程到服务的命名管道桥接。[Windows TUN 与系统代理](07-windows-system-proxy.md)

`routing` 是引擎无关的纯函数包：解析精确、包含子域、仅子域三类规则，统一处理大小写、尾随点和国际化域名（IDN），拒绝 `com`、`co.uk` 等仅命名公共后缀的输入，并按完整 DNS 标签边界匹配。它不生成或执行任何引擎配置，仅提供命中判定，供后续控制层决定代理或直连。本机预览服务的 `POST /v1/preview/rules/normalize` 端点返回规范化结果与逐条错误，Flutter 通过 `LocalServiceClient.normalizeRules` 调用同一逻辑。

`region` 用一份离线别名表从节点名称推断国家和城市的展示名，名称携带中英文、机场代码别名时优先命中城市再命中国家，无法确认时返回空并由界面显示「地区未知」。推断结果随 `subscription.Node` 的 `country`/`city` 字段流转到 Flutter，再填入首页 `ProxyNode`。

`storage` 是当前的持久化实现，用本地 JSON 文件保存节点测速历史的有限窗口（网络 + 指纹 → 最近样本），写入采用临时文件 + 原子替换，且只保存成功与否、延迟与时间这些聚合字段。本机服务通过 `-history` 参数在启动时恢复、在停止时回写，使选优用到的近期成功率跨进程复用。SQLite 未引入。用户设置、凭证引用和可恢复运行配置分别按后续阶段明确的边界实现。

`core` 负责生成 Mihomo 配置、控制引擎和管理 Windows 子进程生命周期。规则以 `MATCH,DIRECT` 收尾，TUN 模式使用 Fake-IP DNS。Windows 服务启动 Mihomo 并确认 Wintun 路由就绪，停用时关闭 TUN 和引擎。本机预览的 `POST /v1/preview/mihomo-config` 端点供开发时核对生成的配置，响应标注 `tunnel: not-connected`。

Flutter 的 Windows 控制器通过结构化消息把已启用的来源和域名规则交给运行程序，读取当前会话的测速结果、自动或手动节点、异常域名和接管状态。`PreviewSessionRunner` 另提供开发预览，通过 `POST /v1/preview/round` 获取聚合节点、逐项延迟和选点结果。

AI 在初始化阶段手工筛选免费来源，作为静态 JSON 随客户端版本发布。目录记录上游仓库和官方公开订阅链接的核验依据。客户端不运行 GitHub 搜索或后台来源采集，第三方来源默认需用户逐个启用。

## 依赖方向

```mermaid
flowchart LR
    UI[Flutter 平台入口] --> App[客户端功能和状态]
    App --> Bridge[最小化本机 IPC 或移动平台消息桥]
    Bridge --> Service[Go 连接服务和会话编排]
    Service --> Domain[选优、订阅规范化、路由编译]
    Service --> Engine[受控 Mihomo 适配器]
    Sources[静态来源目录] --> Subscription[受限订阅导入]
```

数据通过显式消息和有版本的快照传递。Flutter 不直接写引擎配置或执行特权命令。Mihomo 控制接口不暴露给桌面 UI 或未经认证的本地网络进程。

## 当前持久化与阶段 6 目标

- 运行期 TUN 状态、测量轮次和任务取消属于会话，不使用 SQLite 当作网络事实源。
- 当前节点测速历史是 JSON 脱敏聚合数据。它可以帮助排序，不足以授权节点在重启后直接接管流量。
- Windows 用户助手用当前用户的 DPAPI 加密可恢复节点配置和来源关联，经受限命名管道提交给服务校验。手动订阅持久化和分组选点快照属于后续目标。
- UI 设置、域名规则及普通历史不能存储节点凭证。结构化数据库仅在确有查询需求时引入，不视为 Windows 保护凭证的方案。
- 静态来源目录记录公开项目 URL、发布者公开订阅 URL、推送日期与核验结果。个人订阅、凭证、节点身份材料和运行期节点配置不进入来源目录。

## 测量和控制边界

当前 Windows 版在启用过程中刷新已启用订阅并执行单组 HTTPS 节点测试。阶段 6 计划把耗时完整扫描移至显式初始化和后台任务。每次任务仍建立 round ID 并绑定网络身份和来源快照。可信缓存可用于快速开启，未验证或失效组使用 `DIRECT`。三个组独立测量与选点，用户手选只作用于当前会话。实施细节见 [Windows 分组分流与后台测速计划](08-windows-adaptive-routing-plan.md)。
