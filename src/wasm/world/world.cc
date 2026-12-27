#include "wasm/world/world.h"

#include <array>
#include <chrono>
#include <cstdint>
#include <cstring>
#include <expected>
#include <format>
#include <optional>
#include <string>
#include <string_view>
#include <utility>
#include <variant>
#include <vector>

#include "gameinterop/finite.h"
#include "modlock/gameinterop/console_variables.h"
#include "modlock/gameinterop/entity_abi.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"
#include "wasm/text_values.h"

namespace modlock::wasm {

namespace {

// kNotCreated refuses a call that only the mod's own entities take.
constexpr char kNotCreated[] = "the mod did not create the entity";

// kRemovedBot is the reason the server gives when it disconnects a mod's bot.
constexpr char kRemovedBot[] = "removed by its mod";

}  // namespace

World::World(GameServices& services, EngineHost* engine) : services_(services), engine_(engine) {
  services_.TransmitSources().Add(this);
}

World::~World() {
  services_.TransmitSources().Remove(this);
}

std::expected<gameinterop::WorldEntities*, std::string> World::Entities() {
  if (!entities_) {
    // Build the world's entities on the host's resolved calls.
    auto calls = services_.EntityCalls();
    if (!calls) {
      return std::unexpected(calls.error());
    }
    entities_.emplace(**calls);
  }
  return &*entities_;
}

void World::Frame() {
  // The transmit pass withholds by entity index alone, so a gone entity's
  // limits would otherwise apply to the next entity at its index. A text
  // keeps its own, since SetText builds a gone one again.
  if (!visibility_.Empty()) {
    if (const auto system = services_.EntitySystem()) {
      visibility_.Prune(
          [&](uint32_t handle) { return !gameinterop::EntityInstance(*system, handle); },
          [this](uint32_t handle) {
            const auto found = placed_.find(handle);
            return found != placed_.end() && std::holds_alternative<Label>(found->second);
          });
    }
  }
  services_.SweepEffects(std::chrono::steady_clock::now());

  // Finish the entities spawned this frame together.
  if (spawned_ && entities_) {
    entities_->FinishSpawns();
  }
  spawned_ = false;
}

void World::WorldEnding() {
  // Remove what the mod placed and forget the world's entities, then the
  // effects the engine freed with it.
  RemoveWorld();
  entities_.reset();
  scaled_.clear();
  services_.InvalidateEffects();
  spawned_ = false;
}

void World::Leave(int32_t slot) {
  visibility_.Leave(slot);
}

void World::Clear() {
  // Remove what the mod placed and put back the scale of each entity the mod
  // rescaled. A handle whose entity is gone no longer resolves, so a reused
  // index keeps its own scale.
  RemoveWorld();
  if (entities_) {
    for (const auto& [entity, scale] : scaled_) {
      static_cast<void>(
          entities_->FireInput(entity, kSetScale, gameinterop::EntityValue{scale}, std::nullopt));
    }
  }
  scaled_.clear();
  warned_.clear();
}

void World::Withhold(gameinterop::TransmitSet& set, const Sources<CameraSource>& /*cameras*/) {
  // Without a loaded world nothing hangs below an entity.
  visibility_.Withhold(set, [this](uint32_t handle, auto visit) {
    if (entities_) {
      entities_->ForEachDescendant(handle, visit);
    }
  });
}

std::string World::WithAddon(std::string text) const {
  return wasm::WithAddon(std::move(text), addon_);
}

std::expected<entities::AliveResponse, std::string> World::Alive(
    const std::expected<bool, std::string>& alive) {
  if (!alive) {
    return std::unexpected(alive.error());
  }
  entities::AliveResponse response;
  response.set_alive(*alive);
  return response;
}

std::vector<std::string_view> World::DropNonfinite(Pose& pose) {
  std::vector<std::string_view> dropped;
  if (pose.position && !gameinterop::AllFinite(Floats(*pose.position))) {
    pose.position.reset();
    dropped.emplace_back("position");
  }
  if (pose.facing && !gameinterop::AllFinite(Floats(*pose.facing))) {
    pose.facing.reset();
    dropped.emplace_back("facing");
  }
  if (pose.velocity && !gameinterop::AllFinite(*pose.velocity)) {
    pose.velocity.reset();
    dropped.emplace_back("velocity");
  }
  return dropped;
}

void World::WarnDropped(std::string_view call, const std::vector<std::string_view>& parts) {
  for (const auto part : parts) {
    auto line = std::format("{}: left out a {} that is not finite", call, part);
    if (warned_.insert(line).second && warn_) {
      warn_(line);
    }
  }
}

std::expected<bool, std::string> World::Move(uint32_t handle, const Pose& pose) {
  // The world moves a unit, and the engine's teleport any entity without a
  // wrapper, including one the mod did not create.
  const auto found = placed_.find(handle);
  if (found != placed_.end() && std::holds_alternative<Unit>(found->second)) {
    return MoveUnit(handle, pose);
  }
  const auto position = Floats(pose.position.value_or(geometry::Vec3()));
  const auto facing = Floats(pose.facing.value_or(geometry::EulerAngles()));
  const auto system = services_.EntitySystem();
  if (found == placed_.end() || std::holds_alternative<Plain>(found->second)) {
    auto entity = LiveEntity(system, handle);
    if (!entity) {
      return std::unexpected(entity.error());
    }
    return gameinterop::TeleportEntity(*entity, pose.position ? position.data() : nullptr,
                                       pose.facing ? facing.data() : nullptr,
                                       pose.velocity ? pose.velocity->data() : nullptr)
        .transform([] { return true; });
  }

  // A wrapper places its own entity, and keeps the pose it was given.
  std::optional<uint32_t> live;
  std::expected<void, std::string> moved;
  if (auto* effect = std::get_if<Effect>(&found->second)) {
    moved = (*effect)->Move(pose.position, pose.facing ? std::optional(facing) : std::nullopt);
    live = (*effect)->Handle();
  } else {
    auto& label = std::get<Label>(found->second);
    moved = label->SetOrigin(pose.position, pose.facing);
    live = label->Handle();
  }
  if (!moved) {
    return std::unexpected(moved.error());
  }
  if (!live) {
    return false;
  }

  // Neither wrapper takes a velocity.
  if (pose.velocity) {
    auto entity = LiveEntity(system, *live);
    if (!entity) {
      return std::unexpected(entity.error());
    }
    return gameinterop::TeleportEntity(*entity, nullptr, nullptr, pose.velocity->data())
        .transform([] { return true; });
  }
  return true;
}

std::expected<bool, std::string> World::MoveUnit(uint32_t handle, const Pose& pose) {
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  std::optional<std::array<float, 3>> position;
  if (pose.position) {
    position = Floats(*pose.position);
  }
  std::optional<std::array<float, 3>> facing;
  if (pose.facing) {
    facing = Floats(*pose.facing);
  }
  return (*world)->Move(handle, position, facing, pose.velocity);
}

std::expected<bool, std::string> World::Remove(uint32_t handle) {
  // Only the mod's own entities are removed, so a stale or mistaken handle
  // cannot take a player or the map's entities out of the world.
  auto placed = placed_.extract(handle);
  if (placed.empty()) {
    return std::unexpected(kNotCreated);
  }
  visibility_.Remove(handle);
  return Discard(handle, placed.mapped());
}

std::expected<bool, std::string> World::Discard(uint32_t handle, Placed& placed) {
  // A wrapper removes its own entity: a particle first plays its end cap.
  if (auto* effect = std::get_if<Effect>(&placed)) {
    const bool live = (*effect)->Handle().has_value();
    (*effect)->Remove();
    return live;
  }
  if (auto* label = std::get_if<Label>(&placed)) {
    const bool live = (*label)->Handle().has_value();
    (*label)->Remove();
    return live;
  }

  // The world that created any other entity removes it.
  auto world = Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  return (*world)->RemoveEntity(handle);
}

std::expected<void, std::string> World::SetHidden(uint32_t handle, int32_t slot, bool hidden) {
  // Only the mod's own entities take a limit, so a mod cannot keep a player's
  // hero or the map's entities from a client.
  if (!placed_.contains(handle)) {
    return std::unexpected(kNotCreated);
  }

  // Showing the entity again needs no hook.
  if (!hidden) {
    visibility_.Unhide(slot, handle);
    return {};
  }
  if (auto limited = Limit(); !limited) {
    return limited;
  }
  visibility_.Hide(slot, handle);
  return {};
}

std::expected<void, std::string> World::ShowOnlyTo(
    uint32_t handle, const google::protobuf::RepeatedField<int32_t>& players) {
  // Only the mod's own entities take a limit, as for SetHidden.
  if (!placed_.contains(handle)) {
    return std::unexpected(kNotCreated);
  }
  const auto slots = Visibility::Audience(players);
  if (!slots) {
    return std::unexpected(slots.error());
  }
  if (auto limited = Limit(); !limited) {
    return limited;
  }
  visibility_.ShowOnlyTo(handle, *slots);
  return {};
}

std::expected<void, std::string> World::ShowToAll(uint32_t handle) {
  if (!placed_.contains(handle)) {
    return std::unexpected(kNotCreated);
  }
  visibility_.ShowToAll(handle);
  return {};
}

std::expected<void, std::string> World::Limit() {
  // The engine sends only what its transmit pass allows, so a limit needs the
  // shared transmit hook.
  if (auto transmit = services_.Transmit(); !transmit) {
    return transmit;
  }

  // The world's entities find what is parented to a limited one. Without them
  // the limit still holds for the entity itself.
  static_cast<void>(Entities());
  return {};
}

std::expected<players::BotResponse, std::string> World::AddBot(const players::BotOptions& request) {
  // Resolve the hero and the bot service.
  auto heroes = services_.Heroes();
  if (!heroes) {
    return std::unexpected(heroes.error());
  }
  auto hero = FindHero(**heroes, request);
  if (!hero) {
    return std::unexpected(hero.error());
  }
  auto bots = services_.Bots();
  if (!bots) {
    return std::unexpected(bots.error());
  }

  // Create the bot and remember its slot, so Clear can remove it.
  auto slot = (*bots)->Create(request.name().c_str(), request.team(),
                              static_cast<uint32_t>(hero->id), Floats(request.position()));
  if (!slot) {
    return std::unexpected(TeamFull(request.team()).value_or(slot.error()));
  }
  bots_.insert(*slot);
  players::BotResponse response;
  response.set_player(*slot);
  return response;
}

std::optional<std::string> World::TeamFull(int32_t team) {
  // Read what the game compares; without any of it, the reason stays unknown.
  auto variables = gameinterop::ConsoleVariables::Resolve();
  if (!variables) {
    return std::nullopt;
  }
  auto size = variables->ReadInt32("citadel_team_size");
  auto field = services_.Field("CBaseEntity", "m_iTeamNum");
  auto world = Entities();
  if (!size || !field || !world) {
    return std::nullopt;
  }
  auto controllers = (*world)->Find("citadel_player_controller");
  if (!controllers) {
    return std::nullopt;
  }

  // Count the team's players and bots, with a hero or without one.
  int32_t members = 0;
  for (const auto handle : *controllers) {
    auto controller = LiveEntity(handle);
    if (!controller) {
      continue;
    }
    uint8_t on = 0;
    std::memcpy(&on, static_cast<unsigned char*>(*controller) + field->offset, sizeof(on));
    members += on == team ? 1 : 0;
  }
  if (members < *size) {
    return std::nullopt;
  }
  return "team " + std::to_string(team) + " is full: it has " + std::to_string(members) +
         " players and bots, and citadel_team_size is " + std::to_string(*size);
}

std::expected<void, std::string> World::RemoveBot(const players::PlayerRequest& request) {
  // Find the bot the mod added in that slot.
  auto found = bots_.find(request.player());
  if (found == bots_.end()) {
    return std::unexpected("the mod added no bot in that slot");
  }

  // Disconnect the bot's slot.
  auto server = services_.Server();
  if (!server) {
    return std::unexpected(server.error());
  }
  if (!(*server)->DisconnectClient(*found, gameinterop::kDisconnectKicked, kRemovedBot)) {
    return std::unexpected("the server cannot disconnect clients");
  }
  Depart(*found);
  bots_.erase(found);
  return {};
}

bool World::Departing() {
  std::erase_if(departing_, [](const auto& entry) {
    const auto state = gameinterop::ConnectionTracker::StateForSlot(entry.first);
    return !state.occupied || state.generation != entry.second;
  });
  return !departing_.empty();
}

void World::Depart(int32_t slot) {
  departing_[slot] = gameinterop::ConnectionTracker::StateForSlot(slot).generation;
}

void World::RemoveWorld() {
  // Remove the entities the mod created, then the fog controller its fog
  // boxes needed.
  for (auto& [handle, placed] : placed_) {
    static_cast<void>(Discard(handle, placed));
  }
  placed_.clear();
  visibility_.Clear();
  if (fog_) {
    fog_->Remove();
    fog_.reset();
  }

  // Only the engine removes a bot's connection.
  if (auto server = services_.Server()) {
    for (const auto slot : bots_) {
      if ((*server)->DisconnectClient(slot, gameinterop::kDisconnectKicked, kRemovedBot)) {
        Depart(slot);
      }
    }
  }
  bots_.clear();
}

std::expected<void, std::string> World::Precache(const PrecacheOptions& request) {
  std::vector<std::string> resources;
  resources.reserve(request.resources().size());
  for (const auto& resource : request.resources()) {
    resources.push_back(WithAddon(resource));
  }
  return engine_->Precache({request.heroes().begin(), request.heroes().end()},
                           std::move(resources));
}

}  // namespace modlock::wasm
