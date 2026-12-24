// Contract tests for the pawn observer's hero selection, seating, watching
// and respawn, over the same recorded entity images.
#include <array>
#include <cstdint>
#include <cstring>
#include <expected>
#include <string>
#include <vector>

#include "gtest/gtest.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "tests/pawn_observer_fixture.h"

namespace pawn_observer_test {

namespace {

TEST(PawnObserver, PlayerSelectionStopsAfterTeamCallbackLosesConnection) {
  // Seat a player whose team change bumps the connection generation.
  static Fixture* active = nullptr;
  static int observer_spawns = 0;
  Fixture fixture;
  fixture.occupied = true;
  fixture.generation = 7;
  active = &fixture;
  observer_spawns = 0;

  // Install the team change in the controller's table.
  std::array<void*, 106> table{};
  table[105] = reinterpret_cast<void*>(+[](void*, int) { ++active->generation; });
  auto* table_ptr = table.data();
  std::memcpy(fixture.controller.data(), &table_ptr, sizeof(table_ptr));
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);

  // Count observer spawns.
  modlock::gameinterop::PlayerSelectionCalls calls;
  calls.spawn_observer = +[](void*) -> void* {
    ++observer_spawns;
    return nullptr;
  };
  calls.set_pawn = +[](void*, void*, bool, bool, bool, bool) {
  };

  // Selection stops when the team change loses the connection.
  PawnObserver observer{HeroSeamsFor(fixture)};
  const auto refused = observer.SelectPlayer(0, fixture.xuid, 7, 1, {}, calls);
  ASSERT_FALSE(refused);
  EXPECT_NE(refused.error().find("connection changed"), std::string::npos);
  EXPECT_EQ(observer_spawns, 0);
  active = nullptr;
}

TEST(PawnObserver, SpectatorSelectionNeedsNoHeroAndDoesNotCreateCombatPawn) {
  // Seat a player already on the spectator team.
  static int observer_spawns = 0;
  static Fixture* active = nullptr;
  observer_spawns = 0;
  Fixture fixture;
  active = &fixture;
  fixture.occupied = true;
  fixture.generation = 3;
  fixture.controller[kTeamField] = 1;

  // First entry has not selected a hero and still awaits assignment.
  const int32_t awaiting_hero = 1;
  std::memcpy(fixture.controller.data() + kPlayStateField, &awaiting_hero, sizeof(awaiting_hero));

  // Fail on any team change, and record the state replicated to the client.
  static std::vector<int32_t> play_states;
  play_states.clear();
  std::array<void*, 106> table{};
  table[28] = reinterpret_cast<void*>(+[](void* controller, const void*) {
    int32_t state = -1;
    std::memcpy(&state, static_cast<unsigned char*>(controller) + kPlayStateField, sizeof(state));
    play_states.push_back(state);
  });
  table[105] =
      reinterpret_cast<void*>(+[](void*, int) { ADD_FAILURE() << "already on spectator team"; });
  auto* table_ptr = table.data();
  std::memcpy(fixture.controller.data(), &table_ptr, sizeof(table_ptr));
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);

  // Spawn the observer without publishing a pawn, and fail on any pawn bind.
  modlock::gameinterop::PlayerSelectionCalls calls;
  calls.spawn_observer = +[](void*) -> void* {
    ++observer_spawns;
    // The engine can return an actor before publishing m_hPawn.
    return active->controller.data();
  };
  calls.set_pawn = +[](void*, void*, bool, bool, bool, bool) {
    ADD_FAILURE() << "already on spectator team";
  };

  // Selection waits for the pawn and spawns once.
  PawnObserver observer{HeroSeamsFor(fixture)};
  EXPECT_FALSE(observer.SelectPlayer(0, fixture.xuid, 3, 1, {}, calls));
  EXPECT_FALSE(observer.SelectPlayer(0, fixture.xuid, 3, 1, {}, calls));
  EXPECT_EQ(observer_spawns, 1);
  EXPECT_TRUE(play_states.empty());

  // Once the same connection publishes a pawn, selection becomes ready and
  // later observer checks must reuse it rather than creating another actor.
  auto pawn = MakeController(0);
  fixture.image.SetIdentity(2, pawn.data(), 9, 0);
  const uint32_t handle = HandleOf(2, 9);
  std::memcpy(fixture.controller.data() + kPawnHandleField, &handle, sizeof(handle));

  // Failed replication must leave assignment pending even though the camera
  // exists, so a later request retries the active-state notification.
  const auto notify = table[28];
  table[28] = nullptr;
  EXPECT_FALSE(observer.SelectPlayer(0, fixture.xuid, 3, 1, {}, calls));
  int32_t pending_state = 0;
  std::memcpy(&pending_state, fixture.controller.data() + kPlayStateField, sizeof(pending_state));
  EXPECT_EQ(pending_state, awaiting_hero);

