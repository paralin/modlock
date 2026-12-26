#pragma once

// A fake game and the host's services over it, which the tests of what a mod
// places in the world share.

#include <algorithm>
#include <array>
#include <chrono>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <deque>
#include <expected>
#include <memory>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "gtest/gtest.h"
#include "wasm/core/services.h"
#include "wasm/world/sight.h"
#include "wasm/world/world.h"

namespace world_test {

namespace entities = modlock::wasm::entities;
namespace npcs = modlock::wasm::npcs;
namespace objects = modlock::wasm::objects;

using modlock::gameinterop::EntityIndexOf;
using modlock::gameinterop::TransmitSet;
using modlock::gameinterop::Variant;
using modlock::gameinterop::WorldEntities;
using modlock::render::WorldEffectGameCalls;
using modlock::render::WorldEffectGameFactory;
using modlock::render::WorldTextGameCalls;
using modlock::render::WorldTextGameFactory;
using modlock::wasm::Call;
using modlock::wasm::HostCalls;
using modlock::wasm::Reply;
using modlock::wasm::World;

using Vector = std::array<float, 3>;
using Strings = std::vector<std::string>;

// Slots of the players the tests show and hide entities from.
inline constexpr int32_t kAnn = 3;
inline constexpr int32_t kBob = 5;

// Entity is one entity of the fake game. Its memory starts as the game's do,
// with its vtable and its identity, and holds the scene node that children
// hang from.
struct Entity {
  // Node is a scene node's links, at the offsets EntityCalls names.
  struct Node {
    void* owner = nullptr;
    Node* child = nullptr;
    Node* sibling = nullptr;
    Node* parent = nullptr;
  };

  alignas(16) std::array<std::byte, 0x400> memory{};
  Node node;
  Node* body = &node;
  uint32_t handle = 0;
  std::string name;
  std::string text;
  Vector position{};
  Vector facing{};
  Vector velocity{};
  // moved is how the last move placed it: "teleport", or "set" for the
  // setters that keep a unit's animation and a solid model's speed.
  std::string moved;
};

// Game is the entity list and the calls the host makes into it. The calls are
// plain functions, so the game is one static the tests reset.
struct Game {
  static constexpr uint32_t kFirst = 40;
  static constexpr uint32_t kCount = 512;

  std::array<void*, 66> system{};
  alignas(16) std::array<std::byte, size_t{kCount} * modlock::gameinterop::kIdentitySize> list{};
  std::array<void*, 164> vtable{};
  // entity_class reaches schema through CEntityClass::m_pClassInfo and
  // CEntityClassInfo::m_pSchemaBinding; schema binds itself and holds its
  // class name second.
  std::array<void*, 12> entity_class{};
  std::array<void*, 6> class_info{};
  std::array<void*, 8> schema{};
  std::array<std::byte, 0x140> definition{};
  std::deque<Entity> entities;
  uint32_t next = kFirst;
  uint32_t serial = 1;
  bool refuse_message = false;

  Game() {
    // Link the list, Teleport in slot 163, and one class for every entity.
    system[2] = list.data();
    vtable[163] = reinterpret_cast<void*>(&Teleport);
    entity_class[11] = class_info.data();
    class_info[5] = schema.data();
    schema[0] = schema.data();
    schema[1] = const_cast<char*>("CBaseEntity");
  }

  template <typename T>
  static void Write(std::byte* at, const T& value) {
    std::memcpy(at, &value, sizeof(value));
  }

  std::byte* Identity(uint32_t index) {
    return list.data() + size_t{index} * modlock::gameinterop::kIdentitySize;
  }

  // Find returns the entity handle names, live or gone.
  Entity& Find(uint32_t handle) {
    static Entity missing;
    const auto found = std::ranges::find(entities, handle, &Entity::handle);
    EXPECT_NE(found, entities.end()) << "no entity had handle " << handle;
    return found == entities.end() ? missing : *found;
  }

  // Live reports whether handle still names a live entity.
  bool Live(uint32_t handle) {
    return modlock::gameinterop::EntityInstance(system.data(), handle) != nullptr;
  }

  // Living returns how many entities the world holds.
  size_t Living() { return modlock::gameinterop::EntityInstances(system.data()).size(); }

