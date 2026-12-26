#pragma once

#include <cstddef>
#include <cstdint>
#include <functional>
#include <map>
#include <optional>
#include <set>
#include <string>
#include <string_view>
#include <type_traits>
#include <utility>
#include <vector>

#include "modlock/gameinterop/ability_modifier.h"
#include "modlock/gameinterop/ability_slots.h"
#include "modlock/gameinterop/bot_creation.h"
#include "gameinterop/own_shot_guard.h"
#include "modlock/gameinterop/bot_hero_guard.h"
#include "modlock/gameinterop/client_convar_queries.h"
#include "modlock/gameinterop/engine_server.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/entity_dynamics.h"
#include "modlock/gameinterop/free_for_all_relations.h"
#include "modlock/gameinterop/full_updates.h"
#include "modlock/gameinterop/game_rules.h"
#include "modlock/gameinterop/hero_definitions.h"
#include "modlock/gameinterop/item_quality.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/match_clock.h"
#include "modlock/gameinterop/native_damage.h"
#include "modlock/gameinterop/native_user_messages.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "modlock/gameinterop/player_selection.h"
#include "modlock/gameinterop/purchase_hook.h"
#include "modlock/gameinterop/world_entities.h"
#include "modlock/render/world_effect_game_factory.h"
#include "modlock/render/world_text_game_factory.h"
#include "try.h"

namespace modlock::wasm {

// ServerModule is the loaded server.dll the engine services resolve from,
// found on first use.
class ServerModule {
 public:
  Result<const gameinterop::ModuleImage*> operator()() {
    if (!image_) {
      MODLOCK_TRY(image, gameinterop::MappedModuleImage::ForModule(L"server.dll"));
      image_ = *image;
    }
    return &*image_;
  }

 private:
  std::optional<gameinterop::MappedModuleImage> image_;
};

// Lazy is one engine service. Calling it resolves the service on first use,
// through Resolve, and keeps it for the host's lifetime. A failure is retried
// on the next call, so a service that needs a loaded world becomes available
// once one loads. Resolve takes nothing, the server module, or the module and
// the schema system.
template <auto Resolve>
class Lazy {
  using Image = const gameinterop::ModuleImage&;

  static auto Find(ServerModule& server) {
    if constexpr (std::is_invocable_v<decltype(Resolve)>) {
      return Resolve();
    } else if constexpr (std::is_invocable_v<decltype(Resolve), Image>) {
      using Found = std::invoke_result_t<decltype(Resolve), Image>;
      return server().and_then([](auto* image) -> Found { return Resolve(*image); });
    } else {
      using Found = std::invoke_result_t<decltype(Resolve), Image, void*>;
      return server().and_then([](auto* image) -> Found {
        MODLOCK_TRY(schema, gameinterop::ResolveSchemaSystem());
        return Resolve(*image, *schema);
      });
    }
  }

  using Value = decltype(Find(std::declval<ServerModule&>()))::value_type;
  static constexpr bool kPointer = std::is_pointer_v<Value>;

 public:
  // Answer is an engine pointer itself, or a pointer to any other service.
  using Answer = std::conditional_t<kPointer, Value, Value*>;

  explicit Lazy(ServerModule& server) : server_(server) {}

  Result<Answer> operator()() {
    if (!value_) {
      MODLOCK_TRY(found, Find(server_));
      value_.emplace(std::move(*found));
    }
    if constexpr (kPointer) {
      return *value_;
    } else {
      return &*value_;
    }
  }

  // Loaded returns the service when an earlier call resolved it, or null, for
  // a release that has nothing to undo otherwise.
  Value* Loaded() { return value_ ? &*value_ : nullptr; }

 private:
  ServerModule& server_;
  std::optional<Value> value_;
};

// GuardedBots creates bots, with the guard that lets them keep a human's hero.
struct GuardedBots {
  gameinterop::BotCreation creation;
  std::optional<gameinterop::BotHeroGuard> heroes;
};

Result<GuardedBots> ResolveBots(const gameinterop::ModuleImage& server);
Result<gameinterop::AbilityDefinitions> ResolveAbilities(const gameinterop::ModuleImage& server,
                                                         void* schema);
Result<gameinterop::AbilityModifier::Calls> ResolveModifierCalls(
    const gameinterop::ModuleImage& server, void* schema);

// GameServices holds the engine services a host's mods share. Everything runs
// on the engine thread.
class GameServices {
 public:
  virtual ~GameServices() = default;

  // ModifierLayout locates an entity's modifier list and state masks.
  struct ModifierLayout {
    size_t property = 0;
    size_t list = 0;
    size_t mask = 0;
    size_t predicted_mask = 0;
    size_t mask_size = 0;
  };

  ServerModule image;

  // WorldStarting records that the engine has started a world so hooks that
  // need the schema system can install.
  void WorldStarting() { world_started_ = true; }
  bool WorldStarted() const { return world_started_; }

  // server runs console lines and reads the clock.
  Lazy<&gameinterop::EngineServer::Resolve> server{image};
  Lazy<&gameinterop::NativeUserMessages::TryCreate> messages{image};
  Lazy<&gameinterop::FullUpdates::Resolve> full_updates{image};

