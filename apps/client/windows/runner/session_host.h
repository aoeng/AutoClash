#pragma once
#include <windows.h>
#include <condition_variable>
#include <deque>
#include <memory>
#include <mutex>
#include <string>

// One private stdio connection to the current user's existing Go helper.
// Only the native host owns these handles. The Dart engine may disappear.
class SessionHost : public std::enable_shared_from_this<SessionHost> {
 public:
  static constexpr UINT kFrames = WM_APP + 51;
  static std::shared_ptr<SessionHost> Start(HWND window, bool tun);
  bool Send(std::string command);
  std::deque<std::string> Drain(bool* ended);
  void Close();
  bool tun() const { return tun_; }

 private:
  SessionHost(HWND hwnd, bool tun) : window_(hwnd), tun_(tun) {}
  void Read(HANDLE out);
  void Write(HANDLE in);
  void Finish();

  const HWND window_;
  const bool tun_;
  std::mutex mutex_;
  std::condition_variable ready_;
  std::deque<std::string> incoming_;
  std::deque<std::string> outgoing_;
  size_t buffered_ = 0;
  bool ended_ = false;
  bool closed_ = false;
};
