<p align="center">
  <a href="https://github.com/aoeng/AutoClash/releases/tag/v0.4.5%2B13"><img src="docs/design/routing.svg" width="100%" alt="AutoClash routes traffic directly or through a proxy, game or media group"></a>
</p>

<p align="center">
  <strong>Choose which sites and apps need a proxy. Let AutoClash pick a node.</strong><br>
  A cross-platform Mihomo client built with Flutter and Go. The app interface is in Chinese.
</p>

<p align="center">
  <a href="https://github.com/aoeng/AutoClash/releases/tag/v0.4.5%2B13">Download Beta 2</a> · <a href="README.md">简体中文</a> · <a href="https://github.com/aoeng/AutoClash/issues">Report an issue</a>
</p>

## Try AutoClash 0.4.5+13

**Upgrading on Windows?** After installing Beta 2, update the Windows TUN service to 2.13 in Settings. Keep AutoClash in the tray for faster reconnection.

| Device | Download | Before you install |
| --- | --- | --- |
| Windows 11 x64 | [Installer](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-windows-x64.exe) | The installer has no publisher signature. TUN requires the Windows service. |
| macOS 13+ | [Universal ZIP](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-macos-universal.zip) | Intel and Apple silicon. Ad hoc signed, without Apple notarization. Both modes need administrator approval. |
| Linux x64 | [Archive](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-linux-x64.tar.gz) | Requires systemd, GTK 3 and TUN. Follow the [installation steps](docs/09-linux.md#安装预览包). |
| Android 7.0+ | [ARM64](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-android-arm64-v8a.apk) · [ARM 32-bit](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-android-armeabi-v7a.apk) · [x86_64](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-android-x86_64.apk) | Install one signed APK. Most recent phones use ARM64. |

Check the [release notes](https://github.com/aoeng/AutoClash/releases/tag/v0.4.5%2B13) and [SHA-256 checksums](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/SHA256SUMS.txt) before installing. Beta builds are separate from stable updates.

**iOS developers** can download the [unsigned arm64 archive](https://github.com/aoeng/AutoClash/releases/download/v0.4.5%2B13/AutoClash-0.4.5-13-ios-arm64-unsigned.zip). It requires Apple signing and Network Extension entitlements and cannot be installed directly on an iPhone.

## Connect while checks continue

AutoClash starts using a working node while it checks the rest of your subscription in the background. You can pick a node manually and return to automatic selection at any time.

<p align="center">
  <img src="docs/design/desktop-dark.png" width="74%" alt="Dark desktop home screen with the tunnel off">
  <img src="docs/design/narrow-light.png" width="23%" alt="Light narrow layout with the tunnel off">
  <br><sub>Flutter UI test captures with no active subscription.</sub>
</p>

On **Windows**, use separate routing groups for browsing, gaming and downloads. For example, send a game through a node with a stable UDP connection and its updater through a higher-throughput node. Control the connection and switch nodes from the tray.

**macOS, Linux and Android** use one proxy group with domain, IP and subnet rules. macOS can save subscriptions and rules in the login keychain. On Linux and Android, edits last for the current app session.

## First connection

1. Open **订阅** (Subscriptions) and add a trusted HTTPS subscription. AutoClash does not operate proxy servers. Public sources are off by default.
2. On Windows and macOS, choose the system proxy for apps that respect system settings, or TUN for IP traffic including UDP. On Windows, install the TUN service in **设置** (Settings) before using TUN.
3. Add a domain in **规则** (Rules). Turn on the home screen switch and approve the system prompt. Select **当前节点** (Current node) to inspect your options.

> [!IMPORTANT]
> Unmatched traffic goes directly to its destination. If no node is available, affected traffic also falls back to a direct connection, which can expose your network IP. AutoClash has no kill switch. See the [privacy and usage notice in Chinese](DISCLAIMER.md).

When [filing an issue](https://github.com/aoeng/AutoClash/issues/new), include your OS, CPU, app version and steps to reproduce. Remove subscription URLs, credentials and personal network details.

## License

Unless otherwise noted, AutoClash's original source code is licensed under the [GNU General Public License, version 3 only](LICENSE) (`GPL-3.0-only`).

Third-party components and rule data retain their respective licenses. The project license grants no right to use third-party subscriptions or nodes.
