import 'package:material_ui/material_ui.dart';

class AppPalette {
  const AppPalette({
    required this.page,
    required this.surface,
    required this.ink,
    required this.mutedInk,
    required this.line,
  });
  final Color page, surface, ink, mutedInk, line;
  Color get link => ink;
  Color get warnInk => ink;
  Color get warnBg => surface;
  Color get error => ink;
}

const lightPalette = AppPalette(
  page: Color(0xFFFCFCFC),
  surface: Color(0xFFF3F3F3),
  ink: Color(0xFF111111),
  mutedInk: Color(0xFF666666),
  line: Color(0xFFE1E1E1),
);
const darkPalette = AppPalette(
  page: Color(0xFF0B0B0B),
  surface: Color(0xFF171717),
  ink: Color(0xFFF4F4F4),
  mutedInk: Color(0xFFA2A2A2),
  line: Color(0xFF2D2D2D),
);
ThemeData buildLightTheme() => _buildTheme(lightPalette, Brightness.light);
ThemeData buildDarkTheme() => _buildTheme(darkPalette, Brightness.dark);

const _fonts = [
  'Segoe UI',
  'Microsoft YaHei UI',
  'PingFang SC',
  'Noto Sans CJK SC',
];

const mono = TextStyle(
  fontFamily: 'monospace',
  fontFamilyFallback: ['Consolas', 'Menlo', 'Roboto Mono', ..._fonts],
  fontSize: 13,
  fontFeatures: [FontFeature.tabularFigures()],
);
const controlRadius = BorderRadius.all(Radius.circular(7));
const controlShape = RoundedRectangleBorder(borderRadius: controlRadius);

ThemeData _buildTheme(AppPalette p, Brightness brightness) {
  final scheme =
      ColorScheme.fromSeed(
        seedColor: p.ink,
        brightness: brightness,
        dynamicSchemeVariant: DynamicSchemeVariant.monochrome,
      ).copyWith(
        surface: p.page,
        onSurface: p.ink,
        onSurfaceVariant: p.mutedInk,
        surfaceContainer: p.surface,
        primary: p.ink,
        onPrimary: p.page,
        secondary: p.ink,
        onSecondary: p.page,
        secondaryContainer: p.ink,
        onSecondaryContainer: p.page,
        primaryContainer: p.surface,
        onPrimaryContainer: p.ink,
        error: p.ink,
        onError: p.page,
        errorContainer: p.surface,
        onErrorContainer: p.ink,
        outline: p.mutedInk,
        outlineVariant: p.line,
        surfaceTint: Colors.transparent,
      );
  const label = TextStyle(
    fontFamily: 'Segoe UI',
    fontFamilyFallback: _fonts,
    fontSize: 13,
    fontWeight: FontWeight.w600,
  );
  const size = Size(40, 40);
  return ThemeData(
    useMaterial3: true,
    brightness: brightness,
    colorScheme: scheme,
    fontFamily: 'Segoe UI',
    fontFamilyFallback: _fonts,
    scaffoldBackgroundColor: p.page,
    dividerColor: p.line,
    disabledColor: p.ink.withValues(alpha: 0.38),
    textTheme: const TextTheme(
      titleLarge: TextStyle(fontSize: 22, fontWeight: FontWeight.w700),
      titleMedium: TextStyle(fontSize: 15, fontWeight: FontWeight.w600),
      bodyMedium: TextStyle(fontSize: 14),
      bodySmall: TextStyle(fontSize: 12),
      labelLarge: label,
    ),
    dividerTheme: DividerThemeData(color: p.line, space: 1, thickness: 1),
    appBarTheme: AppBarTheme(
      backgroundColor: p.page,
      foregroundColor: p.ink,
      scrolledUnderElevation: 0,
      centerTitle: false,
    ),
    listTileTheme: ListTileThemeData(
      iconColor: p.mutedInk,
      textColor: p.ink,
      contentPadding: EdgeInsets.zero,
      titleTextStyle: TextStyle(
        fontFamily: 'Segoe UI',
        fontFamilyFallback: _fonts,
        fontSize: 14,
        fontWeight: FontWeight.w500,
        color: p.ink,
      ),
      subtitleTextStyle: TextStyle(
        fontFamily: 'Segoe UI',
        fontFamilyFallback: _fonts,
        fontSize: 12,
        color: p.mutedInk,
      ),
    ),
    switchTheme: SwitchThemeData(
      thumbColor: WidgetStateProperty.resolveWith(
        (states) => states.contains(WidgetState.selected) ? p.page : p.mutedInk,
      ),
      trackColor: WidgetStateProperty.resolveWith(
        (states) => states.contains(WidgetState.selected)
            ? (states.contains(WidgetState.disabled) ? p.mutedInk : p.ink)
            : p.surface,
      ),
      trackOutlineColor: WidgetStateProperty.resolveWith(
        (states) => states.contains(WidgetState.selected)
            ? Colors.transparent
            : p.mutedInk,
      ),
      trackOutlineWidth: const WidgetStatePropertyAll(1),
    ),
    dialogTheme: DialogThemeData(
      backgroundColor: p.page,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(14),
        side: BorderSide(color: p.line),
      ),
    ),
    bottomSheetTheme: BottomSheetThemeData(
      backgroundColor: p.page,
      showDragHandle: false,
      constraints: const BoxConstraints(maxWidth: 580),
    ),
    popupMenuTheme: PopupMenuThemeData(color: p.surface, shape: controlShape),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: p.surface,
      isDense: true,
      hintStyle: TextStyle(color: p.mutedInk, fontSize: 13),
      border: const OutlineInputBorder(borderRadius: controlRadius),
      enabledBorder: OutlineInputBorder(
        borderRadius: controlRadius,
        borderSide: BorderSide(color: p.line),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: controlRadius,
        borderSide: BorderSide(color: p.ink),
      ),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: p.ink,
        foregroundColor: p.page,
        minimumSize: size,
        shape: controlShape,
        textStyle: label,
        padding: const EdgeInsets.symmetric(horizontal: 18),
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        foregroundColor: p.ink,
        side: BorderSide(color: p.line),
        minimumSize: size,
        shape: controlShape,
        textStyle: label,
      ),
    ),
    textButtonTheme: TextButtonThemeData(
      style: TextButton.styleFrom(
        foregroundColor: p.ink,
        shape: controlShape,
        textStyle: label,
      ),
    ),
    iconButtonTheme: IconButtonThemeData(
      style: IconButton.styleFrom(
        iconSize: 20,
        foregroundColor: p.ink,
        shape: controlShape,
      ),
    ),
    snackBarTheme: SnackBarThemeData(
      backgroundColor: p.ink,
      contentTextStyle: TextStyle(
        fontFamily: 'Segoe UI',
        fontFamilyFallback: _fonts,
        color: p.page,
        fontSize: 13,
      ),
      behavior: SnackBarBehavior.floating,
      shape: controlShape,
    ),
  );
}

extension AppThemeContext on BuildContext {
  AppPalette get palette =>
      Theme.of(this).brightness == Brightness.dark ? darkPalette : lightPalette;
}
