// Contract tests for what a mod places in the world: the host's own World runs
// over a fake game, and mods built with the previous library and with this one
// make, move, hide and remove one entity of each kind through it.
#include <algorithm>
#include <array>
#include <cstdint>
#include <cstring>
#include <deque>
#include <map>
#include <memory>
#include <optional>
#include <set>
#include <string>
#include <string_view>
#include <vector>

#include "gtest/gtest.h"
#include "tests/mod_source.h"
#include "wasm/game/game.h"
#include "wasm/runtime/instance.h"

namespace {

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
using modlock::wasm::CommandEvent;
using modlock::wasm::CommandResult;
using modlock::wasm::FrameEvent;
using modlock::wasm::HostCalls;
using modlock::wasm::Instance;
using modlock::wasm::Limits;
using modlock::wasm::LogRequest;
using modlock::wasm::Reply;
using modlock::wasm::Runtime;
using modlock::wasm::StartEvent;
using modlock::wasm::World;

using Vector = std::array<float, 3>;

// Slots of the players the tests show and hide entities from.
constexpr int32_t kAnn = 3;
constexpr int32_t kBob = 5;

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

std::unique_ptr<Game> current_game;

Game& Game::Current() {
  return *current_game;
}

// KeyValues returns key value calls that keep nothing.
modlock::gameinterop::KeyValuesCalls KeyValues() {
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

  std::expected<void, std::string> Transmit() override { return {}; }

  // elapsed is how far the game clock runs ahead, for a particle's end cap.
  std::chrono::seconds elapsed{0};

 private:
  WorldEntities::Calls calls_;
  std::unique_ptr<WorldTextGameFactory> text_;
  std::unique_ptr<WorldEffectGameFactory> effects_;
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
Call Event(std::string method, const google::protobuf::MessageLite& request) {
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
    world_ = std::make_unique<World>(*services_, nullptr);
  }

  ~WorldTest() override {
    world_.reset();
    services_.reset();
    current_game.reset();
  }

  static Game& Now() { return *current_game; }

  // Receives reports whether the client of the player in slot receives the
  // entity handle names.
  bool Receives(int32_t slot, uint32_t handle) {
    Update update(slot);
    TransmitSet set(update.info.data());
    for (auto* source : services_->TransmitSources()) {
      source->Withhold(set, services_->CameraSources());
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
  std::unique_ptr<World> world_;
};

// ModTest runs a mod whose chat commands each take one step in the life of a
// model, a text, a particle, a unit, a pickup and a plain entity.
class ModTest : public WorldTest {
 protected:
  // Start loads runtime's module and starts the mod in source.
  void Start(const char* module, std::string source) {
    auto loaded = Instance::Load(runtime_, ReadFile(module), Limits{}, [this](const Call& call) {
      // Keep each log line, and answer the rest from the world.
      if (call.method() == "Log") {
        LogRequest line;
        line.ParseFromString(call.request());
        log_.push_back(line.message());
        return Reply();
      }
      calls_.insert(call.method());
      auto reply = modlock::wasm::Dispatch(HostCalls{.world = world_.get()}, call);
      if (!reply.error().empty()) {
        errors_.push_back(call.method() + ": " + reply.error());
      }
      return reply;
    });
    ASSERT_TRUE(loaded) << loaded.error();
    instance_ = std::move(*loaded);
    StartEvent start;
    start.set_source(std::move(source));
    const auto started = instance_->Deliver(Event("Start", start));
    ASSERT_TRUE(started) << started.error();
    ASSERT_EQ(started->error(), "");
    calls_.clear();
    errors_.clear();
  }

  // Run has Bob type a command and returns what the mod logged of it.
  std::string Run(std::string line) {
    // The mod claims the command, and its handler runs on the next frame.
    log_.clear();
    errors_.clear();
    CommandEvent command;
    command.set_player(kBob);
    command.set_line(line);
    const auto claimed = instance_->Deliver(Event("Command", command));
    EXPECT_TRUE(claimed) << claimed.error();
    CommandResult result;
    EXPECT_TRUE(claimed && result.ParseFromString(claimed->response()) && result.claimed());

    // Run the frame, for the mod and then for its world.
    FrameEvent frame;
    frame.set_tick(++tick_);
    const auto framed = instance_->Deliver(Event("Frame", frame));
    EXPECT_TRUE(framed) << framed.error();
    world_->Frame();
    EXPECT_EQ(log_.size(), 1U);
    return log_.empty() ? "" : log_.front();
  }

  // Made returns the handles of the six entities the mod's make step placed.
  static std::vector<uint32_t> Made() {
    std::vector<uint32_t> handles;
    for (const char* name : {"prop_dynamic_override", "point_worldtext", "info_particle_system",
                             "npc_trooper", "citadel_item_pickup_idol", "prop_dynamic"}) {
      handles.push_back(Now().Only(name));
    }
    return handles;
  }

  Runtime runtime_;
  std::unique_ptr<Instance> instance_;
  std::vector<std::string> log_;
  std::vector<std::string> errors_;
  std::set<std::string> calls_;
  int32_t tick_ = 0;
};

using Strings = std::vector<std::string>;

TEST_F(ModTest, AModOfThePreviousLibraryKeepsWorking) {
  // Make one of each kind. A text answers no entity, as before.
  const auto source = ReadFile(ENTITIES_PREVIOUS_JS);
  ASSERT_NO_FATAL_FAILURE(Start(QUICKJS_WASM, {source.begin(), source.end()}));
  EXPECT_EQ(Run("make"), "make true true true true true true true false true true");
  EXPECT_EQ(errors_, Strings{"ObjectEntity: the object is text, which has no entity"});
  const auto made = Made();
  EXPECT_EQ(Now().Living(), made.size());
  EXPECT_EQ(Now().Find(made[1]).text, "one");
  EXPECT_EQ(Now().Find(made[3]).position, (Vector{10, 11, 12}));

  // Move each one, in the way its kind moves.
  EXPECT_EQ(Run("move"), "move true true true true true true");
  EXPECT_EQ(errors_, Strings{});
  Strings moved;
  for (const auto handle : made) {
    moved.push_back(Now().Find(handle).moved);
  }
  EXPECT_EQ(moved, (Strings{"set", "teleport", "teleport", "set", "teleport", "teleport"}));
  for (const size_t each : {0, 1, 2, 3, 4}) {
    EXPECT_EQ(Now().Find(made[each]).position, (Vector{100, 200, 300})) << each;
  }

  // A part the mod left out stays, but this call turns a text to zero angles.
  EXPECT_EQ(Now().Find(made[0]).facing, (Vector{0, 90, 0}));
  EXPECT_EQ(Now().Find(made[1]).facing, (Vector{0, 0, 0}));
  EXPECT_EQ(Now().Find(made[2]).facing, (Vector{0, 45, 0}));
  EXPECT_EQ(Now().Find(made[3]).velocity, (Vector{5, 0, 0}));
  EXPECT_EQ(Now().Find(made[5]).position, (Vector{16, 17, 18}));
  EXPECT_EQ(Now().Find(made[5]).facing, (Vector{0, 60, 0}));

  // Change the text's words.
  EXPECT_EQ(Run("rename"), "rename true");
  EXPECT_EQ(Now().Find(made[1]).text, "two");

  // Hide the objects from Bob, then show them again.
  EXPECT_EQ(Run("hide"), "hide true true true");
  EXPECT_EQ(Receivers(made), (Strings{"A", "A", "A", "AB", "AB", "AB"}));
  EXPECT_EQ(Run("reveal"), "reveal true true true");
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));

  // Show every one only to Bob, then to everyone.
  EXPECT_EQ(Run("only"), "only true true true true true true");
  EXPECT_EQ(Receivers(made), (Strings{"B", "B", "B", "B", "B", "B"}));
  EXPECT_EQ(Run("all"), "all true true true true true true");
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));

  // Remove them. The particle's entity stays until its end cap has played.
  EXPECT_EQ(Run("remove"), "remove true true true true true true false false");
  EXPECT_EQ(errors_, Strings{"MoveObject: no object has that identifier"});
  EXPECT_EQ(Now().Living(), 1U);
  services_->elapsed = std::chrono::seconds(3);
  world_->Frame();
  EXPECT_EQ(Now().Living(), 0U);
}

