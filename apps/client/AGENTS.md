# Flutter 客户端规则

- 客户端使用 `material_ui`，从 `package:material_ui/material_ui.dart` 导入 Material 组件。
- 界面展示实时 VPN 状态前须先有真实服务端快照。演示节点与虚构地区必须有明显的「示例数据」标记，启停控件不显示成已接管真实网络。
- 跨 feature 的状态通过应用级服务或有类型的消息接口管理，不在节点行 widget 里添加网络、订阅或平台隧道业务。
- 运行时节点切换需要立即更新来源状态，并标记当前是自动还是用户手动。本次会话结束后重新自动筛选。
- 新增 Dart 文件后执行 `dart format lib test`、`flutter analyze` 和 `flutter test`。
- Android / Apple Network Extension / Windows Runner 配置需保留 Flutter 标准生成入口，只修改当前功能必要的平台文件。
