#include "modlock/render/world_effect_game_factory.h"

#include <gtest/gtest.h>

#include <algorithm>
#include <array>
#include <chrono>
#include <cstdint>
#include <limits>
#include <memory>
#include <string>
#include <utility>
#include <vector>

#include "tests/entity_list_fixture.h"

namespace {
using modlock::render::WorldEffectGameCalls;
using modlock::render::WorldEffectGameFactory;

std::vector<std::string> steps;
int removes = 0;
bool accept_result = true;
bool create_result = true;
alignas(16) std::array<void*, 200> vtable;
alignas(16) std::array<void*, 4> entity;
modlock::test_support::FakeEntityList entity_list;

void* Create(void*, const char* name, int) {
  steps.emplace_back(std::string("create:") + name);
  return create_result ? entity.data() : nullptr;
}

void Teleport(void*, const float* p, const float*, const float*) {
  steps.emplace_back("teleport:" + std::to_string(static_cast<int>(p[0])));
}

void SetOrigin(void*, const float* p) {
  steps.emplace_back("move:" + std::to_string(static_cast<int>(p[0])));
}

void Queue(void*, void*, void*) {
  steps.emplace_back("queue");
}

void Execute(void*) {
  steps.emplace_back("execute");
}

bool Accept(void*, const char* input, void*, void*, void* value, int, void*) {
  const auto* variant = static_cast<const char*>(value);
  (void)variant;
  steps.emplace_back(std::string("input:") + input);
  return accept_result;
}

void* MakeKv() {
  steps.emplace_back("keyvalues");
  return reinterpret_cast<void*>(0x2200);
}

void* SetKeyValue(void*, const modlock::gameinterop::MemberName* name, unsigned char) {
  return const_cast<modlock::gameinterop::MemberName*>(name);
}

void SetString(void*, const modlock::gameinterop::MemberName* name, const char* value) {
  steps.emplace_back(std::string("kv:") + name->string + "=" + value);
}

void SetBool(void*, const modlock::gameinterop::MemberName* name, unsigned char value) {
  steps.emplace_back(std::string("kv:") + name->string + "=" + (value ? "1" : "0"));
}

void Remove(void*) {
  ++removes;
  steps.emplace_back("remove");
}

WorldEffectGameCalls Calls() {
  // Build a fake entity with Teleport in slot 163, live in the entity list.
  vtable.fill(nullptr);
  vtable[163] = reinterpret_cast<void*>(&Teleport);
  entity.fill(nullptr);
  entity[0] = vtable.data();
  entity_list.Link(entity.data());

  // Point each engine call at its recorder.
  WorldEffectGameCalls calls;
  calls.create_entity_by_name = &Create;
  calls.entity_system = entity_list.System();
  calls.queue_spawn_entity = &Queue;
  calls.execute_queued_creation = &Execute;
  calls.accept_input = &Accept;
  calls.util_remove = &Remove;
  calls.set_abs_origin = &SetOrigin;
  calls.set_abs_angles = [](void*, const float*) {
  };

  // Record each keyvalue setter.
  calls.key_values.create_key_values = &MakeKv;
  calls.key_values.set_key_value = &SetKeyValue;
  calls.key_values.set_string = &SetString;
  calls.key_values.set_bool = &SetBool;

  // Record numbers, colors and vectors by name.
  calls.key_values.set_int = [](void*, const modlock::gameinterop::MemberName* name, int value) {
    steps.emplace_back(std::string("kv:") + name->string + "=" + std::to_string(value));
  };
  calls.key_values.set_float = [](void*, const modlock::gameinterop::MemberName* name,
                                  float value) {
    steps.emplace_back(std::string("kv:") + name->string + "=" + std::to_string(value));
  };
  calls.key_values.set_color = [](void*, const modlock::gameinterop::MemberName* name,
                                  uint32_t value) {
    steps.emplace_back(std::string("kv:") + name->string + "=" + std::to_string(value));
  };
  calls.key_values.set_vector = [](void*, const modlock::gameinterop::MemberName* name,
                                   const float* value) {
    steps.emplace_back(std::string("kv:") + name->string + "=" + std::to_string(value[0]));
  };
  return calls;
}

class EffectTest : public ::testing::Test {
 protected:
  void SetUp() override {
    steps.clear();
    removes = 0;
    accept_result = true;
    create_result = true;
    factory = std::make_unique<WorldEffectGameFactory>(Calls());
  }