TEST_F(ModTest, StoppingAModOfThePreviousLibraryLeavesNothing) {
  // Make one of each kind, shown only to Bob.
  const auto source = ReadFile(ENTITIES_PREVIOUS_JS);
  ASSERT_NO_FATAL_FAILURE(Start(QUICKJS_WASM, {source.begin(), source.end()}));
  Run("make");
  Run("only");
  const auto made = Made();

  // Stop the mod: nothing it made stays, and no limit outlives it.
  instance_.reset();
  world_->Clear();
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));
  services_->elapsed = std::chrono::seconds(3);
  world_->Frame();
  EXPECT_EQ(Now().Living(), 0U);
}

// Library is a language whose current library runs the mod in ENTITIES_MOD.
struct Library {
  const char* name;
  const char* module;
  std::string (*source)();
};

// LuauMod packs the mod with the Luau library.
std::string LuauMod() {
  const std::string library = LUAU_LIBRARY;
  return Zip({
      {"main.luau", Text(ENTITIES_MOD "/main.luau")},
      {"@modlock/init.luau", Text(library + "/init.luau")},
      {"@modlock/wire.luau", Text(library + "/wire.luau")},
  });
}

// PythonMod packs the mod with the Python library.
std::string PythonMod() {
  const std::string library = PYTHON_LIBRARY;
  return Zip({
      {"main.py", Text(ENTITIES_MOD "/main.py")},
      {"modlock/__init__.py", Text(library + "/__init__.py")},
      {"modlock/heroes.py", Text(library + "/heroes.py")},
      {"modlock/wire.py", Text(library + "/wire.py")},
  });
}

