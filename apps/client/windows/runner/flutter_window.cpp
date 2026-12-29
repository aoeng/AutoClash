#include "flutter_window.h"

#include <optional>
#include <shellapi.h>
#include <commdlg.h>
#include <flutter_windows.h>
#include <vector>
#include "resource.h"
#include "tray_menu.h"
#include "tun_standby.h"
#include "login_startup.h"

namespace {
constexpr UINT kTray = WM_APP + 42;
constexpr UINT kSuspend = WM_APP + 52;
constexpr UINT_PTR kUpdateTimer = 0xAC31;
const UINT kExplorerRestart = RegisterWindowMessageW(L"TaskbarCreated");
using Value = flutter::EncodableValue;
std::wstring Wide(const std::string& text) {
  int size = MultiByteToWideChar(CP_UTF8, 0, text.c_str(), -1, nullptr, 0);
  if (size <= 1) return {};
  std::wstring result(size, L'\0');
  MultiByteToWideChar(CP_UTF8, 0, text.c_str(), -1, result.data(), size);
  result.pop_back();
  return result;
}
}  // namespace


#include "flutter/generated_plugin_registrant.h"

FlutterWindow::FlutterWindow(const flutter::DartProject& project)
    : project_(project) {}

FlutterWindow::~FlutterWindow() {}

bool FlutterWindow::OnCreate() {
  if (!Win32Window::OnCreate()) {
    return false;
  }
  return StartView();
}

