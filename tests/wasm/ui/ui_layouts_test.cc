// Contract tests for the layouts a mod's interface trees show: a layout stays
// inside the mod's addon and its limits, and its press reaches the mod only
// from the player whose tree shows it, small and at a player's pace.
#include <chrono>
#include <cstdint>
#include <string>
#include <utility>
#include <vector>

#include "gtest/gtest.h"
#include "tests/wasm/ui/ui_fixture.h"
#include "wasm/ui/ui.h"

namespace ui_test {

namespace {

// ShowLayout returns a change that shows the layout node id.
Change ShowLayout(std::string id) {
  auto change = Set(std::move(id), modlock::wasm::ui::KIND_LAYOUT);
  change.mutable_set(0)->set_layout("board.xml");
  return change;
}

TEST(UiTrees, TakesALayoutsPressFromThePlayerWhoseTreeShowsIt) {
  // Slot 3's tree shows the layout; slot 4's does not.
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(3, ShowLayout("card")));
  ASSERT_TRUE(trees.Apply(3, Set("ready", modlock::wasm::ui::KIND_BUTTON)));
  ASSERT_TRUE(trees.Apply(4, Set("card", modlock::wasm::ui::KIND_BUTTON)));

  // The press carries the slot the engine named, whatever its line says, and
  // its payload's text: "eyJ2b3RlIjoxfQ" is {"vote":1}.
  auto press = trees.Action(3, "card vote eyJ2b3RlIjoxfQ", kStart);
  ASSERT_TRUE(press) << press.error();
  EXPECT_EQ(press->player(), 3);
  EXPECT_EQ(press->node(), "card");
  EXPECT_EQ(press->action(), "vote");
  EXPECT_EQ(press->payload(), R"({"vote":1})");
  auto bare = trees.Action(3, "card close", kStart);
  ASSERT_TRUE(bare) << bare.error();
  EXPECT_EQ(bare->player(), 3);
  EXPECT_EQ(bare->payload(), "");

  // Another player, a button, a missing layout or a bad name is refused.
  EXPECT_FALSE(trees.Action(4, "card vote eyJ2b3RlIjoxfQ", kStart));
  EXPECT_FALSE(trees.Action(3, "ready vote", kStart));
  EXPECT_FALSE(trees.Action(3, "shop vote", kStart));
  for (const char* line : {"card", "card ", "card a;quit", "card a/b", "card vote !!"}) {
    EXPECT_FALSE(trees.Action(3, line, kStart)) << line;
  }
}

TEST(UiTrees, TakesALayoutsPressesOnlyFromItsBindingsThatPress) {
  // The layout binds a pressing panel and a label.
  UiTrees trees;
  auto change = ShowLayout("card");
  auto* buy = change.mutable_set(0)->add_bindings();
  buy->set_panel("buy");
  buy->set_press(true);
  change.mutable_set(0)->add_bindings()->set_panel("price");
  ASSERT_TRUE(trees.Apply(3, change));

  // Only the pressing binding's press passes, with no payload.
  auto press = trees.Action(3, "card buy", kStart);
  ASSERT_TRUE(press) << press.error();
  EXPECT_EQ(press->action(), "buy");
  EXPECT_FALSE(trees.Action(3, "card price", kStart));
  EXPECT_FALSE(trees.Action(3, "card vote eyJ2b3RlIjoxfQ", kStart));

  // Once the mod stops binding the press, the panel's press is refused.
  change.mutable_set(0)->mutable_bindings(0)->set_press(false);
  ASSERT_TRUE(trees.Apply(3, change));
  EXPECT_FALSE(trees.Action(3, "card buy", kStart));
}

TEST(UiTrees, RefusesBindingsALayoutCannotDraw) {
  // A binding outside a layout, without a panel's name, or a second one of a
  // panel is refused, and the tree stays as it was.
  UiTrees trees;
  auto label = Set("card", modlock::wasm::ui::KIND_LABEL);
  label.mutable_set(0)->add_bindings()->set_panel("buy");
  EXPECT_FALSE(trees.Apply(3, label));
  for (const char* name : {"", "a b", "a;quit"}) {
    auto change = ShowLayout("card");
    change.mutable_set(0)->add_bindings()->set_panel(name);
    EXPECT_FALSE(trees.Apply(3, change)) << name;
  }
  auto twice = ShowLayout("card");
  twice.mutable_set(0)->add_bindings()->set_panel("buy");
  twice.mutable_set(0)->add_bindings()->set_panel("buy");
  EXPECT_FALSE(trees.Apply(3, twice));
  EXPECT_FALSE(trees.Action(3, "card buy", kStart));
}

TEST(UiTrees, HoldsABindingsPropertiesToANodesLimits) {
  // A binding may localize its panel's text, add classes, style it and set an
  // image from the game's content.
  UiTrees trees;
  auto change = ShowLayout("card");
  auto* price = change.mutable_set(0)->add_bindings();
  price->set_panel("price");
  price->set_token("#shop.price");
  (*price->mutable_variables())["gold"] = "300";
  price->add_classes("sold-out");
  price->mutable_style()->set_color(0xff0000ff);
  price->set_image("file://{images}/hud/gold.png");
  ASSERT_TRUE(trees.Apply(3, change));

  // A bad token, variable, class or image is refused as a node's would be.
  const auto refused = [&](auto spoil) {
    auto bad = change;
    spoil(*bad.mutable_set(0)->mutable_bindings(0));
    return !trees.Apply(3, bad);
  };
  EXPECT_TRUE(refused([](auto& b) { b.set_token("shop.price"); }));
  EXPECT_TRUE(refused([](auto& b) { b.set_token("#shop price"); }));
  EXPECT_TRUE(refused([](auto& b) { (*b.mutable_variables())["a b"] = "1"; }));
  EXPECT_TRUE(refused([](auto& b) { b.add_classes("a.b"); }));
  EXPECT_TRUE(refused([](auto& b) { b.set_image("https://example.com/a.png"); }));
}

TEST(UiTrees, RefusesALayoutsOversizedPayload) {
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(3, ShowLayout("card")));

