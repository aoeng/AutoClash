# 初始免费来源目录

[`catalog.json`](catalog.json) 是由 AI 于 2026-12-09 从 GitHub 活跃仓库和发布者 README 手工整理的首批公开订阅源。客户端只读取此静态清单，不含 GitHub 搜索程序、自动爬仓库计划任务或运行期间来源发现。

初始清单包含 9 个格式提示或订阅 URL，来自 6 个近期有更新的公开项目。整理时确认这些 URL 由对应项目 README 链接，并对 URL 执行不下载订阅内容的 HTTP HEAD 检查，检查结果为 200。整理过程中不导入节点、收集凭证或声称节点当前可用。源站可以随时停运、改变内容或停止维护。

| 发布者仓库 | 清单端点 | 声明的格式 | 目录中来源 ID |
| --- | --- | --- | --- |
| [Pawdroid/Free-servers](https://github.com/Pawdroid/Free-servers) | 1 | 自动识别 | `pawdroid-free-servers-sub` |
| [free-nodes/v2rayfree](https://github.com/free-nodes/v2rayfree) | 1 | 自动识别 | `free-nodes-v2rayfree-sub` |
| [Leon406/SubCrawler](https://github.com/Leon406/SubCrawler) | 3 | VLESS、Hysteria2 与聚合列表，自动识别 | `leon406-subcrawler-*` |
| [peasoft/NoMoreWalls](https://github.com/peasoft/NoMoreWalls) | 1 | Mihomo YAML | `peasoft-nomorewalls-mihomo` |
| [MahdiBland/V2RayAggregator](https://github.com/mahdibland/V2RayAggregator) | 2 | Mihomo YAML | `mahdibland-shadowsocksaggregator-*` |
| [yaney01/chromego_merge](https://github.com/yaney01/chromego_merge) | 1 | Mihomo YAML | `yaney01-chromego-merge-mihomo` |

为避免未经知情向第三方免费节点请求连接，所有来源默认 `enabled: false`。用户选择启用来源前应阅读其说明。客户端仍在用户网络上解析订阅，然后每次启用逐个进行当前网络的节点验证。未声明上游软件许可证的项目标记 `NOASSERTION`。分发前分别审视本项目的引擎许可证、第三方程序许可证、用户对外访问说明和计划中的商店政策。收录链接不表示 AutoClash 运营这些服务或担保其稳定性。
