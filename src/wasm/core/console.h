#pragma once

#include <functional>
#include <string>
#include <string_view>

#include "try.h"
#include "wasm/core/console_queue.h"
#include "wasm/core/services.h"

namespace modlock::wasm {

// Console runs mods' lines on the server console. Until the engine starts its
// first world the console is not ready, so lines wait and run in order when
// WorldStarting reports it.
class Console {
 public:
  using Report = ConsoleQueue::Report;

  explicit Console(GameServices& services);

  // Observe registers a callback notified right before each line runs.
  void Observe(Report report) { queue_.Listen(std::move(report)); }

  // Run runs one console command line sent by mod.
  Result<> Run(std::string mod, std::string line) {
    return queue_.Send(std::move(mod), std::move(line));
  }

  // WorldStarting runs the waiting lines before a world's map spawns.
  void WorldStarting();

  // WorldReady runs them when the mods loaded after the world started.
  void WorldReady();

 private:
  GameServices& services_;
  ConsoleQueue queue_;
};

}  // namespace modlock::wasm
