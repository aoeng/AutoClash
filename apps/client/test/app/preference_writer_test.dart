import 'dart:async';

import 'package:autoclash/app/preference_writer.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  testWidgets('短时间内连续保存只写一次，退出时立即写入最后一份', (tester) async {
    final writes = <int>[];
    final writer = PreferenceWriter((data) async {
      writes.add(data['revision'] as int);
      return true;
    }, () => fail('unexpected failure'));
    writer.schedule({'revision': 1});
    writer.schedule({'revision': 2});
    await tester.pump(const Duration(milliseconds: 250));
    expect(writes, isEmpty);
    await tester.pump(const Duration(milliseconds: 100));
    expect(writes, [2]);
    writer.schedule({'revision': 3});
    await writer.flush();
    await tester.pump(const Duration(seconds: 1));
    expect(writes, [2, 3]);
  });

  test('恢复配置等待正在写入的设置，失败不会阻断后续保存', () async {
    final first = Completer<bool>();
    final writes = <int>[];
    var failures = 0;
    final writer = PreferenceWriter((data) async {
      final revision = data['revision'] as int;
      writes.add(revision);
      if (revision == 1) return first.future;
      return true;
    }, () => failures++);
    writer.schedule({'revision': 1});
    final backup = writer.replace({'revision': 2});
    await Future<void>.delayed(Duration.zero);
    expect(writes, [1]);
    first.complete(false);
    expect(await backup, isTrue);
    expect(failures, 1);
    expect(writes, [1, 2]);
  });
}
