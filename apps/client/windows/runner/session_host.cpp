#include "session_host.h"

#include <thread>
#include <utility>
#include <vector>

namespace {
class Handle {
 public:
  HANDLE value = nullptr;
  ~Handle() {
    if (value && value != INVALID_HANDLE_VALUE) CloseHandle(value);
  }
  HANDLE Take() { return std::exchange(value, nullptr); }
};
constexpr size_t kLimit = 32 * 1024 * 1024;
}  // namespace

std::shared_ptr<SessionHost> SessionHost::Start(HWND window, bool tun) {
  std::wstring path(32768, L'\0');
  DWORD count = GetModuleFileNameW(nullptr, path.data(), static_cast<DWORD>(path.size()));
  if (!count || count >= path.size()) return {};
  path.resize(count);
  path.resize(path.find_last_of(L"\\") + 1);
  path += L"autoclash-proxy.exe";
  std::wstring args = L"\"" + path + L"\"" + (tun ? L" --tun" : L"");
  SECURITY_ATTRIBUTES sa{sizeof(SECURITY_ATTRIBUTES), nullptr, TRUE};
  Handle input, output, child_in, child_out, sink;
  if (!CreatePipe(&child_in.value, &input.value, &sa, 0) ||
      !CreatePipe(&output.value, &child_out.value, &sa, 0) ||
      !SetHandleInformation(input.value, HANDLE_FLAG_INHERIT, 0) ||
      !SetHandleInformation(output.value, HANDLE_FLAG_INHERIT, 0)) return {};
  sink.value = CreateFileW(L"NUL", GENERIC_WRITE, FILE_SHARE_READ | FILE_SHARE_WRITE,
                           &sa, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, nullptr);
  if (sink.value == INVALID_HANDLE_VALUE) return {};
  // Explicit allowlist prevents unrelated handles leaking into the helper.
  SIZE_T bytes = 0;
  InitializeProcThreadAttributeList(nullptr, 1, 0, &bytes);
  std::vector<unsigned char> storage(bytes);
  STARTUPINFOEXW startup{};
  startup.StartupInfo.cb = sizeof(startup);
  startup.StartupInfo.dwFlags = STARTF_USESTDHANDLES;
  startup.StartupInfo.hStdInput = child_in.value;
  startup.StartupInfo.hStdOutput = child_out.value;
  startup.StartupInfo.hStdError = sink.value;
  startup.lpAttributeList = reinterpret_cast<LPPROC_THREAD_ATTRIBUTE_LIST>(storage.data());
  if (!InitializeProcThreadAttributeList(startup.lpAttributeList, 1, 0, &bytes)) return {};
  HANDLE handles[] = {child_in.value, child_out.value, sink.value};
  PROCESS_INFORMATION process{};
  const bool started = UpdateProcThreadAttribute(
      startup.lpAttributeList, 0, PROC_THREAD_ATTRIBUTE_HANDLE_LIST, handles,
      sizeof(handles), nullptr, nullptr) &&
      CreateProcessW(path.c_str(), args.data(), nullptr, nullptr, TRUE,
                     EXTENDED_STARTUPINFO_PRESENT | CREATE_NO_WINDOW, nullptr, nullptr,
                     &startup.StartupInfo, &process);
  DeleteProcThreadAttributeList(startup.lpAttributeList);
  if (!started) return {};
  CloseHandle(process.hThread);
  CloseHandle(process.hProcess);
  auto session = std::shared_ptr<SessionHost>(new SessionHost(window, tun));
  std::thread([session, handle = output.Take()] { session->Read(handle); }).detach();
  std::thread([session, handle = input.Take()] { session->Write(handle); }).detach();
  return session;
}

bool SessionHost::Send(std::string command) {
  std::lock_guard<std::mutex> lock(mutex_);
  if (closed_ || ended_ || outgoing_.size() >= 32 || command.size() > 13 * 1024 * 1024 ||
      command.find_first_of("\r\n") != std::string::npos) return false;
  command.push_back('\n');
  outgoing_.push_back(std::move(command));
  ready_.notify_all();
  return true;
}

void SessionHost::Write(HANDLE in) {
  for (;;) {
    std::unique_lock<std::mutex> lock(mutex_);
    ready_.wait(lock, [this] { return closed_ || ended_ || !outgoing_.empty(); });
    if (closed_ || ended_) break;
    std::string line = std::move(outgoing_.front());
    outgoing_.pop_front();
    lock.unlock();
    size_t pos = 0;
    while (pos < line.size()) {
      DWORD sent = 0;
      if (!WriteFile(in, line.data() + pos, static_cast<DWORD>(line.size() - pos),
                     &sent, nullptr) || sent == 0) break;
      pos += sent;
    }
    SecureZeroMemory(line.data(), line.size());
    if (pos != line.size()) break;
  }
  CloseHandle(in);
}

void SessionHost::Read(HANDLE out) {
  char data[16384];
  DWORD read = 0;
  std::string line;
  bool stop = false;
  while (!stop && ReadFile(out, data, sizeof(data), &read, nullptr) && read) {
    for (DWORD i = 0; i < read; i++) {
      if (data[i] != '\n') {
        if (line.size() >= kLimit) { stop = true; break; }
        line.push_back(data[i]);
        continue;
      }
      std::unique_lock<std::mutex> lock(mutex_);
      ready_.wait(lock, [this] { return closed_ || (buffered_ < kLimit && incoming_.size() < 64); });
      if (closed_) { stop = true; break; }
      const bool notify = incoming_.empty();
      buffered_ += line.size();
      incoming_.push_back(std::move(line));
      line.clear();
      if (notify && !PostMessageW(window_, kFrames, 0, 0)) { stop = true; break; }
    }
  }
  CloseHandle(out);
  Finish();
}

void SessionHost::Finish() {
  std::lock_guard<std::mutex> lock(mutex_);
  ended_ = true;
  ready_.notify_all();
  if (!closed_) PostMessageW(window_, kFrames, 0, 0);
}

std::deque<std::string> SessionHost::Drain(bool* ended) {
  std::lock_guard<std::mutex> lock(mutex_);
  std::deque<std::string> frames;
  frames.swap(incoming_);
  buffered_ = 0;
  *ended = ended_;
  ready_.notify_all();
  return frames;
}

void SessionHost::Close() {
  std::lock_guard<std::mutex> lock(mutex_);
  closed_ = true;
  for (auto& command : outgoing_) SecureZeroMemory(command.data(), command.size());
  outgoing_.clear();
  ready_.notify_all();
}
