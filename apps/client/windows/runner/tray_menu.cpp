#include "tray_menu.h"

#include <algorithm>

namespace {
bool HighContrast() {
  HIGHCONTRASTW settings{sizeof(HIGHCONTRASTW)};
  return SystemParametersInfoW(SPI_GETHIGHCONTRAST, sizeof(settings), &settings,
                               0) && (settings.dwFlags & HCF_HIGHCONTRASTON);
}
}  // namespace

TrayMenu::TrayMenu(UINT dpi, bool dark, const std::wstring& status,
                   const std::wstring& action, bool can_measure)
    : dpi_(dpi ? static_cast<int>(dpi) : 96),
      dark_(dark),
      items_{{{kNone, status, false},
              {kNone, L"", false},
              {kOpen, L"打开主界面"},
              {kNodes, L"切换节点"},
              {kMeasure, L"重新测速", can_measure},
              {kToggle, action.empty() ? L"请稍候" : action, !action.empty()},
              {kTheme, dark ? L"切换到浅色主题" : L"切换到暗色主题"},
              {kLightMode, L"进入轻量模式"},
              {kNone, L"", false},
              {kExit, L"退出 AutoClash"}}} {
  menu_ = CreatePopupMenu();
  if (!menu_) return;

  // Keep native text and enablement even for owner-drawn items. In high
  // contrast mode Windows handles all rendering, including separators.
  for (const auto& item : items_) {
    const UINT flags = item.label.empty() ? MF_SEPARATOR :
                       item.enabled ? MF_STRING : MF_STRING | MF_GRAYED;
    if (!AppendMenuW(menu_, flags, item.command, item.label.c_str())) {
      DestroyMenu(menu_);
      menu_ = nullptr;
      return;
    }
  }
  if (HighContrast()) return;

  NONCLIENTMETRICSW metrics{sizeof(NONCLIENTMETRICSW)};
  if (!SystemParametersInfoForDpi(SPI_GETNONCLIENTMETRICS, sizeof(metrics),
                                  &metrics, 0, dpi_)) return;
  font_ = CreateFontIndirectW(&metrics.lfMenuFont);
  background_ = CreateSolidBrush(dark_ ? RGB(23, 23, 23) : RGB(252, 252, 252));
  if (!font_ || !background_) return;

  HDC dc = GetDC(nullptr);
  if (!dc) return;
  const auto previous = SelectObject(dc, font_);
  width_ = Px(204);
  height_ = Px(34);
  for (const auto& item : items_) {
    SIZE size{};
    GetTextExtentPoint32W(dc, item.label.c_str(),
                          static_cast<int>(item.label.size()), &size);
    width_ = std::max(width_, static_cast<int>(size.cx) + Px(36));
    height_ = std::max(height_, static_cast<int>(size.cy) + Px(12));
  }
  SelectObject(dc, previous);
  ReleaseDC(nullptr, dc);

  MENUINFO info{sizeof(MENUINFO)};
  info.fMask = MIM_BACKGROUND | MIM_STYLE;
  info.hbrBack = background_;
  info.dwStyle = MNS_NOCHECK;
  if (!SetMenuInfo(menu_, &info)) return;
  for (UINT i = 0; i < items_.size(); ++i) {
    MENUITEMINFOW entry{sizeof(MENUITEMINFOW)};
    entry.fMask = MIIM_FTYPE | MIIM_DATA | MIIM_STATE;
    entry.fType = MFT_OWNERDRAW;
    entry.fState = items_[i].enabled ? MFS_ENABLED : MFS_DISABLED;
    entry.dwItemData = reinterpret_cast<ULONG_PTR>(&items_[i]);
    SetMenuItemInfoW(menu_, i, TRUE, &entry);
  }
}

TrayMenu::~TrayMenu() {
  if (menu_) DestroyMenu(menu_);
  if (font_) DeleteObject(font_);
  if (background_) DeleteObject(background_);
}

const TrayMenu::Item* TrayMenu::Find(ULONG_PTR data) const {
  for (const auto& item : items_) {
    if (data == reinterpret_cast<ULONG_PTR>(&item)) return &item;
  }
  return nullptr;
}

bool TrayMenu::HandleMessage(UINT message, LPARAM param) const {
  if (!param) return false;
  if (message == WM_MEASUREITEM) {
    auto& measure = *reinterpret_cast<MEASUREITEMSTRUCT*>(param);
    if (measure.CtlType != ODT_MENU) return false;
    const Item* item = Find(measure.itemData);
    if (!item) return false;
    measure.itemWidth = width_;
    measure.itemHeight = item->label.empty() ? Px(9) : height_;
    return true;
  }
  if (message == WM_DRAWITEM) {
    const auto& draw = *reinterpret_cast<const DRAWITEMSTRUCT*>(param);
    if (draw.CtlType != ODT_MENU ||
        reinterpret_cast<HMENU>(draw.hwndItem) != menu_) return false;
    const Item* item = Find(draw.itemData);
    if (!item) return false;
    Draw(draw, *item);
    return true;
  }
  return false;
}

void TrayMenu::Draw(const DRAWITEMSTRUCT& draw, const Item& item) const {
  HDC dc = draw.hDC;
  const int saved = SaveDC(dc);
  if (!saved) return;
  RECT rect = draw.rcItem;
  FillRect(dc, &rect, background_);
  SelectObject(dc, GetStockObject(DC_BRUSH));
  SelectObject(dc, GetStockObject(NULL_PEN));
  if (item.label.empty()) {
    InflateRect(&rect, -Px(12), 0);
    rect.top = (rect.top + rect.bottom) / 2;
    rect.bottom = rect.top + Px(1);
    SetDCBrushColor(dc, dark_ ? RGB(53, 53, 53) : RGB(225, 225, 225));
    FillRect(dc, &rect, static_cast<HBRUSH>(GetStockObject(DC_BRUSH)));
  } else {
    const bool enabled = item.enabled && !(draw.itemState & ODS_DISABLED);
    if (enabled && (draw.itemState & ODS_SELECTED)) {
      RECT highlight = rect;
      InflateRect(&highlight, -Px(5), -Px(2));
      SetDCBrushColor(dc, dark_ ? RGB(55, 55, 55) : RGB(230, 230, 230));
      RoundRect(dc, highlight.left, highlight.top, highlight.right,
                highlight.bottom, Px(10), Px(10));
    }
    const BYTE ink = enabled ? (dark_ ? 244 : 17) : (dark_ ? 162 : 102);
    SetTextColor(dc, RGB(ink, ink, ink));
    SetBkMode(dc, TRANSPARENT);
    SelectObject(dc, font_);
    InflateRect(&rect, -Px(16), 0);
    DrawTextW(dc, item.label.c_str(), -1, &rect,
              DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX);
  }
  RestoreDC(dc, saved);
}