  // Restoring the engine's notification finishes the same camera exactly once.
  table[28] = notify;
  EXPECT_TRUE(observer.SelectPlayer(0, fixture.xuid, 3, 1, {}, calls));
  EXPECT_TRUE(observer.SelectPlayer(0, fixture.xuid, 3, 1, {}, calls));
  EXPECT_EQ(observer_spawns, 1);

  // Joining as an observer finishes assignment without a hero selection.
  EXPECT_EQ(play_states, (std::vector<int32_t>{0}));
  int32_t play_state = -1;
  std::memcpy(&play_state, fixture.controller.data() + kPlayStateField, sizeof(play_state));
  EXPECT_EQ(play_state, 0);

  // Another player's identity is refused.
  EXPECT_FALSE(observer.SelectPlayer(0, fixture.xuid + 1, 3, 1, {}, calls));
  EXPECT_EQ(observer_spawns, 1);
}

TEST(PawnObserver, SpectatorSelectionReleasesTheHeroBeforeTheTeamChanges) {
  // Seat a player on team 2.
  static Fixture* active = nullptr;
  static std::vector<std::string> steps;
  Fixture fixture;
  active = &fixture;
  steps.clear();
  fixture.occupied = true;
  fixture.generation = 3;
  fixture.controller[kTeamField] = 2;

  // Bind them to a hero.
  Instance hero{};
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);
  fixture.image.SetIdentity(2, hero.data(), 7, 0);
  const auto hero_handle = HandleOf(2, 7);
  std::memcpy(fixture.controller.data() + kHeroHandleField, &hero_handle, sizeof(hero_handle));
  std::memcpy(fixture.controller.data() + kPawnHandleField, &hero_handle, sizeof(hero_handle));

  // Keep both hero identifiers visible while changing teams.
  const uint32_t hero_id = 13, pregame_id = 7;
  std::memcpy(fixture.controller.data() + kPlayerHeroIdField, &hero_id, sizeof(hero_id));
  std::memcpy(fixture.controller.data() + kPregameHeroIdField, &pregame_id, sizeof(pregame_id));

  // The controller records each native call in order.
  std::array<void*, 106> table{};
  table[28] = reinterpret_cast<void*>(+[](void*, const void*) { steps.push_back("notify"); });
  table[105] = reinterpret_cast<void*>(+[](void*, int team) {
    EXPECT_EQ(team, 1);
    steps.push_back("team");
  });
  auto* table_ptr = table.data();
  std::memcpy(fixture.controller.data(), &table_ptr, sizeof(table_ptr));

  // The hero records its strip, which must see the old team and the binding.
  std::array<void*, 108> hero_table{};
  hero_table[107] = reinterpret_cast<void*>(+[](void*, int old_team, int new_team) {
    // Observe the old binding before the strip changes the hero fields.
    EXPECT_EQ(old_team, 2);
    EXPECT_EQ(new_team, 1);
    uint32_t bound = 0;
    std::memcpy(&bound, active->controller.data() + kHeroHandleField, sizeof(bound));
    EXPECT_EQ(bound, HandleOf(2, 7));
    std::memset(active->controller.data() + kPlayerHeroIdField, 0, 8);
    steps.push_back("strip");
  });
  auto* hero_table_ptr = hero_table.data();
  std::memcpy(hero.data(), &hero_table_ptr, sizeof(hero_table_ptr));

  // Record native removal and pawn unbinding after the strip.
  modlock::gameinterop::PlayerSelectionCalls calls;
  static void* removed = nullptr;
  removed = nullptr;
  calls.remove = +[](void* entity) {
    removed = entity;
    steps.push_back("remove");
  };
  calls.set_pawn = +[](void* controller, void* pawn, bool retain_old_pawn_team, bool, bool, bool) {
    // Unbind the pawn and keep its team.
    EXPECT_EQ(controller, active->controller.data());
    EXPECT_EQ(pawn, nullptr);
    EXPECT_TRUE(retain_old_pawn_team);
    const uint32_t none = 0xffffffff;
    std::memcpy(static_cast<char*>(controller) + kPawnHandleField, &none, sizeof(none));
    steps.push_back("unbind");
  };
  calls.spawn_observer = +[](void*) -> void* {
    steps.push_back("observer");
    return nullptr;
  };

  // The hero is stripped while bound; its handle is cleared and published,
  // the pawn unbound and removed, before the team changes and the observer
  // spawns.
  PawnObserver observer{HeroSeamsFor(fixture)};
  EXPECT_FALSE(observer.SelectPlayer(0, fixture.xuid, 3, 1, {}, calls));
  uint32_t released = 0;
  std::memcpy(&released, fixture.controller.data() + kHeroHandleField, sizeof(released));
  EXPECT_EQ(released, 0xffffffffu);
  EXPECT_EQ(steps,
            (std::vector<std::string>{"strip", "notify", "unbind", "remove", "team", "observer"}));

  // The client reads its hero's record by these IDs, so the ones the strip
  // cleared are back before the release is published.
  uint32_t kept = 0, kept_pregame = 0;
  std::memcpy(&kept, fixture.controller.data() + kPlayerHeroIdField, sizeof(kept));
  std::memcpy(&kept_pregame, fixture.controller.data() + kPregameHeroIdField, sizeof(kept_pregame));
  EXPECT_EQ(kept, hero_id);
  EXPECT_EQ(kept_pregame, pregame_id);
  EXPECT_EQ(removed, hero.data());
  active = nullptr;
}

