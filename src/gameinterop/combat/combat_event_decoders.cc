#include <algorithm>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <expected>
#include <limits>
#include <string>
#include <string_view>

#include "modlock/gameinterop/combat_events.h"

// The readers of the native payloads that combat events carry.
namespace modlock::gameinterop {
namespace {

// Native modifier-event payload offsets.
constexpr size_t kDamageVictimOffset = 0;
constexpr size_t kDamageAttackerOffset = 4;
constexpr size_t kDamageInfoOffset = 8;
constexpr size_t kDamageResultOffset = 16;
constexpr size_t kHealHealerOffset = 0;
constexpr size_t kHealTargetOffset = 4;
constexpr size_t kHealAbilityOffset = 8;
constexpr size_t kHealAppliedOffset = 0xC;
constexpr size_t kHealLeftoverOffset = 0x10;
constexpr size_t kAbilityCasterOffset = 0;
constexpr size_t kAbilityHandleOffset = 4;
constexpr size_t kAbilityTargetOffset = 8;
constexpr size_t kBrokenPropOffset = 0;
constexpr size_t kBrokenInflictorOffset = 4;
constexpr size_t kBrokenBreakerOffset = 8;
constexpr size_t kLevelHeroOffset = 0;
constexpr size_t kLevelValueOffset = 4;
constexpr size_t kMeleeAttackerOffset = 0;
constexpr size_t kMeleeHeavyOffset = 5;
constexpr size_t kMeleeHitCountOffset = 0x18;
constexpr size_t kMeleeHitStorageOffset = 0x20;
constexpr size_t kParryParrierOffset = 0;
constexpr size_t kParryAttackerOffset = 4;
constexpr size_t kShieldAttackerOffset = 0;
constexpr size_t kShieldVictimOffset = 4;
constexpr size_t kShieldAbsorbedOffset = 12;

// kSuppressedDamage is every TakeDamageFlags bit that keeps a contact from
// having an effect: on health, as a physics force, as an effect, as a flinch,
// on the screen, through procs, as a damage flash and on the combat state.
constexpr uint64_t kNoHealthChange = 0x1;
constexpr uint64_t kNoPhysicsForce = 0x2;
constexpr uint64_t kNoEffects = 0x4;
constexpr uint64_t kNoFlinch = 0x1000;
constexpr uint64_t kNoScreenEffects = 0x10000;
constexpr uint64_t kNoProcs = 0x80000000;
constexpr uint64_t kNoDamageFlash = 0x20000000000;
constexpr uint64_t kNoCombatState = 0x1000000000000000;
constexpr uint64_t kSuppressedDamage = kNoHealthChange | kNoPhysicsForce | kNoEffects | kNoFlinch |
                                       kNoScreenEffects | kNoProcs | kNoDamageFlash |
                                       kNoCombatState;

// Read copies the value at offset from base through read, and reports whether
// all of it was readable.
template <typename T>
bool Read(const BoundedReader& read, const void* base, size_t offset, T& value) {
  return read(static_cast<const unsigned char*>(base) + offset, &value, sizeof(value));
}

// AddressName spells address in hexadecimal.
std::string AddressName(const void* address) {
  char text[32] = {};
  std::snprintf(text, sizeof(text), "0x%llx",
                static_cast<unsigned long long>(reinterpret_cast<std::uintptr_t>(address)));
  return text;
}

// Unreadable says what could not be read, and where.
std::string Unreadable(const void* address, std::string_view what) {
  return "combat event: cannot read " + std::string(what) + " at " + AddressName(address);
}

// ReadContact reads the contact that info, the native damage descriptor,
// describes into event.
std::expected<void, std::string> ReadContact(const void* info, const DamageContactOffsets& offsets,
                                             const BoundedReader& read, DamageContactEvent& event) {
  if (!Read(read, info, offsets.attacker, event.attacker_handle) ||
      !Read(read, info, offsets.flags, event.flags)) {
    return std::unexpected("combat contact: unreadable attacker or damage flags");
  }
  if (offsets.hit_group && !Read(read, info, *offsets.hit_group, event.hit_group)) {
    return std::unexpected("combat contact: unreadable damage hit group");
  }
  if (!Read(read, info, offsets.amount, event.amount) ||
      !Read(read, info, offsets.ability, event.ability_handle)) {
    return std::unexpected("combat contact: unreadable damage amount or ability");
  }
  if (offsets.inflictor && !Read(read, info, *offsets.inflictor, event.inflictor_handle)) {
    return std::unexpected("combat contact: unreadable damage inflictor");
  }
  return {};
}

// ReadDamageSource reads the ability that dealt a hit into event, and whether
// ProcessDamageContact suppressed it, from the descriptor payload points at.
std::expected<void, std::string> ReadDamageSource(const void* payload,
                                                  const DamageResultOffsets& offsets,
                                                  const BoundedReader& read,
                                                  DamageTakenEvent& event) {
  if (!offsets.ability && !offsets.flags) {
    return {};
  }
  const void* info = nullptr;
  if (!Read(read, payload, kDamageInfoOffset, info) || !info) {
    return std::unexpected("combat event: unreadable damage descriptor");
  }
  if (offsets.ability && !Read(read, info, *offsets.ability, event.ability_handle)) {
    return std::unexpected("combat event: unreadable damage ability");
  }

  // Only a suppressed hit carries every suppressing bit.
  uint64_t flags = 0;
  if (offsets.flags && !Read(read, info, *offsets.flags, flags)) {
    return std::unexpected("combat event: unreadable damage flags");
  }
  event.blocked = (flags & kSuppressedDamage) == kSuppressedDamage;
  return {};
}

// ReadDamageResult reads the fields of result, the outcome of one damage
// application, into event, rounding a float damage.
std::expected<void, std::string> ReadDamageResult(const void* result,
                                                  const DamageResultOffsets& offsets,
                                                  const BoundedReader& read,
                                                  DamageTakenEvent& event) {
  const auto unreadable = [&] {
    return std::unexpected(Unreadable(result, "the damage result fields"));
  };
  if (!Read(read, result, offsets.health_lost, event.health_lost) ||
      !Read(read, result, offsets.health_before, event.health_before)) {
    return unreadable();
  }
  if (offsets.damage_dealt_float) {
    float dealt = 0;
    if (!Read(read, result, offsets.damage_dealt, dealt) || !std::isfinite(dealt)) {
      return unreadable();
    }
    event.damage_dealt = static_cast<int32_t>(std::lround(dealt));
  } else if (!Read(read, result, offsets.damage_dealt, event.damage_dealt)) {
    return unreadable();
  }

  // A negative value is refused.
  if (event.health_lost < 0 || event.health_before < 0 || event.damage_dealt < 0) {
    return std::unexpected("combat event: the damage result carries a negative value");
  }
  return {};
}

}  // namespace

std::expected<std::optional<float>, std::string> RuleDamageContact(
    const DamageContactEvent& event, const std::function<bool(const DamageContactEvent&)>& suppress,
    const AdjustDamage& adjust) {
  if (suppress && suppress(event)) {
    return std::nullopt;
  }
  float amount = event.amount;
  if (adjust) {
    adjust(event, amount);
  }
  if (amount != event.amount && (!std::isfinite(amount) || amount < 0)) {
    return std::unexpected("combat contact: adjusted damage must be finite and nonnegative");
  }
  return amount;
}

std::expected<void, std::string> ProcessDamageContact(
    void* event_data, const DamageContactOffsets& offsets, const BoundedReader& read,
    const BoundedWriter& write, const std::function<bool(const DamageContactEvent&)>& suppress,
    const AdjustDamage& adjust) {
  // Read the victim and what the damage descriptor says of the contact.
  if (!event_data || !read || !write || (!suppress && !adjust)) {
    return std::unexpected("combat contact: missing payload or handler");
  }
  unsigned char* info = nullptr;
  DamageContactEvent event;
  if (!Read(read, event_data, kDamageVictimOffset, event.victim_handle) ||
      !Read(read, event_data, kDamageInfoOffset, info) || !info) {
    return std::unexpected("combat contact: unreadable native damage descriptor");
  }
  if (auto contact = ReadContact(info, offsets, read, event); !contact) {
    return contact;
  }

  // Suppress the contact whole.
  const auto ruling = RuleDamageContact(event, suppress, adjust);
  if (!ruling) {
    return std::unexpected(ruling.error());
  }
  if (!*ruling) {
    const uint64_t flags = event.flags | kSuppressedDamage;
    if (!write(info + offsets.flags, &flags, sizeof(flags))) {
      return std::unexpected("combat contact: could not suppress native damage");
    }
    return {};
  }

  // Or write back a changed amount.
  const float amount = **ruling;
  if (amount == event.amount) {
    return {};
  }
  if (!write(info + offsets.amount, &amount, sizeof(amount))) {
    return std::unexpected("combat contact: could not adjust native damage");
  }
  return {};
}

std::expected<DamageTakenEvent, std::string> DecodeDamageTaken(const void* event_data,
                                                               const DamageResultOffsets& offsets,
                                                               const BoundedReader& read) {
  // Refuse a missing payload or reader.
  if (event_data == nullptr) {
    return std::unexpected("combat event: damage payload pointer is null");
  }
  if (!read) {
    return std::unexpected("combat event: no bounded reader is configured");
  }

  // Read the victim, the attacker and the source.
  DamageTakenEvent event{};
  const auto* bytes = static_cast<const unsigned char*>(event_data);
  if (!Read(read, bytes, kDamageVictimOffset, event.victim_handle)) {
    return std::unexpected(Unreadable(event_data, "the damage victim handle"));
  }
  if (!Read(read, bytes, kDamageAttackerOffset, event.attacker_handle)) {
    return std::unexpected(Unreadable(bytes + kDamageAttackerOffset, "the attacker handle"));
  }
  if (auto source = ReadDamageSource(bytes, offsets, read, event); !source) {
    return std::unexpected(source.error());
  }

  // Read what the damage did.
  const void* result = nullptr;
  if (!Read(read, bytes, kDamageResultOffset, result)) {
    return std::unexpected(Unreadable(bytes + kDamageResultOffset, "the damage result pointer"));
  }
  if (result == nullptr) {
    return std::unexpected("combat event: the damage result pointer is null");
  }
  if (auto outcome = ReadDamageResult(result, offsets, read, event); !outcome) {
    return std::unexpected(outcome.error());
  }
  return event;
}

std::expected<HealedEvent, std::string> DecodeHealed(const void* event_data,
                                                     const BoundedReader& read) {
  // Refuse a missing payload or reader.
  if (event_data == nullptr) {
    return std::unexpected("combat event: heal payload pointer is null");
  }
  if (!read) {
    return std::unexpected("combat event: no bounded reader is configured");
  }

  // Read the heal, refusing a negative one.
  HealedEvent event{};
  uint32_t leftover = 0;
  if (!Read(read, event_data, kHealHealerOffset, event.healer_handle) ||
      !Read(read, event_data, kHealTargetOffset, event.target_handle) ||
      !Read(read, event_data, kHealAbilityOffset, event.ability_handle) ||
      !Read(read, event_data, kHealAppliedOffset, event.applied) ||
      !Read(read, event_data, kHealLeftoverOffset, leftover)) {
    return std::unexpected(Unreadable(event_data, "the heal payload"));
  }
  if (event.applied < 0) {
    return std::unexpected("combat event: the applied heal is negative");
  }

  // The request is what was applied plus what full health refused.
  const int64_t requested = int64_t{event.applied} + leftover;
  event.requested =
      static_cast<int32_t>(std::min<int64_t>(requested, std::numeric_limits<int32_t>::max()));
  return event;
}

std::expected<LevelChangedEvent, std::string> DecodeLevelChanged(const void* event_data,
                                                                 const BoundedReader& read) {
  // Read the hero and its new level.
  LevelChangedEvent event;
  if (!event_data || !read || !Read(read, event_data, kLevelHeroOffset, event.hero_handle) ||
      !Read(read, event_data, kLevelValueOffset, event.level)) {
    return std::unexpected(Unreadable(event_data, "the level payload"));
  }
  return event;
}

std::expected<MeleeEvent, std::string> DecodeMelee(const void* event_data,
                                                   const BoundedReader& read) {
  // Read the attacker, the heavy flag and the hit list's count and storage.
  MeleeEvent event;
  uint8_t heavy = 0;
  int32_t count = 0;
  const uint32_t* hits = nullptr;
  if (!event_data || !read ||
      !Read(read, event_data, kMeleeAttackerOffset, event.attacker_handle) ||
      !Read(read, event_data, kMeleeHeavyOffset, heavy) ||
      !Read(read, event_data, kMeleeHitCountOffset, count) ||
      !Read(read, event_data, kMeleeHitStorageOffset, hits)) {
    return std::unexpected(Unreadable(event_data, "the melee payload"));
  }
  event.heavy = heavy != 0;

  // Copy the hits, refusing a count no swing reaches.
  if (count < 0 || count > kMaxMeleeHits || (count > 0 && hits == nullptr)) {
    return std::unexpected("combat event: the melee payload lists " + std::to_string(count) +
                           " hits");
  }
  event.hit_handles.resize(static_cast<size_t>(count));
  if (count > 0 &&
      !read(hits, event.hit_handles.data(), event.hit_handles.size() * sizeof(uint32_t))) {
    return std::unexpected(Unreadable(hits, "the melee hits"));
  }
  return event;
}

std::expected<ParryEvent, std::string> DecodeParry(const void* event_data,
                                                   const BoundedReader& read) {
  // Read the parrier and the attacker it caught.
  ParryEvent event;
  if (!event_data || !read || !Read(read, event_data, kParryParrierOffset, event.parrier_handle) ||
      !Read(read, event_data, kParryAttackerOffset, event.attacker_handle)) {
    return std::unexpected(Unreadable(event_data, "the parry payload"));
  }
  return event;
}

std::expected<ShieldDamageEvent, std::string> DecodeShieldDamage(const void* event_data,
                                                                 const BoundedReader& read) {
  // Refuse a missing payload or reader.
  if (!event_data || !read) {
    return std::unexpected("combat event: shield payload unavailable");
  }

  // Read the attacker, victim and absorbed amount. The native emitter
  // subtracts the amount from the shield after broadcasting. The third handle,
  // at +8, is the shield's caster, not the damaged pawn.
  ShieldDamageEvent event;
  if (!Read(read, event_data, kShieldAttackerOffset, event.attacker_handle) ||
      !Read(read, event_data, kShieldVictimOffset, event.victim_handle) ||
      !Read(read, event_data, kShieldAbsorbedOffset, event.absorbed)) {
    return std::unexpected(Unreadable(event_data, "the shield payload"));
  }
  if (!std::isfinite(event.absorbed) || event.absorbed < 0) {
    return std::unexpected("combat event: invalid shield absorption");
  }
  return event;
}

std::expected<AbilityExecutedEvent, std::string> DecodeAbilityExecuted(const void* event_data,
                                                                       const BoundedReader& read) {
  // Refuse a missing payload or reader.
  if (!event_data) {
    return std::unexpected("combat event: ability payload pointer is null");
  }
  if (!read) {
    return std::unexpected("combat event: no bounded reader is configured");
  }

  // Read the caster, ability and target.
  AbilityExecutedEvent event;
  if (!Read(read, event_data, kAbilityCasterOffset, event.caster_handle) ||
      !Read(read, event_data, kAbilityHandleOffset, event.ability_handle) ||
      !Read(read, event_data, kAbilityTargetOffset, event.target_handle)) {
    return std::unexpected(Unreadable(event_data, "the ability payload"));
  }
  return event;
}

std::expected<void, std::string> DescribeInteractionObject(const void* object,
                                                           const InteractionOffsets& offsets,
                                                           const BoundedReader& read,
                                                           InteractionEvent& event) {
  // Refuse a missing object or reader.
  if (!object || !read) {
    return std::unexpected("interaction: object or reader unavailable");
  }
  if (!Read(read, object, offsets.subclass, event.subclass_id)) {
    return std::unexpected(Unreadable(object, "the object's subclass"));
  }

  // A pickup flying to this actor stood where its vacuum began.
  if (event.kind == InteractionKind::kPickupCollected) {
    uint32_t target = 0;
    float started = 0;
    if (!Read(read, object, offsets.vacuum_target, target) ||
        !Read(read, object, offsets.vacuum_start_time, started)) {
      return std::unexpected(Unreadable(object, "the pickup's vacuum"));
    }
    if (target == event.actor_handle && started > 0 && std::isfinite(started)) {
      if (!Read(read, object, offsets.vacuum_start_position, event.origin)) {
        return std::unexpected(Unreadable(object, "the pickup's vacuum start"));
      }
      event.vacuum_start = started;
      return {};
    }
  }

  // Any other object stands at its absolute origin.
  const void* body = nullptr;
  const void* node = nullptr;
  if (!Read(read, object, offsets.body, body) || !body ||
      !Read(read, body, offsets.scene_node, node) || !node ||
      !Read(read, node, offsets.origin, event.origin)) {
    return std::unexpected(Unreadable(object, "the object's origin"));
  }
  return {};
}

std::expected<InteractionEvent, std::string> DecodePropBroken(const void* event_data,
                                                              const BoundedReader& read) {
  // Refuse a missing payload or reader.
  if (!event_data || !read) {
    return std::unexpected("combat event: prop break payload unavailable");
  }

  // Read the prop, inflictor and breaker.
  InteractionEvent event;
  event.kind = InteractionKind::kPropBroken;
  if (!Read(read, event_data, kBrokenPropOffset, event.object_handle) ||
      !Read(read, event_data, kBrokenInflictorOffset, event.inflictor_handle) ||
      !Read(read, event_data, kBrokenBreakerOffset, event.actor_handle)) {
    return std::unexpected(Unreadable(event_data, "the prop break payload"));
  }
  return event;
}

}  // namespace modlock::gameinterop
