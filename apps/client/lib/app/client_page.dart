import 'package:material_ui/material_ui.dart';

import 'app_theme.dart';

/// Shared frame for a workspace tab or a separate route (e.g. tray actions).
class ClientPage extends StatelessWidget {
  const ClientPage({
    required this.title,
    required this.child,
    this.action,
    this.width = 920,
    super.key,
  });
  final String title;
  final Widget child;
  final Widget? action;
  final double width;
  @override
  Widget build(BuildContext context) {
    final back = ModalRoute.of(context)?.isFirst == false;
    final narrow = MediaQuery.sizeOf(context).width < 600;
    return Scaffold(
      body: SafeArea(
        child: Align(
          alignment: Alignment.topCenter,
          child: ConstrainedBox(
            constraints: BoxConstraints(maxWidth: width),
            child: Column(
              children: [
                Padding(
                  padding: EdgeInsets.fromLTRB(
                    back ? 8 : 20,
                    narrow ? 10 : 24,
                    20,
                    narrow ? 12 : 18,
                  ),
                  child: Row(
                    children: [
                      if (back)
                        IconButton(
                          tooltip: '返回',
                          onPressed: () => Navigator.pop(context),
                          icon: const Icon(Icons.arrow_back_rounded),
                        ),
                      Expanded(
                        child: Text(
                          title,
                          style: TextStyle(
                            fontSize: narrow ? 20 : 23,
                            fontWeight: FontWeight.w700,
                            letterSpacing: -.5,
                          ),
                        ),
                      ),
                      ?action,
                    ],
                  ),
                ),
                Expanded(child: child),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class SectionTitle extends StatelessWidget {
  const SectionTitle(this.title, {this.count, this.action, super.key});
  final String title;
  final String? count;
  final Widget? action;
  @override
  Widget build(BuildContext context) => Container(
    constraints: const BoxConstraints(minHeight: 46),
    decoration: BoxDecoration(
      border: Border(bottom: BorderSide(color: context.palette.line)),
    ),
    child: Row(
      children: [
        Text(
          title,
          style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14),
        ),
        if (count != null)
          Padding(
            padding: const EdgeInsets.only(left: 10),
            child: Text(
              count!,
              style: mono.copyWith(color: context.palette.mutedInk),
            ),
          ),
        const Spacer(),
        ?action,
      ],
    ),
  );
}

/// Details stay out of the normal layout and remain accessible on touch.
class DetailButton extends StatelessWidget {
  const DetailButton(this.title, this.message, {super.key});
  final String title, message;
  @override
  Widget build(BuildContext context) => IconButton(
    tooltip: title,
    icon: const Icon(Icons.info_outline_rounded, size: 18),
    onPressed: () => showDialog<void>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text(title),
        content: SingleChildScrollView(child: Text(message)),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('关闭'),
          ),
        ],
      ),
    ),
  );
}
