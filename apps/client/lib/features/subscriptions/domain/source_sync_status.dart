class SourceSyncStatus {
  SourceSyncStatus.fromJson(Map<String, dynamic> raw)
    : lowRounds = raw['low_rounds'] as int? ?? 0,
      reduced = raw['reduced'] == true,
      lastSuccess = _time(raw['last_success']),
      reviewAt = _time(raw['review_at']),
      updated = _time(raw['updated']),
      failed = _time(raw['failed']),
      next = _time(raw['next']),
      count = raw['count'] as int? ?? 0,
      tested = raw['tested'] as int? ?? 0,
      passed = raw['passed'] as int? ?? 0,
      failures = raw['failures'] as int? ?? 0,
      average = raw['average_ms'] as int? ?? 0,
      score = raw['score'] as int?,
      reason = raw['reason'] as String?;

  final int lowRounds;
  final bool reduced;
  final DateTime? lastSuccess;
  final DateTime? reviewAt;

  String get availability {
    if (tested == 0) return '待测';
    final percent = 100 * passed / tested;
    final digits = percent == percent.round() ? 0 : 1;
    return '${percent.toStringAsFixed(digits)}%';
  }

  String get description {
    final success = lastSuccess;
    final parts = [
      if (tested > 0) '可用率 $availability' else '$count 个节点 · 待测',
      if (average > 0 && passed > 0) '平均 $average ms',
      if (success != null) '最近成功 ${shortTime(success)}',
      if (reduced) '已降频' else if (lowRounds > 0) '低可用 $lowRounds/3',
    ];
    return parts.join('  ·  ');
  }

  static String shortTime(DateTime value) {
    final hour = value.hour.toString().padLeft(2, '0');
    final minute = value.minute.toString().padLeft(2, '0');
    return '${value.month}/${value.day} $hour:$minute';
  }

  final int passed, failures, average, tested;
  final int? score;
  final String? reason;
  String? get advice => switch (reason) {
    'format' => '未解析到支持的节点，请检查订阅格式或更换来源',
    'blocked_dns' => '订阅域名解析到私网或虚拟地址，请检查其他 VPN 的 DNS 设置后重试',
    'address' => '地址或跳转不符合要求，请检查 HTTPS 链接',
    'http' => '订阅服务器拒绝请求或返回错误，请确认链接仍有效',
    'size' => '订阅文件过大，请改用较小的节点清单',
    'timeout' => '刷新超时，请检查网络或等待自动重试',
    'network' => '下载失败，请检查网络与 DNS 后重试',
    _ => null,
  };

  final DateTime? updated;
  final DateTime? failed;
  final DateTime? next;
  final int count;

  static DateTime? _time(Object? value) {
    if (value is! String || value.startsWith('0001-')) return null;
    return DateTime.tryParse(value)?.toLocal();
  }
}
