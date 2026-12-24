#include "login_startup.h"

#include <windows.h>
#include <string>

namespace {
constexpr wchar_t kRun[] = L"Software\\Microsoft\\Windows\\CurrentVersion\\Run";
constexpr wchar_t kName[] = L"AutoClash";
}  // namespace

std::optional<bool> LoginStartup(std::optional<bool> enabled) {
  wchar_t path[MAX_PATH];
  const DWORD length = GetModuleFileNameW(nullptr, path, MAX_PATH);
  if (!length || length >= MAX_PATH) return std::nullopt;
  const std::wstring command = L"\"" + std::wstring(path) + L"\" --autostart";
  wchar_t value[1024]{};
  DWORD bytes = sizeof(value);
  const auto status = RegGetValueW(HKEY_CURRENT_USER, kRun, kName, RRF_RT_REG_SZ,
                                   nullptr, value, &bytes);
  if (status != ERROR_SUCCESS && status != ERROR_FILE_NOT_FOUND) {
    return std::nullopt;
  }
  const bool registered = status == ERROR_SUCCESS &&
                          _wcsicmp(value, command.c_str()) == 0;
  if (!enabled || *enabled == registered) return registered;

  if (*enabled) {
    if (command.size() >= MAX_PATH ||
        RegSetKeyValueW(HKEY_CURRENT_USER, kRun, kName, REG_SZ, command.c_str(),
                        static_cast<DWORD>((command.size() + 1) * sizeof(wchar_t))) != ERROR_SUCCESS) {
      return std::nullopt;
    }
  } else if (RegDeleteKeyValueW(HKEY_CURRENT_USER, kRun, kName) != ERROR_SUCCESS) {
    return std::nullopt;
  }
  return enabled;
}