// LibraryTest runs the mod that reaches every kind through Entity's methods.
class LibraryTest : public ModTest, public ::testing::WithParamInterface<Library> {};

INSTANTIATE_TEST_SUITE_P(Libraries, LibraryTest,
                         ::testing::Values(Library{"Luau", LUAU_WASM, &LuauMod},
                                           Library{"Python", PYTHON_WASM, &PythonMod}),
                         [](const auto& test) { return test.param.name; });

TEST_P(LibraryTest, EntityServesEveryKind) {
  // Make one of each kind.
  ASSERT_NO_FATAL_FAILURE(Start(GetParam().module, GetParam().source()));
  EXPECT_EQ(Run("make"), "make true true");
  EXPECT_EQ(errors_, Strings{});
  const auto made = Made();
  EXPECT_EQ(Now().Living(), made.size());

  // One call moves them all, each in the way its kind moves.
  const std::string all = " true true true true true true";
  EXPECT_EQ(Run("move"), "move" + all);
  Strings moved;
  for (const auto handle : made) {
    const auto& entity = Now().Find(handle);
    moved.push_back(entity.moved);
    EXPECT_EQ(entity.position, (Vector{100, 200, 300})) << entity.name;
    EXPECT_EQ(entity.facing, (Vector{0, 30, 0})) << entity.name;
    EXPECT_EQ(entity.velocity, (Vector{5, 0, 0})) << entity.name;
  }
  EXPECT_EQ(moved[3], "set");

  // A part the mod leaves out stays.
  EXPECT_EQ(Run("turn"), "turn" + all);
  for (const auto handle : made) {
    const auto& entity = Now().Find(handle);
    EXPECT_EQ(entity.position, (Vector{100, 200, 300})) << entity.name;
    EXPECT_EQ(entity.facing, (Vector{0, 60, 0})) << entity.name;
  }

  // A kind keeps the calls that are its own.
  EXPECT_EQ(Run("rename"), "rename true");
  EXPECT_EQ(Now().Find(made[1]).text, "two");

  // Hide every one from Bob, a unit and a pickup included, and show it again.
  EXPECT_EQ(Run("hide"), "hide" + all);
  EXPECT_EQ(Receivers(made), (Strings{"A", "A", "A", "A", "A", "A"}));
  EXPECT_EQ(Run("reveal"), "reveal" + all);
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));

  // Show every one only to Bob, then to everyone.
  EXPECT_EQ(Run("only"), "only" + all);
  EXPECT_EQ(Receivers(made), (Strings{"B", "B", "B", "B", "B", "B"}));
  EXPECT_EQ(Run("all"), "all" + all);
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));

  // Remove them. The particle's entity stays until its end cap has played.
  EXPECT_EQ(Run("remove"), "remove" + all);
  EXPECT_EQ(errors_, Strings{});
  EXPECT_EQ(Now().Living(), 1U);
  services_->elapsed = std::chrono::seconds(3);
  EXPECT_EQ(Run("gone"), "gone false false");
  EXPECT_EQ(errors_, Strings{"MoveEntity: no live entity has that handle"});
  EXPECT_EQ(Now().Living(), 0U);

  // The library reached no call that is deprecated.
  EXPECT_EQ(calls_,
            (std::set<std::string>{"CreateEntity", "CreateModel", "CreateParticle", "CreatePickup",
                                   "CreateText", "MoveEntity", "PickupPresent", "RemoveEntity",
                                   "SetEntityHidden", "SetText", "ShowEntityOnlyTo",
                                   "ShowEntityToAll", "SpawnNpc"}));
}

