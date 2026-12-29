#ifndef RUNNER_FLUTTER_WINDOW_H_
#define RUNNER_FLUTTER_WINDOW_H_

#include <flutter/dart_project.h>
#include <flutter/flutter_view_controller.h>

#include <memory>
#include <flutter/method_channel.h>
#include <flutter/standard_method_codec.h>

#include "win32_window.h"
#include "session_host.h"

class TrayMenu;
class TunStandby;

inline const UINT kRestoreAutoClash =
    RegisterWindowMessageW(L"AutoClash.Client.Restore");

// A window that does nothing but host a Flutter view.
class FlutterWindow : public Win32Window {
 public:
  // Creates a new FlutterWindow hosting a Flutter view running |project|.
  explicit FlutterWindow(const flutter::DartProject& project);
  virtual ~FlutterWindow();

 protected:
  // Win32Window:
  bool OnCreate() override;
  void OnDestroy() override;
  LRESULT MessageHandler(HWND window, UINT const message, WPARAM const wparam,
                         LPARAM const lparam) noexcept override;

 private:
  bool StartView();
  void Wake(const char* intent, bool show);
  void OnFrames();
  void StopSession();
  // The native tray window outlives both the Flutter view and VPN sessions.
  std::unique_ptr<TunStandby> standby_;
  std::shared_ptr<SessionHost> session_;
  std::unique_ptr<flutter::MethodChannel<flutter::EncodableValue>> transport_;
  bool attached_ = false;
  bool resuming_ = false;
  bool wake_visible_ = false;
  bool sleep_requested_ = false;
  bool lost_ = false;
  bool update_timer_ = false;
  std::string intent_;
  std::string link_id_;
  void TrayEvent(const char* action);
  void RestoreWindow();
  void ShowTrayMenu();
  void UpdateTray(bool install);
  // Only set while TrackPopupMenu runs its nested message loop.
  TrayMenu* active_menu_ = nullptr;
  std::unique_ptr<flutter::MethodChannel<flutter::EncodableValue>> tray_;
  std::wstring status_ = L"AutoClash";
  std::wstring action_;
  bool icon_present_ = false;
  bool ready_ = false;
  bool silent_start_ = false;
  bool can_measure_ = false;
  bool exiting_ = false;
  // The project to run.
  flutter::DartProject project_;

  // The Flutter instance hosted by this window.
  std::unique_ptr<flutter::FlutterViewController> flutter_controller_;
};

#endif  // RUNNER_FLUTTER_WINDOW_H_
