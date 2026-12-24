import 'dart:async';

typedef Preferences = Map<String, dynamic>;

/// Coalesce UI edits, but serialize durable writes and explicit flushes.
class PreferenceWriter {
  PreferenceWriter(this._write, this._onFailure);

  final Future<bool> Function(Preferences) _write;
  final void Function() _onFailure;
  Future<void> _tail = Future.value();
  Preferences? _latest;
  Timer? _timer;

  void schedule(Preferences snapshot) {
    _latest = snapshot;
    _timer?.cancel();
    _timer = Timer(const Duration(milliseconds: 300), flush);
  }

  Future<void> flush() {
    _timer?.cancel();
    _timer = null;
    final snapshot = _latest;
    _latest = null;
    if (snapshot != null) {
      _tail = _tail.then((_) async {
        var saved = false;
        try {
          saved = await _write(snapshot);
        } on Object {
          // Keep the queue usable after a helper failure.
        }
        if (!saved) _onFailure();
      });
    }
    return _tail;
  }

  Future<bool> replace(Preferences snapshot) {
    final pending = flush().then((_) => _write(snapshot));
    _tail = pending.then<void>((_) {}, onError: (Object _) {});
    return pending;
  }
}