  // 180 bytes of payload pass; 181 do not, nor does text that is not UTF-8.
  const auto encode = [](size_t bytes) {
    // "QUFB" is "AAA"; a tail of one or two bytes is "QQ" or "QUE".
    std::string encoded;
    for (size_t at = 0; at + 3 <= bytes; at += 3) {
      encoded += "QUFB";
    }
    encoded += bytes % 3 == 1 ? "QQ" : bytes % 3 == 2 ? "QUE" : "";
    return encoded;
  };
  auto most = trees.Action(3, "card keep " + encode(UiTrees::kActionPayload), kStart);
  ASSERT_TRUE(most) << most.error();
  EXPECT_EQ(most->payload(), std::string(UiTrees::kActionPayload, 'A'));
  EXPECT_FALSE(trees.Action(3, "card keep " + encode(UiTrees::kActionPayload + 1), kStart));
  EXPECT_FALSE(trees.Action(3, "card keep " + encode(3000), kStart));
  EXPECT_FALSE(trees.Action(3, "card keep _w", kStart));
}

TEST(UiTrees, KeepsEachPlayersLayoutPressesToAPace) {
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(3, ShowLayout("card")));
  ASSERT_TRUE(trees.Apply(4, ShowLayout("card")));

  // A burst passes and the next press at once is refused, for that player only.
  for (int i = 0; i < static_cast<int>(UiTrees::kActionBurst); ++i) {
    EXPECT_TRUE(trees.Action(3, "card watch", kStart)) << i;
  }
  EXPECT_FALSE(trees.Action(3, "card watch", kStart));
  EXPECT_TRUE(trees.Action(4, "card watch", kStart));

  // A quarter second later one more press passes.
  const auto later = kStart + std::chrono::milliseconds(250);
  EXPECT_TRUE(trees.Action(3, "card watch", later));
  EXPECT_FALSE(trees.Action(3, "card watch", later));
}

TEST(UiTrees, TakesNoLayoutPressOnceTheModStops) {
  // A stopping mod clears every tree, so its layouts' presses go nowhere.
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(3, ShowLayout("card")));
  ASSERT_TRUE(trees.Action(3, "card close", kStart));
  EXPECT_EQ(trees.Clear(), std::vector<int32_t>{3});
  EXPECT_FALSE(trees.Action(3, "card close", kStart));

  // A player who leaves takes their layout's presses with them.
  ASSERT_TRUE(trees.Apply(5, ShowLayout("card")));
  EXPECT_TRUE(trees.Drop(5));
  EXPECT_FALSE(trees.Action(5, "card close", kStart));
}

}  // namespace

}  // namespace ui_test
