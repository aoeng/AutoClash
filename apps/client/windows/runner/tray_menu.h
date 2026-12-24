#ifndef RUNNER_TRAY_MENU_H_
#define RUNNER_TRAY_MENU_H_

#include <windows.h>

#include <array>
#include <string>

// Owns the labels and GDI objects for exactly one native popup. Flutter may
// update its tray state while the Windows popup message loop is running.
class TrayMenu {
 public:
  enum Command : UINT {
    kNone, kOpen, kNodes, kMeasure, kToggle, kLightMode, kExit, kTheme
  };

  TrayMenu(UINT dpi, bool dark, const std::wstring& status,
           const std::wstring& action, bool can_measure);
  ~TrayMenu();
  TrayMenu(const TrayMenu&) = delete;
  TrayMenu& operator=(const TrayMenu&) = delete;

  HMENU handle() const { return menu_; }
  bool HandleMessage(UINT message, LPARAM param) const;

 private:
  struct Item {
    Command command;
    std::wstring label;
    bool enabled = true;
  };

  int Px(int value) const { return MulDiv(value, dpi_, 96); }
  const Item* Find(ULONG_PTR data) const;
  void Draw(const DRAWITEMSTRUCT& draw, const Item& item) const;

  const int dpi_;
  const bool dark_;
  std::array<Item, 10> items_;
  HMENU menu_ = nullptr;
  HBRUSH background_ = nullptr;
  HFONT font_ = nullptr;
  int height_ = 0;
  int width_ = 0;
};

#endif  // RUNNER_TRAY_MENU_H_
