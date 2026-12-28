import '../domain/proxy_domain_rule.dart';

const builtinDomains = <String>[
  'google.com',
  'youtube.com',
  'twitter.com',
  'x.com',
  'facebook.com',
  'instagram.com',
  'telegram.org',
  'wikipedia.org',
  'netflix.com',
  'raw.githubusercontent.com',
];

List<ProxyDomainRule> initialPreviewRules() {
  return [
    const ProxyDomainRule(
      domain: ProxyDomainRule.listKey,
      kind: RuleKind.builtin,
      enabled: true,
      scope: RuleScope.subtree,
    ),
    for (final domain in builtinDomains)
      ProxyDomainRule(
        domain: domain,
        kind: RuleKind.builtin,
        enabled: true,
        scope: RuleScope.subtree,
      ),
  ];
}
