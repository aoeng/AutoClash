import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../domain/proxy_domain_rule.dart';
import '../domain/rule_target.dart';
import 'preview_rules.dart';

abstract interface class RulesController implements Listenable {
  List<ProxyDomainRule> get rules;
  void restoreRules(List<ProxyDomainRule> confirmed);

  void setEnabled(String domain, bool enabled);
  void addUserRule(
    String domain, {
    RuleScope scope = RuleScope.exact,
    ProxyGroup group = ProxyGroup.proxy,
  });
  void removeUserRule(String domain);
  bool addProcessRule(
    String process, {
    required ProxyGroup group,
    String domain = '',
    RuleScope scope = RuleScope.exact,
    RuleTransport transport = RuleTransport.any,
    int? port,
  });
  void setProcessRuleEnabled(ProxyDomainRule rule, bool enabled);
  void removeProcessRule(ProxyDomainRule rule);

  bool saveRule(ProxyDomainRule draft, {ProxyDomainRule? original});
  void toggleRule(ProxyDomainRule rule, bool enabled);
  void deleteRule(ProxyDomainRule rule);
  void moveRule(ProxyDomainRule rule, int position);
}

class PreviewRulesController extends ChangeNotifier implements RulesController {
  PreviewRulesController({List<ProxyDomainRule>? initialRules}) {
    final rules = initialRules ?? initialPreviewRules();
    _rules.addAll(rules.where((rule) => rule.kind == RuleKind.user));
    _rules.addAll(rules.where((rule) => rule.kind == RuleKind.builtin));
  }

  final _rules = <ProxyDomainRule>[];

  @override
  void restoreRules(List<ProxyDomainRule> confirmed) {
    _rules
      ..clear()
      ..addAll(confirmed);
    notifyListeners();
  }

  @override
  List<ProxyDomainRule> get rules => List.unmodifiable(_rules);

  @override
  void setEnabled(String domain, bool enabled) {
    for (final rule in _rules) {
      if (rule.process == null && rule.domain == domain) {
        toggleRule(rule, enabled);
        return;
      }
    }
  }

  @override
  void addUserRule(
    String domain, {
    RuleScope scope = RuleScope.exact,
    ProxyGroup group = ProxyGroup.proxy,
  }) {
    saveRule(
      ProxyDomainRule(
        domain: domain,
        kind: RuleKind.user,
        enabled: true,
        scope: scope,
        group: group,
      ),
    );
  }

  @override
  void removeUserRule(String domain) {
    _rules.removeWhere(
      (rule) =>
          rule.kind == RuleKind.user &&
          rule.process == null &&
          rule.domain == domain,
    );
    notifyListeners();
  }

  @override
  bool addProcessRule(
    String process, {
    required ProxyGroup group,
    String domain = '',
    RuleScope scope = RuleScope.exact,
    RuleTransport transport = RuleTransport.any,
    int? port,
  }) {
    return saveRule(
      ProxyDomainRule(
        domain: domain,
        kind: RuleKind.user,
        enabled: true,
        process: process,
        group: group,
        scope: scope,
        transport: transport,
        port: port,
      ),
    );
  }

  @override
  void setProcessRuleEnabled(ProxyDomainRule rule, bool enabled) {
    if (rule.process != null) toggleRule(rule, enabled);
  }

  @override
  void removeProcessRule(ProxyDomainRule rule) {
    if (rule.process != null) deleteRule(rule);
  }

  @override
  bool saveRule(ProxyDomainRule draft, {ProxyDomainRule? original}) {
    if (draft.kind != RuleKind.user || original?.kind == RuleKind.builtin) {
      return false;
    }
    final process = draft.process?.trim().toLowerCase();
    if (process != null && !validProcessName(process)) return false;
    if (process == null &&
        (draft.transport != RuleTransport.any || draft.port != null)) {
      return false;
    }
    if (draft.port != null && (draft.port! < 1 || draft.port! > 65535)) {
      return false;
    }
    final target = process != null && draft.domain.trim().isEmpty
        ? (domain: '', scope: RuleScope.exact)
        : normalizeUserRule(draft.domain, draft.scope);
    if (target == null) return false;
    if (_rules.any(
      (rule) =>
          !identical(rule, original) &&
          rule.kind == RuleKind.user &&
          rule.process == process &&
          rule.domain == target.domain &&
          rule.scope == target.scope &&
          rule.transport == draft.transport &&
          rule.port == draft.port,
    )) {
      return false;
    }
    final rule = ProxyDomainRule(
      domain: target.domain,
      kind: RuleKind.user,
      enabled: original?.enabled ?? draft.enabled,
      process: process,
      group: draft.group,
      scope: target.scope,
      transport: draft.transport,
      port: draft.port,
    );
    if (original == null) {
      _rules.insert(_userCount, rule);
    } else {
      final index = _rules.indexOf(original);
      if (index < 0) return false;
      _rules[index] = rule;
    }
    notifyListeners();
    return true;
  }

  int get _userCount =>
      _rules.takeWhile((rule) => rule.kind == RuleKind.user).length;

  @override
  void toggleRule(ProxyDomainRule rule, bool enabled) {
    final index = _rules.indexOf(rule);
    if (index < 0 || enabled == rule.enabled) return;
    _rules[index] = rule.copyWith(enabled: enabled);
    notifyListeners();
  }

  @override
  void deleteRule(ProxyDomainRule rule) {
    if (rule.kind == RuleKind.user && _rules.remove(rule)) notifyListeners();
  }

  @override
  void moveRule(ProxyDomainRule rule, int position) {
    final index = _rules.indexOf(rule);
    if (rule.kind != RuleKind.user ||
        index < 0 ||
        index == position ||
        position < 0 ||
        position >= _userCount) {
      return;
    }
    _rules.removeAt(index);
    _rules.insert(position, rule);
    notifyListeners();
  }
}

bool validProcessName(String name) =>
    utf8.encode(name).length <= 255 &&
    RegExp(r'^[\p{L}\p{N}_. -]+\.exe$', unicode: true).hasMatch(name);

({String domain, RuleScope scope})? normalizeUserRule(
  String raw,
  RuleScope scope,
) {
  var text = raw.trim().toLowerCase();
  final prefix = IpPrefix.parse(text);
  if (prefix != null) return (domain: prefix.canonical, scope: RuleScope.cidr);
  if (scope == RuleScope.cidr) return null;
  text = text.replaceAll(RegExp(r'\.+$'), '');
  if (text.startsWith('*.')) {
    scope = RuleScope.subdomains;
    text = text.substring(2);
  } else if (text.startsWith('*')) {
    scope = RuleScope.subdomains;
    text = text.substring(1);
  }
  final labels = text.split('.');
  final validLabel = RegExp(r'^[\p{L}\p{M}\p{N}-]+$', unicode: true);
  if (text.length > 253 ||
      labels.length < 2 ||
      RegExp(r'^[0-9.]+$').hasMatch(text) ||
      labels.any(
        (label) =>
            label.length > 63 ||
            label.startsWith('-') ||
            label.endsWith('-') ||
            !validLabel.hasMatch(label),
      )) {
    return null;
  }
  return (domain: text, scope: scope);
}
