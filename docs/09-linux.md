# Linux TUN 宿主（阶段 7B）

Linux 桌面端启动 Flutter 可执行文件同目录的 `autoclash-proxy`，可选参数 `--tun`。助手以普通用户身份连接 systemd 创建的 `/run/autoclash.sock`。本阶段支持普通代理组和域名、IP、网段规则。助手交叉编译和服务缺失测试见[跨平台接入记录](12-portable-engine.md)。TUN、DNS、切网及故障恢复待真机验收。

## 客户端协议

标准输入输出为 UTF-8，每行一个 JSON 对象。`start` 提交 `sources` 数组（每项包含 `id`、`url`）与 `rules` 数组（每项包含 `domain`、`kind`）。`rules` 更新有序规则。`select` 携带 `node_id`，`auto` 恢复本轮自动首选，`stop` 释放 TUN。输入关闭或助手退出时服务结束当前会话。

`state` 取 `connecting`、`running`、`direct`、`failed`、`stopped`。连接过程中 `message` 提供进度。就绪时返回 `tunnel=true`，`nodes`、`node`、`manual` 沿用 Windows 普通组格式。无有效节点时 `direct` 表示已接管且全部直连。

## 安装预览包

在带 systemd、GTK 3 和 `/dev/net/tun` 的 x86_64 桌面系统使用。先从 [Releases](https://github.com/aoeng/AutoClash/releases) 下载 Linux 包和同名校验文件。从 0.4.1+9 起，云端包已包含 Mihomo、安装脚本和声明文件。先核对发布来源，以下命令使用普通用户终端，仅在安装主机服务时请求管理员权限。

```bash
sha256sum --check AutoClash-0.4.1-9-linux-x64.tar.gz.sha256 &&
mkdir AutoClash-0.4.1-9 &&
tar xzf AutoClash-0.4.1-9-linux-x64.tar.gz -C AutoClash-0.4.1-9 &&
cd AutoClash-0.4.1-9 &&
sha256sum --check components.sha256 &&
sudo bash install-linux.sh "$USER" &&
./autoclash
```

安装会停止已有的 AutoClash 服务，覆盖服务端二进制和 systemd 单元。保留解压目录供以后启动客户端，不要使用 root 身份运行图形界面。引擎对应 [Mihomo v1.19.34 源码](https://github.com/MetaCubeX/mihomo/tree/v1.19.34)。

## 从源码构建和安装

使用带 systemd 和 `/dev/net/tun` 的 x86_64 或 aarch64 Linux 主机。准备 Flutter Linux 桌面工具链、Go 1.27、对应架构的 [Mihomo v1.19.34](https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.34) 解压后可执行文件，以及该文件的可信 SHA-256 校验值。安装脚本校验解压后的可执行文件，压缩包的校验值只适用于压缩包。

在仓库根目录运行以下命令。这里以 x86_64 为例，aarch64 用 `arm64` 替换 `x64`。`MIHOMO_BIN` 和 `MIHOMO_SHA256` 分别指向已准备的文件路径和摘要。

```bash
bash scripts/build-linux.sh
bundle=apps/client/build/linux/x64/release/bundle
sudo bash scripts/install-linux.sh "$USER" "$bundle" "$MIHOMO_BIN" "$MIHOMO_SHA256"
"$bundle/autoclash"
```

安装或升级会停止现有服务及连接，将服务和网络引擎复制到 `/usr/local/lib/autoclash/`，写入 `autoclash.socket` 与 `autoclash.service` 并启用套接字。日常启停由桌面端以普通用户身份完成。需要停用宿主时执行 `sudo systemctl disable --now autoclash.socket` 和 `sudo systemctl stop autoclash.service`。

## 服务权限及生命周期

- systemd 套接字权限 `0600`，所属 UID 为安装时指定的普通用户。服务通过 `SO_PEERCRED` 再检查连接 UID，同一时刻只允许一个控制客户端。TUN 接管的是主机网络，授权用户的开关会影响该主机上其他用户的连接。
- 宿主使用 systemd 临时用户，仅保留 `CAP_NET_ADMIN` 并允许打开 `/dev/net/tun`。引擎路径固定，控制接口为 `0700` 运行目录内的 Unix 套接字。客户端只提交规则、订阅及节点标识。导入时校验 HTTPS 与公网目的地址、过滤节点字段并固定上游 IP。凭证和完整订阅配置只在运行期间处理，Mihomo 通过标准输入接收配置。
- 当前每次开启重新加载订阅并去重，最多 128 份来源及 4096 个不同节点。HTTPS 检测并发 16，每个节点探测上限 5 秒。会话在当前物理网卡地址和新轮次下选优，保留本次助手连接期间最近 20 次同网 HTTPS 结果供排序。协议单行请求最大 1 MiB，完整启动轮次上限 10 分钟。
- 首先在 TUN 关闭时启动并检查引擎版本，先用直连出口启用 `autoclash0`。首个通过 HTTPS 检测的节点可先供规则使用，完成整轮后再按成功率和延迟调整。节点页可在不重启 TUN 的情况下重测当前列表，取消后保留正在使用的出口。只有控制接口确认 TUN 状态、选择器出口、网卡已启用，且内核 UDP 路由查询选中该网卡后才发布就绪状态。当前要求 IPv4 可用，若原网络有 IPv6 出口则同步检查 IPv6 路由。
- 每 4 秒检查物理网络和 TUN 健康。网络变化、引擎退出、控制端断连和停止操作会结束对应会话，先请求关闭 TUN 再退出引擎。规则重载后重新确认出口，失败时停用并通知客户端。切换物理网络后由用户重新开启。Linux 游戏、下载能力分组、后台同步、跨重启缓存和异常域名采集待接入。

## 集中验收

1. 检查普通用户启停、其他 UID 和并发连接拒绝、无订阅直连、订阅故障和空节点回落。开关前后记录 `ip rule` 和 `ip route show table all`，同时比较 IPv6 路由。
2. 使用受控 TCP、UDP、域名、CIDR、DNS 目标检查首次自动选择、手动切换、恢复自动、运行时规则替换和默认直连。分别覆盖 systemd-resolved、普通 resolv.conf、双栈、常见防火墙及双网卡场景。
3. 检查测速取消、网卡切换、关闭 GUI、服务重启、引擎异常退出、升级和重新开启。确认旧轮次结果失效，TUN、策略路由、DNS 和正常联网均恢复，日志中无订阅或凭证。
