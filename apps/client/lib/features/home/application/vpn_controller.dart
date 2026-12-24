import 'package:flutter/foundation.dart';

import '../domain/vpn_snapshot.dart';
import 'preview_data.dart';

abstract interface class VpnController implements Listenable {
  VpnSnapshot get snapshot;

  void toggle();

  void selectNode(ProxyNode node);

  void proxyDomain(DomainSuggestion suggestion);
}

class PreviewVpnController extends ChangeNotifier implements VpnController {
  PreviewVpnController({VpnSnapshot? initial})
    : _snapshot = initial ?? previewSnapshot;

  VpnSnapshot _snapshot;

  @override
  VpnSnapshot get snapshot => _snapshot;

  void previewPhase(VpnPhase phase) {
    _snapshot = snapshotForPhase(phase);
    notifyListeners();
  }

  @override
  void toggle() {
    // Real TUN / VPN control is intentionally not wired in this preview.
  }

  @override
  void selectNode(ProxyNode node) {
    _snapshot = _snapshot.copyWith(
      node: node.copyWith(selectionKind: NodeSelectionKind.manual),
    );
    notifyListeners();
  }

  @override
  void proxyDomain(DomainSuggestion suggestion) {
    final suggestions = _snapshot.suggestions
        .map(
          (item) => item.host == suggestion.host
              ? item.copyWith(proxied: true)
              : item,
        )
        .toList(growable: false);
    _snapshot = _snapshot.copyWith(suggestions: suggestions);
    notifyListeners();
  }
}
