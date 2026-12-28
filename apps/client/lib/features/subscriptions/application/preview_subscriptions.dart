import '../domain/subscription_source.dart';

const previewSources = <SubscriptionSource>[
  SubscriptionSource(
    id: '735754647-free-nodes-mihomo',
    name: 'Free-Nodes · 735754647',
    publisherRepository: 'github.com/735754647/Free-Nodes',
    formatHint: 'mihomo-yaml',
    lastChecked: '2026-12-28',
    enabled: false,
    subscriptionUrl: 'https://735754647.github.io/Free-Nodes/clash.yaml',
  ),
  SubscriptionSource(
    id: 'pawdroid-free-servers-sub',
    name: 'Pawdroid 免费节点',
    publisherRepository: 'github.com/Pawdroid/Free-servers',
    formatHint: 'auto-detect',
    lastChecked: '2026-12-28',
    enabled: false,
    subscriptionUrl:
        'https://raw.githubusercontent.com/Pawdroid/Free-servers/main/sub',
  ),
  SubscriptionSource(
    id: 'zhuhaiuk-free-nodes-mihomo',
    name: 'Zhuhai Free Nodes',
    publisherRepository: 'github.com/zhuhaiuk/free-nodes',
    formatHint: 'mihomo-yaml',
    lastChecked: '2026-12-28',
    enabled: false,
    subscriptionUrl: 'https://raw.githubusercontent.com/zhuhaiuk/free-nodes/main/clash_config.yaml',
  ),
];