  // Only returns the handle of the one live entity named name.
  uint32_t Only(std::string_view name) {
    uint32_t found = 0;
    for (const auto& entity : entities) {
      if (entity.name == name && Live(entity.handle)) {
        EXPECT_EQ(found, 0U) << "more than one " << name;
        found = entity.handle;
      }
    }
    return found;
  }

  static Game& Current();

  static Entity& Of(void* entity) {
    return *std::ranges::find_if(Current().entities,
                                 [&](Entity& made) { return made.memory.data() == entity; });
  }

  static void* Create(void*, const char* name, int) {
    // Take the next index, so no handle repeats.
    auto& game = Current();
    auto& entity = game.entities.emplace_back();
    const uint32_t index = game.next++;
    entity.handle = index | (game.serial << modlock::gameinterop::kSerialShift);
    entity.name = name;
    entity.node.owner = entity.memory.data();

    // Link its identity, vtable and body.
    auto* identity = game.Identity(index);
    Write(identity, static_cast<void*>(entity.memory.data()));
    Write(identity + modlock::gameinterop::kIdentityEHandleOffset, entity.handle);
    Write(entity.memory.data(), static_cast<void*>(game.vtable.data()));
    Write(entity.memory.data() + modlock::gameinterop::kIdentityOffset,
          static_cast<void*>(identity));
    Write(entity.memory.data() + kBody, static_cast<void*>(&entity.body));
    return entity.memory.data();
  }

  static void Remove(void* entity) {
    auto& gone = Of(entity);
    Write(Current().Identity(EntityIndexOf(gone.handle)) +
              modlock::gameinterop::kIdentityEHandleOffset,
          modlock::gameinterop::kInvalidEHandleIndex);
  }

  static void Place(Vector& part, const float* value) {
    if (value != nullptr) {
      std::copy_n(value, 3, part.begin());
    }
  }

  static void Teleport(void* entity, const float* position, const float* facing,
                       const float* velocity) {
    auto& moved = Of(entity);
    Place(moved.position, position);
    Place(moved.facing, facing);
    Place(moved.velocity, velocity);
    moved.moved = "teleport";
  }

  static void SetPosition(void* entity, const float* value) {
    Place(Of(entity).position, value);
    Of(entity).moved = "set";
  }

  static void SetFacing(void* entity, const float* value) {
    Place(Of(entity).facing, value);
    Of(entity).moved = "set";
  }

  static void SetVelocity(void* entity, const float* value) { Place(Of(entity).velocity, value); }

  static bool Accept(void* entity, const char* input, void* activator, void*, void* value, int,
                     void*) {
    // Hang a particle below its parent, and take a text's new words.
    auto& target = Of(entity);
    if (std::string_view(input) == "SetParent") {
      auto& parent = Of(activator).node;
      target.node.parent = &parent;
      target.node.sibling = std::exchange(parent.child, &target.node);
    }
    if (std::string_view(input) == "SetMessage") {
      if (Current().refuse_message) {
        return false;
      }
      target.text = static_cast<const char*>(static_cast<const Variant*>(value)->pointer);
    }
    return true;
  }

  static bool WriteMessage(void* entity, const char* message) {
    Of(entity).text = message;
    return true;
  }

