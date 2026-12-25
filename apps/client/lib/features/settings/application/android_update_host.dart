import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';

import '../domain/android_release.dart';

typedef AndroidDevice = ({
  String version,
  int build,
  List<String> abis,
  bool automatic,
  bool previews,
});

enum InstallResult { opened, permission, invalid, retry }

bool allowedApkRedirect(Uri uri) =>
    uri.scheme == 'https' &&
    uri.port == 443 &&
    uri.userInfo.isEmpty &&
    const {
      'release-assets.githubusercontent.com',
      'objects.githubusercontent.com',
    }.contains(uri.host);

class AndroidUpdateHost {
  static const _channel = MethodChannel('autoclash/android_updates');
  static final _feed = Uri.https(
    'api.github.com',
    '/repos/aoeng/AutoClash/releases',
    {'per_page': '100'},
  );
  late Directory _directory;

  Future<AndroidDevice> info() async {
    final data = (await _channel.invokeMapMethod<String, dynamic>('info'))!;
    _directory = Directory(data['directory'] as String);
    return (
      version: data['version'] as String,
      build: data['build'] as int,
      abis: List<String>.from(data['abis']),
      automatic: data['automatic'] as bool,
      previews: data['previews'] as bool,
    );
  }

  Future<void> save(bool automatic, bool previews) async {
    final saved = await _channel.invokeMethod<bool>('settings', {
      'automatic': automatic,
      'previews': previews,
    });
    if (saved != true) throw const FileSystemException();
  }

  Stream<List<int>> _get(Uri uri, {int? expected}) async* {
    final client = HttpClient()
      ..connectionTimeout = const Duration(seconds: 12)
      ..userAgent = 'AutoClash-Android';
    final timeout = Timer(
      expected == null ? const Duration(seconds: 30) : const Duration(minutes: 5),
      () => client.close(force: true),
    );
    try {
      for (var redirects = 0; ; redirects++) {
        final request = await client.getUrl(uri);
        request.followRedirects = false;
        final response = await request.close();
        if (response.isRedirect && expected != null && redirects < 3) {
          final location = response.headers.value(HttpHeaders.locationHeader);
          if (location == null || !allowedApkRedirect(Uri.parse(location))) {
            throw const FormatException();
          }
          uri = Uri.parse(location);
          await response.drain<void>();
          continue;
        }
        if (response.statusCode != HttpStatus.ok) {
          throw const HttpException('Update unavailable');
        }
        var bytes = 0;
        await for (final part in response.timeout(const Duration(seconds: 25))) {
          bytes += part.length;
          if (bytes > (expected ?? 2 * 1024 * 1024)) {
            throw const FormatException();
          }
          yield part;
        }
        if (expected != null && bytes != expected) {
          throw const FormatException();
        }
        return;
      }
    } finally {
      timeout.cancel();
      client.close(force: true);
    }
  }

  Future<List<dynamic>> releases() async {
    final result = jsonDecode(await utf8.decodeStream(_get(_feed)));
    if (result is! List) throw const FormatException();
    return result;
  }

  Future<String?> _verify(AndroidRelease apk, String method) =>
      _channel.invokeMethod<String>(method, {
        'build': apk.build,
        'version': apk.version,
        'abi': apk.abi,
        'size': apk.size,
        'sha256': apk.sha256,
      });

  Future<void> download(AndroidRelease apk, void Function(int) progress) async {
    final file = File('${_directory.path}/${apk.build}-${apk.sha256}.apk');
    if (await file.exists() && await _verify(apk, 'verify') == 'ready') {
      return;
    }
    await _directory.create(recursive: true);
    final partial = File('${file.path}.part');
    try {
      final output = await partial.open(mode: FileMode.write);
      try {
        var count = 0;
        await for (final part in _get(apk.url, expected: apk.size)) {
          await output.writeFrom(part);
          count += part.length;
          progress(count * 100 ~/ apk.size);
        }
      } finally {
        await output.close();
      }
      await partial.rename(file.path);
      if (await _verify(apk, 'verify') != 'ready') {
        throw const FormatException();
      }
    } finally {
      if (await partial.exists()) await partial.delete();
    }
  }

  Future<InstallResult> install(AndroidRelease apk) async =>
      switch (await _verify(apk, 'install')) {
        'opened' => InstallResult.opened,
        'permission' => InstallResult.permission,
        'invalid' => InstallResult.invalid,
        _ => InstallResult.retry,
      };
}
