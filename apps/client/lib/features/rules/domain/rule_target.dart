import 'dart:io';

import 'gfwlist_data.dart';
import 'proxy_domain_rule.dart';

final _domains = gfwListData.trim().split('\n').toSet();

// Match complete labels. A direct exception under a broader proxy suffix wins.
bool? _listDecision(String host) {
  var hit = false;
  for (
    var suffix = host;
    suffix.contains('.');
    suffix = suffix.substring(suffix.indexOf('.') + 1)
  ) {
    if (_domains.contains('@@$suffix')) return false;
    if (_domains.contains(suffix)) hit = true;
  }
  return hit ? true : null;
}

class IpPrefix {
  const IpPrefix._(this.address, this.bits);

  final InternetAddress address;
  final int bits;

  static IpPrefix? parse(String input) {
    final parts = input.split('/');
    if (parts.length > 2 || parts.first.contains('%')) return null;
    final address = InternetAddress.tryParse(parts.first);
    if (address == null) return null;
    final bytes = address.rawAddress;
    if (bytes.length == 16 &&
        bytes.take(10).every((b) => b == 0) &&
        bytes[10] == 255 &&
        bytes[11] == 255) {
      return null;
    }
    final maxBits = bytes.length * 8;
    if (parts.length == 1) return IpPrefix._(address, maxBits);
    if (!RegExp(r'^(0|[1-9][0-9]{0,2})$').hasMatch(parts.last)) return null;
    final bits = int.parse(parts.last);
    if (bits > maxBits) return null;
    for (var i = bits ~/ 8; i < bytes.length; i++) {
      final keep = (bits - 8 * i).clamp(0, 8).toInt();
      bytes[i] &= 0xff << (8 - keep);
    }
    return IpPrefix._(InternetAddress.fromRawAddress(bytes), bits);
  }

  String get canonical => '${address.address}/$bits';

  bool contains(InternetAddress other) {
    final left = address.rawAddress;
    final right = other.rawAddress;
    if (left.length != right.length) return false;
    for (var i = 0; i * 8 < bits; i++) {
      final mask = 0xff << (8 - (bits - i * 8).clamp(0, 8).toInt());
      if (left[i] != (right[i] & mask)) return false;
    }
    return true;
  }
}

// Keep these exceptions in the same order as localDirectRules in the engine.
final _directNetworks = [
  '127.0.0.0/8',
  '10.0.0.0/8',
  '172.16.0.0/12',
  '192.168.0.0/16',
  '169.254.0.0/16',
  '::1/128',
  'fc00::/7',
  'fe80::/10',
].map((value) => IpPrefix.parse(value)!).toList(growable: false);

class RuleTarget {
  const RuleTarget({
    required this.host,
    required this.process,
    required this.transport,
    required this.port,
  });

  final String host;
  final String process;
  final RuleTransport transport;
  final int? port;

  ({bool local, ProxyDomainRule? rule}) preview(
    Iterable<ProxyDomainRule> rules, {
    required bool grouped,
  }) {
    final address = InternetAddress.tryParse(host);
    if (address != null && _directNetworks.any((ip) => ip.contains(address))) {
      return (local: true, rule: null);
    }
    for (final rule in rules) {
      if (!rule.enabled || !grouped && rule.requiresTun) continue;
      if (rule.process != null && rule.process != process) continue;
      if (rule.transport != RuleTransport.any && rule.transport != transport) {
        continue;
      }
      if (rule.port != null && rule.port != port) continue;
      if (rule.isGfwList) {
        final decision = _listDecision(host);
        if (decision != null) {
          return (local: false, rule: decision ? rule : null);
        }
        continue;
      }
      if (rule.domain.isEmpty && rule.process != null) {
        return (local: false, rule: rule);
      }
      final match = switch (rule.scope) {
        RuleScope.cidr =>
          address != null &&
              IpPrefix.parse(rule.domain)?.contains(address) == true,
        RuleScope.exact => host == rule.domain,
        RuleScope.subtree =>
          host == rule.domain || host.endsWith('.${rule.domain}'),
        RuleScope.subdomains => host.endsWith('.${rule.domain}'),
      };
      if (match) return (local: false, rule: rule);
    }
    return (local: false, rule: null);
  }
}
