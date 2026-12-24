//go:build deps_only

#include "wasm/combat/modifier_holds.h"

#include <algorithm>
#include <array>
#include <cstdio>
#include <iterator>
#include <optional>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/native_memory.h"
#include "modlock/gameinterop/virtual_slots.h"
#include "try.h"
#include "wasm/combat/modifier_masks.h"
#include "wasm/core/services.h"
#include "wasm/core/values.h"
#include "wasm/world/entity_fields.h"

namespace modlock::wasm {

namespace {

// NamedAbility returns the owned ability that key names before its slash, or
// null for a top-level modifier and for an ability the hero does not own.
const gameinterop::PawnObserver::Ability* NamedAbility(
    const std::vector<gameinterop::PawnObserver::Ability>& owned, std::string_view key) {
  const auto slash = key.find('/');
  if (slash == std::string_view::npos) {
    return nullptr;
  }
  const auto named = gameinterop::MakeMemberName(key.substr(0, slash)).hash;
  const auto found =
      std::ranges::find(owned, named, &gameinterop::PawnObserver::Ability::subclass_id);
  return found == owned.end() ? nullptr : &*found;
}

// ModifierName copies the name of the modifier at modifier: its definition,
// at +0x10 as in Deadworks CBaseModifier, keeps its interned name at +0x10, as
// every CEntitySubclassVDataBase does. An unreadable name is empty.
std::string ModifierName(const unsigned char* modifier) {
  // Follow the definition and its interned name only while both are readable.
  const unsigned char* definition = nullptr;
  const char* interned = nullptr;
  if (!TryRead(modifier, 0x10, definition) || !definition || !TryRead(definition, 0x10, interned) ||
      !interned) {
    return {};
  }
  std::array<char, 128> name{};
  if (!gameinterop::ReadNative(interned, name.data(), name.size() - 1)) {
    return {};
  }
  return name.data();
}

}  // namespace

void ModifierHolds::KeepState(uint32_t handle, const std::string& state) {
  states_.insert({handle, state});
}

void ModifierHolds::ForgetState(uint32_t handle, const std::string& state) {
  states_.erase({handle, state});
}

void ModifierHolds::ReleaseState(uint32_t handle, const std::string& state) {
  if (states_.erase({handle, state}) != 0) {
    static_cast<void>(SetModifierState(services_, handle, state, false));
  }
}

void ModifierHolds::WorldReady() {
  // The layout is kept once found; one that fails here is reported by the
  // call that needs it.
  static_cast<void>(services_.Modifiers());
}

void ModifierHolds::Frame() {
  Apply();
}

void ModifierHolds::AfterWorldEnding() {
  // The world's entities go with it, so nothing needs releasing on them.
  states_.clear();
  ReleaseModifiers();
}

void ModifierHolds::AfterLeave(int32_t slot) {
  ReleaseIf([&](Holder holder) { return holder.IsSlot(slot); });
}

void ModifierHolds::AfterClear() {
  // Release held modifier states.
  for (const auto& [entity, state] : states_) {
    static_cast<void>(SetModifierState(services_, entity, state, false));
  }
  states_.clear();

  // Remove each held definition from its target. The native property
  // owns callbacks and deferred deletion; restore durations only afterwards.
  bool removal_logged = false;
  for (const auto& [holder, key] : held_) {
    const auto modifier = modifiers_.find(key);
    void* entity = holder.kind == Holder::Kind::kSlot
                       ? players_.Observer().PawnForSlot(static_cast<int32_t>(holder.id))
                       : LiveEntity(holder.id).value_or(nullptr);
    if (!entity || modifier == modifiers_.end()) {
      continue;
    }
    if (auto removed = modifier->second.RemoveFromEntity(entity); !removed && !removal_logged) {
      std::fprintf(stderr, "[modlock] held modifier cleanup: %s\n", removed.error().c_str());
      removal_logged = true;
    }
  }
  ReleaseModifiers();
}

void ModifierHolds::Apply() {
  // Set each held state again and drop the ones that no longer apply.
  std::erase_if(states_, [this](const auto& hold) {
    return !SetModifierState(services_, hold.first, hold.second, true);
  });

  // Release the holds of each entity that is gone, and renew the others.
  ReleaseIf(
      [](Holder holder) { return holder.kind == Holder::Kind::kEntity && !LiveEntity(holder.id); });
  for (const auto& [holder, key] : held_) {
    static_cast<void>(Renew(holder, key));
  }
}

Result<void*> ModifierHolds::LivingEntity(Holder holder,
                                          const gameinterop::AbilityModifier& modifier) {
  // An entity must exist, alive or not.
  if (holder.kind == Holder::Kind::kEntity) {
    MODLOCK_TRY(entity, LiveEntity(holder.id));
    return modifier.EntityAlive(*entity) ? *entity : nullptr;
  }

  // A player may be without a living hero.
  const auto slot = static_cast<int32_t>(holder.id);
  const auto sample = players_.Observer().Observe(slot);
  if (!sample || sample->health <= 0) {
    return nullptr;
  }
  void* pawn = players_.Observer().PawnForSlot(slot);
  if (pawn == nullptr) {
    return std::unexpected("modifier pawn unavailable");
  }
  return pawn;
}

Result<bool> ModifierHolds::Renew(Holder holder, const std::string& key) {
  // Find the held modifier and the living entity that should carry it.
  const auto modifier = modifiers_.find(key);
  if (modifier == modifiers_.end()) {
    return std::unexpected("the modifier is not held");
  }
  MODLOCK_TRY(entity, LivingEntity(holder, modifier->second));
  if (*entity == nullptr) {
    return false;
  }

  // Attach the modifier again if the game removed it.
  MODLOCK_TRY(attached, modifier->second.AttachedToEntity(*entity));
  if (*attached) {
    return true;
  }
  uint32_t source = 0;
  if (holder.kind == Holder::Kind::kSlot) {
    MODLOCK_TRY(ability, SlotSource(static_cast<int32_t>(holder.id), key));
    source = ability->handle;
  } else {
    source = EntitySource(holder.id, key);
  }
  MODLOCK_CHECK(modifier->second.AttachEntity(*entity, source));
  return true;
}

Result<> ModifierHolds::Hold(Holder holder, const std::string& key) {
  // Check an entity before resolving or mutating the shared definition.
  const bool entity = holder.kind == Holder::Kind::kEntity;
  if (entity) {
    MODLOCK_CHECK(LiveEntity(holder.id));
  }

  // Resolve the modifier once for every slot or entity that holds it.
  MODLOCK_CHECK(EnsureHeldModifier(key));
  held_.emplace(holder, key);

  // A hold that cannot start now ends, so the mod learns why.
  auto alive = Renew(holder, key);
  if (alive && !*alive && entity) {
    alive = std::unexpected("the entity is not alive");
  }
  if (!alive) {
    Release(holder, key);
    return std::unexpected(alive.error());
  }
  return {};
}

void ModifierHolds::Release(Holder holder, const std::string& key) {
  // End the hold, and restore the modifier once no other holder has it.
  if (held_.erase({holder, key}) == 0 ||
      std::ranges::contains(held_, key, &std::pair<Holder, std::string>::second)) {
    return;
  }
  if (auto modifier = modifiers_.find(key); modifier != modifiers_.end()) {
    modifier->second.Restore();
    modifiers_.erase(modifier);
  }
}

template <typename Ends>
void ModifierHolds::ReleaseIf(Ends ends) {
  // Release changes the set, so collect the holds first.
  std::vector<std::pair<Holder, std::string>> ended;
  std::ranges::copy_if(held_, std::back_inserter(ended),
                       [&](const auto& hold) { return ends(hold.first); });
  for (const auto& [holder, key] : ended) {
    Release(holder, key);
  }
}

void ModifierHolds::ReleaseModifiers() {
  for (const auto& [key, modifier] : modifiers_) {
    modifier.Restore();
  }
  modifiers_.clear();
  held_.clear();
}

Result<> ModifierHolds::EnsureHeldModifier(const std::string& key) {
  // Share the definition duration across this mod's holds.
  if (modifiers_.contains(key)) {
    return {};
  }
  MODLOCK_TRY(calls, services_.modifier_calls());
  if (!(*calls)->remove) {
    return std::unexpected("held modifiers require native modifier removal");
  }
  MODLOCK_TRY(modifier, gameinterop::AbilityModifier::Resolve(**calls, key, -1));
  modifiers_.emplace(key, *modifier);
  return {};
}

uint32_t ModifierHolds::EntitySource(uint32_t handle, std::string_view key) {
  // Only a player's hero has the abilities to read.
  const auto slot = players_.SlotOfPawn(handle);
  if (!slot || !key.contains('/')) {
    return gameinterop::kInvalidEHandleIndex;
  }
  const auto owned = players_.Observer().CurrentAbilitiesForSlot(*slot);
  const auto* named = owned ? NamedAbility(*owned, key) : nullptr;
  return named ? named->handle : gameinterop::kInvalidEHandleIndex;
}

Result<> ModifierHolds::HoldModifier(const abilities::HoldModifierRequest& request) {
  const auto holder = Holder::Slot(request.player());
  if (request.has_active() && !request.active()) {
    Release(holder, request.modifier());
    return {};
  }
  return Hold(holder, request.modifier());
}

Result<> ModifierHolds::GiveModifier(const abilities::GiveModifierRequest& request) {
  // Resolve the modifier calls and the ability that applies it.
  MODLOCK_TRY(calls, services_.modifier_calls());
  MODLOCK_CHECK(players_.LivePawn(request.player()));
  MODLOCK_TRY(source, SlotSource(request.player(), request.modifier()));

  // The modifier takes its duration when attached, so the shared definition
  // gets its own duration back right away.
  MODLOCK_TRY(modifier, gameinterop::AbilityModifier::Resolve(**calls, request.modifier(),
                                                              request.seconds()));
  auto attached = modifier->Attach(players_.Observer(), request.player(), source->subclass_id);
  modifier->Restore();
  return attached;
}

Result<> ModifierHolds::HoldEntityModifier(const abilities::HoldEntityModifierRequest& request) {
  const auto holder = Holder::Entity(request.entity());
  if (request.has_active() && !request.active()) {
    Release(holder, request.modifier());
    return {};
  }
  return Hold(holder, request.modifier());
}

Result<> ModifierHolds::GiveEntityModifier(const abilities::GiveEntityModifierRequest& request) {
  // Resolve the modifier calls and the target entity.
  MODLOCK_TRY(calls, services_.modifier_calls());
  MODLOCK_TRY(entity, LiveEntity(request.entity()));

  // The modifier takes its duration when attached, so the shared definition
  // gets its own duration back right away.
  MODLOCK_TRY(modifier, gameinterop::AbilityModifier::Resolve(**calls, request.modifier(),
                                                              request.seconds()));
  auto attached =
      modifier->AttachEntity(*entity, EntitySource(request.entity(), request.modifier()));
  modifier->Restore();
  return attached;
}

Result<gameinterop::PawnObserver::Ability> ModifierHolds::SlotSource(int32_t slot,
                                                                     std::string_view key) {
  // The modifier's own ability applies it when the hero owns that ability.
  MODLOCK_TRY(owned, players_.Observer().CurrentAbilitiesForSlot(slot));
  if (const auto* named = NamedAbility(*owned, key)) {
    return *named;
  }

  // Otherwise the hero's first ability does.
  const auto first = std::ranges::find(*owned, 0, &gameinterop::PawnObserver::Ability::slot);
  if (first == owned->end()) {
    return std::unexpected("the hero has no ability to apply the modifier");
  }
  return *first;
}

Result<std::vector<unsigned char*>> ModifierHolds::EntityModifiers(void* entity) {
  // Find the entity's modifier property; an entity without one holds none.
  MODLOCK_TRY(layout, services_.Modifiers());
  const unsigned char* property = nullptr;
  if (!TryRead(entity, layout->property, property)) {
    return std::unexpected("cannot read the entity's modifiers");
  }
  if (!property) {
    return std::vector<unsigned char*>{};
  }

  // Copy the list's pointers and drop the empty slots.
  MODLOCK_TRY(list, ReadList(property + layout->list));
  std::vector<unsigned char*> modifiers(static_cast<size_t>(list->size));
  if (!modifiers.empty() && !gameinterop::ReadNative(list->elements, modifiers.data(),
                                                     modifiers.size() * sizeof(unsigned char*))) {
    return std::unexpected("cannot read the entity's modifiers");
  }
  std::erase(modifiers, nullptr);
  return modifiers;
}

Result<fields::FieldResponse> ModifierHolds::ReadModifierField(
    const fields::ReadModifierFieldRequest& request) {
  // Find the entity, the field and the entity's modifier list.
  MODLOCK_TRY(entity, LiveEntity(request.entity()));
  if (Size(request.type()) == 0) {
    return std::unexpected("the field type is unknown");
  }
  MODLOCK_TRY(found, services_.Field(request.class_name(), request.field()));
  MODLOCK_CHECK(Holds(*found, request.type(), false, request.class_name(), request.field()));
  MODLOCK_TRY(modifiers, EntityModifiers(*entity));

  // Read the field of the first modifier with the name; without one, answer
  // no value.
  for (auto* modifier : *modifiers) {
    if (ModifierName(modifier) == request.modifier()) {
      return ReadValue(modifier + found->offset, request.type(),
                       request.modifier() + "." + request.field());
    }
  }
  return fields::FieldResponse{};
}

Result<abilities::ActiveResponse> ModifierHolds::ModifierState(
    const abilities::ModifierStateRequest& request) {
  // Read the native mask without creating a hold.
  MODLOCK_TRY(active, ReadModifierState(services_, request.entity(), request.state()));
  abilities::ActiveResponse response;
  response.set_active(*active);
  return response;
}

Result<abilities::ModifiersResponse> ModifierHolds::Modifiers(
    const entities::EntityRequest& request) {
  // Find the entity, its modifiers and the clock their times count on.
  MODLOCK_TRY(entity, LiveEntity(request.entity()));
  MODLOCK_TRY(modifiers, EntityModifiers(*entity));
  std::optional<float> now;
  if (auto server = services_.server()) {
    if (auto clock = (*server)->ReadClock()) {
      now = clock->current_time;
    }
  }

  // Find each CBaseModifier field the answer reads once.
  struct Read {
    const char* field;
    size_t offset = 0;
    bool found = false;
  };

  // Request only the fields returned by the response.
  std::array<Read, 9> reads{{{"m_hCaster"},
                             {"m_hAbility"},
                             {"m_flCreationTime"},
                             {"m_flLastAppliedTime"},
                             {"m_flDuration"},
                             {"m_iStackCount"},
                             {"m_iMaxStackCount"},
                             {"m_iTeam"},
                             {"m_bDisabled"}}};
  for (auto& read : reads) {
    if (auto found = services_.Field("CBaseModifier", read.field)) {
      read.offset = found->offset;
      read.found = true;
    }
  }
  auto [caster, ability, created, applied, duration, stacks, max_stacks, team, disabled] = reads;

  // Read what each modifier keeps; a field the schema or memory denies stays
  // at its default, so one unreadable field still lists the modifier.
  abilities::ModifiersResponse response;
  for (auto* modifier : *modifiers) {
    // Read each optional schema field through a bounded native read.
    auto field = [&]<typename T>(const Read& read, T fallback) {
      T value = fallback;
      if (read.found && !TryRead(modifier, read.offset, value)) {
        value = fallback;
      }
      return value;
    };

    // Identify this modifier and its source entities.
    auto* entry = response.add_modifiers();
    entry->set_name(ModifierName(modifier));
    entry->set_class_name(gameinterop::ObjectClassName(modifier));
    const auto caster_handle = field(caster, uint32_t{0xFFFFFFFFu});
    const auto ability_handle = field(ability, uint32_t{0xFFFFFFFFu});
    entry->set_caster(caster_handle == 0xFFFFFFFFu ? 0 : caster_handle);
    entry->set_ability(ability_handle == 0xFFFFFFFFu ? 0 : ability_handle);

    // Copy its state and timing into the response.
    entry->set_stacks(field(stacks, int16_t{0}));
    entry->set_max_stacks(field(max_stacks, int16_t{0}));
    entry->set_team(field(team, uint8_t{0}));
    entry->set_disabled(field(disabled, uint8_t{0}) != 0);

    // Times count on the server's simulation clock: a duration runs from the
    // last application, and a negative one lasts until removed.
    if (now) {
      entry->set_age(*now - field(created, *now));
      if (const auto seconds = field(duration, -1.0f); seconds >= 0) {
        entry->set_remaining(std::max(0.0f, field(applied, *now) + seconds - *now));
      }
    }
  }
  return response;
}

Result<> ModifierHolds::HoldModifierState(const abilities::HoldModifierStateRequest& request) {
  // Releasing a hold clears the state the hold set.
  auto hold = std::pair(request.entity(), request.state());
  if (request.has_active() && !request.active()) {
    if (states_.erase(hold) == 0) {
      return {};
    }
    return SetModifierState(services_, request.entity(), request.state(), false);
  }

  // Holding sets the state now and every frame after.
  MODLOCK_CHECK(SetModifierState(services_, request.entity(), request.state(), true));
  states_.insert(std::move(hold));
  return {};
}

}  // namespace modlock::wasm
