#include <array>
#include <cmath>
#include <cstdio>
#include <format>
#include <optional>
#include <span>
#include <utility>

#include "gameinterop/entities/entity_list.h"
#include "gameinterop/finite.h"
#include "gameinterop/live_memory.h"
#include "gameinterop/pawn/pawn_observer_internal.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/pawn_observer.h"

namespace modlock::gameinterop {

namespace {

// Trace writes one interop trace line to stderr and flushes it, so the line
// survives a crash that follows it.
template <typename... Args>
void Trace(std::format_string<Args...> format, Args&&... args) {
  const auto line = std::format(format, std::forward<Args>(args)...);
  std::fprintf(stderr, "[modlock] %s\n", line.c_str());
  std::fflush(stderr);
}

// Tracing reports whether interop is traced, which it reads once: Observe runs
// for every player in every frame.
bool Tracing() {
  static const bool tracing = InteropTraceEnabled();
  return tracing;
}

// kTracedFrames is how many occupied frames the stage trace covers. The first
// names the stages of the walk, and the window tells a pawn that has not
// spawned, whose origin is zero, from a dead offset.
constexpr int kTracedFrames = 10;

// WalkTrace traces one frame's walk from a controller to its pawn, while
// interop is traced and the window lasts.
class WalkTrace {
 public:
  WalkTrace() : on_(Tracing() && frames_ < kTracedFrames) { frames_ += on_; }

  template <typename... Args>
  void operator()(std::format_string<Args...> format, Args&&... args) const {
    if (on_) {
      Trace("observe trace: {}", std::format(format, std::forward<Args>(args)...));
    }
  }

  static int Frame() { return frames_; }