  // The offsets of the fields the host reads and writes in an entity.
  static constexpr size_t kTeam = 0x30;
  static constexpr size_t kBody = 0x40;
  static constexpr size_t kSubclass = 0x314;
};

inline std::unique_ptr<Game> current_game;

inline Game& Game::Current() {
  return *current_game;
}

// KeyValues returns key value calls that keep nothing.
inline modlock::gameinterop::KeyValuesCalls KeyValues() {
  modlock::gameinterop::KeyValuesCalls calls;
  calls.create_key_values = []() -> void* {
    return Game::Current().definition.data();
  };
  calls.set_string = [](void*, const modlock::gameinterop::MemberName*, const char*) {
  };
  calls.set_bool = [](void*, const modlock::gameinterop::MemberName*, unsigned char) {
  };
  calls.set_int = [](void*, const modlock::gameinterop::MemberName*, int) {
  };
  calls.set_float = [](void*, const modlock::gameinterop::MemberName*, float) {
  };
  calls.set_color = [](void*, const modlock::gameinterop::MemberName*, uint32_t) {
  };
  calls.set_vector = [](void*, const modlock::gameinterop::MemberName*, const float*) {
  };
  return calls;
}

// Services are the host's services over the fake game.
class Services final : public modlock::wasm::GameServices {
 public:
  Services() {
    // Bind the text and effect factories to the game.
    auto& game = Game::Current();
    WorldTextGameCalls text;
    text.create_entity_by_name = &Game::Create;
    text.entity_system = game.system.data();
    text.queue_spawn_entity = [](void*, void*, void*) {
    };
    text.execute_queued_creation = [](void*) {
    };
    text.accept_input = &Game::Accept;
    text.write_message = &Game::WriteMessage;
    text.key_values = KeyValues();
    text.util_remove = &Game::Remove;
    text_ = std::make_unique<WorldTextGameFactory>(text);

    // Models move through the absolute setters.
    WorldEffectGameCalls effects;
    effects.create_entity_by_name = &Game::Create;
    effects.entity_system = game.system.data();
    effects.queue_spawn_entity = text.queue_spawn_entity;
    effects.execute_queued_creation = text.execute_queued_creation;
    effects.accept_input = &Game::Accept;
    effects.key_values = KeyValues();
    effects.util_remove = &Game::Remove;
    effects.set_abs_origin = &Game::SetPosition;
    effects.set_abs_angles = &Game::SetFacing;
    effects_ = std::make_unique<WorldEffectGameFactory>(effects);

    // Bind the calls that create units, pickups and other entities.
    calls_.entity_system = []() -> std::expected<void*, std::string> {
      return Game::Current().system.data();
    };
    calls_.key_values = KeyValues();
    calls_.find_class = [](void*, const char*, void*) -> void* {
      return Game::Current().entity_class.data();
    };
    calls_.create = &Game::Create;
    calls_.queue = text.queue_spawn_entity;
    calls_.execute = text.execute_queued_creation;
    calls_.remove = &Game::Remove;
    calls_.definition = [](int32_t, uint32_t) -> void* {
      return Game::Current().definition.data();
    };
    calls_.accept_input = &Game::Accept;
    calls_.set_origin = &Game::SetPosition;
    calls_.set_angles = &Game::SetFacing;
    calls_.set_velocity = &Game::SetVelocity;
    calls_.offsets = {.team = Game::kTeam,
                      .subclass = Game::kSubclass,
                      .body = Game::kBody,
                      .scene_node = 0,
                      .scene_owner = offsetof(Entity::Node, owner),
                      .scene_child = offsetof(Entity::Node, child),
                      .scene_sibling = offsetof(Entity::Node, sibling),
                      .scene_parent = offsetof(Entity::Node, parent)};
  }

  std::expected<void*, std::string> EntitySystem() override { return calls_.entity_system(); }

  std::expected<const WorldEntities::Calls*, std::string> EntityCalls() override { return &calls_; }

  std::expected<WorldTextGameFactory*, std::string> Text() override { return text_.get(); }

  std::expected<WorldEffectGameFactory*, std::string> Effects() override { return effects_.get(); }

  void SweepEffects(std::chrono::steady_clock::time_point now) override {
    effects_->Sweep(now + elapsed);
  }

  void InvalidateEffects() override { effects_->InvalidateAfterEngineReset(); }

  // elapsed is how far the game clock runs ahead, for a particle's end cap.
  std::chrono::seconds elapsed{0};

 private:
  WorldEntities::Calls calls_;
  std::unique_ptr<WorldTextGameFactory> text_;
  std::unique_ptr<WorldEffectGameFactory> effects_;
};

// TestSight skips installing the real Windows transmit hook.
class TestSight final : public modlock::wasm::Sight {
 public:
  modlock::Result<> Transmit() override { return {}; }
};

// Update is one player's transmit set, holding every entity until a World
// withholds some.
struct Update {
  explicit Update(int32_t slot) {
    bits.fill(~uint32_t{0});
    uint32_t* pointer = bits.data();
    std::memcpy(info.data(), &pointer, sizeof(pointer));
    std::memcpy(info.data() + TransmitSet::kSlotOffset, &slot, sizeof(slot));
  }

