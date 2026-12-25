#include <cstring>

#include "gameinterop/finite.h"
#include "gameinterop/pawn/pawn_observer_internal.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/pawn_observer.h"

namespace modlock::gameinterop {

std::optional<std::array<float, 3>> PawnObserver::CurrentOriginForSlot(int32_t slot) const {
  // Read the located pawn's scene-node origin.
  const auto here = Locate(slot);
  if (!here) {
    return std::nullopt;
  }
  const float* origin = AbsOriginOf(layout_, here->pawn);
  if (origin == nullptr) {
    return std::nullopt;
  }
  return std::array<float, 3>{origin[0], origin[1], origin[2]};
}

std::expected<void, std::string> PawnObserver::SetEyeAngles(void* pawn,
                                                            const std::array<float, 3>& angles) {
  // Write finite angles to the pawn and replicate them.
  if (!pawn || !offsets_ok_) {
    return std::unexpected("pawn aim is unavailable in this frame");
  }
  if (!AllFinite(angles)) {
    return std::unexpected("pawn aim must be finite");
  }
  std::memcpy(static_cast<unsigned char*>(pawn) + layout_.eye_angles, angles.data(),
              sizeof(float) * angles.size());
  if (!NotifyEntityStateChanged(pawn)) {
    return std::unexpected("pawn aim replication unavailable");
  }
  return {};
}

}  // namespace modlock::gameinterop
