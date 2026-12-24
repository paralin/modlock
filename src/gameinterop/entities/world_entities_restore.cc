#include <optional>
#include <vector>

#include "gameinterop/entities/world_entities_internal.h"
#include "gameinterop/finite.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/native_damage.h"
#include "modlock/gameinterop/world_entities.h"

namespace modlock::gameinterop {

namespace {

// kMaxTeam is the highest team number a target may name.
constexpr int32_t kMaxTeam = 4;

// kRetainDistance is how far a live structure may sit from a matching
// target and still be kept in place of a new one.
constexpr float kRetainDistance = 64;

// DistanceSquared returns the squared distance between two points.
float DistanceSquared(const std::array<float, 3>& a, const std::array<float, 3>& b) {
  float result = 0;
  for (size_t i = 0; i < a.size(); ++i) {
    result += (a[i] - b[i]) * (a[i] - b[i]);
  }
  return result;
}

// Claim gives a living structure to the first target it matches that has none,
// and reports whether there was one. Retained holds each target's structure.
bool Claim(const WorldEntities::Sample& sample, std::span<const WorldEntities::Target> targets,
           std::vector<std::optional<uint32_t>>& retained) {
  const auto& state = sample.state;
  if (!IsStructure(state.designer_name) || state.health <= 0) {
    return false;
  }
  for (size_t i = 0; i < targets.size(); ++i) {
    const auto& target = targets[i];
    if (!retained[i] && target.designer_name == state.designer_name && target.team == state.team &&
        target.subclass_id == state.subclass_id &&
        DistanceSquared(target.position, state.position) < kRetainDistance * kRetainDistance) {
      retained[i] = sample.handle;
      return true;
    }
  }
  return false;
}

}  // namespace

std::expected<void, std::string> WorldEntities::CheckRestored(const Target& target) const {
  if (!IsRestoredNpc(target.designer_name) || !target.subclass_id || target.health <= 0 ||
      target.max_health <= 0 || target.team < 0 || target.team > kMaxTeam ||
      !calls_.definition(kEveryScope, target.subclass_id)) {
    return std::unexpected("unsupported NPC target: " + target.designer_name);
  }
  if (!AllFinite(target.position) || !AllFinite(target.facing) || !AllFinite(target.velocity)) {
    return std::unexpected("NPC target motion is nonfinite");
  }
  return {};
}

std::expected<void, std::string> WorldEntities::Restore(std::span<const Target> targets) {
  // Validate every target and definition before removing any existing world state.
  pending_.clear();
  for (const auto& target : targets) {
    if (auto checked = CheckRestored(target); !checked) {
      return checked;
    }
  }

  // Remove every restored NPC but a living structure that matches a target.
  auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  std::vector<std::optional<uint32_t>> retained(targets.size());
  for (void* entity : EntityInstances(*system)) {
    const auto name = DesignerName(entity);
    if (!IsRestoredNpc(name)) {
      continue;
    }
    auto sample = ReadEntity(entity, std::string(name));
    if (!sample) {
      return std::unexpected(sample.error());
    }
    if (!Claim(*sample, targets, retained)) {
      calls_.remove(entity);
    }
  }

  // Create the missing targets and place every one.
  for (size_t i = 0; i < targets.size(); ++i) {
    // Create each target not kept, apply its state, and wait for it.
    void* entity = retained[i] ? EntityInstance(*system, *retained[i]) : nullptr;
    if (!entity) {
      auto created = Create(targets[i]);
      if (!created) {
        return std::unexpected(created.error());
      }
      entity = *created;
    }
    auto applied = Apply(entity, targets[i]);
    if (!applied) {
      return std::unexpected(applied.error());
    }
    auto handle = ReferenceHandleOf(entity);
    if (!handle) {
      return std::unexpected("restored NPC identity is absent");
    }
    pending_.push_back({*handle, targets[i]});
  }
  return {};
}

std::expected<void, std::string> WorldEntities::FinishRestore() {
  // Place each pending NPC again after its initialization.
  auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  for (const auto& sample : pending_) {
    void* entity = EntityInstance(*system, sample.handle);
    if (!entity) {
      return std::unexpected("restored NPC did not survive initialization");
    }
    auto applied = Apply(entity, sample.state);
    if (!applied) {
      return std::unexpected(applied.error());
    }
  }
  pending_.clear();
  return {};
}

std::expected<void, std::string> WorldEntities::ClearAuthored(const NativeDamage& damage) {
  // Collect the authored actors.
  auto system = calls_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  std::vector<uint32_t> actors;
  for (void* entity : EntityInstances(*system)) {
    const auto name = DesignerName(entity);
    if (name != "npc_trooper_boss" && name != "npc_boss_tier2" &&
        !(IsRestoredNpc(name) && !IsStructure(name)) && !IsRoundObjective(name)) {
      continue;
    }
    if (const auto handle = ReferenceHandleOf(entity)) {
      actors.push_back(*handle);
    }
  }

  // Native death can remove other actors. Reborrow each serial-fenced identity
  // after every mutation instead of retaining the original instance pointers.
  for (const auto handle : actors) {
    // Remove round objectives and kill the other actors.
    void* entity = EntityInstance(*system, handle);
    if (!entity) {
      continue;
    }
    if (IsRoundObjective(DesignerName(entity))) {
      calls_.remove(entity);
      continue;
    }
    auto killed = damage.Kill(entity);
    if (!killed) {
      return killed;
    }
  }
  return {};
}

}  // namespace modlock::gameinterop
