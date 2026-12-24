import 'dart:convert';

List<SubscriptionSource> readCatalog(
  String contents, {
  Set<String> enabledIds = const {},
}) {
  final catalog = jsonDecode(contents) as Map<String, dynamic>;
  return [
    for (final source
        in (catalog['sources'] as List).cast<Map<String, dynamic>>())
      SubscriptionSource(
        id: source['id'] as String,
        name: source['name'] as String,
        publisherRepository: source['publisherRepository'] as String,
        formatHint: source['formatHint'] as String,
        lastChecked: (source['urlCheckedAt'] as String).split('T').first,
        enabled: enabledIds.contains(source['id']),
        subscriptionUrl: source['subscriptionUrl'] as String,
      ),
  ];
}

class SubscriptionSource {
  const SubscriptionSource({
    required this.id,
    required this.name,
    required this.publisherRepository,
    required this.formatHint,
    required this.lastChecked,
    required this.enabled,
    required this.subscriptionUrl,
    this.isManual = false,
  });

  final String id;
  final String name;
  final String publisherRepository;
  final String formatHint;
  final String lastChecked;
  final bool enabled;
  final String subscriptionUrl;
  final bool isManual;

  SubscriptionSource copyWith({bool? enabled, String? name}) {
    return SubscriptionSource(
      id: id,
      name: name ?? this.name,
      publisherRepository: publisherRepository,
      formatHint: formatHint,
      lastChecked: lastChecked,
      enabled: enabled ?? this.enabled,
      subscriptionUrl: subscriptionUrl,
      isManual: isManual,
    );
  }
}
