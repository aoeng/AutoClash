#ifndef RUNNER_TUN_STANDBY_H_
#define RUNNER_TUN_STANDBY_H_

#include <windows.h>

#include <mutex>

// Only the lifetime of this connection is meaningful. Never send a command
// or grant impersonation rights to the server. A missing service is normal.
class TunStandby {
 public:
  TunStandby() {
    timer_ = CreateThreadpoolTimer(Refresh, this, nullptr);
    if (timer_) {
      FILETIME now{};
      SetThreadpoolTimer(timer_, &now, 5000, 250);
    }
  }

  ~TunStandby() {
    if (timer_) {
      SetThreadpoolTimer(timer_, nullptr, 0, 0);
      WaitForThreadpoolTimerCallbacks(timer_, TRUE);
      CloseThreadpoolTimer(timer_);
    }
    if (pipe_ != INVALID_HANDLE_VALUE) CloseHandle(pipe_);
  }

  TunStandby(const TunStandby&) = delete;
  TunStandby& operator=(const TunStandby&) = delete;

 private:
  static void CALLBACK Refresh(PTP_CALLBACK_INSTANCE, void* context, PTP_TIMER) {
    auto& self = *static_cast<TunStandby*>(context);
    std::lock_guard<std::mutex> lock(self.mutex_);
    if (self.pipe_ != INVALID_HANDLE_VALUE) {
      // Detect a service restart without consuming or publishing any data.
      if (PeekNamedPipe(self.pipe_, nullptr, 0, nullptr, nullptr, nullptr)) return;
      CloseHandle(self.pipe_);
    }
    self.pipe_ = CreateFileW(
        LR"(\\.\pipe\AutoClash.Tun.Standby.v1)",
        FILE_READ_DATA | FILE_WRITE_DATA | SYNCHRONIZE, 0, nullptr,
        OPEN_EXISTING,
        FILE_FLAG_OVERLAPPED | SECURITY_SQOS_PRESENT | SECURITY_IDENTIFICATION,
        nullptr);
  }

  PTP_TIMER timer_ = nullptr;
  HANDLE pipe_ = INVALID_HANDLE_VALUE;
  std::mutex mutex_;
};

#endif  // RUNNER_TUN_STANDBY_H_
