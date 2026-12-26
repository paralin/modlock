#include "wasm/core/services.h"

#include <algorithm>
#include <iostream>

#include "modlock/gameinterop/ability_definitions.h"
#include "wasm/core/values.h"

namespace modlock::wasm {

using gameinterop::ModuleImage;

Result<GuardedBots> ResolveBots(const ModuleImage& server) {
  MODLOCK_TRY(creation, gameinterop::BotCreation::Resolve(server));
  GuardedBots bots{.creation = *creation, .heroes = std::nullopt};

  // Without the guard a solo bot match clears a bot's hero that a human
  // plays; the bots still join, so a failure costs only mirrored heroes.
  if (auto guard = gameinterop::BotHeroGuard::Install(server)) {
    bots.heroes = std::move(*guard);
  } else {
    std::cerr << "mod bots: " << guard.error() << '\n';
  }
  return bots;
}

Result<gameinterop::AbilityDefinitions> ResolveAbilities(const ModuleImage& server, void* schema) {
  return gameinterop::AbilityDefinitions::Resolve(server, schema);
}

Result<gameinterop::AbilityModifier::Calls> ResolveModifierCalls(const ModuleImage& server,
                                                                 void* schema) {
  return gameinterop::AbilityModifier::ResolveCalls(server, schema);
}

namespace {

// InWorld gives a world object factory the current world's entity system,
// since each world has its own.
template <typename Factory>
auto InWorld(GameServices& services, Factory& factory)
    -> Result<decltype(std::declval<typename Factory::Answer>()->get())> {
  MODLOCK_TRY(built, factory());
  MODLOCK_TRY(entities, services.EntitySystem());
  (**built)->SetEntitySystem(*entities);
  return (*built)->get();
}

}  // namespace

Result<void*> GameServices::EntitySystem() {
  return gameinterop::ResolveLiveEntitySystem();
}

Result<const gameinterop::WorldEntities::Calls*> GameServices::EntityCalls() {
  MODLOCK_TRY(calls, entity_calls());
  return *calls;
}

Result<render::WorldTextGameFactory*> GameServices::Text() {
  return InWorld(*this, text);
}

Result<render::WorldEffectGameFactory*> GameServices::Effects() {
  return InWorld(*this, effects);
}

void GameServices::SweepEffects(std::chrono::steady_clock::time_point now) {
  if (auto* loaded = effects.Loaded()) {
    (*loaded)->Sweep(now);
  }
}

void GameServices::InvalidateEffects() {
  if (auto* loaded = effects.Loaded()) {
    (*loaded)->InvalidateAfterEngineReset();
  }
}

Result<gameinterop::ClientConvarQueries*> GameServices::ConvarQueries() {
  if (!convar_queries_) {
    convar_queries_.emplace(gameinterop::ClientConvarQueries::Install());
    if (!*convar_queries_) {
      std::cerr << "console variable queries are unavailable: " << convar_queries_->error() << '\n';
    } else {
      std::cerr << "console variable queries installed: the reply slot held the engine's "
                   "stub\n";
    }
  }
  MODLOCK_CHECK(*convar_queries_);
  return &**convar_queries_;
}

Result<void*> GameServices::Rules() {
  // Read the rules through the game's pointer to its current ones.
  MODLOCK_TRY(server, image());
  MODLOCK_TRY(current, rules_());
  void* rules = **current;
  if (!rules) {
    return std::unexpected("the game rules are not active");
  }

  // A rules object whose table leaves the server module is stale.
  const auto table = ReadAt<uintptr_t>(rules);
  if (table < (*server)->base() || table - (*server)->base() >= (*server)->image_bytes().size()) {
    return std::unexpected("the game rules leave the server module");
  }
  return rules;
}

Result<gameinterop::SchemaField> GameServices::Field(const std::string& class_name,
                                                     const std::string& field) {
  return Cached(fields_, std::pair{class_name, field}, [&]() -> Result<gameinterop::SchemaField> {
    MODLOCK_TRY(schema, gameinterop::ResolveSchemaSystem());
    auto resolved =
        gameinterop::SchemaFieldOf(*schema, "server.dll", class_name.c_str(), field.c_str());
    if (!resolved) {
      return std::unexpected(class_name + "." + field + ": " + resolved.error());
    }
    return *resolved;
  });
}

bool GameServices::Derives(const void* class_info, const std::string& class_name) {
  return *Cached(derives_, std::pair{class_info, class_name}, [&]() -> Result<bool> {
    return gameinterop::SchemaClassDerivesFrom(class_info, class_name);
  });
}

Result<GameServices::ModifierLayout> GameServices::Modifiers() {
  if (!modifiers_) {
    // Resolve the modifier property, its list and its two state masks.
    MODLOCK_TRY(property, Field("CBaseEntity", "m_pModifierProp"));
    MODLOCK_TRY(list, Field("CModifierProperty", "m_vecModifiers"));
    MODLOCK_TRY(mask, Field("CModifierProperty", "m_bvEnabledStateMask"));
    MODLOCK_TRY(predicted, Field("CModifierProperty", "m_bvEnabledPredictedStateMask"));
    modifiers_ = {.property = property->offset,
                  .list = list->offset,
                  .mask = mask->offset,
                  .predicted_mask = predicted->offset,
                  .mask_size = std::min(mask->size, predicted->size)};
  }
  return *modifiers_;
}

Result<int64_t> GameServices::ModifierState(const std::string& name) {
  return Cached(modifier_states_, name, [&]() -> Result<int64_t> {
    MODLOCK_TRY(schema, gameinterop::ResolveSchemaSystem());
    auto value =
        gameinterop::SchemaEnumValueOf(*schema, "server.dll", "EModifierState", name.c_str());
    if (!value) {
      return std::unexpected(name + ": " + value.error());
    }
    return *value;
  });
}

void GameServices::GuardOwnShots() {
  if (own_shots_tried_) {
    return;
  }
  own_shots_tried_ = true;
  auto server = image();
  if (!server) {
    std::cerr << "[modlock] friendly fire: " << server.error()
              << "; a hero's bullets may hit the hero itself\n";
    return;
  }
  auto installed = gameinterop::OwnShotGuard::Install(**server);
  if (!installed) {
    std::cerr << "[modlock] friendly fire: " << installed.error()
              << "; a hero's bullets may hit the hero itself\n";
    return;
  }
  own_shots_.emplace(std::move(*installed));
}

Result<const gameinterop::ItemQualities*> GameServices::Qualities() {
  if (!qualities_) {
    MODLOCK_TRY(schema, gameinterop::ResolveSchemaSystem());
    qualities_.emplace(gameinterop::ItemQualities::Resolve(*schema));
    if (!*qualities_) {
      Report("item quality is unavailable", qualities_->error());
    }
  }
  if (!*qualities_) {
    return std::unexpected("item quality is unavailable: " + qualities_->error());
  }
  return &**qualities_;
}

Result<> GameServices::Purchases() {
  if (purchases_) {
    return {};
  }
  MODLOCK_TRY(buy, shop());
  auto hook = gameinterop::PurchaseHook::Install(
      **buy, [this](void* pawn, const gameinterop::PurchaseHook::Purchase& purchase) {
        for (auto* source : purchase_sources_) {
          source->Buying(pawn);
        }
        void* item = purchase();
        for (auto* source : purchase_sources_) {
          source->Bought(pawn, item);
        }
        return item;
      });
  if (!hook) {
    return std::unexpected(hook.error());
  }
  purchases_ = std::move(*hook);
  return {};
}

void GameServices::AddPurchaseSource(PurchaseSource* source) {
  if (std::ranges::find(purchase_sources_, source) == purchase_sources_.end()) {
    purchase_sources_.push_back(source);
  }
}

void GameServices::RemovePurchaseSource(PurchaseSource* source) {
  std::erase(purchase_sources_, source);
}

void GameServices::Report(std::string_view context, std::string_view error) {
  std::string line = std::string(context) + ": " + std::string(error);
  if (reported_.insert(line).second) {
    std::cerr << line << '\n';
  }
}

}  // namespace modlock::wasm
