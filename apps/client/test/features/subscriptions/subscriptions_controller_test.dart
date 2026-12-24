import 'package:autoclash/features/subscriptions/application/subscriptions_controller.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('seeded sources are disabled until the user opts in', () {
    final controller = PreviewSubscriptionsController();
    addTearDown(controller.dispose);

    expect(controller.sources.length, 6);
    expect(controller.sources.every((source) => !source.enabled), isTrue);

    controller.setEnabled(controller.sources.first.id, true);
    expect(controller.sources.first.enabled, isTrue);
  });

  test('manual subscription is added as an enabled source', () {
    final controller = PreviewSubscriptionsController();
    addTearDown(controller.dispose);

    controller.addManualSource('https://example.com/sub');
    final added = controller.sources.last;
    expect(added.enabled, isTrue);
    expect(added.publisherRepository, '手动添加');
    expect(added.name, 'example.com');
  });
}
