# Android 大文件上传中断时的备用流程

用于已在本机签名并校验的 Android 预览版。原始未签名 APK 必须来自标签所指提交的成功主分支构建。私钥留在签名机，GitHub 只接收已签名文件中与原包不同的数据块。每个架构独立操作。

1. 保留同次构建的未签名 APK 和[本地签名后的 APK](../docs/10-android.md)，在两者所在目录使用 Python 3 运行以下命令。脚本路径指向本仓库的 [apk-transfer.py](apk-transfer.py)。

   ```sh
   python apk-transfer.py pack AutoClash-0.4.2-10-android-arm64-v8a-unsigned.apk AutoClash-0.4.2-10-android-arm64-v8a.apk AutoClash-0.4.2-10-android-arm64-v8a.apk.blocks.zip
   ```

2. 为同一个提交建立 `android-v0.4.2+10` 格式的轻量标签，创建勾选预发布的 Release 草稿。上传生成的 `.apk.blocks.zip` 及最终签名包的 `.apk.sha256`。请按实际版本替换文件名和标签。
3. 从主分支手动运行[传输工作流](../.github/workflows/android-transfer.yml)，传入构建记录 ID、草稿 ID、对应架构和本地签名 APK 的小写 SHA-256。仅旧通用包选 `universal`。工作流限制数据块压缩包小于 32 MiB，重组文件后检查完整摘要和发布证书，验证成功才上传到草稿。工作流不会签名或发布。
4. 核对上传的 APK 和校验文件与本地完全一致。发布预览版前移除草稿内的临时 `.blocks.zip`，保留签名 APK 和校验文件。
