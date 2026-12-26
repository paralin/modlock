// Contract tests for what a mod placed and which players receive it.
#include <gtest/gtest.h>

#include <array>
#include <cstdint>
#include <cstring>
#include <map>
#include <memory>
#include <optional>
#include <set>
#include <string>
#include <string_view>
#include <vector>

#include "entity_list_fixture.h"
#include "transmit_fixture.h"
#include "wasm/world/placed.h"

namespace {

using namespace modlock;
using wasm::Placed;

// FakeEffect is a model whose entity is handle, which logs its removal.
struct FakeEffect final : render::WorldEffect {
  FakeEffect(std::vector<std::string>& log, std::optional<uint32_t> handle)
      : log(log), handle(handle) {}

  void Move(const std::optional<geometry::Vec3>&,
            const std::optional<std::array<float, 3>>&) override {}

  std::optional<uint32_t> Handle() const override { return handle; }

  void Remove() override {
    log.push_back("object");
    handle.reset();
  }

  std::vector<std::string>& log;
  std::optional<uint32_t> handle;
};

// FakeText is a text whose entity becomes next when its words change, as a
// refused SetMessage input rebuilds it. Without a next the rebuild fails.
struct FakeText final : render::WorldTextEntity {
  explicit FakeText(std::optional<uint32_t> handle) : handle(handle), next(handle) {}

  void SetMessage(std::string_view words) override {
    if (next) {
      message = words;
      handle = next;
    }
  }

  void SetOrigin(const std::optional<geometry::Vec3>&,
                 const std::optional<geometry::EulerAngles>&) override {}

  std::optional<uint32_t> Handle() const override { return handle; }

  void Remove() override { handle.reset(); }

  std::optional<uint32_t> handle;
  std::optional<uint32_t> next;
  std::string message;
};

// PlacedTest places things in a world where every entity stays at its index
// unless the test says it is gone.
class PlacedTest : public ::testing::Test, protected wasm::Module {
 protected:
  // AddModel places a model behind the entity handle.
  uint32_t AddModel(uint32_t handle) {
    auto added = placed.AddObject(std::make_unique<FakeEffect>(log, handle));
    EXPECT_TRUE(added);
    return added.value_or(0);
  }

  wasm::PlacedThing& Object(uint32_t id) { return **placed.Find(id, true); }

  // Sends reports whether the player in slot receives entity.
  bool Sends(int32_t slot, uint32_t entity) {
    modlock::testing::FakeInfo info(slot);
    gameinterop::TransmitSet set(info.bytes.data());
    looked = 0;
    placed.Withhold(
        set,
        [&](uint32_t handle) {
          ++looked;
          return !gone.contains(handle);
        },
        [&](uint32_t handle, auto visit) {
          if (const auto child = children.find(handle); child != children.end()) {
            visit(child->second);
          }
        });
    return info.Sends(entity);
  }

  void Prune() {
    placed.Prune([&](uint32_t handle) { return !gone.contains(handle); });
  }

