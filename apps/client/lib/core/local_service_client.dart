import 'dart:convert';
import 'dart:io';

class LocalServiceException implements Exception {
  const LocalServiceException(this.statusCode, this.message);

  final int statusCode;
  final String message;

  @override
  String toString() => 'LocalServiceException($statusCode): $message';
}

class ServiceHealth {
  const ServiceHealth({
    required this.app,
    required this.service,
    required this.tunnel,
  });

  final String app;
  final String service;
  final String tunnel;

  bool get isPreviewReady => service == 'local-preview-ready';

  factory ServiceHealth.fromJson(Map<String, dynamic> json) => ServiceHealth(
    app: json['app'] as String? ?? '',
    service: json['service'] as String? ?? '',
    tunnel: json['tunnel'] as String? ?? '',
  );
}

class SubscriptionNode {
  const SubscriptionNode({
    required this.name,
    required this.type,
    required this.server,
    required this.port,
    required this.fingerprint,
    this.country = '',
    this.city = '',
  });

  final String name;
  final String type;
  final String server;
  final int port;
  final String fingerprint;
  final String country;
  final String city;

  factory SubscriptionNode.fromJson(Map<String, dynamic> json) =>
      SubscriptionNode(
        name: json['name'] as String? ?? '',
        type: json['type'] as String? ?? '',
        server: json['server'] as String? ?? '',
        port: (json['port'] as num?)?.toInt() ?? 0,
        fingerprint: json['fingerprint'] as String? ?? '',
        country: json['country'] as String? ?? '',
        city: json['city'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
    'name': name,
    'type': type,
    'server': server,
    'port': port,
    'fingerprint': fingerprint,
    'country': country,
    'city': city,
  };
}

class ImportResult {
  const ImportResult({required this.format, required this.nodes});

  final String format;
  final List<SubscriptionNode> nodes;

  factory ImportResult.fromJson(Map<String, dynamic> json) => ImportResult(
    format: json['format'] as String? ?? '',
    nodes: [
      for (final node in (json['nodes'] as List<dynamic>? ?? const []))
        SubscriptionNode.fromJson(node as Map<String, dynamic>),
    ],
  );
}

class RoundSource {
  const RoundSource({required this.sourceId, required this.nodes});

  final String sourceId;
  final List<SubscriptionNode> nodes;

  Map<String, dynamic> toJson() => {
    'source_id': sourceId,
    'nodes': [for (final node in nodes) node.toJson()],
  };
}

class ProbeRecord {
  const ProbeRecord({
    required this.fingerprint,
    required this.succeeded,
    required this.latencyMs,
    required this.err,
  });

  final String fingerprint;
  final bool succeeded;
  final int latencyMs;
  final String err;

  factory ProbeRecord.fromJson(Map<String, dynamic> json) => ProbeRecord(
    fingerprint: json['fingerprint'] as String? ?? '',
    succeeded: json['succeeded'] as bool? ?? false,
    latencyMs: (json['latency_ms'] as num?)?.toInt() ?? 0,
    err: json['err'] as String? ?? '',
  );
}

class RoundResult {
  const RoundResult({
    required this.found,
    required this.mode,
    required this.tunnel,
    required this.nodes,
    required this.results,
    required this.selectedFingerprint,
  });

  final bool found;
  final String mode;
  final String tunnel;
  final List<SubscriptionNode> nodes;
  final List<ProbeRecord> results;
  final String selectedFingerprint;

  factory RoundResult.fromJson(Map<String, dynamic> json) => RoundResult(
    found: json['found'] as bool? ?? false,
    mode: json['mode'] as String? ?? '',
    tunnel: json['tunnel'] as String? ?? '',
    nodes: [
      for (final node in (json['nodes'] as List<dynamic>? ?? const []))
        SubscriptionNode.fromJson(
          ((node as Map<String, dynamic>)['node'] as Map<String, dynamic>?) ??
              const {},
        ),
    ],
    results: [
      for (final result in (json['results'] as List<dynamic>? ?? const []))
        ProbeRecord.fromJson(result as Map<String, dynamic>),
    ],
    selectedFingerprint:
        (json['selected'] as Map<String, dynamic>?)?['id'] as String? ?? '',
  );
}

class RuleInput {
  const RuleInput({required this.domain, required this.kind});

  final String domain;
  final String kind;

  Map<String, dynamic> toJson() => {'domain': domain, 'kind': kind};
}

class RuleNormalization {
  const RuleNormalization({
    required this.domain,
    required this.kind,
    required this.error,
  });

  final String domain;
  final String kind;
  final String error;

  bool get hasError => error.isNotEmpty;

  factory RuleNormalization.fromJson(Map<String, dynamic> json) =>
      RuleNormalization(
        domain: json['domain'] as String? ?? '',
        kind: json['kind'] as String? ?? '',
        error: json['error'] as String? ?? '',
      );
}

/// The subset of the local service used by a measuring session. Kept as an
/// interface so the session runner can be tested against a fake service.
abstract interface class SessionService {
  Future<ImportResult> importSubscription(String url);

  Future<RoundResult> runRound({
    required String networkId,
    required String roundId,
    required List<RoundSource> sources,
  });
}

class LocalServiceClient implements SessionService {
  LocalServiceClient({
    this.baseUrl = 'http://127.0.0.1:48732',
    HttpClient? client,
  }) : _client = client ?? HttpClient();

  final String baseUrl;
  final HttpClient _client;

  Future<ServiceHealth> health() async {
    final json = await _getJson('/healthz');
    return ServiceHealth.fromJson(json);
  }

  @override
  Future<ImportResult> importSubscription(String url) async {
    final json = await _postJson('/v1/preview/import', {'url': url});
    return ImportResult.fromJson(json);
  }

  @override
  Future<RoundResult> runRound({
    required String networkId,
    required String roundId,
    required List<RoundSource> sources,
  }) async {
    final json = await _postJson('/v1/preview/round', {
      'network_id': networkId,
      'round_id': roundId,
      'sources': [for (final source in sources) source.toJson()],
    });
    return RoundResult.fromJson(json);
  }

  Future<List<RuleNormalization>> normalizeRules(List<RuleInput> rules) async {
    final json = await _postJson('/v1/preview/rules/normalize', {
      'rules': [for (final rule in rules) rule.toJson()],
    });
    return [
      for (final item in (json['rules'] as List<dynamic>? ?? const []))
        RuleNormalization.fromJson(item as Map<String, dynamic>),
    ];
  }

  Future<Map<String, dynamic>> _getJson(String path) async {
    final request = await _client.getUrl(Uri.parse('$baseUrl$path'));
    return _readJsonResponse(request);
  }

  Future<Map<String, dynamic>> _postJson(
    String path,
    Map<String, dynamic> body,
  ) async {
    final request = await _client.postUrl(Uri.parse('$baseUrl$path'));
    request.headers.contentType = ContentType.json;
    request.write(jsonEncode(body));
    return _readJsonResponse(request);
  }

  Future<Map<String, dynamic>> _readJsonResponse(
    HttpClientRequest request,
  ) async {
    final response = await request.close();
    final text = await response.transform(utf8.decoder).join();
    if (response.statusCode < 200 || response.statusCode >= 300) {
      throw LocalServiceException(response.statusCode, text);
    }
    if (text.trim().isEmpty) {
      return const {};
    }
    return jsonDecode(text) as Map<String, dynamic>;
  }
}
