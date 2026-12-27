//go:build deps_only

#include "wasm/movement/hero_movement.h"

#include <algorithm>
#include <array>
#include <cstring>
#include <iostream>
#include <optional>
#include <span>
#include <utility>
#include <vector>

#include "gameinterop/finite.h"
#include "modlock/gameinterop/entity_abi.h"
#include "wasm/fields/entity_fields.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

namespace {

// Finite reports whether a hero can take all of a requested motion.
bool Finite(const std::array<float, 3>& position, const std::array<float, 3>& facing,
            const std::array<float, 3>& velocity) {
  return gameinterop::AllFinite(position) && gameinterop::AllFinite(facing) &&
         gameinterop::AllFinite(velocity);
}

}  // namespace

HeroMovement::HeroMovement(GameServices& services, Roster& players, World& world,
                           ModifierHolds& modifiers)
    : services_(services), players_(players), world_(world), modifiers_(modifiers) {
  services_.MoverSources().Add(this);
}

HeroMovement::~HeroMovement() {
  // Remove the source before the movement hook rechecks its movers, so the
  // hook goes once no running mod moves a hero.
  services_.MoverSources().Remove(this);
  if (auto steps = services_.Steps(); !steps) {
    std::cerr << "mod movement: " << steps.error() << '\n';
  }
}

void HeroMovement::WorldEnding() {
  steers_.clear();
  drives_.clear();
}

void HeroMovement::Leave(int32_t slot) {
  movers_.erase(slot);
  steers_.erase(slot);
  drives_.erase(slot);
}

void HeroMovement::Clear() {
  movers_.clear();
  steers_.clear();
  drives_.clear();

  // Releasing the movement hook cannot fail.
  static_cast<void>(services_.Steps());
}

std::expected<void, std::string> HeroMovement::Teleport(const movement::TeleportRequest& request) {
  // Refuse a pose or a motion that is not finite.
  const auto position = Floats(request.position());
  const auto angles = Floats(request.facing());
  const auto velocity = Floats(request.velocity());
  if (!Finite(position, angles, velocity)) {
    return std::unexpected(kNonfinite);
  }

  // Resolve the teleport call and the player's live hero.
  auto teleport = services_.Teleport();
  if (!teleport) {
    return std::unexpected(teleport.error());
  }
  auto pawn = players_.LivePawn(request.player());
  if (!pawn) {
    return std::unexpected(pawn.error());
  }

  // Teleport the hero, with a velocity when the request sets one.
  if (request.has_velocity()) {
    if (auto moved = gameinterop::TeleportEntity(*pawn, position, angles, velocity); !moved) {
      return moved;
    }
  } else {
    (*teleport)(nullptr, *pawn, position.data(), angles.data());
  }

  // A teleport recomputes the hero's modifier states, dropping held ones.
  modifiers_.Apply();
  return {};
}

std::expected<void, std::string> HeroMovement::Zipline(const movement::ZiplineRequest& request) {
  // Resolve the warp, the player's live hero and its zipline ability.
  const auto lane = request.lane();
  if (lane == movement::LANE_NONE) {
    return std::unexpected("zipline needs a lane");
  }
  auto warp = services_.Zipline();
  if (!warp) {
    return std::unexpected(warp.error());
  }
  auto pawn = players_.LivePawn(request.player());
  if (!pawn) {
    return std::unexpected(pawn.error());
  }
  const auto slots = players_.Observer().SlotNumbers();
  if (!slots) {
    return std::unexpected(slots.error());
  }
  auto owned = players_.Observer().CurrentAbilitiesForSlot(request.player());
  if (!owned) {
    return std::unexpected(owned.error());
  }
  const auto zipline =
      std::ranges::find(*owned, slots->zip_line, &gameinterop::PawnObserver::Ability::slot);
  void* ability = zipline == owned->end()
                      ? nullptr
                      : players_.Observer().AbilityInstance(request.player(), zipline->handle);
  if (ability == nullptr) {
    return std::unexpected("the hero has no zipline ability");
  }

  // The warp falls back to any lane's zipline when the asked lane has none
  // within the ability's reach, so start it at the lane's node nearest the
  // chosen point, or the hero.
  std::array<float, 3> near{};
  if (request.has_near()) {
    near = Floats(request.near());
  } else {
    auto from = Origin(services_, *pawn);
    if (!from) {
      return std::unexpected("the hero has no position");
    }
    near = *from;
  }
  auto node = NearestZiplineNode(*pawn, lane, near);
  if (!node) {
    return std::unexpected(node.error());
  }

  // Ride the way the facing points; a zero forward leaves the way to the game.
  const std::array<float, 3> forward =
      request.has_facing() ? Forward(request.facing()) : std::array<float, 3>{};
  if (!(*warp)(ability, lane, node->data(), forward.data(), request.extra_intro())) {
    return std::unexpected("the hero cannot ride the zipline now");
  }
  return {};
}

