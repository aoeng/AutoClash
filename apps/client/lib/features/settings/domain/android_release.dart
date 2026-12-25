const androidAbis = {'arm64-v8a', 'armeabi-v7a', 'x86_64'};

String? preferredAbi(Iterable<String> abis) =>
    abis.where(androidAbis.contains).firstOrNull;

class AndroidRelease {
  const AndroidRelease({
    required this.tag,
    required this.version,
    required this.build,
    required this.abi,
    required this.size,
    required this.sha256,
  });

  final String tag;
  final String version;
  final int build;
  final String abi;
  final int size;
  final String sha256;

  String get label => '$version+$build';
  String get filename => 'AutoClash-$version-$build-android-$abi.apk';
  Uri get url => Uri.parse(
    'https://github.com/aoeng/AutoClash/releases/download/'
    '${Uri.encodeComponent(tag)}/$filename',
  );

  static final _tag = RegExp(
    r'^(?:android(?:-linux)?-)?v([0-9]+\.[0-9]+\.[0-9]+)\+([1-9][0-9]{0,9})$',
  );
  static final _digest = RegExp(r'^sha256:([0-9a-f]{64})$');

  // Releases can contain desktop-only builds and are not sorted by versionCode.
  static AndroidRelease? select(
    List<dynamic> releases, {
    required int installed,
    required String abi,
    required bool previews,
  }) {
    if (!androidAbis.contains(abi)) throw UnsupportedError(abi);
    var highest = installed;
    RegExpMatch? latest;
    List<dynamic> assets = [];
    for (final release in releases.whereType<Map>()) {
      if (release['draft'] != false ||
          (release['prerelease'] != false &&
              !(previews && release['prerelease'] == true))) {
        continue;
      }
      final match = _tag.firstMatch(release['tag_name'].toString());
      if (match == null) continue;
      final build = int.parse(match[2]!);
      if (build <= highest || build > 2100000000) continue;
      final files = release['assets'];
      if (files is! List ||
          !files.whereType<Map>().any(
            (f) => f['name'].toString().endsWith('.apk'),
          )) {
        continue;
      }
      latest = match;
      highest = build;
      assets = files;
    }
    if (latest == null) return null;
    final version = latest[1]!;
    final name = 'AutoClash-$version-$highest-android-$abi.apk';
    final matches = assets.whereType<Map>().where((f) => f['name'] == name);
    if (matches.isEmpty) throw UnsupportedError(abi);
    final file = matches.singleOrNull;
    final digest = _digest.firstMatch((file?['digest'] ?? '').toString());
    final size = file?['size'];
    if (file?['state'] != 'uploaded' ||
        digest == null ||
        size is! int ||
        size <= 0 ||
        size > 128 * 1024 * 1024) {
      throw const FormatException();
    }
    return AndroidRelease(
      tag: latest[0]!,
      version: version,
      build: highest,
      abi: abi,
      size: size,
      sha256: digest[1]!,
    );
  }
}
