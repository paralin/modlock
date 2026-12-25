//go:build deps_only

#include "wasm/combat/tuning.h"

#include <format>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "wasm/core/text_values.h"

namespace modlock::wasm {

void Tuning::Frame() {
  const auto& manifest = mod_.build.manifest;
  if (written_ || manifest.definitions().empty()) {
    return;
  }

  // Wait for the server, the schema system and the definitions to load.
  auto image = gameinterop::MappedModuleImage::ForModule(L"server.dll");
  auto schema = gameinterop::ResolveSchemaSystem();
  if (!image || !schema) {
    return;
  }
  auto problems = ChangeDefinitions(*image, *schema, "server.dll", manifest.definitions(), undo_,
                                    {.mod = manifest.slug(), .addon = ContentAddon(manifest)});
  if (!problems) {
    return;
  }

  // Log each problem, and the result once, so a log shows whether the changes
  // reached the game.
  written_ = true;
  for (const auto& problem : *problems) {
    mod_.Log("definition change: " + problem);
  }
  mod_.Log(std::format("definition changes: {} in server.dll, {} problems",
                       manifest.definitions().size(), problems->size()));
}

void Tuning::Undo() {
  // A server already unloaded took its definitions with it.
  if (gameinterop::MappedModuleImage::ForModule(L"server.dll")) {
    undo_.Restore();
  } else {
    undo_ = {};
  }
  written_ = false;
}

}  // namespace modlock::wasm
