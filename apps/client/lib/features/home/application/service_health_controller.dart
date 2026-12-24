import 'package:flutter/foundation.dart';

import '../../../core/local_service_client.dart';

enum ServiceReachability { checking, offline, previewReady }

class ServiceHealthController extends ChangeNotifier {
  ServiceHealthController({required this.client});

  final LocalServiceClient client;

  ServiceReachability _state = ServiceReachability.checking;

  ServiceReachability get state => _state;

  Future<void> refresh() async {
    _state = ServiceReachability.checking;
    notifyListeners();
    try {
      final health = await client.health();
      _state = health.isPreviewReady
          ? ServiceReachability.previewReady
          : ServiceReachability.offline;
    } catch (_) {
      _state = ServiceReachability.offline;
    }
    notifyListeners();
  }
}
