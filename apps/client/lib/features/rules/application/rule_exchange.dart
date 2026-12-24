import 'dart:convert';

import '../domain/proxy_domain_rule.dart';
import '../domain/rule_target.dart';
import 'rules_controller.dart';

String exportUserRules(List<ProxyDomainRule> rules) =>
    const JsonEncoder.withIndent('  ').convert({
      'version': 1,
      'rules': [
        for (final r in rules)
          if (r.kind == RuleKind.user)
            {
              'domain': r.domain,
              'scope': r.scope.name,
              'group': r.group.name,
              'enabled': r.enabled,
              'process': ?r.process,
              'transport': r.transport.name,
              'port': ?r.port,
            },
      ],
    });

/// Validate the complete draft through the same normalizer as individual edits.
/// Only append user rules. A single invalid or duplicate entry aborts the import.
List<ProxyDomainRule> mergeUserRules(
  List<ProxyDomainRule> existing,
  String source,
) {
  if (source.length > 131072) throw const FormatException();
  final data = jsonDecode(source);
  if (data is! Map ||
      data['version'] != 1 ||
      data['rules'] is! List ||
      data.length != 2) {
    throw const FormatException();
  }
  final rows = data['rules'] as List;
  if (rows.isEmpty || existing.length + rows.length > 1024) {
    throw const FormatException();
  }
  final draft = PreviewRulesController(initialRules: existing);
  try {
    for (final row in rows) {
      if (row is! Map ||
          row.keys.any(
            (k) => !const {
              'domain',
              'scope',
              'group',
              'enabled',
              'process',
              'transport',
              'port',
            }.contains(k),
          )) {
        throw const FormatException();
      }
      final rule = ProxyDomainRule(
        domain: row['domain'] as String,
        kind: RuleKind.user,
        scope: RuleScope.values.byName(row['scope'] as String),
        group: ProxyGroup.values.byName(row['group'] as String),
        enabled: row['enabled'] as bool,
        process: row['process'] as String?,
        port: row['port'] as int?,
        transport: RuleTransport.values.byName(row['transport'] as String),
      );
      if (!draft.saveRule(rule)) throw const FormatException();
    }
    return draft.rules;
  } on Object {
    throw const FormatException();
  } finally {
    draft.dispose();
  }
}

bool coversRule(ProxyDomainRule earlier, ProxyDomainRule later) {
  if (!earlier.enabled || !later.enabled) return false;
  if (earlier.process != null && earlier.process != later.process ||
      earlier.port != null && earlier.port != later.port ||
      earlier.transport != RuleTransport.any &&
          earlier.transport != later.transport) {
    return false;
  }
  if (earlier.domain.isEmpty) return earlier.process != null;
  if (earlier.scope == RuleScope.cidr || later.scope == RuleScope.cidr) {
    if (earlier.scope != later.scope) return false;
    final a = IpPrefix.parse(earlier.domain), b = IpPrefix.parse(later.domain);
    return a != null && b != null && a.bits <= b.bits && a.contains(b.address);
  }
  if (earlier.domain == later.domain) {
    return earlier.scope == later.scope || earlier.scope == RuleScope.subtree;
  }
  return earlier.scope != RuleScope.exact &&
      later.domain.endsWith('.${earlier.domain}');
}

List<String> shadowedRules(List<ProxyDomainRule> rules, bool grouped) {
  final prior = <ProxyDomainRule>[], issues = <String>[];
  for (final r in rules) {
    if (!r.enabled || !grouped && r.requiresTun) continue;
    for (final first in prior) {
      if (coversRule(first, r)) {
        issues.add(
          '${r.title} · ${r.group.label}\n已被 ${first.title} · ${first.group.label} 覆盖',
        );
        break;
      }
    }
    prior.add(r);
  }
  return issues;
}