  // The match's pause, clock and rift rules.
  Lazy<&gameinterop::GamePause::Resolve> pause{image};
  Lazy<&gameinterop::MatchClock::Resolve> clock{image};
  Lazy<&gameinterop::KothRules::Resolve> rift{image};

  // The game's definitions, and the calls that act on heroes and entities.
  Lazy<&gameinterop::HeroDefinitions::Resolve> heroes{image};
  Lazy<&gameinterop::WorldEntities::ResolveCalls> entity_calls{image};
  Lazy<&gameinterop::PlayerSelectionCalls::Resolve> selection{image};
  Lazy<&ResolveAbilities> abilities{image};
  Lazy<&ResolveModifierCalls> modifier_calls{image};
  Lazy<&gameinterop::ItemFunctions::Resolve> items{image};
  Lazy<&gameinterop::ImbueFunctions::Resolve> imbues{image};
  Lazy<&gameinterop::TrainFunctions::Resolve> training{image};
  Lazy<&gameinterop::BuyFunctions::Resolve> shop{image};
  Lazy<&gameinterop::AbilitySlots::Resolve> slots{image};
  Lazy<&gameinterop::ResolveCreateAbility> create_ability{image};
  Lazy<&gameinterop::ResolveRespawnPawn> respawn{image};
  Lazy<&gameinterop::ResolveChangeTeamKeepingHero> change_team{image};
  Lazy<&gameinterop::ResolveResetHeroPawn> reset_hero{image};
  Lazy<&gameinterop::ResolveTeleportClientCamera> teleport{image};
  Lazy<&gameinterop::ResolveWarpOntoZipline> zipline{image};
  Lazy<&gameinterop::ResolvePawnMotion> motion{image};
  Lazy<&gameinterop::EntityDynamics::Resolve> dynamics{image};
  Lazy<&ResolveBots> bots{image};
  // relations makes teammates enemies while a mod runs a free-for-all.
  Lazy<&gameinterop::FreeForAllRelations::Install> relations{image};
  Lazy<&gameinterop::NativeDamage::Resolve> damage{image};
  Lazy<&gameinterop::ResolveModifyCurrency> currency{image};
  Lazy<&gameinterop::ResolveRequiredSouls> required_souls{image};

  // text and effects create world objects through the current world's entity
  // system, which Text and Effects give them before each use.
  Lazy<&render::WorldTextGameFactory::TryCreate> text{image};
  Lazy<&render::WorldEffectGameFactory::TryCreate> effects{image};
  virtual Result<void*> EntitySystem();
  virtual Result<const gameinterop::WorldEntities::Calls*> EntityCalls();
  virtual Result<render::WorldTextGameFactory*> Text();
  virtual Result<render::WorldEffectGameFactory*> Effects();
  virtual void SweepEffects(std::chrono::steady_clock::time_point now);
  virtual void InvalidateEffects();

  // GuardOwnShots keeps a hero that holds friendly fire from shooting itself.
  // It tries once and reports a failure, which leaves bullets stock.
  void GuardOwnShots();

  // ConvarQueries returns the client console variable queries. It installs
  // them on first use; an install that fails logs one line and stays failed
  // for the host's life, so the hook is tried once.
  Result<gameinterop::ClientConvarQueries*> ConvarQueries();

  // Rules returns the game rules object, which the rules proxy entity points
  // to.
  Result<void*> Rules();

  Result<gameinterop::SchemaField> Field(const std::string& class_name, const std::string& field);

  // Derives reports whether the schema class class_info is class_name or
  // derives from it, caching each answer.
  bool Derives(const void* class_info, const std::string& class_name);
  Result<ModifierLayout> Modifiers();
  Result<int64_t> ModifierState(const std::string& name);

 private:
  Lazy<&gameinterop::ResolveCurrentGameRules> rules_{image};
  std::optional<gameinterop::OwnShotGuard> own_shots_;
  bool own_shots_tried_ = false;
  std::optional<Result<gameinterop::ClientConvarQueries>> convar_queries_;
  std::map<std::pair<std::string, std::string>, gameinterop::SchemaField> fields_;
  std::map<std::pair<const void*, std::string>, bool> derives_;
  std::optional<ModifierLayout> modifiers_;
  std::map<std::string, int64_t, std::less<>> modifier_states_;
 public:
  // PurchaseSource hears a hero's shop purchases before and after the shop
  // creates the item.
  struct PurchaseSource {
    virtual void Buying(void* pawn) = 0;
    virtual void Bought(void* pawn, void* item) = 0;

   protected:
    ~PurchaseSource() = default;
  };

  // Qualities returns the item quality bits and recipe fields from the schema.
  Result<const gameinterop::ItemQualities*> Qualities();

  // Purchases installs the shop purchase hook once.
  Result<> Purchases();

  // AddPurchaseSource and RemovePurchaseSource register a PurchaseSource.
  void AddPurchaseSource(PurchaseSource* source);
  void RemovePurchaseSource(PurchaseSource* source);

  // Report logs a diagnostic once per message.
  void Report(std::string_view context, std::string_view error);

 private:
  bool world_started_ = false;
  std::optional<Result<gameinterop::ItemQualities>> qualities_;
  std::optional<gameinterop::PurchaseHook> purchases_;
  std::vector<PurchaseSource*> purchase_sources_;
  std::set<std::string> reported_;
};

}  // namespace modlock::wasm
