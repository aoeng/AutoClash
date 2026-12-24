import 'package:autoclash/features/home/domain/node_measurement.dart';
import 'package:autoclash/features/home/domain/node_policy.dart';
import 'package:autoclash/features/home/domain/session_rates.dart';
import 'package:autoclash/features/rules/application/rule_exchange.dart';
import 'package:autoclash/features/rules/domain/proxy_domain_rule.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('收藏与黑名单互斥，切换分组不会覆盖其他地区', () {
    final id = '1' * 64;
    final favorite = const NodePolicy().change(id: id, mark: NodeMark.favorite);
    final blocked = favorite
        .change(id: id, mark: NodeMark.blocked)
        .change(group: ProxyGroup.proxy, region: 'JP')
        .change(group: ProxyGroup.download, region: 'US');
    final result = NodePolicy.decode(blocked.encode());
    expect(result.markOf(id), NodeMark.blocked);
    expect(result.favorites, isEmpty);
    expect(result.proxy, 'JP');
    expect(result.download, 'US');
    expect(favorite.markOf(id), NodeMark.favorite);
  });
  test('节点搜索同时匹配名称、地区、协议及来源', () {
    final n = NodeMeasurement.fromJson({
      'name': 'West',
      'country': 'FR',
      'protocol': 'trojan',
      'sources': ['f'],
      'at': '2026-01-01T00:00:00Z',
      'latency_ms': 12,
    });
    expect(matchesNode(n, {'f': 'Sample'}, 'fr west TROJAN sample'), isTrue);
    expect(matchesNode(n, {'f': 'Sample'}, 'east'), isFalse);
  });
  test('流量缺失与零速率分开显示，连接时长超过一天不重置', () {
    expect(SessionRates.format(null), '—');
    expect(SessionRates.format(0), '0 B/s');
    expect(SessionRates.format(1024), '1.0 KB/s');
    expect(SessionRates.duration(90061), '25:01:01');
  });
  test('规则导入只追加用户规则，重复项整批拒绝', () {
    const user = ProxyDomainRule(
      domain: 'example.org',
      kind: RuleKind.user,
      enabled: true,
      scope: RuleScope.subtree,
    );
    const builtin = ProxyDomainRule(
      domain: 'other.example.org',
      kind: RuleKind.builtin,
      enabled: true,
    );
    final data = exportUserRules([user, builtin]);
    final merged = mergeUserRules([builtin], data);
    expect(merged.length, 2);
    expect(merged.first.kind, RuleKind.user);
    expect(shadowedRules(merged, true), hasLength(1));
    expect(() => mergeUserRules(merged, data), throwsFormatException);
    expect(merged.length, 2);
  });
  test('更窄的网段和进程规则不影响更宽的目标', () {
    const a = ProxyDomainRule(
      domain: '192.0.2.0/24',
      kind: RuleKind.user,
      scope: RuleScope.cidr,
      enabled: true,
    );
    const b = ProxyDomainRule(
      domain: '192.0.2.128/26',
      kind: RuleKind.user,
      scope: RuleScope.cidr,
      enabled: true,
      process: 'app.exe',
    );
    expect(coversRule(a, b), isTrue);
    expect(coversRule(b, a), isFalse);
  });
}