PawnObserver::Seams SeatingSeamsFor(Fixture& fixture, bool play_state = true) {
  auto seams = HeroSeamsFor(fixture);
  seams.layout = [play_state]() -> std::expected<EntityLayout, std::string> {
    auto layout = FixtureLayout();
    layout.hero_pawn_handle = kHeroHandleField;
    if (play_state) {
      layout.play_state = kPlayStateField;
    }
    return layout;
  };
  return seams;
}

TEST(PawnObserver, SeatingJoinsATeamlessPlayerAndLeavesThemChoosingAHero) {
  // Seat a teamless player.
  static Fixture* active = nullptr;
  static std::vector<std::string> steps;
  Fixture fixture;
  active = &fixture;
  steps.clear();
  fixture.occupied = true;
  fixture.generation = 3;

  // Record each notification's play state and each team change.
  std::array<void*, 106> table{};
  table[28] = reinterpret_cast<void*>(+[](void*, const void*) {
    int32_t state = 0;
    std::memcpy(&state, active->controller.data() + kPlayStateField, sizeof(state));
    steps.push_back("notify:" + std::to_string(state));
  });
  table[105] = reinterpret_cast<void*>(+[](void* controller, int team) {
    static_cast<unsigned char*>(controller)[kTeamField] = static_cast<unsigned char>(team);
    steps.push_back("team:" + std::to_string(team));
  });
  auto* table_ptr = table.data();
  std::memcpy(fixture.controller.data(), &table_ptr, sizeof(table_ptr));
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);

  // The player has no hero, and creating one records its team.
  const uint32_t none = 0xffffffff;
  std::memcpy(fixture.controller.data() + kHeroHandleField, &none, sizeof(none));
  modlock::gameinterop::PlayerSelectionCalls calls;
  calls.create_pawn = +[](void*, int team) -> void* {
    steps.push_back("pawn:" + std::to_string(team));
    return nullptr;
  };

  // Seating joins the team.
  PawnObserver observer{SeatingSeamsFor(fixture)};
  EXPECT_EQ(observer.ControllerTeam(0), 0);
  const auto seated = observer.SeatForChoice(0, fixture.xuid, 3, 3, calls);
  ASSERT_TRUE(seated) << seated.error();
  EXPECT_TRUE(*seated);

  // The game's own join: the team, the hero pawn, then the play state, which
  // is EPlayerChoosingHero when it replicates.
  EXPECT_EQ(steps, (std::vector<std::string>{"team:3", "pawn:3", "notify:2"}));
  EXPECT_EQ(observer.ControllerTeam(0), 3);

  // An observer promoted into a playing seat follows the same native join.
  fixture.controller[kTeamField] = 1;
  steps.clear();
  const auto promoted = observer.SeatForChoice(0, fixture.xuid, 3, 2, calls);
  ASSERT_TRUE(promoted) << promoted.error();
  EXPECT_TRUE(*promoted);
  EXPECT_EQ(observer.ControllerTeam(0), 2);
  EXPECT_EQ(steps, (std::vector<std::string>{"team:2", "pawn:2", "notify:2"}));

  // A player who has a team is left alone.
  steps.clear();
  const auto again = observer.SeatForChoice(0, fixture.xuid, 3, 2, calls);
  ASSERT_TRUE(again) << again.error();
  EXPECT_FALSE(*again);
  EXPECT_TRUE(steps.empty());

  // A host assignment cannot confirm a team change whose pawn creation failed.
  const auto failed = observer.SeatForChoice(0, fixture.xuid, 3, 3, calls, true);
  ASSERT_FALSE(failed);
  EXPECT_NE(failed.error().find("creation failed"), std::string::npos);
  EXPECT_EQ(observer.ControllerTeam(0), 3);
  EXPECT_EQ(steps, (std::vector<std::string>{"team:3", "pawn:3"}));

  // A returned pawn can precede controller publication; retries must wait
  // without spawning another pawn or repeating the native team change.
  static void* created = nullptr;
  auto hero_pawn = MakeController(0);
  created = hero_pawn.data();
  calls.create_pawn = +[](void*, int team) -> void* {
    steps.push_back("pawn:" + std::to_string(team));
    return created;
  };
  steps.clear();
  EXPECT_FALSE(observer.SeatForChoice(0, fixture.xuid, 3, 3, calls, true));
  EXPECT_FALSE(observer.SeatForChoice(0, fixture.xuid, 3, 3, calls, true));
  EXPECT_EQ(steps, (std::vector<std::string>{"pawn:3"}));

  // A new world cannot finish the old world's pending creation, even when
  // the same connection survives. It must request its own pawn.
  auto next_world_pawn = MakeController(0);
  created = next_world_pawn.data();
  observer.Invalidate();
  steps.clear();
  EXPECT_FALSE(observer.SeatForChoice(0, fixture.xuid, 3, 3, calls, true));
  EXPECT_EQ(steps, (std::vector<std::string>{"pawn:3"}));

  // Once published, the same request finishes the chooser state and succeeds.
  fixture.image.SetIdentity(3, created, 8, 0);
  const auto published = HandleOf(3, 8);
  std::memcpy(fixture.controller.data() + kHeroHandleField, &published, sizeof(published));

  // Finishing a pending join notifies its chooser without recreating the pawn.
  steps.clear();
  const auto corrected = observer.SeatForChoice(0, fixture.xuid, 3, 3, calls, true);
  ASSERT_TRUE(corrected) << corrected.error();
  EXPECT_TRUE(*corrected);
  EXPECT_EQ(steps, (std::vector<std::string>{"notify:2"}));
  created = nullptr;
  active = nullptr;
}

