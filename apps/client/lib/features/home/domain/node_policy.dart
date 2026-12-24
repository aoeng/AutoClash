import '../../rules/domain/proxy_domain_rule.dart';
import 'node_measurement.dart';

enum NodeMark { normal, favorite, blocked }

class NodePolicy {
  const NodePolicy({
    this.favorites = const {},
    this.blocked = const {},
    this.proxy = '',
    this.download = '',
    this.minutes = 25,
  });
  final Set<String> favorites, blocked;
  final String proxy, download;
  final int minutes;

  factory NodePolicy.decode(Object? raw) {
    if (raw is! Map) return const NodePolicy();
    Set<String> ids(Object? map) => map is Map
        ? {
            for (final id in map.keys.whereType<String>())
              if (map[id] == true && RegExp(r'^[a-f0-9]{64}$').hasMatch(id)) id,
          }
        : {};
    final blocked = ids(raw['blocked']);
    return NodePolicy(
      blocked: Set.unmodifiable(blocked),
      favorites: Set.unmodifiable(ids(raw['favorites']).difference(blocked)),
      proxy: raw['proxy_region'] as String? ?? '',
      download: raw['download_region'] as String? ?? '',
      minutes: const [10, 25, 40].contains(raw['refresh_minutes'])
          ? raw['refresh_minutes'] as int
          : 25,
    );
  }
  Map<String, Object> encode() => {
    'favorites': {for (final id in favorites) id: true},
    'blocked': {for (final id in blocked) id: true},
    'proxy_region': proxy,
    'download_region': download,
    'refresh_minutes': minutes,
  };
  NodeMark markOf(String? id) => blocked.contains(id)
      ? NodeMark.blocked
      : favorites.contains(id)
      ? NodeMark.favorite
      : NodeMark.normal;

  NodePolicy change({
    String? id,
    NodeMark? mark,
    ProxyGroup? group,
    String? region,
    int? refresh,
  }) {
    final stars = {...favorites}..remove(id);
    final excluded = {...blocked}..remove(id);
    if (id != null && mark == NodeMark.favorite) stars.add(id);
    if (id != null && mark == NodeMark.blocked) excluded.add(id);
    return NodePolicy(
      favorites: Set.unmodifiable(stars),
      blocked: Set.unmodifiable(excluded),
      proxy: group == ProxyGroup.proxy ? region! : proxy,
      download: group == ProxyGroup.download ? region! : download,
      minutes: refresh ?? minutes,
    );
  }
}

bool matchesNode(
  NodeMeasurement node,
  Map<String, String> titles,
  String query,
) {
  if (query.isEmpty) return true;
  final terms = [
    node.name,
    node.region,
    node.protocol,
    ...node.sourceIds.map((id) => titles[id] ?? id),
  ].join(' ').toLowerCase();
  return query.toLowerCase().split(RegExp(r'\s+')).every(terms.contains);
}
