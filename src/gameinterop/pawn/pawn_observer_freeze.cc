#include <optional>

#include "gameinterop/live_memory.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/movement_hook.h"
#include "modlock/gameinterop/pawn_observer.h"

namespace modlock::gameinterop {

#if defined(_WIN32)
namespace {

// The CBaseEntity fields a freeze writes. The game's own checks of them were
// read at these offsets, so a build that moved one is refused.
constexpr size_t kMoveCollideOffset = 0x2f2;
constexpr size_t kMoveTypeOffset = 0x2f3;
constexpr size_t kTakesDamageOffset = 0x2e0;
constexpr size_t kFlagsOffset = 0x390;

// kFrozenFlag is FL_FROZEN, which makes movement setup drop a player's input.
constexpr uint32_t kFrozenFlag = 1u << 5;

// The MoveType_t values a freeze reads and writes, besides walking.
constexpr uint8_t kNoMovement = 0;
constexpr uint8_t kFlying = 3;
constexpr uint8_t kNoclip = 7;

// CheckFreezeFields checks that the running build keeps the fields a freeze
// writes where it expects them.
std::expected<void, std::string> CheckFreezeFields(void* schema) {
  constexpr char kMovementMissing[] = "native preparation movement fields unavailable";

  const struct {
    const char* name;
    size_t offset;
    size_t size;
    bool networked;
    const char* error;
  } fields[] = {
      {"m_bTakesDamage", kTakesDamageOffset, sizeof(uint8_t), false,
       "native preparation damage field unavailable"},
      {"m_fFlags", kFlagsOffset, sizeof(uint32_t), true, "native preparation flags unavailable"},
      {"m_MoveType", kMoveTypeOffset, sizeof(uint8_t), false, kMovementMissing},
      {"m_MoveCollide", kMoveCollideOffset, sizeof(uint8_t), false, kMovementMissing},
  };

  for (const auto& field : fields) {
    const auto found = SchemaFieldOf(schema, "server.dll", "CBaseEntity", field.name);
    if (!found || found->offset != field.offset || found->size < field.size ||
        (field.networked && !found->networked)) {
      return std::unexpected(field.error);
    }
  }
  return {};
}

// Hold is the state a freeze changes in a pawn.
struct Hold {
  uint32_t flags;
  uint8_t takes_damage;
  uint8_t move_type;
  friend bool operator==(const Hold&, const Hold&) = default;
};

Hold HoldOf(const unsigned char* pawn) {
  return {ReadAt<uint32_t>(pawn, kFlagsOffset), pawn[kTakesDamageOffset], pawn[kMoveTypeOffset]};
}

// Write puts hold on pawn and stops it. SetMoveType owns replication and the
// physics-mode transition of the movement mode.
void Write(unsigned char* pawn, const Hold& hold, uint8_t move_collide, SetMoveType set_move_type) {
  WriteAt(pawn, kFlagsOffset, hold.flags);
  WriteAt(pawn, kTakesDamageOffset, hold.takes_damage);
  set_move_type(pawn, hold.move_type, move_collide);
  // The movement mode holds the pawn even when its velocity cannot be cleared.
  static_cast<void>(SetEntityVelocity(pawn, {}));
}

// ReleasedMoveType returns the mode a pawn found in move_type returns to. A
// pawn still spawning holds a passing mode, MOVETYPE_NONE or MOVETYPE_PUSH,
// until the engine gives it walking, so only a player's own modes, flying and
// noclip, come back, and any other becomes walking.
uint8_t ReleasedMoveType(uint8_t move_type) {
  return move_type == kFlying || move_type == kNoclip ? move_type : MovementHook::kWalking;
}

// DropReplaced forgets the freeze held on slot's pawn when sample shows another
// pawn or player there. A replacement does not inherit the freeze of the pawn
// before it: dropping that ownership is enough, and leaves the flags of the
// new pawn alone.
void DropReplaced(auto& frozen_pawns, int32_t slot, const PawnObserver::Sample& sample) {
  const auto held = frozen_pawns.find(slot);
  if (held != frozen_pawns.end() &&
      (held->second.handle != sample.pawn_handle || held->second.steam_id != sample.steam_id)) {
    frozen_pawns.erase(held);
  }
}

// PrepareFreeze returns the game's move type setter, which it resolves into
// setter once, after checking the fields a freeze writes.
std::expected<SetMoveType, std::string> PrepareFreeze(
    std::optional<std::expected<SetMoveType, std::string>>& setter) {
  if (!setter) {
    const auto server = MappedModuleImage::ForModule(L"server.dll");
    if (!server) {
      return std::unexpected(server.error());
    }
    setter = ResolvePreparationMovement(*server);
  }
  if (!*setter) {
    return *setter;
  }
  const auto schema = ResolveSchemaSystem();
  if (!schema) {
    return std::unexpected(schema.error());
  }
  if (auto checked = CheckFreezeFields(*schema); !checked) {
    return std::unexpected(checked.error());
  }
  return *setter;
}

}  // namespace
#endif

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
  // Find the pawn, and the freeze this observer holds on it.
  const auto sample = Observe(slot);
  if (!sample || !CurrentAbilitiesForSlot(slot)) {
    return std::unexpected("preparation pawn ownership unavailable");
  }
  DropReplaced(frozen_pawns_, slot, *sample);
  auto held = frozen_pawns_.find(slot);
  if (!frozen && held == frozen_pawns_.end()) {
    return {};
  }

  const auto set_move_type = PrepareFreeze(preparation_movement_);
  if (!set_move_type) {
    return std::unexpected(set_move_type.error());
  }

  // Take the pawn, remembering what it goes back to, unless another engine
  // action froze it. The original mode is kept across this pawn's respawns
  // and reconnects.
  auto* pawn = static_cast<unsigned char*>(PawnForSlot(slot));
  const auto now = HoldOf(pawn);
  if (held == frozen_pawns_.end() && (now.flags & kFrozenFlag)) {
    return std::unexpected("pawn already frozen by another engine action");
  }
  if (now.takes_damage > 1) {
    return std::unexpected("invalid native preparation damage Boolean");
  }
  if (held == frozen_pawns_.end()) {
    const FrozenPawn original{sample->pawn_handle, sample->steam_id, now.takes_damage,
                              ReleasedMoveType(now.move_type), pawn[kMoveCollideOffset]};
    held = frozen_pawns_.emplace(slot, original).first;
  }

  // A frozen pawn takes no input and no damage, and without a movement mode
  // the game runs no walking physics for it.
  const FrozenPawn original = held->second;
  const Hold wanted =
      frozen ? Hold{now.flags | kFrozenFlag, 0, kNoMovement}
             : Hold{now.flags & ~kFrozenFlag, original.takes_damage, original.move_type};
  if (frozen && now == wanted) {
    return {};
  }
  Write(pawn, wanted, original.move_collide, *set_move_type);
  if (!frozen) {
    frozen_pawns_.erase(held);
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
