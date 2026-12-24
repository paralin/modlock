// Contract tests for the generated name rules and limits, and for how the
// interface checks apply them: what the last allowed name or count is, and which
// words refuse the first one past it.
#include <string>

#include "gtest/gtest.h"
#include "wasm/rules.gen.h"
#include "wasm/ui/ui_check.h"

namespace modlock::wasm {
namespace {

// Why returns why node cannot be drawn, or an empty string.
std::string Why(const ui::Node& node) {
  const auto checked = CheckNode(node);
  return checked ? "" : checked.error();
}

TEST(Rules, NamesHoldTheirAlphabetsAndLengths) {
  // Each rule takes its longest name and refuses one byte more.
  EXPECT_TRUE(rules::IsNodeId(std::string(64, 'a')));
  EXPECT_FALSE(rules::IsNodeId(std::string(65, 'a')));
  EXPECT_TRUE(rules::IsActionName(std::string(64, 'a')));
  EXPECT_FALSE(rules::IsActionName(std::string(65, 'a')));
  EXPECT_TRUE(rules::IsClassName(std::string(128, 'a')));
  EXPECT_FALSE(rules::IsClassName(std::string(129, 'a')));
  EXPECT_TRUE(rules::IsTextToken("#" + std::string(128, 'a')));
  EXPECT_FALSE(rules::IsTextToken("#" + std::string(129, 'a')));

  // The marks a name may hold differ by rule, and no name is empty.
  EXPECT_TRUE(rules::IsNodeId("ability:0"));
  EXPECT_FALSE(rules::IsActionName("ability:0"));
  EXPECT_TRUE(rules::IsActionName("buy.item-1"));
  EXPECT_FALSE(rules::IsClassName("a.b"));
  EXPECT_FALSE(rules::IsVariableName("a-b"));
  EXPECT_FALSE(rules::IsActionName(""));
  EXPECT_FALSE(rules::IsTextToken("#"));
  EXPECT_FALSE(rules::IsActionName("caf\xc3\xa9"));
}

TEST(Rules, PathsStayInTheAddonAndImagesInTheGame) {
  // A path never climbs out, and an image never leaves the game's content.
  EXPECT_TRUE(rules::IsLayoutPath("shop/card.xml"));
  EXPECT_FALSE(rules::IsLayoutPath("../card.xml"));
  EXPECT_FALSE(rules::IsLayoutPath("/card.xml"));
  EXPECT_FALSE(rules::IsLayoutPath("shop/card.css"));
  EXPECT_TRUE(rules::IsSheetPath("shop/card.css"));
  EXPECT_TRUE(rules::IsContentImage("file://{images}/hud/gold.png"));
  EXPECT_FALSE(rules::IsContentImage("https://example.com/a.png"));
  EXPECT_TRUE(rules::IsImagePlaceholder("{icon}"));
  EXPECT_FALSE(rules::IsImagePlaceholder("{}"));
}

TEST(UiCheck, RefusesANodesIdInWordsOfItsLength) {
  // The length is refused before the letters, each in its own words.
  ui::Node node;
  node.set_id(std::string(64, 'a'));
  EXPECT_EQ(Why(node), "");
  node.set_id(std::string(65, '!'));
  EXPECT_TRUE(Why(node).contains("a node id is too long")) << Why(node);
  node.set_id("a b");
  EXPECT_TRUE(Why(node).contains("a node id is letters, digits, '_', '-', '.' and ':'"))
      << Why(node);
}

TEST(UiCheck, HoldsANodeToTheGeneratedLimits) {
  // Each case fills a field to its limit, which passes, then goes one past.
  const auto bounded = [](size_t most, auto fill) {
    for (const size_t count : {most, most + 1}) {
      ui::Node node;
      node.set_id("node");
      fill(node, count);
      EXPECT_EQ(Why(node).empty(), count == most) << count << ": " << Why(node);
    }
  };
  bounded(rules::kNodeTextMax, [](auto& node, size_t n) { node.set_text(std::string(n, 'x')); });
  bounded(rules::kNodeDataMax, [](auto& node, size_t n) { node.set_data(std::string(n, 'x')); });
  bounded(rules::kNodeClassesCount, [](auto& node, size_t n) {
    for (size_t i = 0; i < n; ++i) {
      node.add_classes("c" + std::to_string(i));
    }
  });
  bounded(rules::kNodeChildrenCount, [](auto& node, size_t n) {
    for (size_t i = 0; i < n; ++i) {
      node.add_children("c" + std::to_string(i));
    }
  });
  bounded(rules::kNodeVariablesCount, [](auto& node, size_t n) {
    for (size_t i = 0; i < n; ++i) {
      (*node.mutable_variables())["v" + std::to_string(i)] = "1";
    }
  });
}

}  // namespace
}  // namespace modlock::wasm
