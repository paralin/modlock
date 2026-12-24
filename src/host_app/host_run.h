#pragma once

#include <filesystem>

#include "host_app/options.h"

namespace modlock::host_app {

// RunHost carries out options and returns the program's exit code. directory
// holds the executable, and beside it the game data file and the interpreter
// modules.
ExitCode RunHost(const Options& options, const std::filesystem::path& directory);

}  // namespace modlock::host_app
