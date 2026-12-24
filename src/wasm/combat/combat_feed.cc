//go:build deps_only

#include "wasm/combat/combat_feed.h"

#include <algorithm>
#include <string_view>
#include <utility>

#include "modlock/gameinterop/entity_abi.h"
#include "wasm/core/values.h"

namespace modlock::wasm {

namespace {

// kModifierEventPrefix starts every EModifierEvent name; a mod may leave it
// out.
constexpr std::string_view kModifierEventPrefix = "MODIFIER_EVENT_";

// kMaxQueued bounds each queue between frames.
constexpr size_t kMaxQueued = 1024;

// ActionOf names a movement execution the game announced.
movement::MovementAction ActionOf(gameinterop::MovementExecution execution) {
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

// EntityOf reads a game handle as the wire's entity, zero for none.
uint32_t EntityOf(uint32_t handle) {
  return handle == gameinterop::kInvalidEHandleIndex ? 0 : handle;
}

// Push queues item unless the queue is full.
template <typename Item>
void Push(std::vector<Item>& queue, Item item) {
  if (queue.size() < kMaxQueued) {
    queue.push_back(std::move(item));
  }
}

}  // namespace

void CombatFeed::Listen() {
  const auto& wants = mod_.wants;
  const bool wanted = wants.damage() || wants.damaged() || wants.kills() || wants.casts() ||
                      wants.heals() || wants.levels() || wants.melees() || wants.parries() ||
                      !wants.modifier_events().empty() || game_.movement.Moving() ||
                      mod_.scope.Limited();
  if (subscription_.Active() || !mod_.instance || unavailable_ || !wanted) {
    return;
  }

  // A mod that wants damage can block or change each hit, and a limited one
  // blocks each hit between its players and others.
  std::function<bool(const gameinterop::DamageContactEvent&)> suppress;
  gameinterop::AdjustDamage adjust;
  if (wants.damage() || mod_.scope.Limited()) {
    suppress = [this](const gameinterop::DamageContactEvent& contact) {
      return Hit(contact);
    };
  }
  if (wants.damage()) {
    adjust = [this](const gameinterop::DamageContactEvent&, float& amount) {
      amount = std::exchange(adjusted_, std::nullopt).value_or(amount);
    };
  }
  auto combat = mod_.engine->OnCombat(
      [this, wants](const gameinterop::CombatEvent& event) { Queue(event, wants); },
      std::move(suppress), std::move(adjust));
  if (!combat) {
    // The hook installs from the game's code, so it fails the same way until
    // the next world; trying again on every frame would only repeat the log.
    unavailable_ = true;
    mod_.Log("damage events are unavailable: " + combat.error());
    return;
  }
  subscription_ = std::move(*combat);
  Watch();
}

void CombatFeed::Watch() {
  // A name the game lacks disables only that event.
  for (const auto& name : mod_.wants.modifier_events()) {
    const auto full =
        name.starts_with(kModifierEventPrefix) ? name : std::string(kModifierEventPrefix) + name;
    auto id = mod_.engine->WatchModifierEvent(full);
    if (!id) {
      mod_.Log("modifier event " + name + " is unavailable: " + id.error());
      continue;
    }

    // An event named twice, with and without the prefix, keeps one watch and
    // answers to both names.
    std::lock_guard lock(lock_);
    auto& names = watched_[*id];
    if (!names.empty()) {
      mod_.engine->UnwatchModifierEvent(*id);
    }
    names.push_back(name);
  }
}

void CombatFeed::Rescope() {
  subscription_.Reset();
  unavailable_ = false;
  adjusted_.reset();
}

bool CombatFeed::Hit(const gameinterop::DamageContactEvent& contact) {
  // The mod rules only hits it hears, and blocks those that cross its scope.
  adjusted_.reset();
  const auto heard = Contact(contact.attacker_handle, contact.victim_handle);
  if (heard != PlayerScope::Contact::kHear) {
    return heard == PlayerScope::Contact::kBlock;
  }
  if (!mod_.wants.damage()) {
    return false;
  }

  // Describe the hit to the mod.
  combat::DamageEvent event;
  event.set_victim(contact.victim_handle);
  event.set_attacker(contact.attacker_handle);
  event.set_inflictor(EntityOf(contact.inflictor_handle));
  event.set_ability(contact.ability_handle);
  event.set_flags(contact.flags);
  event.set_hit_group(contact.hit_group);
  event.set_amount(contact.amount);

  // A hit the mod's own damage request causes arrives while the mod runs, and
  // the instance refuses it; the hit goes through unchanged.
  auto result = mod_.events.Damage(event);
  if (!result) {
    return false;
  }
  if (!result->block() && result->has_amount()) {
    adjusted_ = result->amount();
  }
  return result->block();
}

PlayerScope::Contact CombatFeed::Contact(uint32_t attacker, uint32_t victim) const {
  // Only a limited mod pays for the players' slots.
  return mod_.scope.Limited()
             ? mod_.scope.Hit(game_.roster.SlotOfPawn(attacker), game_.roster.SlotOfPawn(victim))
             : PlayerScope::Contact::kHear;
}

void CombatFeed::Queue(const gameinterop::CombatEvent& event, const StartResult& wants) {
  std::lock_guard lock(lock_);
  if (event.damage && (wants.damaged() || wants.kills())) {
    Push(damaged_, *event.damage);
  }
  if (event.ability && wants.casts()) {
    Push(queued_.casts, *event.ability);
  }
  if ((event.heal && wants.heals()) || (event.level && wants.levels()) ||
      (event.melee && wants.melees()) || (event.parry && wants.parries())) {
    Push(queued_.typed, event);
  }
  if (event.modifier && watched_.contains(event.modifier->id)) {
    Push(queued_.fired, *event.modifier);
  }

  // Keep the facts the movement samples carry.
  if (event.movement) {
    Push(facts_, {event.movement->pawn_handle, ActionOf(event.movement->execution)});
  }
  if (event.ability) {
    Push(facts_, {event.ability->caster_handle, movement::MOVEMENT_ACTION_ABILITY_EXECUTED,
                  event.ability->ability_handle});
  }
  if (event.interaction) {
    Push(facts_, {.pawn = event.interaction->actor_handle,
                  .interaction = InteractionOf(*event.interaction)});
  }
}

void CombatFeed::Sample(FrameEvent& frame) {
  // Sample once per tick, with the facts queued since the last.
  if (frame.tick() == sampled_) {
    return;
  }
  sampled_ = frame.tick();
  std::vector<HeroMovement::MovementFact> facts;
  {
    std::lock_guard lock(lock_);
    facts.swap(facts_);
  }
  if (!game_.movement.Moving()) {
    return;
  }
  for (auto& sample : game_.movement.Samples(facts)) {
    *frame.add_movement() = std::move(sample);
  }
  const auto observed = mod_.engine->ObservedInteractions();
  if (observed.pickups) {
    frame.add_interactions(movement::INTERACTION_KIND_PICKUP_COLLECTED);
  }
  if (observed.breaks) {
    frame.add_interactions(movement::INTERACTION_KIND_PROP_BROKEN);
  }
}

void CombatFeed::Deliver() {
  // Tell the mod each fact it hears, until an event stops it.
  const auto each = [this](const auto& facts, auto deliver) {
    for (const auto& fact : facts) {
      if (!mod_.instance) {
        return;
      }
      deliver(fact);
    }
  };

  // The hits go first, so the other facts the mod causes while it hears them
  // still reach it this frame.
  std::vector<gameinterop::DamageTakenEvent> damaged;
  {
    std::lock_guard lock(lock_);
    damaged.swap(damaged_);
  }
  each(damaged, [this](const auto& hit) { DeliverDamaged(hit); });

  // Take the rest, and the names of the watched events.
  Queues queued;
  decltype(watched_) watched;
  {
    std::lock_guard lock(lock_);
    std::swap(queued, queued_);
    if (!queued.fired.empty()) {
      watched = watched_;
    }
  }
  each(queued.casts, [this](const auto& cast) {
    if (Serves(cast.caster_handle)) {
      static_cast<void>(mod_.events.AbilityCast(
          game_.heroes.Cast(cast.caster_handle, cast.ability_handle, cast.target_handle)));
    }
  });
  each(queued.typed, [this](const auto& fact) { DeliverTyped(fact); });
  each(queued.fired, [&](const auto& fact) {
    if (const auto names = watched.find(fact.id); names != watched.end()) {
      DeliverFired(fact, names->second);
    }
  });
}

void CombatFeed::DeliverDamaged(const gameinterop::DamageTakenEvent& hit) {
  if (Contact(hit.attacker_handle, hit.victim_handle) != PlayerScope::Contact::kHear) {
    return;
  }
  if (mod_.wants.damaged()) {
    combat::DamagedEvent event;
    event.set_victim(hit.victim_handle);
    event.set_attacker(hit.attacker_handle);
    event.set_ability(hit.ability_handle);
    event.set_health_lost(hit.health_lost);
    event.set_health_before(hit.health_before);
    event.set_dealt(hit.damage_dealt);
    static_cast<void>(mod_.events.Damaged(event));
  }

  // A hit that removed all the health its victim had left killed it.
  if (!mod_.instance || !mod_.wants.kills() || hit.health_before <= 0 ||
      hit.health_lost < hit.health_before) {
    return;
  }
  combat::KillEvent kill;
  kill.set_victim(hit.victim_handle);
  kill.set_victim_player(SlotOf(hit.victim_handle));
  kill.set_attacker(EntityOf(hit.attacker_handle));
  kill.set_attacker_player(SlotOf(hit.attacker_handle));
  kill.set_ability(EntityOf(hit.ability_handle));
  static_cast<void>(mod_.events.Killed(kill));
}

void CombatFeed::DeliverTyped(const gameinterop::CombatEvent& fact) {
  // A heal goes to a mod that serves its target or healer.
  if (fact.heal) {
    const auto& heal = *fact.heal;
    if (!Serves(heal.target_handle) && !Serves(heal.healer_handle)) {
      return;
    }
    combat::HealEvent event;
    event.set_target(EntityOf(heal.target_handle));
    event.set_target_player(SlotOf(heal.target_handle));
    event.set_healer(EntityOf(heal.healer_handle));
    event.set_healer_player(SlotOf(heal.healer_handle));
    event.set_ability(EntityOf(heal.ability_handle));
    event.set_applied(heal.applied);
    event.set_requested(heal.requested);
    static_cast<void>(mod_.events.Healed(event));
    return;
  }

  // A level change goes to a mod that serves the hero.
  if (fact.level) {
    const auto& level = *fact.level;
    if (!Serves(level.hero_handle)) {
      return;
    }
    combat::LevelEvent event;
    event.set_hero(EntityOf(level.hero_handle));
    event.set_player(SlotOf(level.hero_handle));
    event.set_level(level.level);
    static_cast<void>(mod_.events.LevelChanged(event));
    return;
  }

  // A swing goes to a mod that serves its attacker or any entity it hit.
  if (fact.melee) {
    const auto& melee = *fact.melee;
    if (!Serves(melee.attacker_handle) &&
        std::ranges::none_of(melee.hit_handles, [this](uint32_t hit) { return Serves(hit); })) {
      return;
    }
    combat::MeleeEvent event;
    event.set_attacker(EntityOf(melee.attacker_handle));
    event.set_attacker_player(SlotOf(melee.attacker_handle));
    event.set_heavy(melee.heavy);
    for (const auto hit : melee.hit_handles) {
      event.add_hits(EntityOf(hit));
    }
    static_cast<void>(mod_.events.Melee(event));
    return;
  }

  // A parry goes to a mod that serves the parrier or the attacker.
  if (fact.parry) {
    const auto& parry = *fact.parry;
    if (!Serves(parry.parrier_handle) && !Serves(parry.attacker_handle)) {
      return;
    }
    combat::ParryEvent event;
    event.set_parrier(EntityOf(parry.parrier_handle));
    event.set_player(SlotOf(parry.parrier_handle));
    event.set_attacker(EntityOf(parry.attacker_handle));
    event.set_attacker_player(SlotOf(parry.attacker_handle));
    static_cast<void>(mod_.events.Parried(event));
  }
}

void CombatFeed::DeliverFired(const gameinterop::ModifierFiredEvent& fact,
                              const std::vector<std::string>& names) {
  // A limited mod hears the events of its own players' heroes.
  if (!Serves(fact.caster_handle) && !Serves(fact.target_handle)) {
    return;
  }
  combat::ModifierFiredEvent event;
  event.set_caster(EntityOf(fact.caster_handle));
  event.set_player(SlotOf(fact.caster_handle));
  event.set_target(EntityOf(fact.target_handle));
  event.set_ability(EntityOf(fact.ability_handle));

  // Report it under each name the mod gave it.
  for (const auto& name : names) {
    if (!mod_.instance) {
      return;
    }
    event.set_name(name);
    static_cast<void>(mod_.events.ModifierFired(event));
  }
}

bool CombatFeed::Serves(uint32_t entity) const {
  if (!mod_.scope.Limited()) {
    return true;
  }
  const auto slot = game_.roster.SlotOfPawn(entity);
  return slot && mod_.scope.Serves(*slot);
}

void CombatFeed::Drop() {
  Rescope();
  sampled_.reset();

  // Forget the queues, and stop the game reporting the modifier events the
  // mod watched.
  std::lock_guard lock(lock_);
  damaged_.clear();
  queued_ = {};
  facts_.clear();
  for (const auto& [id, names] : watched_) {
    mod_.engine->UnwatchModifierEvent(id);
  }
  watched_.clear();
}

}  // namespace modlock::wasm
