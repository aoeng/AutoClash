class SessionRates {
  const SessionRates({this.up, this.down, this.elapsed = 0});
  final int? up, down;
  final int elapsed;

  factory SessionRates.decode(Map<String, dynamic> json) => SessionRates(
    elapsed: json['elapsed'] as int,
    up: json['valid'] == true ? json['up'] as int : null,
    down: json['valid'] == true ? json['down'] as int : null,
  );
  static String format(int? bytes) {
    if (bytes == null) return '—';
    if (bytes < 1024) return '$bytes B/s';
    if (bytes < 1048576) return '${(bytes / 1024).toStringAsFixed(1)} KB/s';
    return '${(bytes / 1048576).toStringAsFixed(1)} MB/s';
  }

  static String duration(int seconds) => [
    seconds ~/ 3600,
    seconds ~/ 60 % 60,
    seconds % 60,
  ].map((n) => n.toString().padLeft(2, '0')).join(':');
}
