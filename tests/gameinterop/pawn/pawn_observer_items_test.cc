// Contract tests for the pawn observer's items, over the same recorded entity
// images.
#include <array>
#include <cstdint>
#include <cstring>
#include <string>

#include "gtest/gtest.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "tests/pawn_observer_fixture.h"

namespace pawn_observer_test {

namespace {

TEST(PawnObserver, GrantsAnItemOnceAndPreservesTheExistingLoadout) {
  // Observe a pawn that has room for a granted item.
  ItemFixture fixture;
  fixture.connection.image.SetIdentity(5, fixture.granted_item.data(), 11, 0);
  PawnObserver observer(fixture.Seams());
  ASSERT_TRUE(observer.Observe());
  modlock::gameinterop::AbilityDefinitions definitions(ItemFixture::Lookup,
                                                       ItemFixture::kAbilityScope);
  auto functions = ItemFixture::Functions();

  // The engine grants the item into the third handle.
  functions.add = +[](void* pawn, const char* name, uint64_t upgrade, void* extra) -> void* {
    // Check the grant's arguments.
    auto& fixture = *ItemFixture::current;
    EXPECT_EQ(pawn, fixture.pawn.data());
    EXPECT_STREQ(name, "upgrade_new");
    EXPECT_EQ(upgrade, 0u);
    EXPECT_EQ(extra, nullptr);

    // Count it and append the granted item.
    ++fixture.adds;
    fixture.InitAbility(fixture.granted_item, 201, 4);
    fixture.handles[2] = HandleOf(5, 11);
    fixture.SetCount(3);
    return fixture.granted_item.data();
  };

  // Unknown and non-item subclasses grant nothing.
  EXPECT_FALSE(observer.GrantItem(0, 999, definitions, functions));
  EXPECT_FALSE(observer.GrantItem(0, 100, definitions, functions));
  EXPECT_EQ(fixture.adds, 0);

  // A valid item grants once, into its slot.
  const auto item = observer.GrantItem(0, 201, definitions, functions);
  ASSERT_TRUE(item) << item.error();
  EXPECT_EQ(item->slot, 4);
  EXPECT_EQ(item->handle, HandleOf(5, 11));
  ASSERT_TRUE(observer.GrantItem(0, 201, definitions, functions));
  EXPECT_EQ(fixture.adds, 1);
  EXPECT_EQ(fixture.removes, 0);

  // The existing loadout stays in front.
  const auto owned = observer.CurrentAbilitiesForSlot(0);
  ASSERT_TRUE(owned);
  ASSERT_EQ(owned->size(), 3);
  EXPECT_EQ(owned->at(0).subclass_id, 100);
  EXPECT_EQ(owned->at(1).subclass_id, 200);
}

// SellNew is a shop that sells upgrade_new into the pawn's third handle from
// source 3, or refuses when the fixture does not apply it.
void* SellNew(void* pawn, const char* name, uint32_t flags, uint8_t source) {
  // Check the purchase's arguments and count it.
  auto& fixture = *ItemFixture::current;
  EXPECT_EQ(pawn, fixture.pawn.data());
  EXPECT_STREQ(name, "upgrade_new");
  EXPECT_EQ(flags, 7u);
  EXPECT_EQ(source, 3);
  ++fixture.buys;
  if (!fixture.apply) {
    return nullptr;
  }

  // Append the sold item.
  fixture.InitAbility(fixture.granted_item, 201, 4);
  fixture.handles[2] = HandleOf(5, 11);
  fixture.SetCount(3);
  return fixture.granted_item.data();
}

TEST(PawnObserver, BuysThroughTheShopAndImbuesTheHeldAbility) {
  // Observe a pawn with room for a bought item, whose items imbue.
  ItemFixture fixture;
  fixture.connection.image.SetIdentity(5, fixture.granted_item.data(), 11, 0);
  PawnObserver observer(fixture.Seams());
  ASSERT_TRUE(observer.Observe());
  modlock::gameinterop::AbilityDefinitions definitions(ItemFixture::Lookup,
                                                       ItemFixture::kAbilityScope);
  const modlock::gameinterop::BuyFunctions shop{&SellNew};
  const uint32_t effects = 1;
  std::memcpy(fixture.definition.data() + 0x20, &effects, sizeof(effects));
  const modlock::gameinterop::ImbueFunctions imbue{
      +[](void*, void*) { return ItemFixture::current->accept; },
      +[](void* item, void* ability) {
        // The bought item imbues the held ability.
        auto& fixture = *ItemFixture::current;
        EXPECT_EQ(item, fixture.granted_item.data());
        EXPECT_EQ(ability, fixture.hero.data());
        ++fixture.imbues;
      },
      0x20};

  // Unknown and non-item subclasses buy nothing.
  EXPECT_FALSE(observer.BuyItem(0, 999, {}, 3, definitions, shop, nullptr));
  EXPECT_FALSE(observer.BuyItem(0, 100, {}, 3, definitions, shop, nullptr));

  // A refusal by the shop says so.
  fixture.apply = false;
  const auto refused = observer.BuyItem(0, 201, {}, 3, definitions, shop, nullptr);
  ASSERT_FALSE(refused);
  EXPECT_NE(refused.error().find("refused"), std::string::npos) << refused.error();
  EXPECT_EQ(fixture.buys, 1);

  // A sale the hero does not own fails.
  const modlock::gameinterop::BuyFunctions lost{
      +[](void*, const char*, uint32_t, uint8_t) -> void* {
        return ItemFixture::current->granted_item.data();
      }};
  fixture.apply = true;
  const auto missing = observer.BuyItem(0, 201, {}, 3, definitions, lost, nullptr);
  ASSERT_FALSE(missing);
  EXPECT_NE(missing.error().find("does not own"), std::string::npos) << missing.error();

  // An imbue the ability refuses, into an empty slot, or without the game's
  // imbue spends nothing. Off Windows the definition read fails, which
  // refuses every imbue the same way.
  fixture.accept = false;
  EXPECT_FALSE(observer.BuyItem(0, 201, 0, 3, definitions, shop, &imbue));
  fixture.accept = true;
  EXPECT_FALSE(observer.BuyItem(0, 201, 2, 3, definitions, shop, &imbue));
  EXPECT_FALSE(observer.BuyItem(0, 201, 0, 3, definitions, shop, nullptr));
  EXPECT_EQ(fixture.buys, 1);
  EXPECT_EQ(fixture.imbues, 0);

#if defined(_WIN32)
  // A sale imbues the held ability once and returns the bought item.
  const auto imbued = observer.BuyItem(0, 201, 0, 3, definitions, shop, &imbue);
  ASSERT_TRUE(imbued) << imbued.error();
  EXPECT_EQ(imbued->handle, HandleOf(5, 11));
  EXPECT_EQ(fixture.buys, 2);
  EXPECT_EQ(fixture.imbues, 1);
  fixture.SetCount(2);
#endif

  // A sale without a target imbues nothing and returns the bought item.
  const int buys = fixture.buys;
  const auto bought = observer.BuyItem(0, 201, {}, 3, definitions, shop, nullptr);
  ASSERT_TRUE(bought) << bought.error();
  EXPECT_EQ(bought->handle, HandleOf(5, 11));
  EXPECT_EQ(bought->slot, 4);
  EXPECT_EQ(fixture.buys, buys + 1);
}

TEST(PawnObserver, ReconcilesItemsIdempotentlyWithoutRemovingHeroAbilities) {
  // Observe the fixture's loadout.
  ItemFixture fixture;
  PawnObserver observer(fixture.Seams());
  ASSERT_TRUE(observer.Observe());
  modlock::gameinterop::AbilityDefinitions definitions(ItemFixture::Lookup,
                                                       ItemFixture::kAbilityScope);
  const std::array targets{modlock::gameinterop::ItemTarget{201, 0x10001}};
  const auto functions = ItemFixture::Functions();

  // A batch with an unknown item changes nothing.
  const std::array invalid{targets[0], modlock::gameinterop::ItemTarget{999, 0x10001}};
  EXPECT_FALSE(observer.ReconcileItems(0, invalid, definitions, functions));
  EXPECT_EQ(fixture.removes, 0);
  EXPECT_EQ(fixture.adds, 0);

  // Reconciling replaces the item once, then does nothing.
  ASSERT_TRUE(observer.ReconcileItems(0, targets, definitions, functions));
  EXPECT_EQ(fixture.removes, 1);
  EXPECT_EQ(fixture.adds, 1);
  ASSERT_TRUE(observer.ReconcileItems(0, targets, definitions, functions));
  EXPECT_EQ(fixture.removes, 1);
  EXPECT_EQ(fixture.adds, 1);
  EXPECT_EQ(fixture.writes, 0);

  // The hero ability survives.
  auto owned = observer.CurrentAbilitiesForSlot(0);
  ASSERT_TRUE(owned);
  ASSERT_EQ(owned->size(), 2u);
  EXPECT_EQ((*owned)[0].subclass_id, 100u);
}

TEST(PawnObserver, RejectsFalseItemDispatchAndLostConnection) {
  // Observe the fixture's loadout.
  ItemFixture fixture;
  PawnObserver observer(fixture.Seams());
  ASSERT_TRUE(observer.Observe());
  modlock::gameinterop::AbilityDefinitions definitions(ItemFixture::Lookup,
                                                       ItemFixture::kAbilityScope);
  const std::array targets{modlock::gameinterop::ItemTarget{201, 0x10001}};

  // A grant the engine does not apply fails after the removal.
  fixture.apply = false;
  EXPECT_FALSE(observer.ReconcileItems(0, targets, definitions, ItemFixture::Functions()));
  EXPECT_EQ(fixture.removes, 1);
  EXPECT_EQ(fixture.adds, 0);

  // A grant that does not appear in the vector fails too.
  fixture.SetCount(1);
  EXPECT_FALSE(observer.ReconcileItems(0, targets, definitions, ItemFixture::Functions()));
  EXPECT_EQ(fixture.adds, 1);  // A non-null returned pointer cannot certify a grant.

  // A disconnect during the removal stops before the grant.
  fixture.apply = true;
  fixture.SetCount(2);
  fixture.disconnect_on_remove = true;
  EXPECT_FALSE(observer.ReconcileItems(0, targets, definitions, ItemFixture::Functions()));
  EXPECT_EQ(fixture.adds, 1);  // No grant after an engine callback changes the session.
}

TEST(PawnObserver, ReconcilesActiveItemSlotsThroughEngineSwap) {
  // Observe a hero ability in slot 7 and an item in slot 4.
  ItemFixture fixture;
  fixture.InitAbility(fixture.hero, 201, 7);
  fixture.InitAbility(fixture.item, 200, 4);
  PawnObserver observer{fixture.Seams()};
  ASSERT_TRUE(observer.Observe());
  modlock::gameinterop::AbilityDefinitions definitions(ItemFixture::Lookup,
                                                       ItemFixture::kAbilityScope);
  auto functions = ItemFixture::Functions();

  // The engine swaps two slots when asked.
  functions.swap_slots = +[](void* component, uint16_t first, uint16_t second) {
    // Check and count the swap, then exchange the two slots when asked.
    auto& f = *ItemFixture::current;
    EXPECT_EQ(component, f.pawn.data() + 0x48);
    ++f.writes;
    if (!f.apply) {
      return;
    }
    for (auto* item : {&f.hero, &f.item}) {
      uint16_t slot;
      std::memcpy(&slot, item->data() + 0x38, sizeof(slot));
      if (slot == first) {
        slot = second;
      } else if (slot == second) {
        slot = first;
      }
      std::memcpy(item->data() + 0x38, &slot, sizeof(slot));
    }
  };

  // A target list with a duplicate slot writes nothing.
  const std::array targets{modlock::gameinterop::ItemTarget{200, 1, 7},
                           modlock::gameinterop::ItemTarget{201, 1, 4}};
  auto duplicate = targets;
  duplicate.back().slot = 7;
  EXPECT_FALSE(observer.ReconcileItems(0, duplicate, definitions, functions));
  EXPECT_EQ(fixture.writes, 0);

  // Reconciling swaps once, then does nothing.
  ASSERT_TRUE(observer.ReconcileItems(0, targets, definitions, functions));
  EXPECT_EQ(fixture.writes, 1);
  ASSERT_TRUE(observer.ReconcileItems(0, targets, definitions, functions));
  EXPECT_EQ(fixture.writes, 1);

  // The slots read back swapped.
  const auto owned = observer.CurrentAbilitiesForSlot(0);
  ASSERT_TRUE(owned);
  EXPECT_EQ(owned->front().slot, 4);
  EXPECT_EQ(owned->back().slot, 7);

  // A swap the engine does not apply fails.
  auto reversed = targets;
  reversed.front().slot = 4;
  reversed.back().slot = 7;
  fixture.apply = false;
  EXPECT_FALSE(observer.ReconcileItems(0, reversed, definitions, functions));
  EXPECT_EQ(fixture.writes, 2);
}

}  // namespace

}  // namespace pawn_observer_test
