# Windows 安装、备份与发布验收

## 试用与迁移

1. 退出旧版时右键托盘图标，选择「退出 AutoClash」。关闭窗口只进入轻量模式。
2. 安装同一构建的 Windows x64 安装包。默认路径为 `%LOCALAPPDATA%\Programs\AutoClash`。安装为当前用户创建开始菜单入口，可以选择桌面快捷方式。
3. 启动后在「设置 → Windows TUN 服务」检查服务。服务不兼容时在此处升级，Windows 会请求管理员授权。安装包不会自动更换当前系统服务。
4. 「设置 → 备份与更新 → 导出加密备份」中选择未被占用的文件名，设置至少 10 个字符的独立密码。请妥善保管密码，遗失后不能恢复。手动订阅地址可能包含访问令牌，备份文件与密码应分开保管。
5. 换机时先停用连接并结束测速。选择「从备份恢复」，输入密码，核对规则和来源数量后确认。当前主题、游戏地区、订阅及规则会被替换。备份中的已启用来源可以在后台刷新，请仅恢复可信文件。新设备需要重新测速。建议先导出当前设置以便回退。
6. 从 Windows 已安装应用卸载时，用户设置与机器上的服务会保留。若也需要移除服务，请在卸载客户端之前使用[服务卸载说明](07-windows-system-proxy.md)，并确认其他会话不再使用服务。

## 构建与本地验收

在仓库根目录使用 PowerShell 7、Go、Flutter 和 Visual Studio 桌面 C++ 工具链。发布版本取自 [pubspec.yaml](../apps/client/pubspec.yaml)，每次推送更新都必须提高加号后的构建号。

```powershell
pwsh -File .\scripts\build-windows.ps1 -Installer
pwsh -File .\scripts\verify-windows-release.ps1
```

[构建脚本](../scripts/build-windows.ps1)调用[打包脚本](../scripts/package-windows.ps1)与 [Inno Setup 配置](../scripts/windows.iss)。Inno Setup 6.7.3 工具包及简体中文语言文件按固定哈希校验，编译器另核对签名。首次运行会下载缺失的构建依赖。文件名为 `AutoClash-版本-构建号-windows-x64.exe`，同目录生成 `.sha256`。同目录校验文件用于检查一致性，验证来源还需可信签名。

[验收脚本](../scripts/verify-windows-release.ps1)检查版本、安装包哈希、服务载荷哈希、Wintun 签名、必要资源、合成设置备份往返和错误密码拒绝。脚本不运行安装程序，不写入用户持久设置，不触发服务安装或 TUN 接管。

## 签名更新流程

自动构建、预览版发布、签名清单核验和独立更新站点见[云端构建与发布](16-cloud-release.md)。节点收藏、黑名单、普通与下载地区偏好及刷新间隔属于本机配置，不随旧格式备份迁移。

### 自建更新通道

本地包默认无更新源，不会访问占位地址。正式通道的配置由发布维护者完成。密钥与更新策略不随用户备份迁移。[格式与信任边界](adr/0007-portable-settings-and-updates.md)

- 在隔离签名环境中生成密钥一次。下方 `AUTOCLASH_KEY_FILE` 指向仓库外、仅签名人可读的私钥文件。将命令打印的公钥提供给构建机。不要将私钥复制到构建机或客户端。
- 在构建机配置 `AUTOCLASH_FEED`，指向以 `/manifest.json` 结尾的 HTTPS 地址。将公钥设置为 `AUTOCLASH_UPDATE_PUBLIC`。没有预先嵌入信任信息的旧版，需要手动安装首个含更新通道的版本。
- 完成需要的 Windows 代码签名后，对最终安装包重新计算校验文件，再在隔离环境生成签名清单。先提供完整安装包，最后切换同目录的清单。清单默认有效 30 天，失效前需续签。客户端拒绝跨站跳转和回退版本。需要回退代码时，重新构建更高构建号的修复包。

```powershell
# 仅在签名机首次初始化时运行
go -C apps/desktop run ./cmd/autoclash-release -generate -key $env:AUTOCLASH_KEY_FILE

# 构建机
pwsh -File .\scripts\build-windows.ps1 -Installer -UpdateFeed $env:AUTOCLASH_FEED -UpdatePublicKey $env:AUTOCLASH_UPDATE_PUBLIC

# 签名机。目录须包含最终安装包，版本号和构建号取实际发布值
go -C apps/desktop run ./cmd/autoclash-release -key $env:AUTOCLASH_KEY_FILE -dir $env:AUTOCLASH_RELEASE_DIR -version $env:AUTOCLASH_VERSION -build $env:AUTOCLASH_BUILD
```

用户主动开启自动更新后，启动时及每隔 24 小时检查并下载新版本。包校验成功后，在用户从托盘明确退出且连接已经关闭时安装。轻量模式不会触发安装。手动检查可在下载后选择「退出并安装」。[安装器互斥机制](https://jrsoftware.org/ishelp/topic_setup_appmutex.htm)会阻止覆盖仍在运行的客户端。

## 第五批验收记录

| 范围 | 本地结果 | 公开发布前还需完成 |
| --- | --- | --- |
| Windows x64 | 0.2.2+5 本地未签名安装包已生成，版本、校验和、服务载荷与备份检查通过 | 干净 Win11 首装、旧版本覆盖、卸载、服务升级与回滚、跨账户备份恢复、托盘退出和真实网络恢复 |
| 更新通道 | 本地 TLS 测试覆盖签名、过期、版本、重定向、包校验和部分下载清理 | 配置正式 HTTPS 源和离线密钥、签名安装包，验证正式客户端从旧版到新版的退出安装 |
| 依赖与隐私 | 包含 Go 及编入模块的许可文本、Flutter 依赖声明、Mihomo GPLv3、Wintun 许可和来源说明 | 复核[对应版本源码](https://github.com/MetaCubeX/mihomo/tree/v1.19.34)的交付、适用许可和[微软运行库再分发资格](https://learn.microsoft.com/en-us/cpp/windows/redistributing-visual-cpp-files)，完成来源可用性、隐私披露、数据清理与无障碍检查 |
| Android | 沿用移动引擎，无 Android 安装包 | 依据 [Google Play VpnService 要求](https://support.google.com/googleplay/android-developer/answer/12564964)检查资格、声明、显著披露与用户同意，完成签名及设备测试 |
| macOS、iOS | 未构建或上架 | 依照 [Apple 审核指南 5.4](https://developer.apple.com/app-store/review/guidelines/#vpn-apps)核实组织账号、数据声明、目标区域要求、扩展授权与签名 |
| Linux | 本批未分发 | 复核发行版打包、系统权限、依赖许可和安装卸载 |

本地验收结果不代表已经公开发布。服务与网络专项测试见[第一、二批](13-windows-stability.md)和[第三、四批](14-tray-and-subscriptions.md)。