TEST_P(LibraryTest, StoppingTheModLeavesNothing) {
  // Make one of each kind, shown only to Bob.
  ASSERT_NO_FATAL_FAILURE(Start(GetParam().module, GetParam().source()));
  EXPECT_EQ(Run("make"), "make true true");
  Run("only");
  const auto made = Made();

  // Stop the mod: nothing it made stays, and no limit outlives it.
  instance_.reset();
  world_->Clear();
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));
  services_->elapsed = std::chrono::seconds(3);
  world_->Frame();
  EXPECT_EQ(Now().Living(), 0U);
}

TEST_F(WorldTest, AnObjectsNumberIsItsEntityHandle) {
  const auto model = Model();
  const auto text = Text("one");
  EXPECT_TRUE(Now().Live(model));
  EXPECT_EQ(Now().Find(model).name, "prop_dynamic_override");
  EXPECT_TRUE(Now().Live(text));
  EXPECT_EQ(Now().Find(text).name, "point_worldtext");
}

TEST_F(WorldTest, MoveEntityKeepsEachKindsWay) {
  // Turn one of each kind in place.
  const std::vector<std::pair<uint32_t, std::string>> placed{
      {Model(), "set"}, {Text("one"), "teleport"}, {Particle(), "teleport"}, {Unit(), "set"}};
  for (const auto& [handle, way] : placed) {
    const auto before = Now().Find(handle).position;
    entities::MoveEntityRequest turn;
    turn.set_entity(handle);
    turn.mutable_facing()->set_yaw(30);
    EXPECT_EQ(Ask("MoveEntity", turn), "");
    EXPECT_EQ(Now().Find(handle).position, before);
    EXPECT_EQ(Now().Find(handle).facing, (Vector{0, 30, 0}));
    EXPECT_EQ(Now().Find(handle).moved, way);

    // Place it without turning it, and give it a velocity.
    entities::MoveEntityRequest place;
    place.set_entity(handle);
    place.mutable_position()->set_x(8);
    place.mutable_velocity()->set_z(9);
    EXPECT_EQ(Ask("MoveEntity", place), "");
    EXPECT_EQ(Now().Find(handle).position, (Vector{8, 0, 0}));
    EXPECT_EQ(Now().Find(handle).facing, (Vector{0, 30, 0}));
    EXPECT_EQ(Now().Find(handle).velocity, (Vector{0, 0, 9}));

    // Once it is gone there is nothing to move. A removed particle stays
    // until its end cap has played.
    EXPECT_EQ(Ask("RemoveEntity", Named(handle)), "");
    services_->elapsed = std::chrono::seconds(3);
    world_->Frame();
    EXPECT_EQ(Ask("MoveEntity", place), "no live entity has that handle");
  }
}

TEST_F(WorldTest, OnlyTheModsOwnEntitiesAreHiddenOrRemoved) {
  // Any live entity moves, as a projectile or a hero does.
  const auto hero = Game::Of(Game::Create(nullptr, "player", -1)).handle;
  entities::MoveEntityRequest move;
  move.set_entity(hero);
  move.mutable_position()->set_x(8);
  EXPECT_EQ(Ask("MoveEntity", move), "");
  EXPECT_EQ(Now().Find(hero).position, (Vector{8, 0, 0}));

  // Nothing else touches what the mod did not create.
  const std::string refused = "the mod did not create the entity";
  EXPECT_EQ(Ask("RemoveEntity", Named(hero)), refused);
  EXPECT_EQ(Ask("SetEntityHidden", Hidden(hero, kBob, true)), refused);
  EXPECT_EQ(Ask("ShowEntityOnlyTo", OnlyTo(hero, kAnn)), refused);
  EXPECT_EQ(Ask("ShowEntityToAll", Named(hero)), refused);
  EXPECT_TRUE(Now().Live(hero));
  EXPECT_EQ(Receivers({hero}), Strings{"AB"});

  // The object calls still take objects alone.
  objects::ObjectRequest object;
  object.set_object(Unit());
  EXPECT_EQ(Ask("RemoveObject", object), "no object has that identifier");
  EXPECT_TRUE(Now().Live(object.object()));
}

