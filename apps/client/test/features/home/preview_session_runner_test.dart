import 'package:autoclash/core/local_service_client.dart';
import 'package:autoclash/features/home/application/preview_session_runner.dart';
import 'package:flutter_test/flutter_test.dart';

class _FakeService implements SessionService {
  _FakeService({this.failingUrl, this.failRound = false});

  final String? failingUrl;
  final bool failRound;

  @override
  Future<ImportResult> importSubscription(String url) async {
    if (url == failingUrl) {
      throw const LocalServiceException(500, 'boom');
    }
    return const ImportResult(
      format: 'text',
      nodes: [
        SubscriptionNode(
          name: '东京',
          type: 'trojan',
          server: 'tokyo.example',
          port: 443,
          fingerprint: 'fp-tokyo',
          country: '日本',
          city: '东京',
        ),
        SubscriptionNode(
          name: '新加坡',
          type: 'trojan',
          server: 'sg.example',
          port: 443,
          fingerprint: 'fp-sg',
          country: '新加坡',
        ),
      ],
    );
  }

  @override
  Future<RoundResult> runRound({
    required String networkId,
    required String roundId,
    required List<RoundSource> sources,
  }) async {
    if (failRound) {
      throw const LocalServiceException(502, 'round failed');
    }
    return const RoundResult(
      found: true,
      mode: 'automatic',
      tunnel: 'not-connected',
      nodes: [
        SubscriptionNode(
          name: '东京',
          type: 'trojan',
          server: 'tokyo.example',
          port: 443,
          fingerprint: 'fp-tokyo',
          country: '日本',
          city: '东京',
        ),
        SubscriptionNode(
          name: '新加坡',
          type: 'trojan',
          server: 'sg.example',
          port: 443,
          fingerprint: 'fp-sg',
          country: '新加坡',
        ),
      ],
      results: [
        ProbeRecord(
          fingerprint: 'fp-tokyo',
          succeeded: true,
          latencyMs: 30,
          err: '',
        ),
        ProbeRecord(
          fingerprint: 'fp-sg',
          succeeded: true,
          latencyMs: 80,
          err: '',
        ),
      ],
      selectedFingerprint: 'fp-tokyo',
    );
  }
}

void main() {
  test('empty source list yields an empty direct-only outcome', () async {
    final runner = PreviewSessionRunner(service: _FakeService());
    final outcome = await runner.measure(const []);

    expect(outcome.found, isFalse);
    expect(outcome.nodes, isEmpty);
    expect(outcome.selected, isNull);
  });

  test('maps nodes and the selected candidate from the round result', () async {
    final runner = PreviewSessionRunner(service: _FakeService());
    final outcome = await runner.measure([
      (id: 's1', url: 'https://example.test/sub'),
    ]);

    expect(outcome.found, isTrue);
    expect(outcome.nodes, hasLength(2));
    expect(outcome.selected?.name, '东京');
    expect(outcome.selected?.latencyMs, 30);
    expect(outcome.nodes.first.country, '日本');
    expect(outcome.nodes.first.area, '东京');
    expect(outcome.nodes.last.country, '新加坡');
  });

  test('a failing source is skipped without aborting the round', () async {
    final runner = PreviewSessionRunner(
      service: _FakeService(failingUrl: 'https://broken.test/sub'),
    );
    final outcome = await runner.measure([
      (id: 'broken', url: 'https://broken.test/sub'),
      (id: 'ok', url: 'https://ok.test/sub'),
    ]);

    expect(outcome.found, isTrue);
    expect(outcome.nodes, hasLength(2));
  });

  test('a round failure propagates to the caller', () async {
    final runner = PreviewSessionRunner(service: _FakeService(failRound: true));

    await expectLater(
      runner.measure([(id: 's1', url: 'https://example.test/sub')]),
      throwsA(isA<LocalServiceException>()),
    );
  });
}