 private:
  inline static int frames_ = 0;
  bool on_;
};

// The EModifierState values of the native dash and climb action states.
constexpr uint16_t kGroundDashingState = 0x25;
constexpr uint16_t kAirDashingState = 0x29;
constexpr uint16_t kClimbingState = 0xbc;

// ReadMovementState reads the pawn's movement fields, or is empty when
// they did not resolve.
std::optional<PawnObserver::Sample::MovementState> ReadMovementState(const EntityLayout& layout,
                                                                     void* pawn) {
  // Without movement fields there is no movement state.
  if (!layout.movement.has_value()) {
    return std::nullopt;
  }

  // Read velocity, ground and action states where their fields exist.
  const MovementLayout& movement = *layout.movement;
  const auto* pawn_bytes = static_cast<const unsigned char*>(pawn);
  PawnObserver::Sample::MovementState state;
  if (movement.abs_velocity.has_value()) {
    std::array<float, 3> velocity{};
    std::memcpy(velocity.data(), pawn_bytes + *movement.abs_velocity, sizeof(velocity));
    if (std::isfinite(velocity[0]) && std::isfinite(velocity[1]) && std::isfinite(velocity[2])) {
      state.abs_velocity = velocity;
    }
  }
  if (movement.ground_entity.has_value()) {
    state.ground_entity_handle = ReadAt<uint32_t>(pawn_bytes, *movement.ground_entity);
    state.grounded_by_handle = *state.ground_entity_handle != kInvalidEHandleIndex;
  }
  if (movement.modifier_property && movement.modifier_state_mask) {
    const auto property = ReadAt<const unsigned char*>(pawn_bytes, *movement.modifier_property);
    if (property) {
      const auto enabled = [&](uint16_t flag) {
        const auto word =
            ReadAt<uint32_t>(property, *movement.modifier_state_mask + (flag / 32) * 4);
        return (word & (uint32_t{1} << (flag % 32))) != 0;
      };
      state.dashing = enabled(kGroundDashingState) || enabled(kAirDashingState);
      state.climbing = enabled(kClimbingState);
    }
  }
  return state;
}

// ReadEyePosition offsets origin by the pawn's view offset, or is empty when
// the field did not resolve or the result is not finite.
std::optional<std::array<float, 3>> ReadEyePosition(const EntityLayout& layout,
                                                    const unsigned char* pawn,
                                                    const float* origin) {
  // Without a view offset there is no eye position.
  if (!layout.view_offset) {
    return std::nullopt;
  }

  // Offset each network float from the origin.
  std::array<float, 3> eye{};
  for (size_t axis = 0; axis < eye.size(); ++axis) {
    const size_t at = *layout.view_offset + kViewOffsetFirstFloat + axis * kViewOffsetFloatStride;
    std::memcpy(&eye[axis], pawn + at, sizeof(float));
    eye[axis] += origin[axis];
  }
  if (!AllFinite(eye)) {
    return std::nullopt;
  }
  return eye;
}

// ReadCurrencies reads the pawn's currencies when their field resolved.
std::optional<std::array<int32_t, 3>> ReadCurrencies(const EntityLayout& layout,
                                                     const unsigned char* pawn) {
  if (!layout.currencies) {
    return std::nullopt;
  }
  std::array<int32_t, 3> currencies{};
  std::memcpy(currencies.data(), pawn + *layout.currencies, sizeof(currencies));
  return currencies;
}

// ReadSpentSouls reads the souls the pawn has spent when their field resolved.
std::optional<int32_t> ReadSpentSouls(const EntityLayout& layout, const unsigned char* pawn) {
  if (!layout.spent_souls) {
    return std::nullopt;
  }
  return ReadAt<int32_t>(pawn, *layout.spent_souls);
}

// ReadScore reads the scoreboard totals from the controller's player data. It
// borrows the engine-owned controller only for the read.
std::optional<ScoreTotals> ReadScore(const EntityLayout& layout, const void* controller) {
  // Without score fields there are no totals.
  if (!layout.score) {
    return std::nullopt;
  }

  // Read each counter from the player data.
  const ScoreLayout& offsets = *layout.score;
  const auto* data = static_cast<const unsigned char*>(controller) + offsets.player_data_global;
  ScoreTotals totals;
  for (const auto& counter : kScoreCounters) {
    std::memcpy(&(totals.*counter.total), data + offsets.*counter.offset, sizeof(int32_t));
  }
  return totals;
}

// ReadStamina reads the pawn's native stamina. It is empty when the field did
// not resolve or the values are not sane, never a fabricated default.
std::optional<PawnObserver::Sample::Stamina> ReadStamina(const EntityLayout& layout,
                                                         const unsigned char* pawn) {
  // Without stamina fields there is no stamina.
  if (!layout.stamina) {
    return std::nullopt;
  }

  // Read the current and maximum stamina.
  const auto current = ReadAt<float>(pawn, layout.stamina->current);
  const auto max = ReadAt<float>(pawn, layout.stamina->max);
  if (!std::isfinite(current) || !std::isfinite(max) || max <= 0) {
    return std::nullopt;
  }
  return PawnObserver::Sample::Stamina{.current = current, .max = max};
}

// ApplyMovementAbilities copies the mantle, slide and jump abilities' state
// into movement. The jump state is copied only from a unique jump ability.
void ApplyMovementAbilities(PawnObserver::Sample::MovementState& movement,
                            const AbilitySlotNumbers& slots,
                            std::span<const PawnObserver::Ability> abilities) {
  // Mantle and slide read from their slots; find the jump ability.
  const PawnObserver::Ability* jump = nullptr;
  bool ambiguous = false;
  for (const auto& ability : abilities) {
    if (ability.slot == slots.mantle) {
      movement.mantling = ability.channeling;
      movement.mantle_ability_handle = ability.handle;
      movement.mantle_start_time = ability.mantle_start_time;
    }
    if (ability.slot == slots.slide) {
      movement.sliding = ability.sliding;
    }
    if (ability.slot == slots.jump) {
      ambiguous = jump != nullptr;
      jump = &ability;
    }
  }
  if (jump == nullptr || ambiguous) {
    return;
  }

  // Copy the jump's wall and zipline state.
  if (jump->consecutive_wall_jumps) {
    movement.jump_ability_handle = jump->handle;
    movement.consecutive_wall_jumps = jump->consecutive_wall_jumps;
  }
  movement.current_wall_normal = jump->current_wall_normal;
  movement.wall_contact_position = jump->wall_contact_position;
  movement.wall_jump_normal_used = jump->wall_jump_normal_used;
  movement.wall_jump_facing = jump->wall_jump_facing;
  movement.last_time_on_zipline = jump->last_time_on_zipline;
}

}  // namespace

std::optional<PawnObserver::Sample> PawnObserver::Observe(int32_t slot) {
  // Slot occupancy comes from the engine-reported client lifecycle, never
  // from entity bytes. An occupied-to-empty transition is the confirmed
  // disconnect that rearms placement; an empty slot while already empty
  // changes nothing.
  const auto connection =
      seams_.slot_state ? seams_.slot_state(slot) : ConnectionTracker::SlotState{};
  if (connection.occupied != trace_slot_occupied_ && Tracing()) {
    trace_slot_occupied_ = connection.occupied;
    Trace("interop trace: pawn slot {} state {} generation {}", slot,
          connection.occupied ? "empty->occupied" : "occupied->empty", connection.generation);
  }
  if (!connection.occupied) {
    return std::nullopt;
  }

  // Resolve the layout, once per world, and the entity list.
  if (auto layout = ResolveLayout(); !layout) {
    NoteDegradation(layout.error().c_str());
    return std::nullopt;
  }
  if (!seams_.entity_system) {
    NoteDegradation("no entity-system resolver");
    return std::nullopt;
  }
  const auto system = seams_.entity_system();
  if (!system) {
    NoteDegradation(system.error().c_str());
    return std::nullopt;
  }
  auto* entity_list = EntityListOf(*system);

  // The controller for a Source player slot lives at entity index slot+1.
  const WalkTrace trace;
  const auto* controller = EntityOfIndex(entity_list, slot + 1);
  if (!controller) {
    trace("controller identity at index {} did not resolve", slot + 1);
    return std::nullopt;
  }
  const uint32_t handle = ObservedPawnHandle(controller);
  trace("frame {} pawn handle = {:#010x} (index {} serial {})", WalkTrace::Frame(), handle,
        EntityIndexOf(handle), handle >> kSerialShift);

  // Resolve the hero pawn and its origin.
  const auto pawn = HeroPawnOf(entity_list, handle);
  if (!pawn) {
    trace("{}", pawn.error());
    return std::nullopt;
  }
  const float* origin = AbsOriginOf(layout_, *pawn);
  if (!origin) {
    trace("pawn origin chain is incomplete");
    return std::nullopt;
  }
  trace("full walk ok, origin {:.1f} {:.1f} {:.1f} xuid {}", origin[0], origin[1], origin[2],
        connection.xuid);
  return ReadSample(slot, {*pawn, entity_list, handle, connection.generation}, controller,
                    connection);
}

std::optional<PawnObserver::Sample> PawnObserver::ReadSample(
    int32_t slot, const Located& here, const void* controller,
    const ConnectionTracker::SlotState& connection) {
  // Read the pose, and reject one that is not finite.
  const auto* pawn = static_cast<const unsigned char*>(here.pawn);
  const float* origin = AbsOriginOf(layout_, here.pawn);
  const auto eye_angles = ReadAt<std::array<float, 3>>(pawn, layout_.eye_angles);
  const auto camera_angles = ReadAt<std::array<float, 3>>(pawn, layout_.camera_angles);
  if (!AllFinite(std::span(origin, 3)) || !AllFinite(camera_angles) || !AllFinite(eye_angles)) {
    return std::nullopt;
  }

  // Movement is read directly from the pawn and its movement abilities. In
  // particular, velocity is not reconstructed from origin deltas when this
  // optional layout is absent.
  auto movement = movement_enabled_ ? ReadMovementState(layout_, here.pawn) : std::nullopt;
  if (movement) {
    if (const auto abilities = AbilitiesOf(here)) {
      ApplyMovementAbilities(*movement, ability_layout_->slots, *abilities);
    }
  }

  // ConnectionTracker's generation changes for every accepted client,
  // including a same-XUID reconnect that occurs between observer frames.
  return Sample{
      .slot = slot,
      .x = origin[0],
      .y = origin[1],
      .z = origin[2],
      .steam_id = connection.xuid,
      .session_generation = connection.generation,
      .pawn_handle = here.pawn_handle,
      .pawn = here.pawn,
      .movement = std::move(movement),
      .hero_id = ReadAt<uint32_t>(pawn, layout_.hero_id),
      .team = pawn[layout_.team],
      .health = ReadAt<int32_t>(pawn, layout_.health),
      .max_health = ReadAt<int32_t>(pawn, layout_.max_health),
      .level = ReadAt<int32_t>(pawn, layout_.level),
      .currencies = ReadCurrencies(layout_, pawn),
      .spent_souls = ReadSpentSouls(layout_, pawn),
      .eye_angles = eye_angles,
      .camera_angles = camera_angles,
      .eye_position = ReadEyePosition(layout_, pawn, origin),
      .is_bot = connection.is_bot,
      .effective_max_health =
          seams_.effective_max_health ? seams_.effective_max_health(here.pawn) : std::nullopt,
      .upgrade_bonuses = ReadPawnUpgradeBonuses(here.pawn),
      .score = ReadScore(layout_, controller),
      .stamina = ReadStamina(layout_, pawn),
  };
}

}  // namespace modlock::gameinterop