  // Did reports whether step ran.
  static bool Did(const std::string& step) {
    return std::find(steps.begin(), steps.end(), step) != steps.end();
  }

  std::unique_ptr<WorldEffectGameFactory> factory;
};

TEST_F(EffectTest, CreatesMovesAndRemovesOneNativeEffect) {
  // Create an effect at a point.
  modlock::geometry::Vec3 at;
  at.set_x(4);
  at.set_y(5);
  at.set_z(6);
  auto effect = factory->Create(modlock::render::ParticleSettings{
      .resource = "particles/environment/powerup_spawner_ambient.vpcf", .origin = at});
  ASSERT_TRUE(effect) << effect.error();
  ASSERT_EQ(steps, (std::vector<std::string>{
                       "create:info_particle_system", "teleport:4", "keyvalues",
                       "kv:effect_name=particles/environment/powerup_spawner_ambient.vpcf",
                       "kv:start_active=1", "queue", "execute", "input:Start"}));

  // Move it, then remove it: the end cap plays and the entity stays until
  // the end cap has had time to run.
  at.set_x(8);
  effect->get()->Move(at, std::nullopt);
  EXPECT_EQ(steps.back(), "teleport:8");
  effect->get()->Remove();
  effect->reset();
  EXPECT_EQ(steps.back(), "input:StopPlayEndCap");
  const auto now = std::chrono::steady_clock::now();
  factory->Sweep(now);
  EXPECT_EQ(removes, 0);
  factory->Sweep(now + std::chrono::seconds(3));
  EXPECT_EQ(removes, 1);
  factory->Sweep(now + std::chrono::seconds(6));
  EXPECT_EQ(removes, 1);
}

// The live resolver exposes allocate/construct/member calls, without typed setters.
TEST_F(EffectTest, UsesTheNativeFreshMemberSurface) {
  // Keep the fresh member surface's storage alive across calls.
  static std::array<std::uint64_t, 7> storage;
  static std::array<std::uint64_t, 2> member;

  // Swap the recorded keyvalue calls for the fresh member surface.
  auto calls = Calls();
  calls.key_values = {};
  calls.key_values.allocate = [](size_t) -> void* {
    return storage.data();
  };
  calls.key_values.construct_key_values = [](void* memory, void*, unsigned char) -> void* {
    return memory;
  };
  calls.key_values.set_key_value = [](void*, const modlock::gameinterop::MemberName*,
                                      unsigned char) -> void* {
    member = {4, 0};
    return member.data();
  };

  // The effect still starts and removes once.
  WorldEffectGameFactory native_factory(calls);
  auto effect = native_factory.Create(modlock::render::ParticleSettings{
      .resource = "particles/environment/powerup_spawner_ambient.vpcf"});
  ASSERT_TRUE(effect) << effect.error();
  EXPECT_EQ(steps.back(), "input:Start");
  effect->reset();
  native_factory.Sweep(std::chrono::steady_clock::time_point::max());
  EXPECT_EQ(removes, 1);
}

TEST_F(EffectTest, RejectsUnshippedEffectWithoutSpawning) {
  // An effect the game does not ship is refused before anything spawns.
  auto effect = factory->Create(modlock::render::ParticleSettings{.resource = "custom.vpcf"});
  ASSERT_FALSE(effect);
  EXPECT_NE(effect.error().find("not one of the shipped"), std::string::npos);
  EXPECT_TRUE(steps.empty());
  EXPECT_EQ(removes, 0);
}

TEST_F(EffectTest, RefusedSettingsCreateNoEntity) {
  // Each setting is one that a spawned particle would refuse.
  using Settings = modlock::render::ParticleSettings;
  static constexpr float nan = std::numeric_limits<float>::quiet_NaN();
  static constexpr std::uint32_t dead = modlock::test_support::FakeEntityList::kHandle + 0x8000;
  const std::pair<const char*, void (*)(Settings&)> cases[] = {
      {"control point entity is no longer live",
       [](Settings& settings) { settings.control_points.push_back({1, dead}); }},
      {"parent is no longer live", [](Settings& settings) { settings.parent = dead; }},
      {"transform is not finite", [](Settings& settings) { settings.angles = {0, nan, 0}; }},
      {"tint control point",
       [](Settings& settings) { settings.tint.emplace().control_point = 64; }},
      {"data control point",
       [](Settings& settings) { settings.data.emplace().value = {nan, 0, 0}; }},
  };

  // None reaches the engine, so none leaves an entity that never spawned.
  for (const auto& [want, spoil] : cases) {
    Settings settings{.resource = "particles/generic/generic_ping_ground_arrow.vpcf"};
    spoil(settings);
    auto particle = factory->CreateParticle(settings);
    ASSERT_FALSE(particle) << want;
    EXPECT_NE(particle.error().find(want), std::string::npos) << particle.error();
    EXPECT_TRUE(steps.empty()) << want;
    EXPECT_EQ(removes, 0) << want;
  }
}

// Only the spawn call frees keyvalues, so a creation that fails before it must
// not have built any.
TEST_F(EffectTest, FailedParticleBuildsNoKeyValues) {
  const modlock::render::ParticleSettings settings{
      .resource = "particles/environment/powerup_spawner_ambient.vpcf"};
  create_result = false;
  EXPECT_FALSE(factory->CreateParticle(settings));
  EXPECT_FALSE(Did("keyvalues"));
  EXPECT_FALSE(Did("queue"));
  EXPECT_EQ(removes, 0);

  create_result = true;
  entity_list.Delete();
  EXPECT_FALSE(factory->CreateParticle(settings));
  EXPECT_FALSE(Did("keyvalues"));
  EXPECT_FALSE(Did("queue"));
  EXPECT_EQ(removes, 1);
}

TEST_F(EffectTest, FailedModelBuildsNoKeyValuesAndLeavesNoEntity) {
  // The engine creates no entity.
  const modlock::render::WorldModelSettings settings{
      .resource = "models/props_gameplay/crate_wood_small.vmdl"};
  create_result = false;
  EXPECT_FALSE(factory->CreateModel(settings));
  EXPECT_FALSE(Did("keyvalues"));
  EXPECT_EQ(removes, 0);

  // The entity it creates has no live handle.
  create_result = true;
  entity_list.Delete();
  EXPECT_FALSE(factory->CreateModel(settings));
  EXPECT_FALSE(Did("keyvalues"));
  EXPECT_EQ(removes, 1);

  // The keyvalues do not build, so the entity goes unspawned.
  auto calls = Calls();
  calls.key_values.set_string = nullptr;
  removes = 0;
  EXPECT_FALSE(WorldEffectGameFactory(calls).CreateModel(settings));
  EXPECT_FALSE(Did("queue"));
  EXPECT_EQ(removes, 1);
}

TEST_F(EffectTest, FailedStartRemovesCreatedEntity) {
  // A refused Start removes the entity it created.
  accept_result = false;
  auto effect = factory->Create(modlock::render::ParticleSettings{
      .resource = "particles/generic/generic_ping_ground_arrow.vpcf"});
  ASSERT_FALSE(effect);
  EXPECT_NE(effect.error().find("rejected Start"), std::string::npos);
  EXPECT_EQ(removes, 1);
}

TEST_F(EffectTest, InvalidationNeverCallsEngineRemove) {
  // Invalidation forgets the entity without removing it.
  auto effect = factory->Create(modlock::render::ParticleSettings{
      .resource = "particles/environment/powerup_spawner_ambient_beam.vpcf"});
  ASSERT_TRUE(effect);
  effect->get()->InvalidateAfterEngineReset();
  effect->reset();
  EXPECT_EQ(removes, 0);
}

TEST_F(EffectTest, ConfiguredParticleCanStartPausedAndChangePlaybackWithoutRespawning) {
  // Create a paused, turned particle.
  modlock::render::ParticleSettings settings;
  settings.resource = "particles/generic/generic_ping_ground_arrow.vpcf";
  settings.start_active = false;
  settings.angles = {10, 20, 30};
  auto particle = factory->CreateParticle(settings);
  ASSERT_TRUE(particle) << particle.error();
  EXPECT_EQ(steps.back(), "execute");

  // Start, stop and detach each send one input.
  ASSERT_TRUE(particle->get()->Start());
  EXPECT_EQ(steps.back(), "input:Start");
  ASSERT_TRUE(particle->get()->Stop());
  EXPECT_EQ(steps.back(), "input:StopPlayEndCap");
  ASSERT_TRUE(particle->get()->Detach());
  EXPECT_EQ(steps.back(), "input:ClearParent");

  // A removed particle sends nothing more.
  particle->get()->Remove();
  const auto count = steps.size();
  EXPECT_FALSE(particle->get()->Start());
  EXPECT_FALSE(particle->get()->Stop());
  EXPECT_FALSE(particle->get()->Transform(settings.origin, settings.angles));
  EXPECT_EQ(steps.size(), count);
  particle->reset();
  factory->Sweep(std::chrono::steady_clock::time_point::max());
  EXPECT_EQ(removes, 1);
}

TEST_F(EffectTest, ConfiguredParticleAcceptsOtherGameResourcesButRejectsPathTraversal) {
  // Another game resource is accepted.
  modlock::render::ParticleSettings settings;
  settings.resource = "particles/test/another_effect.vpcf";
  auto particle = factory->CreateParticle(settings);
  ASSERT_TRUE(particle) << particle.error();
  particle->reset();

  // A path out of the particles tree is refused.
  steps.clear();
  settings.resource = "particles/../../other.vpcf";
  EXPECT_FALSE(factory->CreateParticle(settings));
  EXPECT_TRUE(steps.empty());
}

TEST_F(EffectTest, VisualModelDisablesCollisionAndOwnsItsLifetime) {
  // Create a glowing, half translucent model with collision off.
  const modlock::render::WorldModelSettings settings{
      .resource = "models/npc/boss_tier_01_brazier_guardian/boss_tier_01_brazier_guardian.vmdl",
      .scale = 0.22f,
      .color_rgba = 0x8020ff40u,
      .glow = true};
  auto model = factory->CreateModel(settings);
  ASSERT_TRUE(model) << model.error();

  // Each keyvalue was set before the spawn.
  for (const auto* expected :
       {"create:prop_dynamic_override", "kv:classname=prop_dynamic_override", "kv:solid=0",
        "kv:spawnflags=1792", "kv:scales=0.220000", "kv:rendermode=1", "kv:renderamt=128",
        "kv:glowstate=3", "kv:glowrange=0"}) {
    EXPECT_NE(std::find(steps.begin(), steps.end(), expected), steps.end()) << expected;
  }
  EXPECT_EQ(steps.back(), "execute");

  // Moving it sets its origin without a warp.
  modlock::geometry::Vec3 origin;
  origin.set_x(42);
  model->get()->Move(origin, std::nullopt);
  EXPECT_EQ(steps.back(), "move:42");

  // Destruction removes it once; invalidation forgets it.
  model->reset();
  EXPECT_EQ(removes, 1);
  model = factory->CreateModel(settings);
  ASSERT_TRUE(model);
  model->get()->InvalidateAfterEngineReset();
  model->reset();
  EXPECT_EQ(removes, 1);

  // A model the engine removed first neither moves nor is removed again.
  model = factory->CreateModel(settings);
  ASSERT_TRUE(model);
  entity_list.Delete();
  model->get()->Move(origin, std::nullopt);
  EXPECT_EQ(steps.back(), "execute");
  EXPECT_FALSE(model->get()->Handle());
  model->reset();
  EXPECT_EQ(removes, 1);
}

TEST_F(EffectTest, SolidModelCollidesThroughItsPhysicsShape) {
  auto model = factory->CreateModel(modlock::render::WorldModelSettings{
      .resource = "models/props_gameplay/crate_wood_small.vmdl", .solid = true});
  ASSERT_TRUE(model) << model.error();
  for (const auto* expected : {"kv:solid=6", "kv:spawnflags=1536"}) {
    EXPECT_NE(std::find(steps.begin(), steps.end(), expected), steps.end()) << expected;
  }
}

TEST_F(EffectTest, FogVolumesRemoveOnceAndInvalidateWithTheirWorld) {
  // Create a fog controller and a volume.
  auto controller = factory->CreateFogController({}, 8192);
  ASSERT_TRUE(controller) << controller.error();
  auto volume = factory->CreateFogVolume({}, {0, 90, 0}, {1600, -8192, -4096}, {8192, 8192, 4096},
                                         4, {12, 85, 55});
  ASSERT_TRUE(volume) << volume.error();

  // Each keyvalue was set.
  for (const auto* expected :
       {"create:env_volumetric_fog_controller", "create:env_volumetric_fog_volume", "kv:IsMaster=1",
        "kv:box_mins=1600.000000", "kv:FogStrength=4.000000", "kv:OverrideTintColor=1",
        "kv:FogSunLightStrength=1.000000"}) {
    EXPECT_NE(std::find(steps.begin(), steps.end(), expected), steps.end()) << expected;
  }

  // The volume removes once; the invalidated controller does not remove.
  volume->get()->Remove();
  volume->reset();
  EXPECT_EQ(removes, 1);
  controller->get()->InvalidateAfterEngineReset();
  controller->reset();
  EXPECT_EQ(removes, 1);
}

}  // namespace
