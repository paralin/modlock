// Contract tests for what a mod places in the world: the host's own World runs
// over a fake game, and its calls make, move, hide and remove entities of each
// kind.
#include <chrono>
#include <cstdint>
#include <limits>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "gtest/gtest.h"
#include "tests/wasm/world/world_fixture.h"

namespace world_test {

namespace {

TEST_F(WorldTest, AnObjectsNumberIsItsEntityHandle) {
  const auto model = Model();
  const auto text = Text("one");
  EXPECT_TRUE(Now().Live(model));
  EXPECT_EQ(Now().Find(model).name, "prop_dynamic_override");
  EXPECT_TRUE(Now().Live(text));
  EXPECT_EQ(Now().Find(text).name, "point_worldtext");
}

TEST_F(WorldTest, ARefusedFieldCreatesNoEntity) {
  // This game has no schema, so it knows no field.
  entities::EntityOptions options;
  options.set_designer_name("prop_dynamic");
  auto* write = options.add_fields();
  write->set_class_name("CBaseEntity");
  write->set_field("m_iHealht");
  write->set_type(modlock::wasm::fields::FIELD_TYPE_INT32);
  write->mutable_value()->set_number(5);
  EXPECT_NE(Ask("CreateEntity", options), "");
  EXPECT_TRUE(Now().entities.empty());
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

TEST_F(WorldTest, MoveEntitiesKeepsEachKindsWay) {
  // Move one of each kind and one that is gone, without turning any.
  const auto gone = Unit();
  EXPECT_EQ(Ask("RemoveEntity", Named(gone)), "");
  world_->Frame();
  const std::vector<std::pair<uint32_t, std::string>> placed{
      {Model(), "set"}, {gone, ""}, {Text("one"), "teleport"}, {Unit(), "set"}};
  entities::MoveEntitiesRequest place;
  entities::MoveEntitiesRequest push;
  for (const auto& [handle, way] : placed) {
    const auto x = static_cast<float>(place.entities_size() + 1);
    place.add_entities(handle);
    push.add_entities(handle);
    for (const float part : {x, 0.0F, 0.0F}) {
      place.add_positions(part);
    }
    for (const float part : {0.0F, 0.0F, 9.0F}) {
      push.add_velocities(part);
    }
  }
  entities::MoveEntitiesResponse moved;
  EXPECT_EQ(Ask("MoveEntities", place, &moved), "");
  ASSERT_EQ(moved.result().unmoved_size(), 1);
  EXPECT_EQ(moved.result().unmoved(0), gone);
  EXPECT_EQ(moved.result().error(), "no live entity has that handle");
  for (const auto& [handle, way] : placed) {
    if (handle != gone) {
      EXPECT_EQ(Now().Find(handle).moved, way);
    }
  }

  // A list that doesn't match the entities moves nothing.
  auto uneven = place;
  uneven.add_facings(30);
  uneven.set_positions(0, 50);
  EXPECT_EQ(Ask("MoveEntities", uneven), "each list needs three numbers for each entity");

  // Nor does a call with too many entities.
  entities::MoveEntitiesRequest many;
  many.mutable_entities()->Resize(5001, placed[0].first);
  EXPECT_EQ(Ask("MoveEntities", many),
            "a call moves at most 5000 entities, and this one asks for 5001");

  // A velocity alone leaves each one where the first call put it.
  EXPECT_EQ(Ask("MoveEntities", push), "");
  float x = 0;
  for (const auto& [handle, way] : placed) {
    ++x;
    if (handle != gone) {
      EXPECT_EQ(Now().Find(handle).position, (Vector{x, 0, 0}));
      EXPECT_EQ(Now().Find(handle).velocity, (Vector{0, 0, 9}));
    }
  }
}

TEST_F(WorldTest, AMoveLeavesOutOnlyWhatIsNotFinite) {
  constexpr auto kNaN = std::numeric_limits<float>::quiet_NaN();
  constexpr auto kInfinity = std::numeric_limits<float>::infinity();
  Strings logged;
  world_->OnWarning([&](std::string_view line) { logged.emplace_back(line); });
  for (const auto handle : {Model(), Text("one"), Particle(), Unit()}) {
    // A bad velocity leaves the good position and facing.
    entities::MoveEntityRequest move;
    move.set_entity(handle);
    move.mutable_position()->set_x(8);
    move.mutable_facing()->set_yaw(30);
    move.mutable_velocity()->set_z(kNaN);
    EXPECT_EQ(Ask("MoveEntity", move), "");
    EXPECT_EQ(Now().Find(handle).position, (Vector{8, 0, 0}));
    EXPECT_EQ(Now().Find(handle).facing, (Vector{0, 30, 0}));
    EXPECT_EQ(Now().Find(handle).velocity, (Vector{0, 0, 0}));

    // A bad position and facing leave it in place with the good velocity.
    move.mutable_position()->set_x(kInfinity);
    move.mutable_facing()->set_yaw(kNaN);
    move.mutable_velocity()->set_z(9);
    EXPECT_EQ(Ask("MoveEntity", move), "");
    EXPECT_EQ(Now().Find(handle).position, (Vector{8, 0, 0}));
    EXPECT_EQ(Now().Find(handle).facing, (Vector{0, 30, 0}));
    EXPECT_EQ(Now().Find(handle).velocity, (Vector{0, 0, 9}));
  }
  EXPECT_EQ(logged, (Strings{"MoveEntity: left out a velocity that is not finite",
                             "MoveEntity: left out a position that is not finite",
                             "MoveEntity: left out a facing that is not finite"}));

  // The older calls for a unit and an object do the same.
  logged.clear();
  const auto unit = Unit();
  npcs::MoveNpcRequest walk;
  walk.set_npc(unit);
  walk.mutable_position()->set_x(4);
  walk.mutable_velocity()->set_x(kNaN);
  entities::AliveResponse there;
  EXPECT_EQ(Ask("MoveNpc", walk, &there), "");
  EXPECT_TRUE(there.alive());
  EXPECT_EQ(Now().Find(unit).position, (Vector{4, 0, 0}));
  const auto model = Model();
  objects::MoveObjectRequest shift;
  shift.set_object(model);
  shift.mutable_position()->set_x(5);
  shift.mutable_facing()->set_yaw(kNaN);
  EXPECT_EQ(Ask("MoveObject", shift), "");
  EXPECT_EQ(Now().Find(model).position, (Vector{5, 0, 0}));
  EXPECT_EQ(logged, (Strings{"MoveNpc: left out a velocity that is not finite",
                             "MoveObject: left out a facing that is not finite"}));

  // A unit that is gone is gone, whatever its numbers, and logs nothing.
  EXPECT_EQ(Ask("RemoveEntity", Named(unit)), "");
  world_->Frame();
  logged.clear();
  world_->Clear();
  EXPECT_EQ(Ask("MoveNpc", walk, &there), "");
  EXPECT_FALSE(there.alive());
  EXPECT_EQ(logged, Strings{});
}

TEST_F(WorldTest, ABatchNamesAnEntityWithANonfiniteNumber) {
  constexpr auto kNaN = std::numeric_limits<float>::quiet_NaN();
  for (const auto handle : {Model(), Text("one"), Particle(), Unit()}) {
    const auto before = Now().Find(handle).position;
    const auto first = Model();
    const auto last = Model();
    entities::MoveEntitiesRequest place;
    for (const auto& [entity, x] : {std::pair{first, 1.0F}, {handle, kNaN}, {last, 3.0F}}) {
      place.add_entities(entity);
      for (const float part : {x, 0.0F, 0.0F}) {
        place.add_positions(part);
      }
    }
    entities::MoveEntitiesResponse moved;
    EXPECT_EQ(Ask("MoveEntities", place, &moved), "");
    ASSERT_EQ(moved.result().unmoved_size(), 1);
    EXPECT_EQ(moved.result().unmoved(0), handle);
    EXPECT_EQ(moved.result().error(), "a move needs finite numbers");
    EXPECT_EQ(Now().Find(handle).position, before);
    EXPECT_EQ(Now().Find(first).position, (Vector{1, 0, 0}));
    EXPECT_EQ(Now().Find(last).position, (Vector{3, 0, 0}));
  }
}

TEST_F(WorldTest, APushThatIsNotFiniteIsRefused) {
  constexpr auto kNaN = std::numeric_limits<float>::quiet_NaN();
  entities::PushEntityRequest push;
  push.set_entity(Model());
  push.mutable_velocity()->set_x(kNaN);
  EXPECT_EQ(Ask("PushEntity", push), "a move needs finite numbers");
  push.mutable_velocity()->set_x(5);
  push.mutable_spin()->set_z(kNaN);
  EXPECT_EQ(Ask("PushEntity", push), "a move needs finite numbers");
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

}  // namespace world_test