TEST(PawnObserver, SeatingRefusesWithoutThePlayStateAndLeavesTheTeamScreen) {
  // Seat a teamless player.
  static Fixture* active = nullptr;
  Fixture fixture;
  active = &fixture;
  fixture.occupied = true;
  fixture.generation = 3;

  // Fail on any team change.
  std::array<void*, 106> table{};
  table[105] = reinterpret_cast<void*>(+[](void*, int) { ADD_FAILURE() << "team changed"; });
  auto* table_ptr = table.data();
  std::memcpy(fixture.controller.data(), &table_ptr, sizeof(table_ptr));
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);
  modlock::gameinterop::PlayerSelectionCalls calls;
  calls.create_pawn = +[](void*, int) -> void* {
    return nullptr;
  };

  // Without the play state seating is refused and the team stays.
  PawnObserver observer{SeatingSeamsFor(fixture, false)};
  const auto refused = observer.SeatForChoice(0, fixture.xuid, 3, 2, calls);
  ASSERT_FALSE(refused);
  EXPECT_NE(refused.error().find("play state"), std::string::npos);
  EXPECT_EQ(observer.ControllerTeam(0), 0);
  EXPECT_FALSE(observer.SeatForChoice(0, fixture.xuid, 3, 1, calls));
  active = nullptr;
}

TEST(PawnObserver, HeroSelectionDoesNotTreatObserverPawnAsHeroPawn) {
  // Track the hero pawn and the native calls.
  static Fixture* active = nullptr;
  static void* hero_pawn = nullptr;
  static int created = 0;
  static int selected = 0;

  // Seat a player on team 2.
  Fixture fixture;
  active = &fixture;
  fixture.occupied = true;
  fixture.generation = 3;
  fixture.controller[kTeamField] = 2;

  // Fail on any team change.
  std::array<void*, 106> table{};
  table[105] = reinterpret_cast<void*>(+[](void*, int) { ADD_FAILURE(); });
  auto* table_ptr = table.data();
  std::memcpy(fixture.controller.data(), &table_ptr, sizeof(table_ptr));
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);

  // Bind the player to a spectator pawn; the hero pawn is separate.
  auto spectator = MakeController(0);
  auto hero = MakeController(0);
  hero_pawn = hero.data();
  fixture.image.SetIdentity(2, spectator.data(), 7, 0);
  fixture.image.SetIdentity(3, hero.data(), 8, 0);
  const auto spectator_handle = HandleOf(2, 7);
  std::memcpy(fixture.controller.data() + kPawnHandleField, &spectator_handle,
              sizeof(spectator_handle));

  // Creating the hero publishes its handle, and selection checks it.
  modlock::gameinterop::PlayerSelectionCalls calls;
  created = selected = 0;
  calls.create_pawn = +[](void*, int) -> void* {
    ++created;
    const auto handle = HandleOf(3, 8);
    std::memcpy(active->controller.data() + kHeroHandleField, &handle, sizeof(handle));
    return hero_pawn;
  };
  calls.select_hero = +[](void* pawn, void*) {
    EXPECT_EQ(pawn, hero_pawn);
    ++selected;
  };

  // Selection creates and selects the hero once.
  PawnObserver observer{HeroSeamsFor(fixture)};
  EXPECT_TRUE(observer.SelectPlayer(0, fixture.xuid, 3, 2, {&fixture, 13}, calls));
  EXPECT_EQ(created, 1);
  EXPECT_EQ(selected, 1);
}

