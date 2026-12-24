#include <filesystem>
#include <iostream>

#include "host_app/host_run.h"
#include "host_app/options.h"
#include "modlock/host_app/stdio_guard.h"

int main(int argc, char** argv) {
  // Guard stdio and unbuffer the output.
  modlock::host_app::InstallStdioGuard();
  std::cout << std::unitbuf;

  // Read the options and carry them out.
  const auto options = modlock::host_app::ParseOptions(argc, argv);
  if (!options) {
    return options.error();
  }
  return modlock::host_app::RunHost(*options, std::filesystem::absolute(argv[0]).parent_path());
}