bool FlutterWindow::StartView() {
  RECT frame = GetClientArea();

  // The size here must match the window dimensions to avoid unnecessary surface
  // creation / destruction in the startup path.
  flutter_controller_ = std::make_unique<flutter::FlutterViewController>(
      frame.right - frame.left, frame.bottom - frame.top, project_);
  // Ensure that basic setup of the controller was successful.
  if (!flutter_controller_->engine() || !flutter_controller_->view()) {
    return false;
  }
  RegisterPlugins(flutter_controller_->engine());
  transport_ = std::make_unique<flutter::MethodChannel<Value>>(
      flutter_controller_->engine()->messenger(), "autoclash/session",
      &flutter::StandardMethodCodec::GetInstance());
  transport_->SetMethodCallHandler([this](const auto& call, auto result) {
    const auto& method = call.method_name();
    if (method == "open" || method == "attach") {
      const auto* args = std::get_if<flutter::EncodableList>(call.arguments());
      if (!args || args->size() != 2) { result->Error("invalid"); return; }
      const auto* tun = std::get_if<bool>(&(*args)[0]);
      const auto* id = std::get_if<std::string>(&(*args)[1]);
      if (!tun || !id || attached_) { result->Error("busy"); return; }
      if (method == "open") {
        if (session_) { result->Error("busy"); return; }
        session_ = SessionHost::Start(GetHandle(), *tun);
      }
      if (!session_ || *tun != session_->tun()) { result->Error("absent"); return; }
      link_id_ = *id;
      attached_ = true;
      PostMessageW(GetHandle(), SessionHost::kFrames, 0, 0);
    } else if (method == "send/" + link_id_) {
      const auto* text = std::get_if<std::string>(call.arguments());
      if (!text || !attached_ || !session_ || !session_->Send(*text)) {
        result->Error("write"); return;
      }
    } else if (method == "close/" + link_id_) {
      if (attached_) StopSession();
    } else { result->NotImplemented(); return; }
    result->Success();
  });
  tray_ = std::make_unique<flutter::MethodChannel<Value>>(
      flutter_controller_->engine()->messenger(), "autoclash/tray",
      &flutter::StandardMethodCodec::GetInstance());
  tray_->SetMethodCallHandler([this](const auto& call, auto result) {
    const auto& method = call.method_name();
    if (method == "wakeState") {
      result->Success(Value(flutter::EncodableList{
          Value(resuming_), Value(wake_visible_), Value(session_ != nullptr),
          Value(session_ && session_->tun()), Value(intent_), Value(lost_)}));
      intent_.clear();
      resuming_ = false;
      lost_ = false;
      return;
    }
    if (method == "suspend") {
      sleep_requested_ = icon_present_ && !active_menu_ && !exiting_ &&
                         !IsWindowVisible(GetHandle());
      if (sleep_requested_) PostMessageW(GetHandle(), kSuspend, 0, 0);
      result->Success(Value(sleep_requested_));
      return;
    }
    if (method == "scheduleUpdate") {
      const auto* enabled = std::get_if<bool>(call.arguments());
      if (!enabled) { result->Error("invalid"); return; }
      if (*enabled && !update_timer_) {
        update_timer_ = SetTimer(GetHandle(), kUpdateTimer, 86400000, nullptr) != 0;
        if (!update_timer_) { result->Error("timer"); return; }
      } else if (!*enabled && update_timer_) {
        KillTimer(GetHandle(), kUpdateTimer);
        update_timer_ = false;
      }
      result->Success();
      return;
    }
    if (method == "loginStartup") {
      const auto* enabled = std::get_if<bool>(call.arguments());
      const auto state = LoginStartup(enabled ? std::optional<bool>(*enabled)
                                              : std::nullopt);
      if (state) result->Success(Value(*state));
      else result->Error("login_startup");
      return;
    }
    if (method == "exportBackup" || method == "importBackup") {
      const bool save = method == "exportBackup";
      std::vector<wchar_t> path(32768);
      OPENFILENAMEW dialog{};
      dialog.lStructSize = sizeof(dialog);
      dialog.hwndOwner = GetHandle();
      dialog.lpstrFilter = L"AutoClash 加密备份 (*.acbackup)\0*.acbackup\0\0";
      dialog.lpstrDefExt = L"acbackup";
      dialog.lpstrFile = path.data();
      dialog.nMaxFile = static_cast<DWORD>(path.size());
      dialog.lpstrTitle = save ? L"导出加密备份" : L"选择 AutoClash 备份";
      dialog.Flags = OFN_PATHMUSTEXIST | OFN_NOCHANGEDIR | OFN_EXPLORER |
                     (save ? 0 : OFN_FILEMUSTEXIST);
      if (!(save ? GetSaveFileNameW(&dialog) : GetOpenFileNameW(&dialog))) {
        result->Success();
        return;
      }
      const int count = WideCharToMultiByte(CP_UTF8, 0, path.data(), -1,
                                             nullptr, 0, nullptr, nullptr);
      if (count < 2) {
        result->Error("invalid_path");
        return;
      }
      std::string utf8(count, '\0');
      WideCharToMultiByte(CP_UTF8, 0, path.data(), -1, utf8.data(), count,
                          nullptr, nullptr);
      utf8.pop_back();
      result->Success(Value(utf8));
      return;
    }
    if (method == "theme") {
      const auto* mode = std::get_if<std::string>(call.arguments());
      if (!mode) {
        result->Error("invalid");
        return;
      }
      if (*mode == "system") {
        SetFrameTheme(std::nullopt);
      } else {
        SetFrameTheme(*mode == "dark");
      }
    } else if (method == "sync") {
      const auto* values = std::get_if<flutter::EncodableList>(call.arguments());
      if (!values || values->size() != 5) {
        result->Error("invalid");
        return;
      }
      status_ = Wide(std::get<std::string>((*values)[0]));
      action_ = Wide(std::get<std::string>((*values)[1]));
      can_measure_ = std::get<bool>((*values)[2]);
      if (!ready_) silent_start_ = std::get<bool>((*values)[3]);
      if (std::get<bool>((*values)[4])) {
        if (!standby_) standby_ = std::make_unique<TunStandby>();
      } else {
        standby_.reset();
      }
      ready_ = true;
      UpdateTray(!icon_present_);
    } else if (method == "hide") {
      if (icon_present_) ShowWindow(GetHandle(), SW_HIDE);
      else RestoreWindow();
    } else if (method == "restore") {
      RestoreWindow();
    } else if (method == "quit") {
      exiting_ = true;
      PostMessage(GetHandle(), WM_CLOSE, 0, 0);
    } else {
      result->NotImplemented();
      return;
    }
    result->Success();
  });
  SetChildContent(flutter_controller_->view()->GetNativeWindow());

  flutter_controller_->engine()->SetNextFrameCallback([&]() {
    // Never strand a hidden instance if Explorer cannot create its icon.
    if (wake_visible_ || !silent_start_ || !icon_present_) this->Show();
  });

  // Flutter can complete the first frame before the "show window" callback is
  // registered. The following call ensures a frame is pending to ensure the
  // window is shown. It is a no-op if the first frame hasn't completed yet.
  flutter_controller_->ForceRedraw();

  return true;
}

