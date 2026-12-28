import 'dart:io';

import 'package:autoclash/features/rules/application/preview_rules.dart';
import 'package:autoclash/features/rules/domain/gfwlist_data.dart';
import 'package:autoclash/features/rules/domain/proxy_domain_rule.dart';
import 'package:autoclash/features/rules/domain/rule_target.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('内置列表与引擎规则一致，遵守例外、开关与用户优先级', () {
    final reference = File('../desktop/internal/routing/gfwlist.txt')
        .readAsLinesSync()
        .skip(1);
    expect(gfwListData.trim().split('\n'), orderedEquals(reference));
    final rules = initialPreviewRules();
    ProxyDomainRule? hit(String host) => RuleTarget(
      host: host,
      process: '',
      port: null,
      transport: RuleTransport.any,
    ).preview(rules, grouped: true).rule;
    expect(hit('api.github.com')?.wireKind, 'gfwlist');
    expect(hit('dl.google.com'), isNull);
    expect(hit('notgithub.com'), isNull);
    rules.insert(
      0,
      const ProxyDomainRule(
        domain: 'dl.google.com',
        kind: RuleKind.user,
        enabled: true,
      ),
    );
    expect(hit('dl.google.com')?.kind, RuleKind.user);
    rules.removeWhere((r) => r.isGfwList);
    expect(hit('api.github.com'), isNull);
  });
}
