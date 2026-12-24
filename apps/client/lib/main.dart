import 'dart:io';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'app/autoclash_app.dart';
import 'features/subscriptions/domain/subscription_source.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  var sources = const <SubscriptionSource>[];
  if (!Platform.isWindows) {
    try {
      sources = readCatalog(
        await rootBundle.loadString('assets/source-catalog.json'),
      );
    } on Object {
      // A missing catalog must never enable preview or third-party sources.
      debugPrint('无法读取内置订阅目录');
    }
  }
  runApp(AutoClashApp(bundledSources: sources));
}
