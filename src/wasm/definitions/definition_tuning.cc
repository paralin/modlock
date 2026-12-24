//go:build deps_only

#include "wasm/definitions/definition_tuning.h"

#include <format>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "wasm/text_values.h"

namespace modlock::wasm {

void DefinitionTuning::Apply(const Manifest& manifest, const Log& log) {
  // A manifest without definition changes needs no tuning.
  if (applied_ || manifest.definitions().empty()) {
    applied_ = true;
    return;
  }

  // Wait for the server and the schema system to load.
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

  // Log each problem and report the result once, so a log shows whether the
  // changes reached the game.
  applied_ = true;
  for (const auto& problem : *problems) {
    log("definition change: " + problem);
  }
  log(std::format("definition changes: {} in server.dll, {} problems",
                  manifest.definitions().size(), problems->size()));
}

void DefinitionTuning::Undo() {
  // A server already unloaded took its definitions with it.
  applied_ = false;
  if (!gameinterop::MappedModuleImage::ForModule(L"server.dll")) {
    undo_ = {};
    return;
  }
  undo_.Restore();
}

}  // namespace modlock::wasm