  std::vector<std::string> log;
  // gone holds the entities whose index is empty or another entity's.
  std::set<uint32_t> gone;
  std::map<uint32_t, uint32_t> children;
  int looked = 0;
  Placed placed{*this, [this](uint32_t handle) { log.push_back(std::to_string(handle)); }};
};

TEST_F(PlacedTest, EachKindOfThingHasItsOwnError) {
  const auto id = AddModel(300);
  EXPECT_EQ(id, 300u);
  placed.AddEntity(301);
  EXPECT_TRUE(placed.Find(id, true));
  EXPECT_TRUE(placed.Find(id, false));
  EXPECT_TRUE(placed.Find(301, false));
  EXPECT_EQ(placed.Find(301, true).error(), "no object has that identifier");
  EXPECT_EQ(placed.Find(999, false).error(), "the mod did not create the entity");
  EXPECT_EQ(placed.SetText(id, "words").error(), "the object is not text");
  EXPECT_FALSE(placed.AddObject(std::make_unique<FakeEffect>(log, std::nullopt)));
}

TEST_F(PlacedTest, AnUnrestrictedThingReachesTheNextPlayerInASlot) {
  // One model has an audience, one is hidden from the player who leaves, and
  // one has no limit.
  const auto shown = AddModel(300);
  const auto hidden = AddModel(301);
  AddModel(302);
  placed.ShowOnlyTo(Object(shown), 0b110);
  placed.SetHidden(Object(hidden), 1, true);
  EXPECT_TRUE(Sends(1, 300));
  EXPECT_FALSE(Sends(1, 301));

  // The next player there is outside the audience and hidden from nothing.
  Leave(1);
  EXPECT_FALSE(Sends(1, 300));
  EXPECT_TRUE(Sends(1, 301));
  EXPECT_TRUE(Sends(1, 302));
  EXPECT_TRUE(Sends(2, 300));
}

TEST_F(PlacedTest, ALimitCoversTheEntitiesBelow) {
  const auto id = AddModel(300);
  children[300] = 310;
  placed.ShowOnlyTo(Object(id), 0b1);
  EXPECT_TRUE(Sends(0, 310));
  EXPECT_FALSE(Sends(1, 310));

  // ShowToAll lifts the audience and leaves the players it is hidden from.
  placed.SetHidden(Object(id), 2, true);
  placed.ShowToAll(Object(id));
  EXPECT_TRUE(Sends(1, 300));
  EXPECT_FALSE(Sends(2, 300));
}

TEST_F(PlacedTest, ASlotOutOfRangeIsIgnored) {
  const auto id = AddModel(300);
  for (const int32_t slot : {-1, 64, 1000}) {
    placed.SetHidden(Object(id), slot, true);
  }
  EXPECT_FALSE(Object(id).Limited());
  Leave(-1);
  Leave(64);
}

TEST_F(PlacedTest, ARemovedThingStaysWithheldUntilItIsGone) {
  // An object and an entity shown only to slot 0, and an object hidden from
  // slot 2, keep their limits while the engine removes them.
  const auto shown = AddModel(300);
  const auto hidden = AddModel(301);
  placed.AddEntity(302);
  placed.ShowOnlyTo(Object(shown), 0b1);
  placed.SetHidden(Object(hidden), 2, true);
  placed.ShowOnlyTo(**placed.Find(302), 0b1);
  EXPECT_TRUE(placed.RemoveObject(shown));
  EXPECT_TRUE(placed.RemoveObject(hidden));
  placed.Retire(302);
  Prune();
  EXPECT_TRUE(Sends(0, 300));
  EXPECT_FALSE(Sends(1, 300));
  EXPECT_TRUE(Sends(1, 301));
  EXPECT_FALSE(Sends(2, 301));
  EXPECT_TRUE(Sends(0, 302));
  EXPECT_FALSE(Sends(1, 302));

  // Another entity that takes any retired index reaches everyone, before and
  // after the prune.
  gone.insert(300);
  gone.insert(301);
  gone.insert(302);
  EXPECT_TRUE(Sends(1, 300));
  EXPECT_TRUE(Sends(2, 301));
  EXPECT_TRUE(Sends(1, 302));
  Prune();
  gone.clear();
  EXPECT_TRUE(Sends(1, 300));
  EXPECT_TRUE(Sends(2, 301));
  EXPECT_TRUE(Sends(1, 302));
}

TEST_F(PlacedTest, RebuiltTextKeepsItsIdentifierAndLimits) {
  auto owned = std::make_unique<FakeText>(300);
  auto* text = owned.get();
  const auto id = *placed.AddObject(std::move(owned));
  EXPECT_EQ(id, 300u);
  placed.ShowOnlyTo(Object(id), 0b1);

  // Words the entity takes in place change nothing else.
  EXPECT_TRUE(placed.SetText(id, "first"));
  EXPECT_EQ(Object(id).entity, 300);

  // A rebuild moves the object to the new entity and hides both.
  text->next = 301;
  EXPECT_TRUE(placed.SetText(id, "second"));
  EXPECT_EQ(text->message, "second");
  EXPECT_EQ(Object(id).entity, 301);
  for (const uint32_t entity : {300, 301}) {
    EXPECT_TRUE(Sends(0, entity));
    EXPECT_FALSE(Sends(1, entity));
  }

  // Lifting the limit frees the new entity only.
  placed.ShowToAll(Object(id));
  EXPECT_FALSE(Sends(1, 300));
  EXPECT_TRUE(Sends(1, 301));
}

TEST_F(PlacedTest, TextWhoseEntityIsGoneRetiresNothing) {
  auto owned = std::make_unique<FakeText>(300);
  auto* text = owned.get();
  const auto id = *placed.AddObject(std::move(owned));
  placed.ShowOnlyTo(Object(id), 0b1);
  EXPECT_TRUE(placed.SetText(id, "words"));

  // A failed rebuild keeps the identifier, the limits and the old words.
  text->handle.reset();
  text->next.reset();
  EXPECT_TRUE(placed.SetText(id, "lost"));
  EXPECT_EQ(text->message, "words");
  EXPECT_TRUE(Object(id).Limited());

  // A rebuild that works limits the new entity and not the old index.
  text->next = 301;
  EXPECT_TRUE(placed.SetText(id, "back"));
  EXPECT_TRUE(Sends(1, 300));
  EXPECT_FALSE(Sends(1, 301));
}

TEST_F(PlacedTest, TheTransmitPassReadsOnlyLimitedThings) {
  for (uint32_t entity = 1000; entity < 3000; ++entity) {
    AddModel(entity);
  }
  EXPECT_TRUE(Sends(0, 1000));
  EXPECT_EQ(looked, 0);

  // A thing leaves the pass once its limits are lifted.
  placed.SetHidden(Object(1000), 0, true);
  EXPECT_FALSE(Sends(0, 1000));
  EXPECT_EQ(looked, 1);
  placed.SetHidden(Object(1000), 0, false);
  EXPECT_TRUE(Sends(0, 1000));
  EXPECT_EQ(looked, 0);
}

TEST_F(PlacedTest, AStopRemovesObjectsFirst) {
  placed.AddEntity(5);
  const auto first = AddModel(300);
  placed.SetHidden(Object(first), 0, true);
  WorldEnding();
  EXPECT_EQ(log, (std::vector<std::string>{"object", "5"}));
  EXPECT_FALSE(placed.Contains(first));
  EXPECT_TRUE(Sends(0, 300));
}

TEST(AtIndex, AnEntityBeingDeletedIsStillAtItsIndex) {
  // Link one live entity.
  test_support::FakeEntityList list;
  alignas(16) std::array<std::byte, 0x100> entity{};
  list.Link(entity.data());
  const uint32_t handle = test_support::FakeEntityList::kHandle;
  EXPECT_TRUE(wasm::AtIndex(list.System(), handle));
  EXPECT_FALSE(wasm::AtIndex(list.System(), handle + (1u << gameinterop::kSerialShift)));
  EXPECT_FALSE(wasm::AtIndex(list.System(), handle + gameinterop::kMaxEntitiesInList));
  EXPECT_FALSE(wasm::AtIndex(nullptr, handle));

  // Mark it for deletion: its live handle goes, and it stays at its index.
  const uint32_t flags = gameinterop::kEfDeleteFlags;
  std::memcpy(list.identity.data() + gameinterop::kIdentityFlagsOffset, &flags, sizeof(flags));
  EXPECT_EQ(gameinterop::EntityInstance(list.System(), handle), nullptr);
  EXPECT_TRUE(wasm::AtIndex(list.System(), handle));
}

}  // namespace
