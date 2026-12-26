// Contract tests for the queue between the game's fights and a mod's frames:
// it keeps only what the mod wants, names watched events and stays bounded.
#include <gtest/gtest.h>

#include <string>
#include <vector>

#include "wasm/combat/combat_feed.h"
#include "wasm/runtime/mods.h"

namespace modlock::wasm {

struct CombatQueueTestPeer {
  static void Push(CombatFeed& feed, const gameinterop::CombatEvent& event,
                   const StartResult& wants) {
    feed.Queue(event, wants);
  }

  static void Watch(CombatFeed& feed, uint32_t id, std::string name) {
    feed.watched_[id].push_back(std::move(name));
  }

  static std::vector<gameinterop::DamageTakenEvent> TakeHits(CombatFeed& feed) {
    std::vector<gameinterop::DamageTakenEvent> out;
    out.swap(feed.damaged_);
    return out;
  }

  static CombatFeed::Queues TakeFights(CombatFeed& feed) {
    CombatFeed::Queues out;
    std::swap(out, feed.queued_);
    return out;
  }

  static std::vector<HeroMovement::MovementFact> TakeFacts(CombatFeed& feed) {
    std::vector<HeroMovement::MovementFact> out;
    out.swap(feed.facts_);
    return out;
  }

  static const std::unordered_map<uint32_t, std::vector<std::string>>& Watched(
      const CombatFeed& feed) {
    return feed.watched_;
  }
};

namespace {

using gameinterop::CombatEvent;

struct DummyOwner final : GameOwner {
  bool Serves(int32_t) const override { return true; }
  void Describe(players::PlayersResponse&) override {}
  void Impacted(const combat::ImpactEvent&) override {}
};

LoadedMod MakeMod(Mods& mods, EngineHost* engine = nullptr) {
  return {.host = mods,
          .name = "test",
          .slug = "test",
          .engine = engine,
          .log = mods.Log("test"),
          .events = ModClient([](const Call&) { return Reply{}; })};
}

CombatEvent Hit() {
  CombatEvent event;
  event.kind = CombatEvent::Kind::kDamageTaken;
  event.damage = gameinterop::DamageTakenEvent{.victim_handle = 7, .health_lost = 5};
  return event;
}

CombatEvent Cast() {
  CombatEvent event;
  event.kind = CombatEvent::Kind::kAbilityExecuted;
  event.ability = gameinterop::AbilityExecutedEvent{.caster_handle = 7, .ability_handle = 9};
  return event;
}

CombatEvent Heal() {
  CombatEvent event;
  event.kind = CombatEvent::Kind::kHealed;
  event.heal = gameinterop::HealedEvent{.target_handle = 7, .applied = 3};
  return event;
}

CombatEvent Fired(uint32_t id) {
  CombatEvent event;
  event.kind = CombatEvent::Kind::kModifierFired;
  event.modifier = gameinterop::ModifierFiredEvent{.id = id, .caster_handle = 7};
  return event;
}

TEST(CombatQueueTest, KeepsOnlyWhatTheModWants) {
  // A mod that wants nothing still samples movement, which casts are part of.
  Mods mods;
  auto mod = MakeMod(mods);
  DummyOwner owner;
  Game game{mods.game, nullptr, owner, "test"};
  CombatFeed feed{mod, game};
  StartResult wants;
  CombatQueueTestPeer::Push(feed, Hit(), wants);
  CombatQueueTestPeer::Push(feed, Cast(), wants);
  CombatQueueTestPeer::Push(feed, Heal(), wants);
  EXPECT_TRUE(CombatQueueTestPeer::TakeHits(feed).empty());
  EXPECT_TRUE(CombatQueueTestPeer::TakeFights(feed).casts.empty());
  const auto facts = CombatQueueTestPeer::TakeFacts(feed);
  ASSERT_EQ(facts.size(), 1U);
  EXPECT_EQ(facts[0].pawn, 7U);
  EXPECT_EQ(facts[0].action, movement::MOVEMENT_ACTION_ABILITY_EXECUTED);
  EXPECT_EQ(facts[0].ability, 9U);

  // Kills need the hits too. Each take empties its part.
  wants.set_kills(true);
  wants.set_casts(true);
  wants.set_heals(true);
  CombatQueueTestPeer::Push(feed, Hit(), wants);
  CombatQueueTestPeer::Push(feed, Cast(), wants);
  CombatQueueTestPeer::Push(feed, Heal(), wants);
  EXPECT_EQ(CombatQueueTestPeer::TakeHits(feed).size(), 1U);
  EXPECT_TRUE(CombatQueueTestPeer::TakeHits(feed).empty());
  const auto fights = CombatQueueTestPeer::TakeFights(feed);
  EXPECT_EQ(fights.casts.size(), 1U);
  EXPECT_EQ(fights.typed.size(), 1U);
}

TEST(CombatQueueTest, NamesEachWatchedEvent) {
  Mods mods;
  EngineHost engine;
  auto mod = MakeMod(mods, &engine);
  DummyOwner owner;
  Game game{mods.game, &engine, owner, "test"};
  CombatFeed feed{mod, game};
  const StartResult wants;
  CombatQueueTestPeer::Watch(feed, 3, "PARRY");
  CombatQueueTestPeer::Watch(feed, 3, "MODIFIER_EVENT_PARRY");
  CombatQueueTestPeer::Push(feed, Fired(3), wants);
  CombatQueueTestPeer::Push(feed, Fired(4), wants);
  auto fights = CombatQueueTestPeer::TakeFights(feed);
  ASSERT_EQ(fights.fired.size(), 1U);
  EXPECT_EQ(CombatQueueTestPeer::Watched(feed).at(3),
            (std::vector<std::string>{"PARRY", "MODIFIER_EVENT_PARRY"}));

  // The watch lasts past a take, until the queue is dropped.
  CombatQueueTestPeer::Push(feed, Fired(3), wants);
  EXPECT_EQ(CombatQueueTestPeer::TakeFights(feed).fired.size(), 1U);
  CombatQueueTestPeer::Push(feed, Fired(3), wants);
  feed.Drop();
  EXPECT_TRUE(CombatQueueTestPeer::TakeFights(feed).fired.empty());
  CombatQueueTestPeer::Push(feed, Fired(3), wants);
  EXPECT_TRUE(CombatQueueTestPeer::TakeFights(feed).fired.empty());
}

TEST(CombatQueueTest, DropsWhatPassesTheLimit) {
  Mods mods;
  auto mod = MakeMod(mods);
  DummyOwner owner;
  Game game{mods.game, nullptr, owner, "test"};
  CombatFeed feed{mod, game};
  StartResult wants;
  wants.set_damaged(true);
  for (size_t i = 0; i < CombatFeed::kMaxQueued + 10; ++i) {
    CombatQueueTestPeer::Push(feed, Hit(), wants);
  }
  EXPECT_EQ(CombatQueueTestPeer::TakeHits(feed).size(), CombatFeed::kMaxQueued);
}

}  // namespace
}  // namespace modlock::wasm
