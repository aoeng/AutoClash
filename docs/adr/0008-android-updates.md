# ADR-0008 · Android 分架构更新和用户确认安装

Android 独立 APK 保持统一包名、签名与构建号。系统按优先级提供 [SUPPORTED_ABIS](https://developer.android.com/reference/android/os/Build#SUPPORTED_ABIS)，客户端选择第一个支持的架构。仅匹配该架构的完整文件名，缺包时不降级到其他包。0.4.3+11 以前的客户端需要手动升级一次。

从固定仓库 [GitHub Releases 接口](https://docs.github.com/en/rest/releases/releases#list-releases) 读取最近一页，最多 100 条、2 MiB。过滤草稿、未授权的预览版与非 APK 发布，按递增构建号判断更新。接受 `android-v`、`android-linux-v` 和 `v` 加三段版本号及构建号的标签。下载地址由固定仓库、标签及文件名构造，仅允许 GitHub 指定的 HTTPS 资产主机跳转。包大小上限 128 MiB。

GitHub 资产摘要用于校验下载完整性。信任依据是与已安装应用一致的 APK 签名。下载完成和点安装时均检查大小、SHA-256、包名、更高的构建号、版本名、单一签名证书和目标架构的原生库。安装包保存在应用私有缓存，限制 [FileProvider](https://developer.android.com/reference/androidx/core/content/FileProvider) 只共享更新目录中的文件，向系统安装器授予临时只读权限。安装需用户确认，不使用静默安装权限。

自动更新和预览版均需显式启用，设置仅保存在本机。Android 使用 GitHub 直发渠道，切换应用商店或签名密钥前须重新审核安装权限与信任边界。[发布步骤](../16-cloud-release.md#android-分架构更新)
