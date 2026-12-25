# Android VPN 宿主

阶段 7C 采用同进程 `VpnService`，宿主负责系统授权、通知、TUN 文件描述符和物理网络，Go 引擎负责转发与选点。Flutter 使用 `autoclash/vpn`，`command` 接收 Windows 命令 JSON 字符串，`status` 无参数。两个方法均返回 Windows 状态 JSON 字符串，启动时先返回 `connecting`，由 Flutter 轮询 `status` 取得后续结果。

## 安装预览包

从 [Releases](https://github.com/aoeng/AutoClash/releases) 下载与系统匹配的已签名 APK 及同名 `.sha256` 校验文件。最低 Android 7.0（API 24）。从 0.4.2+10 起每个 APK 均可独立安装，只需选择一个。

| 文件名后缀 | 适用系统 |
| --- | --- |
| `-arm64-v8a.apk` | 64 位 ARM，常见于近年的 Android 手机和平板 |
| `-armeabi-v7a.apk` | 32 位 ARM 系统，包括使用 32 位系统的部分 64 位芯片设备 |
| `-x86_64.apk` | x86-64 Android 设备或模拟器 |

已配置 ADB 时可用 `adb shell getprop ro.product.cpu.abilist` 查看设备支持的架构，优先选择列表中靠前的匹配项。三个包使用相同的应用 ID、签名和构建号。APK 内的原生库已压缩，安装时系统会将它们解压到设备上，请预留足够空间。

首次开启前添加可信订阅并授权 VPN。应用先以直连方式建立隧道，首个通过检测的节点可立即用于匹配的规则，其余节点在后台继续测试。可在节点页搜索已加载节点、筛选延迟、手选或恢复自动。

同包名的旧调试版若使用不同签名，系统会阻止覆盖。卸载会移除应用数据，请先妥善保存设置和订阅。真机安装、VPN 授权、网络切换和流量转发仍需验证。

## 软件更新

0.4.2+10 及更早的客户端需手动覆盖安装一次 0.4.3+11 或更高版本。打开「设置 → 软件更新」可看到当前版本和系统首选的受支持架构。

- 「检查更新」从 GitHub Releases 查找更高的 Android 构建号。默认仅检查正式版，单独开启「接收预览版」才会纳入预览版。关闭预览版不会降级已安装的应用。
- 「自动更新」默认关闭。开启后立即检查，在下次启动和运行期间每 24 小时检查并下载匹配的 APK，可能使用移动数据。已有待安装包时暂停定时检查。应用被系统终止后不会在后台唤醒。
- 下载完成后点「安装更新」。Android 8 及以上若提示允许安装此来源的应用，请核实来源并授权，返回后再次点安装。系统安装器会要求确认，更新会中断当前连接，建议先停用 VPN。若取消，可回到设置重试。
- 待验收项包括三个架构的覆盖升级、首次授权和拒绝、取消安装、下载中断、缓存被清理、校验失败、安装后 VPN 恢复。详见[更新信任边界](adr/0008-android-updates.md)。

## 发布签名

GitHub Actions 使用 [Flutter 分架构打包](https://docs.flutter.dev/deployment/android#build-an-apk)，分别生成三个 `android-<ABI>-unsigned` 产物。每份包含 APK 和 SHA-256。发布人核对提交与产物摘要后，解压到同一目录，在保存密钥的 Windows 用户账户下执行[签名脚本](../scripts/sign-android.ps1)。需要 PowerShell 7、Java 和 Android SDK Build Tools。脚本核对应用 ID、架构与版本，先对齐 APK 再签名，并校验 v2、v3 和证书指纹。只上传最终 APK 和对应的 SHA-256。

```powershell
foreach ($abi in 'arm64-v8a','armeabi-v7a','x86_64') {
    ./scripts/sign-android.ps1 -InputApk "./AutoClash-0.4.2-10-android-$abi-unsigned.apk" -BuildTools "$env:ANDROID_HOME/build-tools/36.0.0"
}
```

- 应用 ID 为 `dev.autoclash.autoclash`，发布证书 SHA-256 为 `d7ebe8b566f06d7e6b60d87b2d1e21438e0ed4e38099d22ff66397f1292cfb14`。
- 默认密钥目录为 `%LOCALAPPDATA%\AutoClash-Release\signing`。密钥库为 `android-release.p12`，密码用当前用户 DPAPI 保护，单独存入 `android-password.dpapi`。后续版本必须沿用签名密钥，迁移或重装前需在原账户下做好可恢复的加密备份。不要上传密钥或加密密码文件。

## Go 桥接约定

Android 应用模块按 `apps/client/android/app/libs/autoclash.aar` 是否存在选择 `src/engine` 或 `src/noEngine` 实现。`gomobile bind` 导出 `mobile.Mobile` 和 `mobile.Protector`，Go 包名为 `mobile`。AAR 由 Go 子模块构建，二进制留在本地构建目录。缺少 AAR 时，点击开启返回 `failed` 和「当前版本未集成 Android 转发引擎」，系统继续使用原网络。

```java
interface Protector { boolean protect(long fd); }
class Mobile {
    static native String start(long fd, String home, String request, Protector protector);
    static native String command(String request);
    static native String status();
    static native void stop();
}
```

`fd` 是宿主借出的 TUN 描述符，Go 在 `start` 返回前复制并管理副本，原始描述符由宿主在调用结束时关闭。`home` 使用应用的 `noBackupFilesDir/engine`。`stop` 需幂等，关闭所有副本、结束协程并释放对 `Protector` 的引用。出站 TCP、UDP、DNS 与测速套接字在连接前调用 `protect`，先执行 `VpnService.protect`，再通过临时复制的文件描述符绑定物理网络。返回 `false` 时引擎必须中止该次拨号。

## 构建带引擎的应用

准备 Android SDK、NDK、JDK、Go 和 Flutter。在仓库根目录执行下列 PowerShell 命令。Go 绑定工具版本取自移动子模块，目标 AAR 不进入仓库。

```powershell
Set-Location apps/desktop/mobile
$version = go list -m -f '{{.Version}}' golang.org/x/mobile
go install "golang.org/x/mobile/cmd/gomobile@$version"
go install "golang.org/x/mobile/cmd/gobind@$version"
$env:PATH = "$(go env GOPATH)\bin;$env:PATH"
$libs = '../../client/android/app/libs'
New-Item -ItemType Directory -Force -Path $libs | Out-Null
gomobile bind -target=android -androidapi=24 -tags=with_gvisor -o "$libs/autoclash.aar" .
if ($LASTEXITCODE) { throw 'Android engine build failed' }
Set-Location ../../client
flutter build apk --debug
```

构建后确认安装包包含目标 ABI 的本机库。未打包 AAR 的 APK 仅用于验证缺失引擎的提示。详见[共享引擎和验证边界](12-portable-engine.md)。

## 生命周期

- `start` 申请系统 VPN 权限。Android 13 起首次申请通知权限，拒绝通知时按照系统策略从任务管理器查看前台服务。启动意图只携带会话序号，订阅和规则保留在进程内存中。
- `VpnService` 启动前台通知并监听具备 `INTERNET` 和 `NOT_VPN` 能力的网络。优先已验证的网络，同等条件下按以太网、Wi-Fi、蜂窝网络顺序选择。网络变化合并 300 毫秒，切换出口时先停旧内核，按最新规则重新建立 TUN。现有长连接需要重连。等待网络或引擎就绪超过 30 秒时停用并提示失败。
- TUN 使用 MTU 1500、IPv4 地址 `172.19.0.1/30`、DNS `172.19.0.2`、IPv6 地址 `fdfe:dcba:9876::1/126` 和双栈默认路由。引擎返回 `running` 或 `direct` 且 `tunnel` 为真后才显示已开启。服务每 1.5 秒读取内核状态，Flutter 可通过 `status` 读取最新结果。
- `rules` 更新分流配置，`select` 和 `auto` 透传手动及自动选择。`initialize` 和运行中的 `cancel` 交给已启动内核处理。连接中的 `cancel`、`stop`、通知停止按钮、系统撤销授权均结束会话。过期授权回调和上一网络的任务结果按会话及网络轮次丢弃。
- 服务使用 `START_NOT_STICKY`，进程退出后需用户再次开启。当前没有提供 Android 始终开启 VPN 和跨进程恢复。服务调用在单线程执行器中串行执行，启动、状态、命令接口需快速返回，长耗时任务由 Go 异步执行。

## 集中验收

按[开发计划](06-development-plan.md)阶段 7C 统一验证。Android 源码接入、带 AAR 构建、实际转发和渠道发布分别记录状态。真机验证包括同意和拒绝授权、取消后迟到授权、通知停止、撤销授权、缺少或异常引擎、双栈 DNS 和 TCP/UDP 出站、套接字保护、Wi-Fi 与蜂窝切换、离线超时、前后台切换及进程终止后的网络恢复。核对用户订阅与凭证没有出现在通知、日志及错误信息中。发布前还需审核 VPN 声明、传输加密和签名。当前以上构建与真机验收均待执行。
