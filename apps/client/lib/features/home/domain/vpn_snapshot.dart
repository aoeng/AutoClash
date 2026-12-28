enum VpnPhase { preview, stopped, connecting, running, noNodes, failed }

enum NodeSelectionKind { automatic, manual }

class ProxyNode {
  const ProxyNode({
    required this.name,
    required this.country,
    this.area,
    this.latencyMs,
    this.probeStatus,
    this.selectionKind = NodeSelectionKind.automatic,
    this.id,
  });

  final String name;
  final String country;
  final String? area;
  final int? latencyMs;
  final String? probeStatus;
  final NodeSelectionKind selectionKind;
  final String? id;

  String get selectionId => id ?? name;

  String get region {
    final normalizedArea = area?.trim();
    if (normalizedArea == null || normalizedArea.isEmpty) return country;
    return '$country · $normalizedArea';
  }

  bool get selectable => probeStatus == null || probeStatus == 'passed';

  String get latencyLabel => switch (probeStatus) {
    'queued' => '排队中',
    'deferred' => '暂缓测速',
    'testing' => '测速中',
    'failed' => '不可用',
    _ => latencyMs == null ? '—' : '$latencyMs ms',
  };

  ProxyNode copyWith({NodeSelectionKind? selectionKind}) {
    return ProxyNode(
      name: name,
      country: country,
      area: area,
      latencyMs: latencyMs,
      probeStatus: probeStatus,
      selectionKind: selectionKind ?? this.selectionKind,
      id: id,
    );
  }
}

class DomainSuggestion {
  const DomainSuggestion({
    required this.host,
    required this.failureStage,
    this.proxied = false,
  });

  final String host;
  final String failureStage;
  final bool proxied;

  DomainSuggestion copyWith({bool? proxied}) {
    return DomainSuggestion(
      host: host,
      failureStage: failureStage,
      proxied: proxied ?? this.proxied,
    );
  }
}

class VpnSnapshot {
  const VpnSnapshot({
    required this.phase,
    this.node,
    this.nodes = const [],
    this.suggestions = const [],
    this.message,
  });

  final VpnPhase phase;
  final ProxyNode? node;
  final List<ProxyNode> nodes;
  final List<DomainSuggestion> suggestions;
  final String? message;

  VpnSnapshot copyWith({
    VpnPhase? phase,
    ProxyNode? node,
    List<ProxyNode>? nodes,
    List<DomainSuggestion>? suggestions,
    String? message,
  }) {
    return VpnSnapshot(
      phase: phase ?? this.phase,
      node: node ?? this.node,
      nodes: nodes ?? this.nodes,
      suggestions: suggestions ?? this.suggestions,
      message: message ?? this.message,
    );
  }
}