TEST(PawnObserver, WatchingKeepsTheHeroAndReturnsToIt) {
  // Track the camera, the rebound pawn and the spawns.
  static Fixture* active = nullptr;
  static void* camera_pawn = nullptr;
  static void* rebound = nullptr;
  static int spawns = 0;

  // Seat a player on team 2.
  Fixture fixture;
  active = &fixture;
  fixture.occupied = true;
  fixture.generation = 3;
  fixture.controller[kTeamField] = 2;

  // Give them a living hero and a camera.
  Instance hero{}, camera{};
  camera_pawn = camera.data();
  const int32_t health = 800;
  std::memcpy(hero.data() + kHealthField, &health, sizeof(health));

  // Register them and bind the hero.
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);
  fixture.image.SetIdentity(2, hero.data(), 7, 0);
  fixture.image.SetIdentity(3, camera.data(), 8, 0);
  const auto hero_handle = HandleOf(2, 7);
  std::memcpy(fixture.controller.data() + kHeroHandleField, &hero_handle, sizeof(hero_handle));
  std::memcpy(fixture.controller.data() + kPawnHandleField, &hero_handle, sizeof(hero_handle));

  // The game binds the camera it spawns, and the hero it is given.
  modlock::gameinterop::PlayerSelectionCalls calls;
  spawns = 0;
  rebound = nullptr;
  calls.spawn_observer = +[](void*) -> void* {
    ++spawns;
    const auto handle = HandleOf(3, 8);
    std::memcpy(active->controller.data() + kPawnHandleField, &handle, sizeof(handle));
    return camera_pawn;
  };
  calls.set_pawn = +[](void* controller, void* pawn, bool retain_old_pawn_team, bool, bool, bool) {
    EXPECT_FALSE(retain_old_pawn_team);
    rebound = pawn;
    const auto handle = pawn == camera_pawn ? HandleOf(3, 8) : HandleOf(2, 7);
    std::memcpy(static_cast<char*>(controller) + kPawnHandleField, &handle, sizeof(handle));
  };

  // The hero stays the player's hero while a single camera watches.
  PawnObserver observer{HeroSeamsFor(fixture)};
  EXPECT_EQ(observer.CameraPawnForSlot(0, calls).value_or(nullptr), camera.data());
  EXPECT_EQ(observer.CameraPawnForSlot(0, calls).value_or(nullptr), camera.data());
  EXPECT_EQ(spawns, 1);
  uint32_t kept = 0;
  std::memcpy(&kept, fixture.controller.data() + kHeroHandleField, sizeof(kept));
  EXPECT_EQ(kept, hero_handle);
  EXPECT_EQ(observer.WatchingSlots(), std::vector<int32_t>{0});

  // When the game turns the camera back to the hero, the next watch binds
  // the same camera again instead of spawning another.
  std::memcpy(fixture.controller.data() + kPawnHandleField, &hero_handle, sizeof(hero_handle));
  EXPECT_EQ(observer.CameraPawnForSlot(0, calls).value_or(nullptr), camera.data());
  EXPECT_EQ(rebound, camera.data());
  EXPECT_EQ(spawns, 1);

  // Returning binds the hero and hands back the camera to remove, once.
  EXPECT_EQ(observer.ReturnToHero(0, calls).value_or(0), HandleOf(3, 8));
  EXPECT_EQ(rebound, hero.data());
  EXPECT_EQ(observer.ReturnToHero(0, calls).value_or(1), 0u);
  EXPECT_TRUE(observer.WatchingSlots().empty());

  // A camera still bound after the player reconnects returns the player to
  // their living hero and is removed, since the observer recorded it.
  const auto camera_handle = HandleOf(3, 8);
  ASSERT_TRUE(observer.CameraPawnForSlot(0, calls));
  fixture.generation = 4;
  rebound = nullptr;
  EXPECT_EQ(observer.ReturnToHero(0, calls).value_or(0), camera_handle);
  EXPECT_EQ(rebound, hero.data());

  // A pawn the observer did not record, such as the game's own camera while a
  // respawned hero already has health, returns the player to the hero but is
  // never handed back for removal.
  std::memcpy(fixture.controller.data() + kPawnHandleField, &camera_handle, sizeof(camera_handle));
  rebound = nullptr;
  PawnObserver restarted{HeroSeamsFor(fixture)};
  EXPECT_EQ(restarted.ReturnToHero(0, calls).value_or(1), 0u);
  EXPECT_EQ(rebound, hero.data());
  active = nullptr;
}

