import '../domain/vpn_snapshot.dart';

const fastestPreviewNode = ProxyNode(
  name: '东京 · 樱花-03',
  country: '日本',
  area: '东京',
  latencyMs: 42,
);

const previewNodes = <ProxyNode>[
  fastestPreviewNode,
  ProxyNode(name: '新加坡 · 狮城-12', country: '新加坡', area: '新加坡', latencyMs: 68),
  ProxyNode(name: '洛杉矶 · 西岸-08', country: '美国', area: '洛杉矶', latencyMs: 183),
  ProxyNode(name: '边缘-07', country: '地区未知', latencyMs: 57),
];

const previewSuggestions = <DomainSuggestion>[
  DomainSuggestion(host: 'www.google.com', failureStage: '连接超时'),
  DomainSuggestion(host: 'github.com', failureStage: 'DNS 解析失败'),
  DomainSuggestion(host: 'api.openai.com', failureStage: '连接被重置'),
];

const runningSuggestion = DomainSuggestion(
  host: 'chat.example.org',
  failureStage: 'DNS 超时 · 3 次',
);

const previewSnapshot = VpnSnapshot(
  phase: VpnPhase.preview,
  node: fastestPreviewNode,
  nodes: previewNodes,
  suggestions: previewSuggestions,
);

VpnSnapshot snapshotForPhase(VpnPhase phase) {
  switch (phase) {
    case VpnPhase.preview:
      return previewSnapshot;
    case VpnPhase.stopped:
      return const VpnSnapshot(phase: VpnPhase.stopped, nodes: previewNodes);
    case VpnPhase.connecting:
      return const VpnSnapshot(phase: VpnPhase.connecting, nodes: previewNodes);
    case VpnPhase.running:
      return const VpnSnapshot(
        phase: VpnPhase.running,
        node: fastestPreviewNode,
        nodes: previewNodes,
        suggestions: [runningSuggestion],
      );
    case VpnPhase.noNodes:
      return const VpnSnapshot(phase: VpnPhase.noNodes, message: '暂无可用的代理节点');
    case VpnPhase.failed:
      return const VpnSnapshot(
        phase: VpnPhase.failed,
        message: '系统网络权限被拒绝',
        nodes: previewNodes,
      );
  }
}