TEST_F(WorldTest, AHiddenEntityStaysHiddenWhileItRetires) {
  // Hide a unit from Bob, then remove it.
  const auto unit = Unit();
  EXPECT_EQ(Ask("SetEntityHidden", Hidden(unit, kBob, true)), "");
  EXPECT_EQ(Receivers({unit}), Strings{"A"});
  EXPECT_EQ(Ask("RemoveEntity", Named(unit)), "");

  // Until a frame finds it gone, its index stays kept from Bob alone.
  EXPECT_EQ(Receivers({unit}), Strings{"A"});
  world_->Frame();
  EXPECT_EQ(Receivers({unit}), Strings{"AB"});
}

TEST_F(WorldTest, ALimitEndsWithItsEntityAndPlayer) {
  // A unit the game removes takes its limit with it, so whatever takes its
  // index next reaches everyone.
  const auto unit = Unit();
  EXPECT_EQ(Ask("SetEntityHidden", Hidden(unit, kBob, true)), "");
  Game::Remove(Now().Find(unit).memory.data());
  world_->Frame();
  EXPECT_EQ(Receivers({unit}), Strings{"AB"});

  // Whoever takes Bob's slot sees every entity but those shown only to him.
  const auto hidden = Model();
  const auto shown = Model();
  EXPECT_EQ(Ask("SetEntityHidden", Hidden(hidden, kBob, true)), "");
  EXPECT_EQ(Ask("ShowEntityOnlyTo", OnlyTo(shown, kBob)), "");
  EXPECT_EQ(Receivers({hidden, shown}), (Strings{"A", "B"}));
  world_->Leave(kBob);
  EXPECT_EQ(Receivers({hidden, shown}), (Strings{"AB", "-"}));
}

TEST_F(WorldTest, HidingAModelHidesWhatIsParentedToIt) {
  // Hang a trail on a model in a world that holds only objects.
  const auto model = Model();
  const auto trail = Particle(model);
  EXPECT_EQ(Ask("SetEntityHidden", Hidden(model, kBob, true)), "");
  EXPECT_EQ(Receivers({model, trail}), (Strings{"A", "A"}));
}

TEST_F(WorldTest, ATextKeepsItsNumberAndLimitsWhenItIsBuiltAgain) {
  // Hide one text from Bob and show another only to him.
  const auto hidden = Text("one");
  const auto shown = Text("one");
  EXPECT_EQ(Ask("SetEntityHidden", Hidden(hidden, kBob, true)), "");
  EXPECT_EQ(Ask("ShowEntityOnlyTo", OnlyTo(shown, kBob)), "");

  // One refuses its new words, and the game removed the other. Its index is
  // free for anyone while it is gone.
  Now().refuse_message = true;
  Game::Remove(Now().Find(shown).memory.data());
  world_->Frame();
  EXPECT_EQ(Receivers({shown}), Strings{"AB"});

  // Both come back as new entities with the limits they had.
  std::vector<uint32_t> rebuilt;
  for (const auto text : {hidden, shown}) {
    objects::SetTextRequest words;
    words.set_object(text);
    words.set_text("two");
    EXPECT_EQ(Ask("SetText", words), "");
    EXPECT_FALSE(Now().Live(text));
    rebuilt.push_back(Now().entities.back().handle);
  }
  world_->Frame();
  EXPECT_EQ(Receivers(rebuilt), (Strings{"A", "B"}));

  // The number still names it: Bob sees both, and both can go.
  EXPECT_EQ(Ask("SetEntityHidden", Hidden(hidden, kBob, false)), "");
  EXPECT_EQ(Ask("ShowEntityToAll", Named(shown)), "");
  EXPECT_EQ(Receivers(rebuilt), (Strings{"AB", "AB"}));
  for (const auto text : {hidden, shown}) {
    entities::AliveResponse removed;
    EXPECT_EQ(Ask("RemoveEntity", Named(text), &removed), "");
    EXPECT_TRUE(removed.alive());
  }
  EXPECT_EQ(Now().Living(), 0U);
}

TEST_F(WorldTest, TheWorldsEndRemovesEveryKind) {
  // End a world that holds an object and a unit.
  Model();
  Unit();
  EXPECT_EQ(Now().Living(), 2U);
  world_->WorldEnding();
  EXPECT_EQ(Now().Living(), 0U);
}

}  // namespace