TEST(PawnObserver, ReturnLeavesTheGamesCameraAfterTheHeroDies) {
  // Track the camera and seat a player on team 3.
  static Fixture* active = nullptr;
  static void* camera_pawn = nullptr;
  Fixture fixture;
  active = &fixture;
  fixture.occupied = true;
  fixture.generation = 3;
  fixture.controller[kTeamField] = 3;

  // Give them a hero, a camera and a death camera.
  Instance hero{}, camera{}, death{};
  camera_pawn = camera.data();
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);
  fixture.image.SetIdentity(2, hero.data(), 7, 0);
  fixture.image.SetIdentity(3, camera.data(), 8, 0);
  fixture.image.SetIdentity(4, death.data(), 9, 0);

  // Bind the hero.
  const auto hero_handle = HandleOf(2, 7);
  std::memcpy(fixture.controller.data() + kHeroHandleField, &hero_handle, sizeof(hero_handle));
  std::memcpy(fixture.controller.data() + kPawnHandleField, &hero_handle, sizeof(hero_handle));

  // Spawning binds the camera; the dead hero cannot be bound.
  modlock::gameinterop::PlayerSelectionCalls calls;
  calls.spawn_observer = +[](void*) -> void* {
    const auto handle = HandleOf(3, 8);
    std::memcpy(active->controller.data() + kPawnHandleField, &handle, sizeof(handle));
    return camera_pawn;
  };
  calls.set_pawn = +[](void*, void*, bool, bool, bool, bool) {
    ADD_FAILURE() << "hero is dead";
  };

  // Watch through the camera.
  PawnObserver observer{HeroSeamsFor(fixture)};
  ASSERT_TRUE(observer.CameraPawnForSlot(0, calls));

  // The hero dies and the game binds its own camera, which a later watch
  // reuses; the respawn returns the player to the hero.
  const auto death_handle = HandleOf(4, 9);
  std::memcpy(fixture.controller.data() + kPawnHandleField, &death_handle, sizeof(death_handle));
  EXPECT_EQ(observer.ReturnToHero(0, calls).value_or(0), HandleOf(3, 8));
  EXPECT_EQ(observer.CameraPawnForSlot(0, calls).value_or(nullptr), death.data());
  EXPECT_TRUE(observer.WatchingSlots().empty());
  active = nullptr;
}

TEST(PawnObserver, RespawnUsesDeadHeroHandleAndRejectsStaleConnections) {
  // Track the respawned pawn and the respawns.
  static void* expected_pawn = nullptr;
  static int respawned = 0;

  // Seat a player on team 3 with a spectator and a hero.
  Fixture fixture;
  fixture.occupied = true;
  fixture.generation = 3;
  fixture.controller = MakeController(HandleOf(2, 7));
  Instance spectator{}, hero{};

  // Give the fixture hero its identity.
  expected_pawn = hero.data();
  respawned = 0;
  const uint32_t hero_id = 13;
  std::memcpy(hero.data() + kHeroField, &hero_id, sizeof(hero_id));

  // Register them and name the hero.
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);
  fixture.image.SetIdentity(2, spectator.data(), 7, 0);
  fixture.image.SetIdentity(3, hero.data(), 8, 0);
  auto hero_handle = HandleOf(3, 8);
  std::memcpy(fixture.controller.data() + kHeroHandleField, &hero_handle, sizeof(hero_handle));
  fixture.controller[kTeamField] = 3;
  hero[kTeamField] = 3;
  PawnObserver observer{HeroSeamsFor(fixture)};

  // Respawning restores the hero's health.
  auto respawn = +[](void* pawn, bool force) {
    // Check the respawn and give the pawn health.
    EXPECT_EQ(pawn, expected_pawn);
    EXPECT_TRUE(force);
    ++respawned;
    const int32_t health = 100;
    std::memcpy(static_cast<char*>(pawn) + kHealthField, &health, sizeof(health));
  };

  // The wrong team respawns nothing.
  EXPECT_FALSE(observer.RespawnPlayer(0, 2, respawn, {}));
  EXPECT_EQ(respawned, 0);

  // The dead hero respawns once.
  ASSERT_TRUE(observer.RespawnPlayer(0, 3, respawn, {}));
  EXPECT_EQ(respawned, 1);
  ASSERT_TRUE(observer.RespawnPlayer(0, 3, respawn, {}));
  EXPECT_EQ(respawned, 1);

  // A dead placeholder pawn, which has no hero, is refused.
  const int32_t dead = 0;
  const uint32_t no_hero = 0;
  std::memcpy(hero.data() + kHealthField, &dead, sizeof(dead));
  std::memcpy(hero.data() + kHeroField, &no_hero, sizeof(no_hero));
  EXPECT_FALSE(observer.RespawnPlayer(0, 3, respawn, {}));
  EXPECT_EQ(respawned, 1);

  // A stale hero handle is refused.
  hero_handle = HandleOf(3, 9);
  std::memcpy(fixture.controller.data() + kHeroHandleField, &hero_handle, sizeof(hero_handle));
  EXPECT_FALSE(observer.RespawnPlayer(0, 3, respawn, {}));
  EXPECT_EQ(respawned, 1);
}

// HeroChange is a player whose game accepts or refuses heroes as it does: a
// hero loads in a field of its own, and a change of team strips a hero.
struct HeroChange {
  static constexpr size_t kLoadingField = 0xc0;
  static inline HeroChange* active = nullptr;

  Fixture fixture;
  Instance hero{};
  std::array<void*, 106> table{};
  void* table_ptr = table.data();
  std::vector<std::string> steps;
  bool refuse = false;

  HeroChange(int player_team, int pawn_team, uint32_t spawned) {
    // Seat the player on their hero pawn.
    active = this;
    fixture.occupied = true;
    fixture.generation = 3;
    fixture.controller[kTeamField] = static_cast<unsigned char>(player_team);
    hero[kTeamField] = static_cast<unsigned char>(pawn_team);
    Set(kHeroField, spawned);
    fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);
    fixture.image.SetIdentity(3, hero.data(), 8, 0);
    const auto handle = HandleOf(3, 8);
    std::memcpy(fixture.controller.data() + kHeroHandleField, &handle, sizeof(handle));

