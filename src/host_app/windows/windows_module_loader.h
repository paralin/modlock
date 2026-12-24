#pragma once

#include "modlock/host_app/module_loader.h"
#include "try.h"

namespace modlock::host_app {

// WindowsModuleLoader maps libraries with LoadLibraryW.
class WindowsModuleLoader final : public ModuleLoader {
 public:
  [[nodiscard]] Result<std::unique_ptr<LoadedModule>> Load(
      const std::filesystem::path& path) override;
};

}  // namespace modlock::host_app
