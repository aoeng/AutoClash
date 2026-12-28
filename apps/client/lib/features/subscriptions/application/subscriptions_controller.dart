import 'package:flutter/foundation.dart';

import '../domain/subscription_source.dart';
import 'preview_subscriptions.dart';

enum ManualSourceError { invalidUrl, duplicate, missing }

abstract interface class SubscriptionsController implements Listenable {
  List<SubscriptionSource> get sources;
  bool get publicCdn;
  void setPublicCdn(bool enabled);

  void setEnabled(String id, bool enabled);
  void enablePublicSources();

  ManualSourceError? addManualSource(String url);
  ManualSourceError? updateManualSource(String id, String url);
  void removeManualSource(String id);
}

class PreviewSubscriptionsController extends ChangeNotifier
    implements SubscriptionsController {
  static final _httpsHost = RegExp(
    r'^https://[^/?#@%]+(?:[/?#]|$)',
    caseSensitive: false,
  );
  static final _invalidUrlCharacter = RegExp(
    r'[\s\\\x00-\x1f\x7f]|%(?![a-fA-F\d]{2})',
  );

  PreviewSubscriptionsController({
    List<SubscriptionSource>? initialSources,
    bool publicCdn = true,
    this.onPublicSourcesChanged,
    this.onManualSourcesChanged,
  }) : _sources = List.of(initialSources ?? previewSources),
       _publicCdn = publicCdn;

  bool _publicCdn;
  @override
  bool get publicCdn => _publicCdn;

  @override
  void setPublicCdn(bool enabled) {
    if (_publicCdn == enabled) return;
    _publicCdn = enabled;
    onPublicSourcesChanged?.call([
      for (final s in _sources)
        if (!s.isManual && s.enabled) s.id,
    ]);
    notifyListeners();
  }

  List<SubscriptionSource> _sources;
  void restoreSources(List<SubscriptionSource> sources, {bool? publicCdn}) {
    _publicCdn = publicCdn ?? _publicCdn;
    _sources = List.of(sources);
    notifyListeners();
  }

  late int _nextManualId = _sources.length;
  final ValueChanged<List<String>>? onPublicSourcesChanged;
  final VoidCallback? onManualSourcesChanged;

  @override
  List<SubscriptionSource> get sources => List.unmodifiable(_sources);

  void rename(String id, String value) {
    final index = _manualIndex(id);
    if (index < 0 || value.trim().isEmpty || value.length > 64) return;
    _sources[index] = _sources[index].copyWith(name: value.trim());
    onManualSourcesChanged?.call();
    notifyListeners();
  }

  void disableBatch(Set<String> ids) {
    bool manual = false, public = false;
    for (var i = 0; i < _sources.length; i++) {
      final source = _sources[i];
      if (!source.enabled || !ids.contains(source.id)) continue;
      _sources[i] = source.copyWith(enabled: false);
      if (source.isManual) {
        manual = true;
      } else {
        public = true;
      }
    }
    if (manual) onManualSourcesChanged?.call();
    if (public) _savePublicSelection();
    if (public || manual) notifyListeners();
  }

  @override
  void setEnabled(String id, bool enabled) {
    final index = _sources.indexWhere((source) => source.id == id);
    if (index < 0 || _sources[index].enabled == enabled) return;
    final source = _sources[index];
    _sources[index] = source.copyWith(enabled: enabled);
    if (source.isManual) {
      onManualSourcesChanged?.call();
    } else {
      _savePublicSelection();
    }
    notifyListeners();
  }

  @override
  void enablePublicSources() {
    if (!_sources.any((source) => !source.isManual && !source.enabled)) return;
    _sources = [
      for (final source in _sources)
        source.isManual ? source : source.copyWith(enabled: true),
    ];
    _savePublicSelection();
    notifyListeners();
  }

  void _savePublicSelection() {
    onPublicSourcesChanged?.call([
      for (final source in _sources)
        if (!source.isManual && source.enabled) source.id,
    ]);
  }

  @override
  ManualSourceError? addManualSource(String url) => _saveManualSource(url);

  @override
  ManualSourceError? updateManualSource(String id, String url) =>
      _saveManualSource(url, id: id);

  int _manualIndex(String id) =>
      _sources.indexWhere((source) => source.isManual && source.id == id);

  ManualSourceError? _saveManualSource(String url, {String? id}) {
    final index = id == null ? -1 : _manualIndex(id);
    if (id != null && index < 0) return ManualSourceError.missing;
    final normalized = url.trim();
    final address = Uri.tryParse(normalized);
    if (address == null ||
        !_httpsHost.hasMatch(normalized) ||
        address.host.isEmpty ||
        address.port < 1 ||
        address.port > 65535 ||
        _invalidUrlCharacter.hasMatch(normalized)) {
      return ManualSourceError.invalidUrl;
    }
    final previous = index < 0 ? null : _sources[index];
    if (previous?.subscriptionUrl == normalized) return null;
    final key = _requestUri(address);
    for (final source in _sources) {
      if (source.id == id) continue;
      final existing = Uri.tryParse(source.subscriptionUrl);
      if (existing != null && _requestUri(existing) == key) {
        return ManualSourceError.duplicate;
      }
    }
    final source = SubscriptionSource(
      id: id ?? _newManualId(),
      name:
          previous != null &&
              previous.name != Uri.tryParse(previous.subscriptionUrl)?.host
          ? previous.name
          : address.host,
      publisherRepository: '手动添加',
      formatHint: 'auto-detect',
      lastChecked: '未刷新',
      enabled: previous?.enabled ?? true,
      subscriptionUrl: normalized,
      isManual: true,
    );
    if (previous == null) {
      _sources.add(source);
    } else {
      _sources[index] = source;
    }
    onManualSourcesChanged?.call();
    notifyListeners();
    return null;
  }

  // Compare the requested resource without rewriting a signed URL for storage.
  Uri _requestUri(Uri address) {
    final request = address.removeFragment();
    return request.path.isEmpty ? request.replace(path: '/') : request;
  }

  String _newManualId() {
    while (_sources.any((source) => source.id == 'manual-$_nextManualId')) {
      _nextManualId++;
    }
    return 'manual-${_nextManualId++}';
  }

  @override
  void removeManualSource(String id) {
    final index = _manualIndex(id);
    if (index < 0) return;
    _sources.removeAt(index);
    onManualSourcesChanged?.call();
    notifyListeners();
  }
}