    // The controller's team change strips the hero of the pawn it moves.
    table[105] = reinterpret_cast<void*>(+[](void* controller, int team) {
      active->steps.push_back("team:" + std::to_string(team));
      static_cast<unsigned char*>(controller)[kTeamField] = static_cast<unsigned char>(team);
      active->hero[kTeamField] = static_cast<unsigned char>(team);
      active->Strip();
    });
    std::memcpy(fixture.controller.data(), &table_ptr, sizeof(table_ptr));
  }

  ~HeroChange() { active = nullptr; }

  void Set(size_t field, uint32_t value) {
    std::memcpy(hero.data() + field, &value, sizeof(value));
  }

  uint32_t Get(size_t field) const {
    uint32_t value = 0;
    std::memcpy(&value, hero.data() + field, sizeof(value));
    return value;
  }

  // Strip clears both heroes of a pawn whose hero has spawned, and no other.
  void Strip() {
    if (Get(kHeroField)) {
      Set(kHeroField, 0);
      Set(kLoadingField, 0);
    }
  }

  PawnObserver::Seams Seams() {
    auto seams = HeroSeamsFor(fixture);
    seams.layout = [layout = *seams.layout()]() -> std::expected<EntityLayout, std::string> {
      auto with_loading = layout;
      with_loading.loading_hero_id = kLoadingField;
      return with_loading;
    };
    return seams;
  }

  static modlock::gameinterop::PlayerSelectionCalls Calls() {
    modlock::gameinterop::PlayerSelectionCalls calls;
    calls.create_pawn = +[](void*, int) -> void* {
      return nullptr;
    };
    calls.select_hero = +[](void*, void* definition) {
      // The game changes nothing for a hero it refuses or the pawn has.
      const auto id = *static_cast<uint32_t*>(definition);
      active->steps.push_back("hero:" + std::to_string(id));
      if (active->refuse || id == active->Get(kHeroField) || id == active->Get(kLoadingField)) {
        return;
      }
      active->Strip();
      active->Set(kLoadingField, id);
    };
    calls.change_pawn_team = +[](void* pawn, int team) {
      active->steps.push_back("pawn:" + std::to_string(team));
      static_cast<unsigned char*>(pawn)[kTeamField] = static_cast<unsigned char>(team);
      active->Strip();
    };
    return calls;
  }
};

TEST(PawnObserver, RefusedHeroKeepsThePlayersHeroAndTeam) {
  // A player stands on hero 1, and the game refuses hero 13 on the other team.
  uint32_t definition = 13;
  HeroChange change{2, 2, 1};
  change.refuse = true;
  PawnObserver observer{change.Seams()};
  const auto refused =
      observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13}, HeroChange::Calls());
  ASSERT_FALSE(refused);
  EXPECT_NE(refused.error().find("refused"), std::string::npos);

  // Nothing about the player changed.
  EXPECT_EQ(change.Get(kHeroField), 1u);
  EXPECT_EQ(change.fixture.controller[kTeamField], 2);
  EXPECT_EQ(change.steps, (std::vector<std::string>{"hero:13"}));

  // A refusal on the player's own team is an error too.
  EXPECT_FALSE(
      observer.SelectPlayer(0, change.fixture.xuid, 3, 2, {&definition, 13}, HeroChange::Calls()));
  EXPECT_EQ(change.Get(kHeroField), 1u);
}

TEST(PawnObserver, HeroSelectionLeavesAHeroOnTheWantedTeam) {
  // Another hero on the other team loads through the team change.
  uint32_t definition = 13;
  {
    HeroChange change{2, 2, 1};
    PawnObserver observer{change.Seams()};
    ASSERT_TRUE(observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13},
                                      HeroChange::Calls()));
    EXPECT_EQ(change.Get(HeroChange::kLoadingField), 13u);
    EXPECT_EQ(change.hero[kTeamField], 3);
  }

  // The team change strips the same hero, which is selected again.
  {
    HeroChange change{2, 2, 13};
    PawnObserver observer{change.Seams()};
    ASSERT_TRUE(observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13},
                                      HeroChange::Calls()));
    EXPECT_EQ(change.Get(HeroChange::kLoadingField), 13u);
    EXPECT_EQ(change.steps, (std::vector<std::string>{"hero:13", "team:3", "hero:13"}));
  }

  // A pawn the controller's change missed joins the team before its hero.
  {
    HeroChange change{2, 0, 0};
    PawnObserver observer{change.Seams()};
    ASSERT_TRUE(observer.SelectPlayer(0, change.fixture.xuid, 3, 2, {&definition, 13},
                                      HeroChange::Calls()));
    EXPECT_EQ(change.hero[kTeamField], 2);
    EXPECT_EQ(change.Get(HeroChange::kLoadingField), 13u);
    EXPECT_EQ(change.steps, (std::vector<std::string>{"pawn:2", "hero:13"}));
  }
}

