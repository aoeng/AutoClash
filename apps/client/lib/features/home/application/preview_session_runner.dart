import '../../../core/local_service_client.dart';
import '../domain/vpn_snapshot.dart';

/// A single subscription source reference passed into a measuring round. Kept
/// decoupled from the subscriptions feature so the runner only needs an ID and
/// a URL.
typedef SourceRef = ({String id, String url});

/// The observable result of one local preview round. It never implies that a
/// real VPN tunnel was brought up.
class SessionOutcome {
  const SessionOutcome({
    required this.found,
    required this.nodes,
    required this.selected,
  });

  final bool found;
  final List<ProxyNode> nodes;
  final ProxyNode? selected;
}

/// Orchestrates one bounded import + probe round against the local service and
/// maps the result onto the home domain model. A source that fails to import is
/// skipped without aborting the remaining sources.
class PreviewSessionRunner {
  PreviewSessionRunner({
    required this.service,
    this.networkId = 'preview-local',
  });

  final SessionService service;
  final String networkId;

  Future<SessionOutcome> measure(List<SourceRef> sources) async {
    final roundSources = <RoundSource>[];
    for (final source in sources) {
      try {
        final imported = await service.importSubscription(source.url);
        if (imported.nodes.isEmpty) continue;
        roundSources.add(
          RoundSource(sourceId: source.id, nodes: imported.nodes),
        );
      } catch (_) {
        // An unreachable source must not fail the whole round.
      }
    }

    if (roundSources.isEmpty) {
      return const SessionOutcome(found: false, nodes: [], selected: null);
    }

    final result = await service.runRound(
      networkId: networkId,
      roundId: 'round-${DateTime.now().microsecondsSinceEpoch}',
      sources: roundSources,
    );
    return _mapResult(result);
  }

  SessionOutcome _mapResult(RoundResult result) {
    final latencyByFingerprint = <String, int>{
      for (final record in result.results)
        if (record.succeeded) record.fingerprint: record.latencyMs,
    };

    final nodes = <ProxyNode>[
      for (final node in result.nodes)
        ProxyNode(
          name: node.name,
          country: node.country.isEmpty ? '地区未知' : node.country,
          area: node.city.isEmpty ? null : node.city,
          latencyMs: latencyByFingerprint[node.fingerprint],
        ),
    ];

    ProxyNode? selected;
    if (result.found && result.selectedFingerprint.isNotEmpty) {
      for (var index = 0; index < result.nodes.length; index++) {
        if (result.nodes[index].fingerprint == result.selectedFingerprint) {
          selected = nodes[index];
          break;
        }
      }
    }

    return SessionOutcome(
      found: result.found && selected != null,
      nodes: nodes,
      selected: selected,
    );
  }
}
