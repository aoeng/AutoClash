import 'dart:convert';
import 'dart:io';

import 'package:autoclash/core/local_service_client.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('local service client talks to the Go loopback API', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    addTearDown(server.close);

    server.listen((request) async {
      final response = request.response;
      response.headers.contentType = ContentType.json;

      switch (request.uri.path) {
        case '/healthz':
          response.write(
            jsonEncode({
              'app': 'AutoClash',
              'service': 'local-preview-ready',
              'tunnel': 'not-connected',
            }),
          );
        case '/v1/preview/import':
          final body = await utf8.decoder.bind(request).join();
          final decoded = jsonDecode(body) as Map<String, dynamic>;
          expect(decoded['url'], isNotEmpty);
          response.write(
            jsonEncode({
              'format': 'text',
              'nodes': [
                {
                  'name': '东京',
                  'type': 'trojan',
                  'server': 'example.com',
                  'port': 443,
                  'fingerprint': 'fp-1',
                },
              ],
            }),
          );
        case '/v1/preview/round':
          response.write(
            jsonEncode({
              'found': true,
              'mode': 'automatic',
              'tunnel': 'not-connected',
              'nodes': [
                {
                  'node': {
                    'name': '东京',
                    'type': 'trojan',
                    'server': 'example.com',
                    'port': 443,
                    'fingerprint': 'fp-1',
                  },
                  'source_ids': ['s1'],
                },
              ],
              'results': [
                {'fingerprint': 'fp-1', 'succeeded': true, 'latency_ms': 20},
              ],
              'selected': {'id': 'fp-1', 'name': '东京', 'latency_ms': 20},
            }),
          );
        case '/v1/preview/rules/normalize':
          final body = await utf8.decoder.bind(request).join();
          final decoded = jsonDecode(body) as Map<String, dynamic>;
          final rules = decoded['rules'] as List<dynamic>;
          expect(rules.first['domain'], '*.Example.COM.');
          response.write(
            jsonEncode({
              'rules': [
                {'domain': 'example.com', 'kind': 'subdomains'},
                {
                  'domain': 'co.uk',
                  'kind': 'subtree',
                  'error': 'public suffix',
                },
              ],
            }),
          );
        default:
          response.statusCode = HttpStatus.notFound;
      }

      await response.close();
    });

    final client = LocalServiceClient(
      baseUrl: 'http://127.0.0.1:${server.port}',
      client: HttpClient(),
    );

    final health = await client.health();
    expect(health.isPreviewReady, isTrue);
    expect(health.tunnel, 'not-connected');

    final imported = await client.importSubscription('https://example.com/sub');
    expect(imported.format, 'text');
    expect(imported.nodes.single.name, '东京');

    final round = await client.runRound(
      networkId: 'wifi',
      roundId: 'round-1',
      sources: [RoundSource(sourceId: 's1', nodes: imported.nodes)],
    );
    expect(round.found, isTrue);
    expect(round.mode, 'automatic');
    expect(round.results.single.succeeded, isTrue);
    expect(round.selectedFingerprint, 'fp-1');

    final normalized = await client.normalizeRules([
      const RuleInput(domain: '*.Example.COM.', kind: ''),
      const RuleInput(domain: 'co.uk', kind: 'subtree'),
    ]);
    expect(normalized, hasLength(2));
    expect(normalized.first.domain, 'example.com');
    expect(normalized.first.kind, 'subdomains');
    expect(normalized.first.hasError, isFalse);
    expect(normalized.last.hasError, isTrue);
  });
}
