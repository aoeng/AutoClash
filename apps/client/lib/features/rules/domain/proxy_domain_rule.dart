enum RuleKind { builtin, user }

enum ProxyGroup {
  proxy('普通代理'),
  game('游戏'),
  download('视频下载');

  const ProxyGroup(this.label);
  final String label;
}

enum RuleScope { exact, subtree, subdomains, cidr }

enum RuleTransport { any, tcp, udp }

extension RuleScopeLabel on RuleScope {
  String get label => switch (this) {
    RuleScope.exact => '仅本域',
    RuleScope.subtree => '含子域',
    RuleScope.subdomains => '仅子域',
    RuleScope.cidr => 'IP / 网段',
  };
}

class ProxyDomainRule {
  const ProxyDomainRule({
    required this.domain,
    required this.kind,
    required this.enabled,
    this.scope = RuleScope.exact,
    this.group = ProxyGroup.proxy,
    this.process,
    this.transport = RuleTransport.any,
    this.port,
  });

  final String domain;
  final RuleKind kind;
  final bool enabled;
  final RuleScope scope;
  final ProxyGroup group;
  final String? process;
  final RuleTransport transport;
  final int? port;

  bool get requiresTun => process != null || group != ProxyGroup.proxy;

  // This marker is stored like a built-in toggle, never used as a destination.
  static const listKey = 'gfwlist.invalid';
  bool get isGfwList => kind == RuleKind.builtin && domain == listKey;
  String get wireKind => isGfwList ? 'gfwlist' : scope.name;

  String get title => [
    ?process,
    if (domain.isNotEmpty) isGfwList ? 'GFWList' : domain,
    if (port != null) port.toString(),
  ].join(' · ');

  String get description => [
    if (domain.isNotEmpty) isGfwList ? '内置域名与直连例外' : scope.label,
    if (transport != RuleTransport.any) transport.name.toUpperCase(),
    group.label,
  ].join(' · ');

  ProxyDomainRule copyWith({bool? enabled, RuleScope? scope}) {
    return ProxyDomainRule(
      domain: domain,
      kind: kind,
      enabled: enabled ?? this.enabled,
      scope: scope ?? this.scope,
      group: group,
      process: process,
      transport: transport,
      port: port,
    );
  }
}
