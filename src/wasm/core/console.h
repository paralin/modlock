#pragma once

#include <string>
#include <vector>

#include "try.h"
#include "wasm/core/services.h"

namespace modlock::wasm {

// Console runs mods' lines on the server console. Until the engine starts its
// first world the console is not ready, so lines wait and run in order when
// WorldStarting reports it.
class Console {
 public:
  explicit Console(GameServices& services) : services_(services) {}

  // Run runs one console command line. A line that sets a variable may set a
  // development-only or cheat-protected one. A cheat command runs with
  // sv_cheats off, and players can then no longer run it themselves.
  Result<> Run(std::string line);

  // WorldStarting runs the waiting lines before a world's map spawns.
  void WorldStarting();

  // WorldReady runs them when the mods loaded after the world started.
  void WorldReady();

 private:
  GameServices& services_;
  // pending_ waits for the engine's first world; started_ marks it.
  std::vector<std::string> pending_;
  bool started_ = false;
};

}  // namespace modlock::wasm
