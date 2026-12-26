//go:build deps_only

#include "wasm/core/console_queue.h"

#include <utility>

#include "modlock/wasm_console_lines.h"

namespace modlock::wasm {

std::expected<void, std::string> ConsoleQueue::Send(std::string mod, std::string line) {
  // Refuse a line that reaches outside the game.
  if (auto refused = RefuseConsoleLine(line); !refused.empty()) {
    return std::unexpected(std::move(refused));
  }
  if (!started_) {
    waiting_.push_back({.mod = std::move(mod), .line = std::move(line)});
    return {};
  }

  // Report the line once it is certain to reach the console.
  const auto run = open_();
  if (!run) {
    return std::unexpected(run.error());
  }
  if (report_) {
    report_(mod, line);
  }
  if (!(*run)(line)) {
    return std::unexpected("the server console is unavailable");
  }
  return {};
}

std::vector<std::string> ConsoleQueue::Start() {
  started_ = true;
  std::vector<std::string> errors;
  for (auto& waiting : std::exchange(waiting_, {})) {
    if (auto sent = Send(std::move(waiting.mod), std::move(waiting.line)); !sent) {
      errors.push_back(std::move(sent.error()));
    }
  }
  return errors;
}

}  // namespace modlock::wasm
