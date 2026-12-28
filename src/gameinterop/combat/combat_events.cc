#include "modlock/gameinterop/combat_events.h"

#include <algorithm>
#include <array>
#include <atomic>
#include <cstdint>
#include <cstdio>
#include <expected>
#include <functional>
#include <memory>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

#include "modlock/gameinterop/entity_abi.h"

#if defined(_WIN32)
#include <windows.h>

#include <safetyhook.hpp>
#endif

namespace modlock::gameinterop {
namespace {

// kMaxModifierEvent bounds a plausible EModifierEvent value.
constexpr int64_t kMaxModifierEvent = 1024;

// kMovementEventNames pairs each movement fact with its EModifierEvent name.
constexpr std::array<std::pair<std::string_view, MovementExecution>, 10> kMovementEventNames{{
    {"MODIFIER_EVENT_LANDED_ON_GROUND", MovementExecution::kLandedOnGround},
    {"MODIFIER_EVENT_ATTACHED_TO_ZIPLINE", MovementExecution::kAttachedToZipline},
    {"MODIFIER_EVENT_PLAYER_GROUND_DASH_STARTED", MovementExecution::kGroundDash},
    {"MODIFIER_EVENT_PLAYER_SLIDE_STARTED", MovementExecution::kSlide},
    {"MODIFIER_EVENT_BOUNCE_PAD_ACTIVATED", MovementExecution::kBouncePadActivated},
    {"MODIFIER_EVENT_DASH_JUMP_EXECUTED", MovementExecution::kDashJump},
    {"MODIFIER_EVENT_AIR_JUMP_EXECUTED", MovementExecution::kAirJump},
    {"MODIFIER_EVENT_WALL_JUMP_EXECUTED", MovementExecution::kWallJump},
    {"MODIFIER_EVENT_AIR_DASH_EXECUTED", MovementExecution::kAirDash},
    {"MODIFIER_EVENT_MELEE_ATTACK_STARTED", MovementExecution::kMeleeAttackStarted},
}};

#if defined(_WIN32)

// kServer is the module whose schema lays out every event's payload.
constexpr char kServer[] = "server.dll";

// kUnobservedEvent stands for an id the running game does not name. No
// EModifierEvent value reaches it, so only that event goes unobserved.
constexpr uint32_t kUnobservedEvent = UINT32_MAX;

// EventIds are the running game's EModifierEvent values, resolved by name at
// install; the thunks dispatch on these, never on the framework's constants.
struct EventIds {
  uint32_t pre_damage = kUnobservedEvent;
  uint32_t damage = kUnobservedEvent;
  uint32_t healed = kUnobservedEvent;
  uint32_t ability = kUnobservedEvent;
  uint32_t shield_broadcast = kUnobservedEvent;
  uint32_t prop_broken = kUnobservedEvent;
  uint32_t level = kUnobservedEvent;
  uint32_t melee = kUnobservedEvent;
  uint32_t parry = kUnobservedEvent;
  std::array<std::pair<uint32_t, MovementExecution>, kMovementEventNames.size()> movement{};
};

// Installed is what the thunks work with. One hook may exist at a time, so
// there is one, set whole at install and cleared when the hook goes.
struct Installed {
  EventIds ids;
  DamageResultOffsets result;
  DamageContactOffsets contact;
  // interaction holds the object offsets; without them neither interaction
  // kind is observed.
  std::optional<InteractionOffsets> interaction;

