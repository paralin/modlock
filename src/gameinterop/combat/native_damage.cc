#include "modlock/gameinterop/native_damage.h"

#include <algorithm>
#include <cstring>
#include <initializer_list>
#include <memory>
#include <new>

#include "gameinterop/live_memory.h"
#include "modlock/gameinterop/entity_abi.h"

namespace modlock::gameinterop {

namespace {

// kDamageAlignment is the alignment of the game's CTakeDamageInfo.
constexpr std::align_val_t kDamageAlignment{16};

// These are TakeDamageFlags_t values: DFLAG_PREVENT_DEATH keeps the victim
// alive, and DFLAG_FORCE_DEATH kills it whatever its health.
constexpr uint64_t kPreventDeath = 0x8;
constexpr uint64_t kForceDeath = 0x10;

// DamageFlags returns the named TakeDamageFlags_t values together.
std::expected<uint64_t, std::string> DamageFlags(void* schema_system,
                                                 std::initializer_list<const char*> names) {
  uint64_t flags = 0;
  for (const char* name : names) {
    const auto flag = SchemaEnumValueOf(schema_system, "server.dll", "TakeDamageFlags_t", name);
    if (!flag) {
      return std::unexpected(flag.error());
    }
    flags |= static_cast<uint64_t>(*flag);
  }
  return flags;
}

}  // namespace

std::expected<NativeDamage, std::string> NativeDamage::Resolve(const ModuleImage& server,
                                                               void* schema_system) {
  // Resolve the damage calls.
  NativeDamage calls;
  const SignatureCall signatures[] = {
      {"damage.construct", &calls.construct_},
      {"damage.destroy", &calls.destroy_},
      {"entity.take-damage", &calls.damage_},
  };
  auto resolved = ResolveSignatures(server, signatures);
  if (!resolved) {
    return std::unexpected(resolved.error());
  }

  // Resolve the damage info's size, its fields and the victim's.
  const SchemaOffset fields[] = {
      {"CTakeDamageInfo", "m_nDamageFlags", sizeof(uint64_t), &calls.flags_offset_},
      {"CTakeDamageInfo", "m_hAbility", sizeof(uint32_t), &calls.ability_offset_},
      {"CTakeDamageInfo", "m_iHitGroupId", sizeof(int32_t), &calls.hit_group_offset_},
      {"CBaseEntity", "m_iHealth", sizeof(int32_t), &calls.health_offset_},
      {"CBaseEntity", "m_lifeState", sizeof(uint8_t), &calls.life_state_offset_},
  };
  if (auto found = ResolveSchemaOffsets(schema_system, "server.dll", fields); !found) {
    return std::unexpected(found.error());
  }
  const auto size = SchemaClassSizeOf(schema_system, "server.dll", "CTakeDamageInfo");
  if (!size) {
    return std::unexpected(size.error());
  }
  if (calls.flags_offset_ > *size || *size - calls.flags_offset_ < sizeof(uint64_t)) {
    return std::unexpected("native damage field storage is incomplete");
  }
  calls.size_ = *size;

  // Forced deaths bypass mitigation and procs while preserving engine credit.
  const auto kill =
      DamageFlags(schema_system, {"DFLAG_SUPPRESS_DAMAGE_MODIFICATION", "DFLAG_ALLOW_SUICIDE",
                                  "DFLAG_DO_NOT_PROC", "DFLAG_IGNORE_RESISTANCES"});
  if (!kill) {
    return std::unexpected(kill.error());
  }
  calls.kill_flags_ = *kill;

  // Environmental damage additionally suppresses credit and rewards.
  const auto unrewarded = DamageFlags(
      schema_system, {"DFLAG_SUPPRESS_DIRECT_GOLD_BOUNTY", "DFLAG_SUPPRESS_COINS_GOLD_BOUNTY",
                      "DFLAG_SUPPRESS_KILL_CREDIT", "DFLAG_SUPPRESS_DEATH_CREDIT"});
  if (!unrewarded) {
    return std::unexpected(unrewarded.error());
  }
  calls.hazard_flags_ = *kill | *unrewarded;
  return calls;
}

std::expected<void, std::string> NativeDamage::Kill(void* pawn, void* attacker, void* inflictor,
                                                    void* ability) const {
  // A living zero-health pawn still needs its death transition.
  if (!pawn || !ReferenceHandleOf(pawn)) {
    return std::unexpected("elimination pawn is absent");
  }
  const auto life = ReadAt<uint8_t>(pawn, life_state_offset_);
  if (life != 0) {
    return {};
  }
  const auto health = ReadAt<int32_t>(pawn, health_offset_);

  // Use the engine's ordinary attribution with forced, exact lethal damage.
  const auto flags = (attacker ? kill_flags_ : hazard_flags_) | kForceDeath;
  return Apply(pawn, inflictor ? inflictor : (attacker ? attacker : pawn),
               attacker ? attacker : pawn, ability, static_cast<float>(std::max(1, health)), flags);
}

std::expected<void, std::string> NativeDamage::Hazard(void* pawn, float amount) const {
  if (!pawn || !ReferenceHandleOf(pawn)) {
    return std::unexpected("hazard pawn is absent");
  }
  return Apply(pawn, pawn, pawn, nullptr, amount, hazard_flags_);
}

std::expected<void, std::string> NativeDamage::Hit(void* victim, void* inflictor, void* attacker,
                                                   void* ability, float amount,
                                                   int32_t hit_group) const {
  if (!ReferenceHandleOf(victim) || !ReferenceHandleOf(inflictor) || !ReferenceHandleOf(attacker) ||
      (ability && !ReferenceHandleOf(ability))) {
    return std::unexpected("native damage participant is absent");
  }
  return Apply(victim, inflictor, attacker, ability, amount, 0, hit_group);
}

std::expected<void, std::string> NativeDamage::Apply(void* victim, void* inflictor, void* attacker,
                                                     void* ability, float amount,
                                                     uint64_t extra_flags,
                                                     int32_t hit_group) const {
  // Allocate and construct the damage info, destroyed when done.
  auto* memory = ::operator new(size_, kDamageAlignment, std::nothrow);
  if (!memory) {
    return std::unexpected("native damage allocation failed");
  }
  std::memset(memory, 0, size_);
  construct_(memory, inflictor, attacker, ability, amount, 0, 0);
  const auto release = [destroy = destroy_](void* value) {
    destroy(value);
    ::operator delete(value, kDamageAlignment);
  };
  const std::unique_ptr<void, decltype(release)> info(memory, release);

  // Set the flags.
  const auto flags = ReadAt<uint64_t>(memory, flags_offset_);
  WriteAt(memory, flags_offset_, (flags & ~kPreventDeath) | extra_flags);

  // Name the ability and hit group, then apply the damage.
  if (ability) {
    WriteAt(memory, ability_offset_, *ReferenceHandleOf(ability));
  }
  if (hit_group >= 0) {
    WriteAt(memory, hit_group_offset_, hit_group);
  }
  damage_(victim, memory, nullptr);
  return {};
}

}  // namespace modlock::gameinterop
