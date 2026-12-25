//go:build deps_only

#include "wasm/combat/combat_queue.h"

#include <utility>

#include "modlock/gameinterop/entity_abi.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {
namespace {

// MovementActionOf names a movement execution the game announced.
movement::MovementAction MovementActionOf(gameinterop::MovementExecution execution) {
  using enum gameinterop::MovementExecution;
  switch (execution) {
    case kLandedOnGround:
      return movement::MOVEMENT_ACTION_LANDED;
    case kAttachedToZipline:
      return movement::MOVEMENT_ACTION_ZIPLINE_ATTACHED;
    case kGroundDash:
      return movement::MOVEMENT_ACTION_GROUND_DASH;
    case kSlide:
      return movement::MOVEMENT_ACTION_SLIDE;
    case kBouncePadActivated:
      return movement::MOVEMENT_ACTION_BOUNCE_PAD;
    case kDashJump:
      return movement::MOVEMENT_ACTION_DASH_JUMP;
    case kAirJump:
      return movement::MOVEMENT_ACTION_AIR_JUMP;
    case kWallJump:
      return movement::MOVEMENT_ACTION_WALL_JUMP;
    case kAirDash:
      return movement::MOVEMENT_ACTION_AIR_DASH;
    case kMeleeAttackStarted:
      return movement::MOVEMENT_ACTION_MELEE_STARTED;
  }
  return movement::MOVEMENT_ACTION_UNKNOWN;
}

// InteractionOf describes a completed interaction to a mod.
movement::Interaction InteractionOf(const gameinterop::InteractionEvent& event) {
  movement::Interaction out;
  out.set_kind(event.kind == gameinterop::InteractionKind::kPropBroken
                   ? movement::INTERACTION_KIND_PROP_BROKEN
                   : movement::INTERACTION_KIND_PICKUP_COLLECTED);
  out.set_entity(event.object_handle);
  out.set_designer_name(event.designer_name);
  out.set_subclass_id(event.subclass_id);
  SetVector(out.mutable_origin(), event.origin);
  if (event.vacuum_start) {
    out.set_vacuum_start(*event.vacuum_start);
  }
  if (event.inflictor_handle != gameinterop::kInvalidEHandleIndex) {
    out.set_inflictor(event.inflictor_handle);
  }
  return out;
}

// Append adds value to queue while it has room.
template <typename T>
void Append(std::vector<T>& queue, const T& value) {
  if (queue.size() < CombatQueue::kLimit) {
    queue.push_back(value);
  }
}

// WantsTyped reports whether a mod hears the heal, level, swing or parry in
// event.
bool WantsTyped(const gameinterop::CombatEvent& event, const StartResult& wants) {
  return (event.heal && wants.heals()) || (event.level && wants.levels()) ||
         (event.melee && wants.melees()) || (event.parry && wants.parries());
}

}  // namespace

void CombatQueue::Push(const gameinterop::CombatEvent& event, const StartResult& wants) {
  std::lock_guard lock(lock_);
  if (event.damage && (wants.damaged() || wants.kills())) {
    Append(hits_, *event.damage);
  }
  if (event.ability && wants.casts()) {
    Append(fights_.casts, *event.ability);
  }
  if (WantsTyped(event, wants)) {
    Append(fights_.typed, event);
  }
  if (event.modifier && fights_.watched.contains(event.modifier->id)) {
    Append(fights_.fired, *event.modifier);
  }

  // Queue what the movement samples carry.
  if (event.movement) {
    Append(facts_, {.pawn = event.movement->pawn_handle,
                    .action = MovementActionOf(event.movement->execution)});
  }
  if (event.ability) {
    Append(facts_, {.pawn = event.ability->caster_handle,
                    .action = movement::MOVEMENT_ACTION_ABILITY_EXECUTED,
                    .ability = event.ability->ability_handle});
  }
  if (event.interaction) {
    Append(facts_, {.pawn = event.interaction->actor_handle,
                    .interaction = InteractionOf(*event.interaction)});
  }
}

bool CombatQueue::Watch(uint32_t id, std::string name) {
  std::lock_guard lock(lock_);
  auto& names = fights_.watched[id];
  names.push_back(std::move(name));
  return names.size() == 1;
}

std::vector<gameinterop::DamageTakenEvent> CombatQueue::TakeHits() {
  std::lock_guard lock(lock_);
  return std::exchange(hits_, {});
}

CombatQueue::Fights CombatQueue::TakeFights() {
  // The names stay for the events still to come, and are copied only for those
  // that came.
  std::lock_guard lock(lock_);
  Fights taken{.casts = std::exchange(fights_.casts, {}),
               .typed = std::exchange(fights_.typed, {}),
               .fired = std::exchange(fights_.fired, {}),
               .watched = {}};
  if (!taken.fired.empty()) {
    taken.watched = fights_.watched;
  }
  return taken;
}

std::vector<HeroMovement::MovementFact> CombatQueue::TakeFacts() {
  std::lock_guard lock(lock_);
  return std::exchange(facts_, {});
}

std::vector<uint32_t> CombatQueue::Clear() {
  std::lock_guard lock(lock_);
  std::vector<uint32_t> ids;
  for (const auto& [id, names] : fights_.watched) {
    ids.push_back(id);
  }
  hits_.clear();
  fights_ = {};
  facts_.clear();
  return ids;
}

}  // namespace modlock::wasm