  // The hook's owner holds these.
  CombatEventsHook::Handler* handler = nullptr;
  std::function<bool(const DamageContactEvent&)>* suppress_damage = nullptr;
  AdjustDamage* adjust_damage = nullptr;
  safetyhook::InlineHook* fire = nullptr;
  safetyhook::InlineHook* broadcast = nullptr;
  safetyhook::InlineHook* pickup = nullptr;
  safetyhook::InlineHook* breakable = nullptr;
};

Installed g_installed;

// g_watched counts, for each EModifierEvent value, the consumers that asked to
// hear it whole. The engine thread changes a count and any thread that fires
// an event reads it.
std::array<std::atomic<uint32_t>, kMaxModifierEvent> g_watched{};

// Report hands event to the handler.
void Report(const CombatEvent& event) {
  if (g_installed.handler) {
    (*g_installed.handler)(event);
  }
}

// Decoded returns the event that a decoder's result makes: its value in
// payload, or the reason decoding failed.
template <typename T>
CombatEvent Decoded(CombatEvent::Kind kind, std::optional<T> CombatEvent::* payload,
                    std::expected<T, std::string> value) {
  CombatEvent event;
  if (!value) {
    event.reason = std::move(value.error());
    return event;
  }
  event.kind = kind;
  event.*payload = std::move(*value);
  return event;
}

// Describe copies an interaction's object while the native call owns it. A
// failed read still reports the interaction, without its place, so a
// completion is never lost for want of an origin.
void Describe(void* object, InteractionEvent& event) {
  event.object_handle = ReferenceHandleOf(object).value_or(kInvalidEHandleIndex);
  event.designer_name = std::string(DesignerName(object));
  if (auto described =
          DescribeInteractionObject(object, *g_installed.interaction, ReadNative, event);
      !described) {
    std::fprintf(stderr, "[modlock] interaction: %s\n", described.error().c_str());
  }
}

void __fastcall PickupThunk(void* pickup, void* collector) {
  // Copy the pickup and its collector before the completion applies and
  // deactivates it; the handles name what the native call was given.
  std::optional<CombatEvent> event;
  if (g_installed.handler && pickup) {
    event.emplace();
    event->kind = CombatEvent::Kind::kInteraction;
    auto& interaction = event->interaction.emplace();
    interaction.kind = InteractionKind::kPickupCollected;
    interaction.actor_handle = ReferenceHandleOf(collector).value_or(kInvalidEHandleIndex);
    Describe(pickup, interaction);
  }

  // Complete it once, then report the completion.
  g_installed.pickup->call<void>(pickup, collector);
  if (event) {
    Report(*event);
  }
}

// GuardedHandleOf reads an entity's handle through guarded loads. A watched
// event's arguments are not known to be entities for every event, so a null,
// foreign or leaving one reads kInvalidEHandleIndex instead of faulting.
uint32_t GuardedHandleOf(void* entity) {
  // Read the identity, which must point back at the entity.
  const uint8_t* identity = nullptr;
  const void* owner = nullptr;
  if (entity == nullptr ||
      !ReadNative(static_cast<const uint8_t*>(entity) + kIdentityOffset, &identity,
                  sizeof(identity)) ||
      identity == nullptr || !ReadNative(identity, &owner, sizeof(owner)) || owner != entity) {
    return kInvalidEHandleIndex;
  }

  // A deleted or deleting entity has no handle.
  uint32_t stored = 0;
  uint32_t flags = 0;
  if (!ReadNative(identity + kIdentityEHandleOffset, &stored, sizeof(stored)) ||
      !ReadNative(identity + kIdentityFlagsOffset, &flags, sizeof(flags))) {
    return kInvalidEHandleIndex;
  }
  return LiveHandleOf(stored, flags).value_or(kInvalidEHandleIndex);
}

// ContactDamage lets the handlers suppress or adjust damage before the game
// applies it.
void ContactDamage(void* event_data) {
  const auto& suppress = *g_installed.suppress_damage;
  const auto& adjust = *g_installed.adjust_damage;
  if (!suppress && !adjust) {
    return;
  }
  if (auto processed = ProcessDamageContact(event_data, g_installed.contact, ReadNative,
                                            WriteNative, suppress, adjust);
      !processed) {
    CombatEvent failure;
    failure.reason = processed.error();
    Report(failure);
  }
}

void __fastcall BreakableHitThunk(void* prop, void* attacker, void* ability, const float* position,
                                  float amount, int32_t kind, bool heavy) {
  // Props take their hits here and fire no PRE_DAMAGE_TAKEN, so ask the
  // handlers about this one too. A blocked hit never reaches the prop. The
  // game counts a dash as the same kind as a melee, so only a heavy melee is
  // flagged, and the ability tells the others apart.
  const auto& suppress = *g_installed.suppress_damage;
  const auto& adjust = *g_installed.adjust_damage;
  if (suppress || adjust) {
    DamageContactEvent contact;
    const auto handle = [](void* entity) {
      const auto found = GuardedHandleOf(entity);
      return found == kInvalidEHandleIndex ? 0 : found;
    };
    contact.victim_handle = handle(prop);
    contact.attacker_handle = handle(attacker);
    contact.ability_handle = handle(ability);
    contact.amount = amount;
    contact.flags = heavy ? kDamageHeavyMelee : 0;
    auto ruling = RuleDamageContact(contact, suppress, adjust);
    if (!ruling) {
      CombatEvent failure;
      failure.reason = ruling.error();
      Report(failure);
    } else if (!*ruling) {
      return;
    } else {
      amount = **ruling;
    }
  }
  g_installed.breakable->call<void>(prop, attacker, ability, position, amount, kind, heavy);
}

// ReportPayload decodes the payload of an event the hook reads whole and
// reports it. Every other event's payload stays unread.
void ReportPayload(uint32_t id, void* target, const void* event_data) {
  using Kind = CombatEvent::Kind;
  const auto& ids = g_installed.ids;
  if (id == ids.damage) {
    // A blocked hit took nothing, so nobody hears of it.
    const auto event = Decoded(Kind::kDamageTaken, &CombatEvent::damage,
                               DecodeDamageTaken(event_data, g_installed.result, ReadNative));
    if (!event.damage || !event.damage->blocked) {
      Report(event);
    }
  } else if (id == ids.healed) {
    // A hero at full health is healed by nothing about ten times a second.
    const auto event =
        Decoded(Kind::kHealed, &CombatEvent::heal, DecodeHealed(event_data, ReadNative));
    if (!event.heal || event.heal->applied != 0) {
      Report(event);
    }
  } else if (id == ids.level) {
    Report(Decoded(Kind::kLevelChanged, &CombatEvent::level,
                   DecodeLevelChanged(event_data, ReadNative)));
  } else if (id == ids.melee) {
    Report(Decoded(Kind::kMelee, &CombatEvent::melee, DecodeMelee(event_data, ReadNative)));
  } else if (id == ids.parry) {
    Report(Decoded(Kind::kParry, &CombatEvent::parry, DecodeParry(event_data, ReadNative)));
  } else if (id == ids.ability) {
    Report(Decoded(Kind::kAbilityExecuted, &CombatEvent::ability,
                   DecodeAbilityExecuted(event_data, ReadNative)));
  } else if (id == ids.prop_broken && g_installed.interaction) {
    auto event = Decoded(Kind::kInteraction, &CombatEvent::interaction,
                         DecodePropBroken(event_data, ReadNative));
    if (event.interaction) {
      Describe(target, *event.interaction);
    }
    Report(event);
  }
}

// ReportMovement reports the movement fact that id names, if it names one.
void ReportMovement(uint32_t id, void* caster) {
  const auto& movement = g_installed.ids.movement;
  const auto found = std::ranges::find(movement, id, [](const auto& known) { return known.first; });
  if (found == movement.end()) {
    return;
  }
  if (const auto handle = ReferenceHandleOf(caster)) {
    CombatEvent event;
    event.kind = CombatEvent::Kind::kMovementExecuted;
    event.movement = MovementExecutedEvent{found->second, *handle};
    Report(event);
  }
}

// ReportWatched reports an event a consumer watches, with the handles of its
// three entities.
void ReportWatched(uint32_t id, void* caster, void* target, void* cast_entity) {
  if (id >= g_watched.size() || g_watched[id].load(std::memory_order_relaxed) == 0) {
    return;
  }
  CombatEvent event;
  event.kind = CombatEvent::Kind::kModifierFired;
  event.modifier = ModifierFiredEvent{id, GuardedHandleOf(caster), GuardedHandleOf(target),
                                      GuardedHandleOf(cast_entity)};
  Report(event);
}

__int64 __fastcall FireModifierEventThunk(uint32_t id, void* caster, void* target,
                                          void* cast_entity, void* event_data) {
  if (id == g_installed.ids.pre_damage) {
    ContactDamage(event_data);
  }

  // Decode before the call: the payload may reference stack storage the
  // native dispatch is entitled to reuse once its listeners return.
  if (g_installed.handler) {
    ReportPayload(id, target, event_data);
    ReportMovement(id, caster);
    ReportWatched(id, caster, target, cast_entity);
  }

  // The native returns the aggregated modifier response; every argument is
  // forwarded unconditionally so observation never suppresses native events.
  return g_installed.fire->call<__int64>(id, caster, target, cast_entity, event_data);
}

__int64 __fastcall BroadcastThunk(uint32_t id, void* event_data) {
  // Damage and heal broadcasts duplicate modifier events and stay unread, so
  // nothing counts twice.
  if (id == g_installed.ids.shield_broadcast && g_installed.handler) {
    Report(Decoded(CombatEvent::Kind::kShieldDamage, &CombatEvent::shield,
                   DecodeShieldDamage(event_data, ReadNative)));
  }
  return g_installed.broadcast->call<__int64>(id, event_data);
}

// ResolveEventIds reads every id by name from the running server module, since
// game updates renumber EModifierEvent. A name the game no longer has disables
// only that event.
EventIds ResolveEventIds(const ModuleImage& server) {
  const auto resolve = [&server](std::string_view name) {
    auto id = ModifierEventIndex(server, name);
    if (id) {
      return *id;
    }
    std::fprintf(stderr, "[modlock] combat events: %s; it is not observed\n", id.error().c_str());
    return kUnobservedEvent;
  };
  EventIds ids;
  ids.pre_damage = resolve("MODIFIER_EVENT_PRE_DAMAGE_TAKEN");
  ids.damage = resolve("MODIFIER_EVENT_DAMAGE_TAKEN");
  ids.healed = resolve("MODIFIER_EVENT_UNIT_HEALED");
  ids.ability = resolve("MODIFIER_EVENT_ABILITY_EXECUTED");
  ids.shield_broadcast = resolve("MODIFIER_EVENT_UNIT_SHIELD_ABSORBED_DAMAGE_BROADCAST");
  ids.prop_broken = resolve("MODIFIER_EVENT_BREAKABLE_PROP_BROKEN");
  ids.level = resolve("MODIFIER_EVENT_HERO_LEVEL_CHANGED");
  ids.melee = resolve("MODIFIER_EVENT_MELEE_ATTACK");
  ids.parry = resolve("MODIFIER_EVENT_PARRY_SUCCESS");
  for (size_t i = 0; i < kMovementEventNames.size(); ++i) {
    ids.movement[i] = {resolve(kMovementEventNames[i].first), kMovementEventNames[i].second};
  }
  return ids;
}

// ResolveResultOffsets finds the damage result's fields in the live schema.
std::expected<DamageResultOffsets, std::string> ResolveResultOffsets(void* schema_system) {
  constexpr char kResult[] = "CTakeDamageResult";
  DamageResultOffsets offsets;
  const std::pair<const char*, size_t*> fields[] = {
      {"m_nHealthLost", &offsets.health_lost},
      {"m_nHealthBefore", &offsets.health_before},
      {"m_nDamageDealt", &offsets.damage_dealt},
  };
  for (const auto& [name, offset] : fields) {
    // Each field must hold an int; dealt damage may instead be a float.
    auto field = SchemaFieldOf(schema_system, kServer, kResult, name);
    if (!field && offset == &offsets.damage_dealt) {
      field = SchemaFieldOf(schema_system, kServer, kResult, "m_flTotalledDamageDealt");
      offsets.damage_dealt_float = field.has_value();
    }
    if (!field) {
      return std::unexpected(field.error());
    }
    if (field->size < sizeof(int32_t)) {
      return std::unexpected(
          std::string("combat event: CTakeDamageResult field storage too short: ") + name);
    }
    *offset = field->offset;
  }
  return offsets;
}

// ResolveContactOffsets finds the damage info's fields that the contact
// handlers need: its attacker and flags, and for an adjustment also its
// amount, ability, inflictor and hit group.
std::expected<DamageContactOffsets, std::string> ResolveContactOffsets(void* schema_system,
                                                                       bool adjusts) {
  // Find returns a field's offset, or nullopt when it is missing or too small.
  const auto find = [schema_system](const char* name, size_t size) -> std::optional<size_t> {
    const auto field = SchemaFieldOf(schema_system, kServer, "CTakeDamageInfo", name);
    if (!field || field->size < size) {
      return std::nullopt;
    }
    return field->offset;
  };
  const auto attacker = find("m_hAttacker", sizeof(uint32_t));
  const auto flags = find("m_nDamageFlags", sizeof(uint64_t));
  if (!attacker || !flags) {
    return std::unexpected("combat contact: native attacker or flags schema unavailable");
  }
  DamageContactOffsets offsets{.attacker = *attacker, .flags = *flags};
  if (!adjusts) {
    return offsets;
  }
  const auto amount = find("m_flDamage", sizeof(float));
  const auto ability = find("m_hAbility", sizeof(uint32_t));
  offsets.inflictor = find("m_hInflictor", sizeof(uint32_t));
  if (!amount || !ability || !offsets.inflictor) {
    return std::unexpected("combat contact: native damage source schema unavailable");
  }
  offsets.amount = *amount;
  offsets.ability = *ability;
  offsets.hit_group = find("m_iHitGroupId", sizeof(int32_t));
  if (!offsets.hit_group) {
    return std::unexpected("combat contact: native hit group schema unavailable");
  }
  return offsets;
}

// ResolveInteractionOffsets finds the fields that describe an interaction's
// object.
std::expected<InteractionOffsets, std::string> ResolveInteractionOffsets(void* schema_system) {
  InteractionOffsets offsets;
  constexpr size_t kPosition = sizeof(float) * 3;
  const SchemaOffset fields[] = {
      {"CBaseEntity", "m_nSubclassID", sizeof(uint32_t), &offsets.subclass},
      {"CBaseEntity", "m_CBodyComponent", sizeof(void*), &offsets.body},
      {"CBodyComponent", "m_pSceneNode", sizeof(void*), &offsets.scene_node},
      {"CGameSceneNode", "m_vecAbsOrigin", kPosition, &offsets.origin},
      {"CCitadel_Pickup", "m_vVacuumStartPos", kPosition, &offsets.vacuum_start_position},
      {"CCitadel_Pickup", "m_flVacuumStartTime", sizeof(float), &offsets.vacuum_start_time},
      {"CCitadel_Pickup", "m_hVacuumTarget", sizeof(uint32_t), &offsets.vacuum_target},
  };
  if (auto resolved = ResolveSchemaOffsets(schema_system, kServer, fields); !resolved) {
    return std::unexpected(resolved.error());
  }
  return offsets;
}

// Resolve reads the event ids and the damage fields from the running game; no
// offset is invented. contacts asks for what a contact handler reads, and
// adjusts for what an adjustment reads besides.
std::expected<Installed, std::string> Resolve(const ModuleImage& server, void* schema_system,
                                              bool contacts, bool adjusts) {
  Installed installed;
  installed.ids = ResolveEventIds(server);
  auto result = ResolveResultOffsets(schema_system);
  if (!result) {
    return std::unexpected(result.error());
  }
  installed.result = *result;
  if (!contacts) {
    return installed;
  }
  auto contact = ResolveContactOffsets(schema_system, adjusts);
  if (!contact) {
    return std::unexpected(contact.error());
  }
  installed.contact = *contact;
  installed.result.flags = contact->flags;
  if (adjusts) {
    installed.result.ability = contact->ability;
  }
  return installed;
}

// Hook creates a disabled detour of target.
template <typename Thunk>
safetyhook::InlineHook Hook(void* target, Thunk* thunk) {
  return safetyhook::create_inline(target, reinterpret_cast<void*>(thunk),
                                   safetyhook::InlineHook::StartDisabled);
}

#endif

}  // namespace

struct CombatEventsHook::Impl {
  Handler handler;
  std::function<bool(const DamageContactEvent&)> suppress_damage;
  AdjustDamage adjust_damage;
#if defined(_WIN32)
  safetyhook::InlineHook hook;
  safetyhook::InlineHook broadcast;
  safetyhook::InlineHook pickup;
  safetyhook::InlineHook breakable;
  ObservedInteractions observed;