std::expected<std::array<float, 3>, std::string> HeroMovement::NearestZiplineNode(
    void* pawn, int32_t lane, const std::array<float, 3>& near) {
  // Find the map's zipline nodes and read the hero's team.
  auto world = world_.Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  auto nodes = (*world)->Find("zip_line_node");
  if (!nodes) {
    return std::unexpected(nodes.error());
  }
  auto team_field = services_.Field("CBaseEntity", "m_iTeamNum");
  auto lane_field = services_.Field("CCitadelZipLineNode", "m_iPrimaryLane");
  if (!team_field) {
    return std::unexpected(team_field.error());
  }
  if (!lane_field) {
    return std::unexpected(lane_field.error());
  }
  const auto team = [&](void* entity) {
    uint8_t value = 0;
    std::memcpy(&value, static_cast<unsigned char*>(entity) + team_field->offset, sizeof(value));
    return value;
  };
  const auto hero_team = team(pawn);

  // Take the nearest node on the lane that the hero's team may ride; team 4
  // marks a node every team rides.
  std::optional<std::array<float, 3>> nearest;
  float nearest_distance = 0;
  for (const auto handle : *nodes) {
    auto node = LiveEntity(handle);
    if (!node) {
      continue;
    }
    void* entity = *node;
    int16_t node_lane = 0;
    std::memcpy(&node_lane, static_cast<unsigned char*>(entity) + lane_field->offset,
                sizeof(node_lane));
    const auto node_team = team(entity);
    if (node_lane != lane || (node_team != hero_team && node_team != 4)) {
      continue;
    }
    const auto at = Origin(services_, entity);
    if (!at) {
      continue;
    }
    const float dx = (*at)[0] - near[0];
    const float dy = (*at)[1] - near[1];
    const float dz = (*at)[2] - near[2];
    const float distance = dx * dx + dy * dy + dz * dz;
    if (!nearest || distance < nearest_distance) {
      nearest = at;
      nearest_distance = distance;
    }
  }
  if (!nearest) {
    return std::unexpected("this map has no zipline on that lane for the hero's team");
  }
  return *nearest;
}

std::expected<void, std::string> HeroMovement::MovePlayer(
    const movement::MovePlayerRequest& request) {
  // Refuse a pose or a motion that is not finite before any part is set.
  const auto position = Floats(request.position());
  const auto facing = Floats(request.facing());
  const auto velocity = Floats(request.velocity());
  if (!Finite(position, facing, velocity)) {
    return std::unexpected(kNonfinite);
  }

  // Resolve the motion setters and the player's live hero.
  auto motion = services_.Motion();
  if (!motion) {
    return std::unexpected(motion.error());
  }
  const auto slot = request.player();
  auto live = players_.LivePawn(slot);
  if (!live) {
    return std::unexpected(live.error());
  }

  // The aim takes the whole facing; tilting the body by pitch would lean the
  // whole hero.
  void* pawn = *live;
  if (auto aimed = players_.Observer().SetEyeAngles(pawn, facing); !aimed) {
    return aimed;
  }
  const std::array<float, 3> body{0, facing[1], 0};
  (*motion)->set_angles(pawn, body.data());
  (*motion)->set_velocity(pawn, velocity.data());
  (*motion)->set_origin(pawn, position.data());
  return {};
}

std::expected<void, std::string> HeroMovement::Steer(const movement::SteerRequest& request) {
  // Without steering, the slot's bot goes back to its own commands.
  const auto slot = request.player();
  if (!request.has_steering()) {
    steers_.erase(slot);
    return services_.Steps();
  }

  // Steer the live hero, and drop the steering if the movement hook fails.
  if (auto pawn = players_.LivePawn(slot); !pawn) {
    return std::unexpected(pawn.error());
  }
  steers_.insert_or_assign(slot, request.steering());
  auto steps = services_.Steps();
  if (!steps) {
    steers_.erase(slot);
  }
  return steps;
}

std::expected<void, std::string> HeroMovement::Drive(const movement::DriveRequest& request) {
  // A request without a command stops the drive.
  const auto slot = request.player();
  if (!request.has_command()) {
    drives_.erase(slot);
    return services_.Steps();
  }

  // Only a bot can be driven, through the shared hook.
  if (!gameinterop::ConnectionTracker::StateForSlot(slot).is_bot) {
    return std::unexpected("no bot plays in that slot");
  }
  if (auto installed = services_.Commands(); !installed) {
    return std::unexpected(installed.error());
  }

  // Find the slot's drive.
  const auto& command = request.command();
  const bool fresh = !drives_.contains(slot);
  auto& drive = drives_[slot];

  // A press waits for the next command even when the mod drives again first.
  const auto pressed = drive.pressed | command.pressed();
  drive = {.angles = Floats(command.facing()),
           .forward = std::clamp(command.forward(), -1.0f, 1.0f),
           .left = std::clamp(command.left(), -1.0f, 1.0f),
           .held = command.held(),
           .pressed = pressed};

  // A new drive starts the movement step; a failed start drops it.
  if (!fresh) {
    return {};
  }
  auto steps = services_.Steps();
  if (!steps) {
    drives_.erase(slot);
  }
  return steps;
}

