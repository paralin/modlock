#include <cstring>

#include "live_memory.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/movement_hook.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "pawn_observer_internal.h"

namespace modlock::gameinterop {

std::expected<SetMoveType, std::string> ResolvePreparationMovement(const ModuleImage& server) {
  // Movement setup tests FL_FROZEN before clearing buttons and movement axes.
  const auto input = ResolveSignature(server, "preparation.frozen-input");
  if (!input) {
    return std::unexpected(input.error());
  }

  // TakeDamageOld skips damage when m_bTakesDamage is false. The following
  // instructions distinguish this entry gate from its later damage comparison.
  const auto damage = ResolveSignature(server, "preparation.damage-gate");
  if (!damage) {
    return std::unexpected(damage.error());
  }

  // SetMoveType owns replication and the physics-mode transition.
  const auto movement = ResolveSignature(server, "entity.set-move-type");
  if (!movement) {
    return std::unexpected(movement.error());
  }
  return reinterpret_cast<SetMoveType>(*movement);
}

std::expected<void, std::string> PawnObserver::SetPreparationFrozen(int32_t slot, bool frozen) {
#if defined(_WIN32)
  // Drop the freeze of a pawn this player no longer owns.
  const auto sample = Observe(slot);
  if (!sample || !CurrentAbilitiesForSlot(slot)) {
    return std::unexpected("preparation pawn ownership unavailable");
  }
  auto owned = frozen_pawns_.find(slot);
  if (owned != frozen_pawns_.end() &&
      (owned->second.handle != sample->pawn_handle || owned->second.steam_id != sample->steam_id)) {
    frozen_pawns_.erase(owned);
    owned = frozen_pawns_.end();
    // A replacement does not inherit this observer's freeze. Releasing the old
    // ownership is complete without touching flags belonging to the new pawn.
  }

  // Releasing a pawn this observer never froze changes nothing.
  if (!frozen && owned == frozen_pawns_.end()) {
    return {};
  }

  // Resolve the native move type setter once.
  if (!preparation_movement_) {
    const auto server = MappedModuleImage::ForModule(L"server.dll");
    if (!server) {
      return std::unexpected(server.error());
    }
    preparation_movement_ = ResolvePreparationMovement(*server);
  }
  if (!*preparation_movement_) {
    return std::unexpected(preparation_movement_->error());
  }
  const auto set_move_type = **preparation_movement_;

  // Resolve the schema and the damage field at its pinned offset.
  auto schema = ResolveSchemaSystem();
  if (!schema) {
    return std::unexpected(schema.error());
  }
  auto damage = SchemaFieldOf(*schema, "server.dll", "CBaseEntity", "m_bTakesDamage");
  if (!damage || damage->offset != 0x2e0 || damage->size < sizeof(uint8_t)) {
    return std::unexpected("native preparation damage field unavailable");
  }

  // Resolve the flags and movement fields at their pinned offsets.
  auto field = SchemaFieldOf(*schema, "server.dll", "CBaseEntity", "m_fFlags");
  if (!field || field->offset != 0x390 || field->size < sizeof(uint32_t) || !field->networked) {
    return std::unexpected("native preparation flags unavailable");
  }
  auto movement = SchemaFieldOf(*schema, "server.dll", "CBaseEntity", "m_MoveType");
  auto collision = SchemaFieldOf(*schema, "server.dll", "CBaseEntity", "m_MoveCollide");
  if (!movement || movement->offset != 0x2f3 || movement->size < sizeof(uint8_t) || !collision ||
      collision->offset != 0x2f2 || collision->size < sizeof(uint8_t)) {
    return std::unexpected("native preparation movement fields unavailable");
  }

  // Read the pawn's flags and damage state, refusing a freeze another action owns.
  auto* pawn = static_cast<unsigned char*>(PawnForSlot(slot));
  const auto flags = ReadAt<uint32_t>(pawn, field->offset);
  constexpr uint32_t kFrozen = 1u << 5;
  if (frozen && (flags & kFrozen) && owned == frozen_pawns_.end()) {
    return std::unexpected("pawn already frozen by another engine action");
  }
  const uint8_t takes_damage = pawn[damage->offset];
  if (takes_damage > 1) {
    return std::unexpected("invalid native preparation damage Boolean");
  }

  // Remember the original state of a pawn this freeze takes. A pawn still
  // spawning holds a passing mode, MOVETYPE_NONE or MOVETYPE_PUSH, until the
  // engine gives it walking, so release restores only a player's own modes,
  // flying and noclip, and walks otherwise.
  if (frozen && owned == frozen_pawns_.end()) {
    // Record the flags, damage and movement it held.
    constexpr uint8_t kFlying = 3;
    constexpr uint8_t kNoclip = 7;
    const uint8_t current = pawn[movement->offset];
    const uint8_t move_type =
        current == kFlying || current == kNoclip ? current : MovementHook::kWalking;
    owned = frozen_pawns_
                .emplace(slot, FrozenPawn{sample->pawn_handle, sample->steam_id, takes_damage,
                                          move_type, pawn[collision->offset]})
                .first;
  }

  // Compute the desired flags, damage and movement.
  const uint32_t desired_flags = frozen ? flags | kFrozen : flags & ~kFrozen;
  const uint8_t desired_damage = frozen ? 0 : owned->second.takes_damage;

  // MOVETYPE_NONE prevents preparation from running native walking physics.
  // Keep the original mode across respawns and reconnects of this retained pawn.
  const uint8_t desired_movement = frozen ? 0 : owned->second.move_type;
  if (frozen && flags == desired_flags && takes_damage == desired_damage &&
      pawn[movement->offset] == desired_movement) {
    return {};
  }

  // Write the state, release the ownership on unfreeze, and replicate it.
  std::memcpy(pawn + field->offset, &desired_flags, sizeof(desired_flags));
  pawn[damage->offset] = desired_damage;
  set_move_type(pawn, desired_movement, owned->second.move_collide);
  SetEntityVelocity(pawn, {});
  if (!frozen) {
    frozen_pawns_.erase(owned);
  }
  if (!NotifyEntityStateChanged(pawn)) {
    return std::unexpected("preparation replication unavailable");
  }
  return {};
#else
  return std::unexpected("native preparation control requires Windows");
#endif
}

}  // namespace modlock::gameinterop