  // RuleBreakables readies the hook that lets the damage handlers rule on hits
  // on breakable props. A game build without the function leaves those hits
  // to the game.
  void RuleBreakables(const ModuleImage& server) {
    if (!suppress_damage && !adjust_damage) {
      return;
    }
    auto hit = ResolveSignature(server, "breakable.hit");
    if (!hit) {
      std::fprintf(stderr, "[modlock] combat events: %s; hits on breakable props are not heard\n",
                   hit.error().c_str());
      return;
    }
    breakable = Hook(*hit, &BreakableHitThunk);
  }

  // ObserveInteractions readies installed and the pickup hook for the
  // interactions this game build can deliver. They need the objects' fields
  // and, for pickups, the completion; either missing disables only that
  // feature.
  void ObserveInteractions(const ModuleImage& server, void* schema_system, Installed& installed) {
    auto offsets = ResolveInteractionOffsets(schema_system);
    if (!offsets) {
      std::fprintf(stderr, "[modlock] combat events: %s; interactions are not observed\n",
                   offsets.error().c_str());
      return;
    }
    installed.interaction = *offsets;
    observed.breaks = installed.ids.prop_broken != kUnobservedEvent;
    auto complete = ResolveSignature(server, "pickup.complete");
    if (!complete) {
      std::fprintf(stderr, "[modlock] combat events: %s; pickups are not observed\n",
                   complete.error().c_str());
      return;
    }
    pickup = Hook(*complete, &PickupThunk);
    observed.pickups = static_cast<bool>(pickup);
  }

