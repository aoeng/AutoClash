import '../domain/subscription_source.dart';

const previewSources = <SubscriptionSource>[
  SubscriptionSource(
    id: 'pawdroid-free-servers-sub',
    name: 'Pawdroid 免费节点',
    publisherRepository: 'github.com/Pawdroid/Free-servers',
    formatHint: 'auto-detect',
    lastChecked: '2026-12-09',
    enabled: false,
    subscriptionUrl:
        'https://raw.githubusercontent.com/Pawdroid/Free-servers/main/sub',
  ),
  SubscriptionSource(
    id: 'free-nodes-v2rayfree-sub',
    name: 'free-nodes/v2rayfree 免费节点',
    publisherRepository: 'github.com/free-nodes/v2rayfree',
    formatHint: 'auto-detect',
    lastChecked: '2026-12-09',
    enabled: false,
    subscriptionUrl:
        'https://raw.githubusercontent.com/free-nodes/v2rayfree/main/sub',
  ),
  SubscriptionSource(
    id: 'leon406-subcrawler-vless',
    name: 'Leon406/SubCrawler VLESS',
    publisherRepository: 'github.com/Leon406/SubCrawler',
    formatHint: 'auto-detect',
    lastChecked: '2026-12-09',
    enabled: false,
    subscriptionUrl: 'https://raw.githubusercontent.com/Leon406/SubCrawler/master/sub/share/vless',
  ),
  SubscriptionSource(
    id: 'peasoft-nomorewalls-mihomo',
    name: 'peasoft/NoMoreWalls Mihomo',
    publisherRepository: 'github.com/peasoft/NoMoreWalls',
    formatHint: 'mihomo-yaml',
    lastChecked: '2026-12-09',
    enabled: false,
    subscriptionUrl: 'https://raw.githubusercontent.com/peasoft/NoMoreWalls/master/list.meta.yml',
  ),
  SubscriptionSource(
    id: 'mahdibland-eternity',
    name: 'MahdiBland Eternity Mihomo',
    publisherRepository: 'github.com/mahdibland/V2RayAggregator',
    formatHint: 'mihomo-yaml',
    lastChecked: '2026-12-09',
    enabled: false,
    subscriptionUrl: 'https://raw.githubusercontent.com/mahdibland/ShadowsocksAggregator/master/Eternity.yml',
  ),
  SubscriptionSource(
    id: 'yaney01-chromego-merge',
    name: 'yaney01/chromego_merge Mihomo',
    publisherRepository: 'github.com/yaney01/chromego_merge',
    formatHint: 'mihomo-yaml',
    lastChecked: '2026-12-09',
    enabled: false,
    subscriptionUrl: 'https://raw.githubusercontent.com/yaney01/chromego_merge/main/sub/merged_proxies_new.yaml',
  ),
];