void FlutterWindow::StopSession() {
  attached_ = false;
  if (session_) session_->Close();
  session_.reset();
}

void FlutterWindow::Wake(const char* intent, bool show) {
  if (exiting_) return;
  if (*intent && intent_ != "exit") intent_ = intent;
  wake_visible_ = wake_visible_ || show;
  silent_start_ = !wake_visible_;
  if (flutter_controller_) return;
  resuming_ = true;
  if (!StartView()) {
    tray_.reset();
    transport_.reset();
    flutter_controller_.reset();
    status_ = L"AutoClash · 无法打开界面";
    if (intent_ == "exit") {
      exiting_ = true;
      PostMessageW(GetHandle(), WM_CLOSE, 0, 0);
    }
  }
}

void FlutterWindow::OnFrames() {
  if (!session_) return;
  bool ended = false;
  auto frames = session_->Drain(&ended);
  bool recover = false;
  for (auto& frame : frames) {
    if (attached_ && transport_) {
      transport_->InvokeMethod("frame/" + link_id_, std::make_unique<Value>(std::move(frame)));
      continue;
    }
    // The first field in a Go state frame is the phase. No private payload
    // or delta history is retained while the UI is asleep.
    std::wstring label;
    if (frame.rfind(R"({"state":"failed")", 0) == 0) {
      recover = true;
      label = L"连接中断";
    } else if (frame.rfind(R"({"state":"running")", 0) == 0) {
      label = L"已开启";
    } else if (frame.rfind(R"({"state":"direct")", 0) == 0) {
      label = L"全部直连";
    }
    if (!label.empty()) {
      const std::wstring title = L"AutoClash · " + label + L" · 轻量";
      if (status_ != title) {
        status_ = title;
        UpdateTray(false);
      }
    }
  }
  if (ended) {
    if (attached_ && transport_) {
      transport_->InvokeMethod("closed/" + link_id_, nullptr);
    } else {
      lost_ = true;
      recover = true;
    }
    StopSession();
  }
  if (recover && !flutter_controller_) Wake("", false);
}

void FlutterWindow::UpdateTray(bool install) {
  NOTIFYICONDATAW icon{};
  icon.cbSize = sizeof(icon);
  icon.hWnd = GetHandle();
  icon.uID = 1;
  icon.uFlags = NIF_ICON | NIF_MESSAGE | NIF_TIP;
  icon.uCallbackMessage = kTray;
  icon.hIcon = LoadIcon(GetModuleHandle(nullptr), MAKEINTRESOURCE(IDI_APP_ICON));
  wcsncpy_s(icon.szTip, status_.c_str(), _TRUNCATE);
  icon_present_ = Shell_NotifyIconW(install ? NIM_ADD : NIM_MODIFY, &icon) != FALSE;
  if (!icon_present_ && !install) UpdateTray(true);
  if (!icon_present_ && !IsWindowVisible(GetHandle())) RestoreWindow();
}

void FlutterWindow::TrayEvent(const char* action) {
  sleep_requested_ = false;
  if (!tray_ || resuming_) {
    Wake(action, false);
    return;
  }
  if (tray_) tray_->InvokeMethod(action, nullptr);
}

void FlutterWindow::RestoreWindow() {
  sleep_requested_ = false;
  if (!tray_ || resuming_) {
    Wake("", true);
    return;
  }
  TrayEvent("show");
  ShowWindow(GetHandle(), SW_RESTORE);
  SetForegroundWindow(GetHandle());
}

