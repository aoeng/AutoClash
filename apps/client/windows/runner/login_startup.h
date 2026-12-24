#ifndef RUNNER_LOGIN_STARTUP_H_
#define RUNNER_LOGIN_STARTUP_H_

#include <optional>

// Read when enabled is absent. An empty result means the request failed.
std::optional<bool> LoginStartup(std::optional<bool> enabled);

#endif  // RUNNER_LOGIN_STARTUP_H_