  // Start publishes installed with this hook's handlers to the thunks, then
  // enables the detours.
  std::expected<void, std::string> Start(Installed installed) {
    installed.handler = &handler;
    installed.suppress_damage = &suppress_damage;
    installed.adjust_damage = &adjust_damage;
    installed.fire = &hook;
    installed.broadcast = &broadcast;
    installed.pickup = pickup ? &pickup : nullptr;
    installed.breakable = breakable ? &breakable : nullptr;
    g_installed = std::move(installed);
    if (!hook.enable()) {
      return std::unexpected("FireModifierEvent hook could not be enabled");
    }
    if (!broadcast.enable()) {
      return std::unexpected("combat broadcast hook could not be enabled");
    }
    if (pickup && !pickup.enable()) {
      std::fprintf(stderr,
                   "[modlock] combat events: pickup completion hook could not be "
                   "enabled; pickups are not observed\n");
      observed.pickups = false;
    }
    if (breakable && !breakable.enable()) {
      std::fprintf(stderr,
                   "[modlock] combat events: breakable hit hook could not be enabled; hits on "
                   "breakable props are not heard\n");
    }
    return {};
  }

  ~Impl() {
    if (g_installed.fire != &hook) {
      return;
    }

    // Remove the detours, then clear what the thunks used.
    breakable.reset();
    pickup.reset();
    broadcast.reset();
    hook.reset();
    g_installed = {};
    for (auto& watched : g_watched) {
      watched.store(0, std::memory_order_relaxed);
    }
  }
#endif
};

CombatEventsHook::CombatEventsHook(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

CombatEventsHook::CombatEventsHook(CombatEventsHook&&) noexcept = default;
CombatEventsHook& CombatEventsHook::operator=(CombatEventsHook&&) noexcept = default;
CombatEventsHook::~CombatEventsHook() = default;

std::expected<void, std::string> CombatEventsHook::Watch(uint32_t id) {
#if defined(_WIN32)
  if (id >= g_watched.size()) {
    return std::unexpected("modifier event " + std::to_string(id) + " is out of range");
  }
  g_watched[id].fetch_add(1, std::memory_order_relaxed);
  return {};
#else
  static_cast<void>(id);
  return std::unexpected("modifier events require a Windows game server");
#endif
}

void CombatEventsHook::Unwatch(uint32_t id) {
#if defined(_WIN32)
  if (id < g_watched.size() && g_watched[id].load(std::memory_order_relaxed) != 0) {
    g_watched[id].fetch_sub(1, std::memory_order_relaxed);
  }
#else
  static_cast<void>(id);
#endif
}

ObservedInteractions CombatEventsHook::Observed() const {
#if defined(_WIN32)
  return impl_ ? impl_->observed : ObservedInteractions{};
#else
  return {};
#endif
}

std::expected<uint32_t, std::string> ModifierEventIndex(const ModuleImage& image,
                                                        std::string_view name) {
  auto value = EnumeratorValue(image, name, kMaxModifierEvent);
  if (!value) {
    return std::unexpected("modifier event " + value.error());
  }
  return *value;
}

std::expected<CombatEventsHook, std::string> CombatEventsHook::Install(
    const ModuleImage& server, void* schema_system, Handler handler,
    std::function<bool(const DamageContactEvent&)> suppress_damage, AdjustDamage adjust_damage) {
#if defined(_WIN32)
  // Install once, and find both hook targets.
  if (g_installed.fire != nullptr || !handler) {
    return std::unexpected("combat events hook is already installed or handler absent");
  }
  auto target = ResolveSignature(server, "combat.fire-modifier-event");
  if (!target) {
    return std::unexpected(target.error());
  }
  auto broadcast = ResolveSignature(server, "combat.broadcast");
  if (!broadcast) {
    return std::unexpected(broadcast.error());
  }

  // Resolve what the thunks read from the running game.
  auto installed =
      Resolve(server, schema_system, suppress_damage || adjust_damage, adjust_damage != nullptr);
  if (!installed) {
    return std::unexpected(installed.error());
  }

  // Create the detours, disabled, and start them together.
  auto impl = std::make_unique<Impl>(std::move(handler), std::move(suppress_damage),
                                     std::move(adjust_damage));
  impl->hook = Hook(*target, &FireModifierEventThunk);
  if (!impl->hook) {
    return std::unexpected("inline hook on FireModifierEvent failed");
  }
  impl->broadcast = Hook(*broadcast, &BroadcastThunk);
  if (!impl->broadcast) {
    return std::unexpected("combat broadcast hook could not be created");
  }
  impl->ObserveInteractions(server, schema_system, *installed);
  impl->RuleBreakables(server);
  if (auto started = impl->Start(std::move(*installed)); !started) {
    return std::unexpected(started.error());
  }
  return CombatEventsHook(std::move(impl));

#else
  // Other platforms have no hook.
  (void)server;
  (void)schema_system;
  (void)handler;
  (void)suppress_damage;
  (void)adjust_damage;
  return std::unexpected("the combat events hook requires the Windows host build");
#endif
}

}  // namespace modlock::gameinterop
