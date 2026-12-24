// Contract tests for the queue between the game's fights and a mod's frames:
// it keeps only what the mod wants, names watched events and stays bounded.
#include "wasm/combat/combat_queue.h"

#include <gtest/gtest.h>

namespace modlock::wasm {
namespace {

using gameinterop::CombatEvent;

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
  CombatQueue queue;
  StartResult wants;
  queue.Push(Hit(), wants);
  queue.Push(Cast(), wants);
  queue.Push(Heal(), wants);
  EXPECT_TRUE(queue.TakeHits().empty());
  EXPECT_TRUE(queue.TakeFights().casts.empty());
  const auto facts = queue.TakeFacts();
  ASSERT_EQ(facts.size(), 1U);
  EXPECT_EQ(facts[0].pawn, 7U);
  EXPECT_EQ(facts[0].action, movement::MOVEMENT_ACTION_ABILITY_EXECUTED);
  EXPECT_EQ(facts[0].ability, 9U);

  // Kills need the hits too. Each take empties its part.
  wants.set_kills(true);
  wants.set_casts(true);
  wants.set_heals(true);
  queue.Push(Hit(), wants);
  queue.Push(Cast(), wants);
  queue.Push(Heal(), wants);
  EXPECT_EQ(queue.TakeHits().size(), 1U);
  EXPECT_TRUE(queue.TakeHits().empty());
  const auto fights = queue.TakeFights();
  EXPECT_EQ(fights.casts.size(), 1U);
  EXPECT_EQ(fights.typed.size(), 1U);
}

TEST(CombatQueueTest, NamesEachWatchedEvent) {
  CombatQueue queue;
  const StartResult wants;
  EXPECT_TRUE(queue.Watch(3, "PARRY"));
  EXPECT_FALSE(queue.Watch(3, "MODIFIER_EVENT_PARRY"));
  queue.Push(Fired(3), wants);
  queue.Push(Fired(4), wants);
  auto fights = queue.TakeFights();
  ASSERT_EQ(fights.fired.size(), 1U);
  EXPECT_EQ(fights.watched.at(3), (std::vector<std::string>{"PARRY", "MODIFIER_EVENT_PARRY"}));

  // The watch lasts past a take, until the queue is cleared.
  queue.Push(Fired(3), wants);
  EXPECT_EQ(queue.TakeFights().fired.size(), 1U);
  queue.Push(Fired(3), wants);
  EXPECT_EQ(queue.Clear(), std::vector<uint32_t>{3});
  EXPECT_TRUE(queue.TakeFights().fired.empty());
  queue.Push(Fired(3), wants);
  EXPECT_TRUE(queue.TakeFights().fired.empty());
}

TEST(CombatQueueTest, DropsWhatPassesTheLimit) {
  CombatQueue queue;
  StartResult wants;
  wants.set_damaged(true);
  for (size_t i = 0; i < CombatQueue::kLimit + 10; ++i) {
    queue.Push(Hit(), wants);
  }
  EXPECT_EQ(queue.TakeHits().size(), CombatQueue::kLimit);
}

}  // namespace
}  // namespace modlock::wasm