TEST(PawnObserver, RespawnWaitsForTheHeroAndJoinsItsTeam) {
  static int respawned = 0;
  respawned = 0;
  const auto respawn = +[](void* pawn, bool) {
    EXPECT_EQ(static_cast<unsigned char*>(pawn)[kTeamField], 2);
    ++respawned;
  };

  // The move keeps the hero while the controller's teardown flag is clear.
  constexpr size_t flag = 0xf0;
  const modlock::gameinterop::ChangeTeamKeepingHero change_team{
      .controller = +[](void*, int) { ADD_FAILURE() << "the controller moved"; },
      .pawn =
          +[](void* pawn, int team) {
            EXPECT_EQ(HeroChange::active->fixture.controller[flag], 0);
            static_cast<unsigned char*>(pawn)[kTeamField] = static_cast<unsigned char>(team);
          },
      .keep_hero = flag,
  };

  // A hero that still loads is refused.
  HeroChange change{2, 0, 0};
  change.fixture.controller[flag] = 1;
  change.Set(HeroChange::kLoadingField, 13);
  PawnObserver observer{change.Seams()};
  const auto loading = observer.RespawnPlayer(0, 3, respawn, change_team);
  ASSERT_FALSE(loading);
  EXPECT_NE(loading.error().find("loading"), std::string::npos);

  // Once spawned, it joins its player's team and respawns with its hero.
  change.Set(HeroChange::kLoadingField, 0);
  change.Set(kHeroField, 13);
  EXPECT_FALSE(observer.RespawnPlayer(0, 3, respawn, {}));
  EXPECT_EQ(respawned, 0);
  ASSERT_TRUE(observer.RespawnPlayer(0, 3, respawn, change_team));
  EXPECT_EQ(respawned, 1);
  EXPECT_EQ(change.Get(kHeroField), 13u);
  EXPECT_EQ(change.fixture.controller[flag], 1);

  // A player on no team has none to respawn on.
  change.fixture.controller[kTeamField] = 0;
  EXPECT_FALSE(observer.RespawnPlayer(0, 3, respawn, change_team));
  EXPECT_EQ(respawned, 1);
}

TEST(PawnObserver, TeamChangeRepairsAPawnWhoseControllerAlreadyAgrees) {
  // Give the connection a controller on team 3 and its unchanged hero on team 2.
  static Fixture* active = nullptr;
  static int moves = 0;
  static int repairs = 0;
  Fixture fixture;
  Instance hero{};
  active = &fixture;
  moves = 0;
  repairs = 0;

  // The fixture teardown flag is separate from the real game's byte offset.
  constexpr size_t flag = 0xf0;
  fixture.occupied = true;
  fixture.generation = 3;
  fixture.controller[kTeamField] = 3;
  fixture.controller[flag] = 1;
  hero[kTeamField] = 2;
  hero[0xf1] = 0x5a;

  // Register the hero and bind it to this controller.
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);
  fixture.image.SetIdentity(2, hero.data(), 7, 0);
  const auto handle = HandleOf(2, 7);
  std::memcpy(fixture.controller.data() + kHeroHandleField, &handle, sizeof(handle));
  std::memcpy(fixture.controller.data() + kPawnHandleField, &handle, sizeof(handle));
  PawnObserver observer{HeroSeamsFor(fixture)};

  // Model the native controller early-out, then the pawn's native transition.
  modlock::gameinterop::ChangeTeamKeepingHero change{
      .controller =
          +[](void* entity, int team) {
            if (static_cast<unsigned char*>(entity)[kTeamField] != team) {
              ++moves;
              static_cast<unsigned char*>(entity)[kTeamField] = static_cast<unsigned char>(team);
            }
          },
      .pawn =
          +[](void* entity, int team) {
            EXPECT_EQ(active->controller[flag], 0);
            ++repairs;
            static_cast<unsigned char*>(entity)[kTeamField] = static_cast<unsigned char>(team);
          },
      .keep_hero = flag,
  };

  // A matching controller must not suppress repair of the mismatched pawn.
  ASSERT_TRUE(observer.MovePlayer(0, 3, 3, change));
  EXPECT_EQ(moves, 0);
  EXPECT_EQ(repairs, 1);
  EXPECT_EQ(hero[kTeamField], 3);
  EXPECT_EQ(fixture.controller[flag], 1);
  EXPECT_EQ(hero[0xf1], 0x5a);

  // Both teams already match, so the next call performs no native work.
  ASSERT_TRUE(observer.MovePlayer(0, 3, 3, change));
  EXPECT_EQ(repairs, 1);

  // A normal move still updates the controller and its same hero in place.
  ASSERT_TRUE(observer.MovePlayer(0, 3, 2, change));
  EXPECT_EQ(moves, 1);
  EXPECT_EQ(repairs, 2);
  EXPECT_EQ(hero[kTeamField], 2);
  EXPECT_EQ(hero[0xf1], 0x5a);
  active = nullptr;
}

}  // namespace

}  // namespace pawn_observer_test