  std::array<uint32_t, TransmitSet::kEntityCount / 32> bits;
  alignas(void*) std::array<uint8_t, TransmitSet::kSlotOffset + 8> info{};
};

// Event returns a call delivering request to the mod's method.
inline Call Event(std::string method, const google::protobuf::MessageLite& request) {
  Call call;
  call.set_method(std::move(method));
  call.set_request(request.SerializeAsString());
  return call;
}

// WorldTest runs a World over a fresh game.
class WorldTest : public ::testing::Test {
 protected:
  WorldTest() {
    current_game = std::make_unique<Game>();
    services_ = std::make_unique<Services>();
    sight_ = std::make_unique<TestSight>();
    world_ = std::make_unique<World>(*services_, *sight_, nullptr);
  }

  ~WorldTest() override {
    world_.reset();
    sight_.reset();
    services_.reset();
    current_game.reset();
  }

  static Game& Now() { return *current_game; }

  // Receives reports whether the client of the player in slot receives the
  // entity handle names.
  bool Receives(int32_t slot, uint32_t handle) {
    Update update(slot);
    TransmitSet set(update.info.data());
    for (auto* source : sight_->Transmitters()) {
      source->Withhold(set, *sight_);
    }
    return set.Sends(handle);
  }

  // Receivers returns which of Ann and Bob receive each entity, such as "AB"
  // for both and "-" for neither.
  std::vector<std::string> Receivers(const std::vector<uint32_t>& handles) {
    std::vector<std::string> result;
    for (const auto handle : handles) {
      std::string who;
      who += Receives(kAnn, handle) ? "A" : "";
      who += Receives(kBob, handle) ? "B" : "";
      result.push_back(who.empty() ? "-" : who);
    }
    return result;
  }

  // Ask makes one call of a mod and returns its error.
  std::string Ask(std::string method, const google::protobuf::MessageLite& request,
                  google::protobuf::MessageLite* response = nullptr) {
    const Reply reply = modlock::wasm::Dispatch(HostCalls{.world = world_.get()},
                                                Event(std::move(method), request));
    if (response != nullptr) {
      EXPECT_TRUE(response->ParseFromString(reply.response()));
    }
    return reply.error();
  }

  // Text places a text and returns its handle.
  uint32_t Text(std::string words) {
    objects::TextOptions options;
    options.set_text(std::move(words));
    options.mutable_position()->set_x(1);
    objects::ObjectResponse response;
    EXPECT_EQ(Ask("CreateText", options, &response), "");
    return response.object();
  }

  // Model places a model and returns its handle.
  uint32_t Model() {
    objects::ModelOptions options;
    options.set_resource("models/crate.vmdl");
    options.mutable_facing()->set_yaw(90);
    objects::ObjectResponse response;
    EXPECT_EQ(Ask("CreateModel", options, &response), "");
    return response.object();
  }

  // Particle starts a particle, below parent when given, and returns its
  // handle.
  uint32_t Particle(uint32_t parent = 0) {
    objects::ParticleOptions options;
    options.set_resource("particles/glow.vpcf");
    if (parent != 0) {
      options.set_parent(parent);
    }
    objects::ObjectResponse response;
    EXPECT_EQ(Ask("CreateParticle", options, &response), "");
    return response.object();
  }

  // Unit spawns a trooper and returns its handle.
  uint32_t Unit() {
    npcs::NpcOptions options;
    options.set_class_name("npc_trooper");
    npcs::NpcResponse response;
    EXPECT_EQ(Ask("SpawnNpc", options, &response), "");
    return response.npc();
  }

  static entities::EntityRequest Named(uint32_t handle) {
    entities::EntityRequest request;
    request.set_entity(handle);
    return request;
  }

  static entities::SetEntityHiddenRequest Hidden(uint32_t handle, int32_t player, bool hidden) {
    entities::SetEntityHiddenRequest request;
    request.set_entity(handle);
    request.set_player(player);
    request.set_hidden(hidden);
    return request;
  }

  static entities::ShowEntityOnlyToRequest OnlyTo(uint32_t handle, int32_t player) {
    entities::ShowEntityOnlyToRequest request;
    request.set_entity(handle);
    request.add_players(player);
    return request;
  }

  std::unique_ptr<Services> services_;
  std::unique_ptr<TestSight> sight_;
  std::unique_ptr<World> world_;
};

}  // namespace world_test
