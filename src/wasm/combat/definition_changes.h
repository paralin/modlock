#pragma once

#include <string>
#include <string_view>
#include <vector>

#include "modlock/gameinterop/game_symbols.h"
#include "modlock/gameinterop/native_memory.h"
#include "src/wasm/manifest.pb.h"
#include "try.h"

namespace modlock::wasm {

// DefinitionUndo keeps the game's own values that definition changes
// overwrote, so a mod's changes leave with the mod: ability, modifier, unit
// and bot difficulty definitions last for the process and would otherwise
// carry into the next mod the server runs. It is not thread safe; it is used
// on the thread that changes the definitions.
class DefinitionUndo {
 public:
  // Save keeps the size bytes at storage before a change writes them. Only
  // the first value kept for a place counts, so writing the changes again in
  // a later world keeps the game's own. world marks hero data, which belongs
  // to the current world.
  void Save(unsigned char* storage, size_t size, bool world);

  // Restore writes every kept value back and forgets them. The module that
  // holds them must still be loaded.
  void Restore();

  // ForgetWorld drops the kept hero values, whose storage ends with the world.
  void ForgetWorld();

 private:
  struct Saved {
    unsigned char* storage;
    std::vector<unsigned char> value;
    bool world;
  };

  std::vector<Saved> saved_;
};

// DefinitionText says how text fields reach the game. Each {addon} in a value
// becomes addon when addon is not empty. A CUtlString's characters come from
// allocate, the game's allocator, because the game may free them; a
// CGlobalSymbol comes from intern_symbol, the game's symbol table, because the
// game compares symbols by pointer. A field whose call returns null is
// reported and left unchanged.
struct DefinitionText {
  std::string_view mod;
  std::string_view addon;
  void* (*allocate)(size_t) = gameinterop::AllocateNative;
  const char* (*intern_symbol)(const char*) = gameinterop::InternGlobalSymbol;
};

// DefinitionEntry is one entry's parsed data and the schema class that data
// is, such as CitadelHeroData_t or CCitadelPlayerBotNPCBrainVData. The class
// bounds every change: a field path starts at it, so a change reaches only
// storage the data really has.
struct DefinitionEntry {
  unsigned char* data = nullptr;
  std::string type;
};

// ChangeDefinition applies one definition's properties, fields, copies and
// text fields to entry, keeping each overwritten value in undo, and returns
// its problems. Each Class.field step of a path must name the class of the
// data it stands on or one of that class's ancestors: the entry's class, then
// the type of the field or map value the step before selected. A copy needs
// both fields to have the same type. Properties need an entry that is a
// CitadelAbilityVData. A change that fails these is reported and not written.
std::vector<std::string> ChangeDefinition(const wasm::Definition& change,
                                          const DefinitionEntry& entry, void* schema,
                                          const char* module_name, DefinitionUndo& undo,
                                          const DefinitionText& text = {});

// ChangeDefinitions writes a manifest's definition changes into one game
// module's parsed definitions, keeping each value it overwrites in undo.
// Ability, modifier, unit and bot difficulty definitions last for the process;
// hero definitions belong to the current world, so a caller applies the changes
// again in each world. It fails without writing while an entry is not loaded yet, so
// a caller retries later. An entry, property or field it can never resolve is
// skipped and reported in the returned problems. A hero is a
// CitadelHeroData_t and a bot difficulty a CBotDifficultyDefinition; an
// ability, modifier or unit entry names its own class through its type
// information, and one that names none is skipped.
Result<std::vector<std::string>> ChangeDefinitions(
    const gameinterop::ModuleImage& module, void* schema, const char* module_name,
    const google::protobuf::RepeatedPtrField<wasm::Definition>& definitions, DefinitionUndo& undo,
    const DefinitionText& text = {});

}  // namespace modlock::wasm
