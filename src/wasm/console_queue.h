#pragma once

#include <expected>
#include <functional>
#include <string>
#include <string_view>
#include <vector>

namespace modlock::wasm {

// ConsoleQueue takes the console lines a host's mods send and runs them in
// order. The console is not ready until the engine starts its first world, so
// earlier lines wait for it. A waiting line runs even when its mod has stopped
// since. Everything runs on the engine thread.
class ConsoleQueue {
 public:
  // Run runs one line, and reports whether the console took it.
  using Run = std::function<bool(const std::string& line)>;
  // Open returns how to run a line, or why the console is unavailable.
  using Open = std::function<std::expected<Run, std::string>()>;
  // Report hears each line of the mod named mod just before the line runs.
  using Report = std::function<void(std::string_view mod, std::string_view line)>;

  explicit ConsoleQueue(Open open) : open_(std::move(open)) {}

  // Listen replaces the report.
  void Listen(Report report) { report_ = std::move(report); }

  // Send runs line for the mod named mod, or keeps it until Start. It refuses a
  // line that reaches outside the game (RefuseConsoleLine).
  std::expected<void, std::string> Send(std::string mod, std::string line);

  // Start runs the waiting lines and lets each later one run at once. It
  // returns the error of each line that did not run.
  std::vector<std::string> Start();

  // Started reports whether Start ran.
  [[nodiscard]] bool Started() const { return started_; }

 private:
  // Waiting is a line that waits for Start.
  struct Waiting {
    std::string mod;
    std::string line;
  };

  Open open_;
  Report report_;
  std::vector<Waiting> waiting_;
  bool started_ = false;
};

}  // namespace modlock::wasm
