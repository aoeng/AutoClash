import 'package:autoclash/features/rules/application/rules_controller.dart';
import 'package:autoclash/features/rules/domain/proxy_domain_rule.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('built-in rules start enabled and can be toggled off', () {
    final controller = PreviewRulesController();
    addTearDown(controller.dispose);

    final builtin = controller.rules
        .where((rule) => rule.kind == RuleKind.builtin)
        .toList(growable: false);
    expect(builtin.where((rule) => !rule.isGfwList), hasLength(10));
    expect(builtin.singleWhere((rule) => rule.isGfwList).wireKind, 'gfwlist');
    expect(controller.rules.every((rule) => rule.enabled), isTrue);

    controller.setEnabled('google.com', false);
    final google = controller.rules.firstWhere(
      (rule) => rule.domain == 'google.com',
    );
    expect(google.enabled, isFalse);
  });

  test('user rule can be added and removed without duplicates', () {
    final controller = PreviewRulesController();
    addTearDown(controller.dispose);

    controller.addUserRule('  api.example.com  ');
    expect(
      controller.rules.any((rule) => rule.domain == 'api.example.com'),
      isTrue,
    );

    controller.addUserRule('api.example.com');
    expect(
      controller.rules.where((rule) => rule.domain == 'api.example.com').length,
      1,
    );

    controller.removeUserRule('api.example.com');
    expect(
      controller.rules.any((rule) => rule.domain == 'api.example.com'),
      isFalse,
    );
  });

  test('wildcard input normalizes to subdomain-only scope', () {
    final controller = PreviewRulesController();
    addTearDown(controller.dispose);

    controller.addUserRule('*.Example.COM.');

    final rule = controller.rules.firstWhere(
      (rule) => rule.domain == 'example.com' && rule.kind == RuleKind.user,
    );
    expect(rule.scope, RuleScope.subdomains);
  });

  test('built-in rules default to subtree scope', () {
    final controller = PreviewRulesController();
    addTearDown(controller.dispose);

    final builtin = controller.rules
        .where((rule) => rule.kind == RuleKind.builtin)
        .toList(growable: false);
    expect(builtin.every((rule) => rule.scope == RuleScope.subtree), isTrue);
  });
}
