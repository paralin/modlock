#include <algorithm>
#include <cmath>
#include <cstring>

#include "live_memory.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/pawn_observer.h"

namespace modlock::gameinterop {

std::expected<void, std::string> PawnObserver::SetPracticeStamina(int32_t slot, float now,
                                                                  std::optional<float> stamina) {
  // The engine clock owns "now"; a non-finite time or value is a caller defect.
  if (!std::isfinite(now)) {
    return std::unexpected("stamina latch time is not finite");
  }
  if (stamina && !std::isfinite(*stamina)) {
    return std::unexpected("stamina is not finite");
  }

  // Locate the pawn and read its stamina resource.
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  if (!layout_.stamina) {
    return std::unexpected("stamina schema capability is unavailable");
  }
  const auto& st = *layout_.stamina;
  auto* pawn = static_cast<unsigned char*>(here->pawn);
  float current = 0, max = 0;
  std::memcpy(&current, pawn + st.current, sizeof(current));
  std::memcpy(&max, pawn + st.max, sizeof(max));

  // The native maximum bounds the target; it must be a real capacity.
  if (!std::isfinite(current) || !std::isfinite(max) || max <= 0) {
    return std::unexpected("native stamina resource is not usable");
  }

  // Mirror the installed HeroRefresh field relationships: current = value,
  // latchValue = value, latchTime = the caller's simulation time. Native
  // m_flPrevRegenRate is retained untouched.
  const float value = std::clamp(stamina.value_or(max), 0.0f, max);
  std::memcpy(pawn + st.current, &value, sizeof(value));
  std::memcpy(pawn + st.latch_value, &value, sizeof(value));
  std::memcpy(pawn + st.latch_time, &now, sizeof(now));
  if (!NotifyEntityStateChanged(pawn)) {
    return std::unexpected("stamina replication notification is unavailable");
  }

  // The notification callback can mutate or destroy entities. Locate the
  // same pawn again, then verify the write.
  if (const auto after = Relocate(slot, *here); !after) {
    return std::unexpected(after.error());
  }
  float written_current = 0, written_latch_value = 0, written_latch_time = 0;
  std::memcpy(&written_current, pawn + st.current, sizeof(written_current));
  std::memcpy(&written_latch_value, pawn + st.latch_value, sizeof(written_latch_value));
  std::memcpy(&written_latch_time, pawn + st.latch_time, sizeof(written_latch_time));
  if (written_current != value || written_latch_value != value || written_latch_time != now) {
    return std::unexpected("stamina readback differs after replication notification");
  }
  return {};
}

}  // namespace modlock::gameinterop
