#include <flutter/dart_project.h>
#include <flutter/flutter_view_controller.h>
#include <windows.h>
#include <algorithm>

#include "flutter_window.h"
#include "utils.h"

int APIENTRY wWinMain(_In_ HINSTANCE instance, _In_opt_ HINSTANCE prev,
                      _In_ wchar_t *command_line, _In_ int show_command) {
  // Attach to console when present (e.g., 'flutter run') or create a
  // new console when running with a debugger.
  if (!::AttachConsole(ATTACH_PARENT_PROCESS) && ::IsDebuggerPresent()) {
    CreateAndAttachConsole();
  }

  // The setup program checks this handle before replacing runtime files.
  HANDLE app_mutex = CreateMutexW(nullptr, FALSE, L"AutoClash.Client.Windows");
  if (app_mutex && GetLastError() == ERROR_ALREADY_EXISTS) {
    const auto args = GetCommandLineArguments();
    if (std::find(args.begin(), args.end(), "--autostart") == args.end()) {
      HWND existing = FindWindowW(L"FLUTTER_RUNNER_WIN32_WINDOW", L"AutoClash");
      if (existing && kRestoreAutoClash) {
        PostMessageW(existing, kRestoreAutoClash, 0, 0);
      }
    }
    CloseHandle(app_mutex);
    return EXIT_SUCCESS;
  }
  // Initialize COM, so that it is available for use in the library and/or
  // plugins.
  ::CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);

  flutter::DartProject project(L"data");

  std::vector<std::string> command_line_arguments =
      GetCommandLineArguments();

  project.set_dart_entrypoint_arguments(std::move(command_line_arguments));

  FlutterWindow window(project);
  Win32Window::Point origin(10, 10);
  // Fit the desktop navigation without allocating a full-width rendering
  // surface for the small dashboard. The window remains freely resizable.
  Win32Window::Size size(920, 680);
  if (!window.Create(L"AutoClash", origin, size)) {
    return EXIT_FAILURE;
  }
  window.SetQuitOnClose(true);

  ::MSG msg;
  while (::GetMessage(&msg, nullptr, 0, 0)) {
    ::TranslateMessage(&msg);
    ::DispatchMessage(&msg);
  }

  if (app_mutex) CloseHandle(app_mutex);
  ::CoUninitialize();
  return EXIT_SUCCESS;
}