std::expected<void, std::string> HeroMovement::SetVelocity(
    const movement::SetVelocityRequest& request) {
  const auto velocity = Floats(request.velocity());
  if (!gameinterop::AllFinite(velocity)) {
    return std::unexpected(kNonfinite);
  }
  auto pawn = players_.LivePawn(request.player());
  if (!pawn) {
    return std::unexpected(pawn.error());
  }
  return gameinterop::SetEntityVelocity(*pawn, velocity);
}

std::expected<void, std::string> HeroMovement::WatchMovement(
    const movement::WatchMovementRequest& request) {
  if (request.player() < 0 || request.player() >= gameinterop::kMaxPlayerSlots) {
    return std::unexpected("no player has that slot");
  }
  if (request.watch()) {
    movers_.insert(request.player());
  } else {
    movers_.erase(request.player());
  }
  // A sample without its command still serves, so a missing hook is logged.
  if (auto steps = services_.Steps(); !steps) {
    services_.Report("mod movement", steps.error());
  }
  return {};
}

namespace {

using ObservedMovement = gameinterop::PawnObserver::Sample::MovementState;

// FillState copies how the hero moves into out.
void FillState(const ObservedMovement& movement, movement::MovementSample& out) {
  // Copy the slide, mantle, climb, dash and jump.
  out.set_sliding(movement.sliding);
  out.set_mantling(movement.mantling);
  out.set_climbing(movement.climbing);
  out.set_dashing(movement.dashing);
  out.set_jump_ability(movement.jump_ability_handle.value_or(0));
  out.set_wall_jumps(movement.consecutive_wall_jumps.value_or(0));
  out.set_mantle_ability(movement.mantle_ability_handle.value_or(0));
  out.set_mantle_start(movement.mantle_start_time.value_or(0));

  // Copy the wall jump and the zipline.
  if (movement.wall_contact_position) {
    SetVector(out.mutable_wall_contact(), *movement.wall_contact_position);
  }
  if (movement.current_wall_normal) {
    SetVector(out.mutable_wall_normal(), *movement.current_wall_normal);
  }
  if (movement.wall_jump_normal_used) {
    SetVector(out.mutable_wall_jump_normal(), *movement.wall_jump_normal_used);
  }
  out.set_wall_jump_facing(movement.wall_jump_facing.value_or(0));
  if (movement.last_time_on_zipline) {
    out.set_zipline_time(*movement.last_time_on_zipline);
  }
}

// AddFacts adds what pawn did this tick: its interactions, actions and casts.
void AddFacts(std::span<const HeroMovement::MovementFact> facts, uint32_t pawn,
              movement::MovementSample& out) {
  for (const auto& fact : facts) {
    if (fact.pawn != pawn) {
      continue;
    }
    if (fact.interaction) {
      *out.add_interactions() = *fact.interaction;
      continue;
    }
    out.add_actions(fact.action);
    if (fact.action == movement::MOVEMENT_ACTION_ABILITY_EXECUTED) {
      out.add_casts(fact.ability);
    }
  }
}

}  // namespace

std::vector<movement::MovementSample> HeroMovement::Samples(std::span<const MovementFact> facts) {
  std::vector<movement::MovementSample> samples;
  for (const auto slot : movers_) {
    // Skip a dead or unmoving pawn.
    const auto sample = players_.Observer().Observe(slot);
    if (!sample || sample->health <= 0 || !sample->movement) {
      continue;
    }
    const auto& movement = *sample->movement;
    if (!movement.abs_velocity || !movement.grounded_by_handle) {
      continue;
    }

    // Record its pose, how it moves, its command and what it did this tick.
    auto& out = samples.emplace_back();
    out.set_player(slot);
    out.set_pawn(sample->pawn_handle);
    SetVector(out.mutable_position(), {static_cast<float>(sample->x), static_cast<float>(sample->y),
                                       static_cast<float>(sample->z)});
    SetVector(out.mutable_velocity(), *movement.abs_velocity);
    out.set_grounded(*movement.grounded_by_handle);
    FillState(movement, out);
    if (auto command = services_.Command(sample->pawn)) {
      *out.mutable_command() = std::move(*command);
    }
    AddFacts(facts, sample->pawn_handle, out);
  }
  return samples;
}

gameinterop::CommandHook::Command* HeroMovement::DriveOf(int32_t slot) {
  const auto found = drives_.find(slot);
  return found == drives_.end() ? nullptr : &found->second;
}

movement::Steering* HeroMovement::SteerOf(int32_t slot) {
  const auto found = steers_.find(slot);
  return found == steers_.end() ? nullptr : &found->second;
}

bool HeroMovement::Moves() const {
  return !movers_.empty() || !steers_.empty() || !drives_.empty();
}

void HeroMovement::Aim(void* pawn, const std::array<float, 3>& angles) {
  static_cast<void>(players_.Observer().SetEyeAngles(pawn, angles));
}

}  // namespace modlock::wasm
