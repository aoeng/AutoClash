# 云端构建与发布

## 构建候选包

推送 `main` 会自动执行 [AutoClash packages](../.github/workflows/packages.yml)。工作流从 [pubspec.yaml](../apps/client/pubspec.yaml) 读取版本，从 Go 模块读取工具链版本。Flutter 固定为 3.50.2。Windows、Linux 和 Android 并行构建。在 [Actions](https://github.com/aoeng/AutoClash/actions/workflows/packages.yml) 手动运行时，勾选 `apple` 增加 Apple 扩展版任务。单独验证 iOS 时勾选 `ios_only`，优先只构建未签名的 iOS 应用，核对扩展标识、引擎、版本与 arm64 架构。开发包不具备直接安装条件。

| 目标 | 内容 | 公开稳定版前的检查 |
| --- | --- | --- |
| Windows x64 | Go 测试与 vet、Flutter 分析与测试、Inno Setup 安装包、SHA-256 和离线包检查 | 正式代码签名、升级服务及网络恢复实测 |
| Linux x64 | Go 测试与 vet、Flutter 压缩包、助手、安装脚本和校验文件 | 按 [Linux 说明](09-linux.md) 核对内置 Mihomo 并验收 systemd 与 TUN |
| Android | 执行移动引擎测试，按 arm64-v8a、armeabi-v7a 和 x86_64 分包，检查版本、ELF 架构及原生库压缩方式，每个架构单独提供 APK 和摘要 | [本机签名](10-android.md)，验收授权、重连和分流 |
| iOS、macOS | 构建共享引擎和未签名应用，检查内嵌 PacketTunnel 扩展 | 独立签名、授权配置和真机验收，不能直接安装或上架 |

Mac 双模式客户端使用 [Mac desktop](../.github/workflows/macos-free.yml)，生成 [独立桌面版](17-macos-desktop.md) 通用 ZIP 和 SHA-256 文件，保留 14 天。构建使用本机临时签名。原有 [macOS universal](../.github/workflows/macos.yml) 用于验证 [Apple 扩展版](11-apple.md)。两个流程都可以在 Actions 中手动运行，不创建 Release。

桌面候选保留 14 天，移动和 Apple 候选保留 7 天。推送与源码版本一致的标签（如 `v0.4.0+8`）会重新构建并创建桌面 Release 草稿。手动运行时可以选择已存在的版本标签并勾选 `draft`。只有草稿任务具有内容写权限。可给 `release-draft` 环境配置人工审核。未签名移动端和 Apple 候选不加入草稿。

**预览版** 在发布草稿时勾选 **Set as a pre-release**，说明签名状态和待验收项。预览版供手动下载或已主动启用「接收预览版」的 Android 客户端检查，不部署到稳定通道。不要把同一构建号的预览包换成内容不同的正式包，正式发布时请递增构建号。

## 云端集成测试

主分支提交或手动选择 `main` 运行 [AutoClash packages](https://github.com/aoeng/AutoClash/actions/workflows/packages.yml) 会增加两项隔离任务。查看运行摘要及保留 7 天的测试产物。无需在开发电脑安装、切换代理或提供订阅。测试任务无发布权限。

- **Flutter interaction captures** 使用测试宿主和空订阅，切换主题、打开节点及订阅页。320 × 680 下检查首页、节点、订阅、规则和设置，并用 140% 字号检查规则页工具栏。产物 `flutter-ui-screenshots` 包含十张组件渲染图。字体使用固定版本的 [Noto Sans SC](https://github.com/google/fonts/tree/2894aab31764f10f29c421bdfd2340d3b382d384/ofl/notosanssc)，截图不能证明原生窗口或托盘表现。
- **Isolated Windows integration** 只在独立的 GitHub 托管 Windows 机器中运行[验收脚本](../scripts/ci-windows-integration.ps1)。它会校验并安装同一工作流的 Windows 包、同版本覆盖安装、启动客户端、切换该机器的系统代理、安装及升级服务、模拟文件延迟释放与超时恢复、短暂接管 TUN、检查 DNS 和断开恢复，最后移除服务和应用。请勿在个人电脑运行。订阅和代理使用受控应答器，公共订阅与外部节点测试保持关闭。TUN 开启后通过 HTTPS 读取本次提交在 GitHub 上的公开 README，验证直连出口。
- `windows-integration` 包含 Markdown 和 JSON。测试跳过或缺少成功记录也计为失败。场景总耗时包含工具启动开销。单项数据区分界面消息循环就绪、10 秒空闲 CPU 与进程内存、模拟首轮、单节点 DPAPI 缓存恢复、本机 HTTPS、引擎候选复核与切换、TUN 路由就绪、停用和重连。可读取服务子进程创建时间时，另列启动命令到创建引擎、创建引擎到路由就绪两个阶段。服务还上报私有控制管道就绪、启用 TUN 和核对路由各阶段耗时。`tun_reconnect_ms` 为首次重开，`tun_reconnect_median_ms` 和 `tun_reconnect_max_ms` 汇总五次重开，另记 `tun_recovery_service_ms`。`tun_same_uplink_wake_ms` 记录在测试进程内向服务循环注入唤醒事件后的确认耗时，使用真实 Mihomo 与 Wintun，并检查网卡索引和停止后释放情况。该场景没有实际挂起虚拟机。`tray_sample_available` 为 0 表示本次未取得托盘样本。每次使用新机器，单次数据仅供定位问题。

Windows 日常任务还验证 HTTPS 响应停滞后的缓存、退避和恢复。UDP 测试用真实 Mihomo 混合端口和游戏组，加一个只应答测试报文的回环 SOCKS5 节点。十个弱网报文交替注入 40/80 毫秒延迟、固定丢两个，再模拟连续无应答和恢复。另经真实混合端口验证 STUN 事务、错误口令和禁用 UDP 的节点，并用合成探针验证选点时考虑丢包、抖动和过期时间。网络损伤只在测试应答端产生，不对整台机器限速。

### 手动专项测试

在 Actions 上从 `main` 手动运行。以下任务互相独立，不修改个人网络，不上传订阅或节点凭证。

- [Windows TUN timings](../.github/workflows/windows-tun-timings.yml) 在独立机器上分别测试首次 DNS 查询后立即停止、再使用 160 毫秒和再使用 4 秒三种情形。各组都走正式的启动、路由校验与停用流程，记录首次启动和之后五次重连，逐次检查虚拟 DNS、进程退出、网卡清理和双栈出口恢复。额外验证空闲到期、网络标识或唤醒代次变化时拒绝复用，以及强制终止引擎后的清理。使用时长不计入重连耗时。服务计时不包含 Flutter 重试延时。TUN 路由就绪不能说明订阅内的代理已连通。另有同一台云机连续 10 次销毁后创建、预热后 100 次开关。默认测试断开 1 分钟后重连。勾选 `long_idle` 再增加 5、10、30 分钟的独立云机测试。各组完全退出后再次建卡并验证连接与销毁。`warmup_ms` 单列提前创建耗时，`total_ms` 从连接请求计至路由可用。
- 界面空闲采样后尝试把同一窗口调整为原先的 1280 × 720，并确认尺寸再记录内存。长测使用独立启动的默认窗口。每个进程记录私有内存、工作集、句柄、线程和 CPU。长测稳态差值比较预热后和结束前两个相同长度的采样窗口，每段占总样本的四分之一，最多 90 次，第一段同等长度的预热样本不参与对比。

- [Windows endurance](../.github/workflows/windows-endurance.yml) 需要同一提交的主分支推送构建 ID（Actions 地址末尾的数字）。Windows x64 必须已成功。输入 10 至 180 分钟，默认 30 分钟。验收脚本保持服务管道和 TUN 连接，每 10 秒检查系统路由并查询新的测试域名。独立采集界面、服务和 Mihomo 的工作集、私有内存、句柄数和累计 CPU 时间。会话异常、路由丢失、DNS 异常、进程重启或采样不足会使任务失败。结果见 `windows-endurance` 中的 `windows.csv`、`windows.json` 和 `windows.md`。增长量用于筛查趋势，单次增长不能证明存在泄漏。
- [Windows idle standby](../.github/workflows/windows-idle.yml) 复用相同提交、已成功的主分支 Windows 构建 ID。默认断开后连续空闲 180 分钟，勾选 `smoke` 可先预演 1 分钟。安装版客户端持有驻留管道，测试通过独立控制管道启停。空闲时关闭控制管道，每 10 秒核对网卡身份、网络、地址、路由和 DNS，检查无 Mihomo 进程并采样界面与服务的资源占用。最后复连、验证虚拟 DNS、停用并强制退出客户端，检查设备实例移除和双栈网络释放。再次打开客户端，验证预热、路由、DNS 和第二次退出清理。`unbound_record` 和 `unbound_after_reopen` 分别记录两次退出后是否仍有一条无地址、无路由、无 IP 绑定的停用记录，有多条或未完全释放均判失败。结果在 `windows-idle` 的 `windows.json` 和 `windows.csv`。
- [Public node sample](../.github/workflows/windows-public-nodes.yml) 需勾选 `public`。仅使用随项目发布的静态公开目录，各来源按协议和服务器分散后轮流取样，跨来源去重后最多 12 个。通过独立测速引擎并发进行双目标 HTTPS 验证，选中首个可用出口，读回选择并经该组再验证。`first_verified_ms` 从引擎就绪开始计时，`first_selected_https_ms` 从样本地址准备完成开始计时，包含引擎启动和选中后的验证。读回当前选择并确认支持 UDP 后，对最多 6 个 HTTPS 可用节点各试 3 个 STUN 请求。以 Cloudflare 为主目标，Google 和主目标的固定 IP 只作诊断。分别统计发包、收包、超时、无效报文、协议和独立服务器数。云机直连、引擎 DIRECT 和回环应答器用作对照，均不参与节点评分。独立测速引擎拒绝未匹配的流量，避免以直连结果计分。主目标至少 2 次事务匹配、包含映射地址的有效回复才计入 UDP 合格数。没有成功选中并复验的节点时任务失败，UDP 结果单独统计。任务不启用 TUN 或系统代理，不传输用户业务流量。外部服务能看到测试流量及其网络出口。仅保留计数和毫秒数，不保存原始日志、节点或订阅内容。结果只反映测试时云端出口及本次样本，不能代表本地质量。

不同版本升级、具体游戏服务器的真实对局、实际无线网络切换和个人电脑上的代理兼容性仍需专项验收。

## Android 分架构更新

按[签名流程](10-android.md#发布签名)完成三个架构的签名。跨平台版本使用 `v0.4.4+12` 格式的标签，单独发布 Android 也可用 `android-v0.4.4+12`。在同一草稿内上传 `AutoClash-0.4.4-12-android-<ABI>.apk` 和各自的 `.sha256`，按实际版本替换。发布前核对三个文件的 GitHub 资产 `digest`、大小、包名、架构和证书。客户端读取 GitHub Releases 元数据，不需要把 Android 密钥传到 Actions 或改动 Windows 清单。

## Windows 签名更新

官方 Windows 构建从[通道配置](../.github/windows-update.json)读取 Ed25519 公钥与清单地址。自动更新由用户主动开启，客户端会拒绝重定向、无效签名、过期清单和构建号不高于当前版本的安装包。未预置信任信息的旧版须手动升级一次。首个正式版发布前清单可以不存在。

1. 提高版本与构建号，推送匹配的标签。检查构建结果并下载草稿中的 Windows 安装包，在可信环境完成验收和 Windows 发布者签名。
2. 在签名机上使用与该发布标签一致且已审查的源码。将最终安装包放入独立目录，使用 PowerShell 7 和 Go 执行下方命令。脚本从当前 Windows 用户的 DPAPI 存储读取密钥，经管道传给签名工具，核对公钥并生成、复核清单和校验文件。私钥不得放入仓库、构建机、工作流或 Release。

   ```powershell
   pwsh -File ./scripts/sign-windows-release.ps1 -Directory C:\Release\AutoClash
   ```

3. 以最终安装包及其 `.sha256` 替换草稿中的同名文件，添加 `manifest.json`。人工核对标签、源码、完整产物及许可后，作为最新正式版发布。
4. [更新工作流](../.github/workflows/update-feed.yml)使用默认分支的验证工具，检查触发事件与最新正式版的标签、签名、有效期、平台、大小及摘要。全部通过后，将安装包和清单部署到专用 [GitHub Pages](https://docs.github.com/en/pages/getting-started-with-github-pages/using-custom-workflows-with-github-pages) 站点。部署会替换整个项目站点。须将 Pages 来源设为 GitHub Actions，允许受信任的发布标签和默认分支部署。
5. 清单有效期为 30 天。到期前对同一份最终安装包续签，替换最新正式版的清单，再从默认分支手动运行更新工作流并勾选确认。如果需要回退功能，用更高构建号发布修复版。

签名机默认密钥文件为 `%LOCALAPPDATA%\AutoClash-Release\signing\windows-ed25519.dpapi`，仅复制该文件不能保证在另一账户或设备上恢复。迁移前需制定密钥恢复或轮换方案。

独立分支仓库不会自动接入官方通道。可在自有仓库配置 `AUTOCLASH_FEED` 和 `AUTOCLASH_UPDATE_PUBLIC` 两个 Actions 变量，按[自建通道说明](15-windows-release.md)管理密钥并手动部署到独立站点。两项都留空将禁用更新。

## 待验收

- Windows 安装包及服务 2.13 的首次安装、覆盖、移除和异常恢复。分别测试系统代理和 TUN，核对手选、黑名单与临时规则在后台和重新附加后的行为。
- 长时间托盘驻留、连续开关窗口、资源管理器重启、休眠唤醒及切网。记录宿主、助手和内核合计 CPU、工作集及恢复耗时。
- 五平台工具链及产物检查，移动端和 Apple 的设备签名，公开发布前的许可、隐私和渠道审核。
- 在独立测试通道验证清单被修改、安装包摘要错误、过期、旧构建号时均拒绝更新。确认启用自动更新后，安装只发生在用户明确退出且网络连接已释放时。