void FlutterWindow::ShowTrayMenu() {
  POINT cursor{};
  if (active_menu_ || !GetCursorPos(&cursor)) return;
  const auto monitor = MonitorFromPoint(cursor, MONITOR_DEFAULTTONEAREST);
  const bool dark = UsesDarkTheme();
  TrayMenu menu(FlutterDesktopGetDpiForMonitor(monitor), dark, status_, action_,
                can_measure_);
  if (!menu.handle()) return;
  SetForegroundWindow(GetHandle());
  active_menu_ = &menu;
  int item = TrackPopupMenu(menu.handle(), TPM_RETURNCMD | TPM_RIGHTBUTTON,
                           cursor.x, cursor.y, 0, GetHandle(), nullptr);
  active_menu_ = nullptr;
  PostMessage(GetHandle(), WM_NULL, 0, 0);
  switch (item) {
    case TrayMenu::kOpen: RestoreWindow(); break;
    case TrayMenu::kNodes: RestoreWindow(); TrayEvent("nodes"); break;
    case TrayMenu::kMeasure: TrayEvent("measure"); break;
    case TrayMenu::kToggle: TrayEvent("toggle"); break;
    case TrayMenu::kTheme: TrayEvent(dark ? "themeLight" : "themeDark"); break;
    case TrayMenu::kLightMode: RestoreWindow(); TrayEvent("light"); break;
    case TrayMenu::kExit: TrayEvent("exit"); break;
  }
}

void FlutterWindow::OnDestroy() {
  standby_.reset();
  StopSession();
  transport_.reset();
  tray_.reset();
  if (flutter_controller_) {
    flutter_controller_ = nullptr;
  }

  Win32Window::OnDestroy();
}

LRESULT
FlutterWindow::MessageHandler(HWND hwnd, UINT const message,
                              WPARAM const wparam,
                              LPARAM const lparam) noexcept {
  if (active_menu_ && active_menu_->HandleMessage(message, lparam)) return TRUE;
  if (message == WM_TIMER && wparam == kUpdateTimer && update_timer_) {
    if (!flutter_controller_) Wake("update", false);
    else if (!resuming_) TrayEvent("daily");
    return 0;
  }
  if (message == SessionHost::kFrames) {
    OnFrames();
    return 0;
  }
  if (message == kSuspend) {
    if (sleep_requested_ && !active_menu_ && !exiting_ && icon_present_ &&
        !IsWindowVisible(hwnd)) {
      sleep_requested_ = false;
      attached_ = false;
      SetChildContent(nullptr);
      transport_.reset();
      tray_.reset();
      flutter_controller_.reset();
      wake_visible_ = false;
    }
    return 0;
  }
  if (message == WM_DESTROY && icon_present_) {
    NOTIFYICONDATAW icon{};
    icon.cbSize = sizeof(icon);
    icon.hWnd = hwnd;
    icon.uID = 1;
    Shell_NotifyIconW(NIM_DELETE, &icon);
    icon_present_ = false;
  }
  if (ready_ && !exiting_) {
    if (kRestoreAutoClash && message == kRestoreAutoClash) {
      RestoreWindow();
      return 0;
    }
    if (message == kExplorerRestart) UpdateTray(true);
    if (message == kTray) {
      if (lparam == WM_LBUTTONUP) RestoreWindow();
      if (lparam == WM_RBUTTONUP) ShowTrayMenu();
      return 0;
    }
    if (message == WM_CLOSE && icon_present_ && !flutter_controller_) return 0;
    if (message == WM_CLOSE && icon_present_) {
      TrayEvent("light");
      return 0;
    }
    if (message == WM_SIZE && wparam == SIZE_MINIMIZED && icon_present_) {
      ShowWindow(hwnd, SW_HIDE);
      TrayEvent("minimize");
      return 0;
    }
  }
  // Give Flutter, including plugins, an opportunity to handle window messages.
  if (flutter_controller_) {
    std::optional<LRESULT> result =
        flutter_controller_->HandleTopLevelWindowProc(hwnd, message, wparam,
                                                      lparam);
    if (result) {
      return *result;
    }
  }

  switch (message) {
    case WM_FONTCHANGE:
      if (flutter_controller_) flutter_controller_->engine()->ReloadSystemFonts();
      break;
  }

  return Win32Window::MessageHandler(hwnd, message, wparam, lparam);
}
