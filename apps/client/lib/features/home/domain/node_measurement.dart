enum MeasurementStage {
  idle,
  subscriptions,
  preparing,
  https,
  udp,
  download,
  done,
  failed,
  canceled,
}

class ProbeHistoryEntry {
  ProbeHistoryEntry.fromJson(Map<String, dynamic> json)
    : at = DateTime.parse(json['at'] as String).toLocal(),
      passed = json['passed'] == true,
      latencyMs = json['latency_ms'] as int? ?? 0,
      failure = json['failure'] as String?;

  final DateTime at;
  final bool passed;
  final int latencyMs;
  final String? failure;
}

class NodeMeasurement {
  NodeMeasurement.fromJson(Map<String, dynamic> json)
    : id = json['id'] as String?,
      name = json['name'] as String,
      country = json['country'] as String?,
      region = [
        if (json['country'] case final String country) country,
        if (json['city'] case final String city) city,
      ].join(' · '),
      protocol = json['protocol'] as String,
      sourceIds = List<String>.unmodifiable(json['sources'] as List<dynamic>),
      at = DateTime.parse(json['at'] as String).toLocal(),
      passed = json['passed'] == true,
      latencyMs = json['latency_ms'] as int,
      failure = json['failure'] as String?,
      status = json['status'] as String?,
      retryAt = DateTime.tryParse(json['retry_at'] as String? ?? '')?.toLocal(),
      history = List.unmodifiable([
        for (final entry in json['history'] as List? ?? const [])
          ProbeHistoryEntry.fromJson(entry as Map<String, dynamic>),
      ]),
      groups = List<String>.unmodifiable(json['groups'] as List? ?? const []),
      udpReceived = (json['udp'] as Map?)?['received'] as int?,
      udpLatency = (json['udp'] as Map?)?['latency_ms'] as int?,
      udpJitter = (json['udp'] as Map?)?['jitter_ms'] as int?,
      downloadBps = json['download_bps'] as int?;

  final String? id;
  final String name;
  final String? country;
  final String region;
  final String protocol;
  final List<String> sourceIds;
  final DateTime at;
  final bool passed;
  final int latencyMs;
  final String? failure;
  final String? status;
  final DateTime? retryAt;
  final List<ProbeHistoryEntry> history;
  final List<String> groups;
  final int? udpReceived;
  final int? udpLatency;
  final int? udpJitter;
  final int? downloadBps;
}

class LiveProbe {
  const LiveProbe(this.status, this.latencyMs);

  final String status;
  final int? latencyMs;
}

class MeasurementSnapshot {
  const MeasurementSnapshot({
    this.stage = MeasurementStage.idle,
    this.completed = 0,
    this.total = 0,
    this.message,
    this.nodes = const [],
    this.historySaved = false,
    this.tests = const {},
  });

  factory MeasurementSnapshot.decode(
    Map<String, dynamic> json,
    List<NodeMeasurement> previous, {
    Map<String, LiveProbe> previousTests = const {},
  }) {
    final stage = MeasurementStage.values.byName(json['stage'] as String);
    return MeasurementSnapshot(
      stage: stage,
      completed: json['completed'] as int,
      total: json['total'] as int,
      message: json['message'] as String?,
      historySaved: json['history_saved'] == true,
      tests: json['tests'] is Map
          ? Map.unmodifiable({
              for (final entry in (json['tests'] as Map).entries)
                entry.key as String: LiveProbe(
                  entry.value['status'] as String,
                  entry.value['latency_ms'] as int?,
                ),
            })
          : switch (stage) {
              MeasurementStage.https ||
              MeasurementStage.udp ||
              MeasurementStage.download => previousTests,
              _ => const {},
            },
      nodes: json['nodes'] is List || stage == MeasurementStage.done
          ? List.unmodifiable([
              for (final node in json['nodes'] as List<dynamic>? ?? const [])
                NodeMeasurement.fromJson(node as Map<String, dynamic>),
            ])
          : previous,
    );
  }

  final MeasurementStage stage;
  final int completed;
  final int total;
  final String? message;
  final List<NodeMeasurement> nodes;
  final bool historySaved;
  final Map<String, LiveProbe> tests;

  MeasurementSnapshot retainSources(Set<String> keep) {
    final retained = nodes
        .where((node) => node.sourceIds.any(keep.contains))
        .toList(growable: false);
    return MeasurementSnapshot(nodes: retained);
  }

  MeasurementSnapshot withoutDetails() => nodes.isEmpty
      ? this
      : MeasurementSnapshot(
          stage: stage,
          completed: completed,
          total: total,
          message: message,
          historySaved: historySaved,
        );

  bool get busy =>
      stage == MeasurementStage.subscriptions ||
      stage == MeasurementStage.preparing ||
      stage == MeasurementStage.https ||
      stage == MeasurementStage.udp ||
      stage == MeasurementStage.download;
}
