// Contract tests for the nine console commands a player's game reports with:
// each reads into its own report, and a line for another mod or of another kind
// is told apart.
#include <optional>
#include <string>
#include <string_view>
#include <type_traits>

#include "gtest/gtest.h"
#include "wasm/reports.gen.h"

namespace modlock::wasm::reports {
namespace {

// Taken returns the Report line holds for the mod "duel", or nothing when the
// line holds none or another kind.
template <typename Report>
std::optional<Report> Taken(std::string_view line) {
  std::optional<Report> taken;
  const auto handled = Dispatch(line, "duel", [&](const auto& report) {
    if constexpr (std::is_same_v<std::remove_cvref_t<decltype(report)>, Report>) {
      taken = report;
    }
  });
  EXPECT_EQ(handled, true) << line;
  return taken;
}

TEST(Reports, ReadsAPress) {
  const auto press = Taken<PressReport>("modlockpress duel ready");
  ASSERT_TRUE(press);
  EXPECT_EQ(press->node, "ready");
}

TEST(Reports, ReadsALayoutsAction) {
  // The payload stays encoded, and a press without one leaves it empty.
  const auto action = Taken<ActionReport>("modlockaction duel card vote QUFB");
  ASSERT_TRUE(action);
  EXPECT_EQ(action->node, "card");
  EXPECT_EQ(action->action, "vote");
  EXPECT_EQ(action->payload, "QUFB");
  EXPECT_EQ(Taken<ActionReport>("modlockaction duel card close")->payload, "");
}

TEST(Reports, ReadsAnInput) {
  // The value is the rest of the line, spaces included.
  const auto input = Taken<InputReport>("modlockinput duel zoom wheel:1:0.5 x");
  ASSERT_TRUE(input);
  EXPECT_EQ(input->node, "zoom");
  EXPECT_EQ(input->value, "wheel:1:0.5 x");
  EXPECT_EQ(Taken<InputReport>("modlockinput duel zoom")->value, "");
}

TEST(Reports, ReadsAWindow) {
  const auto window = Taken<WindowReport>("modlockwindow duel scores 120 64 cm93MQ");
  ASSERT_TRUE(window);
  EXPECT_EQ(window->node, "scores");
  EXPECT_EQ(window->first, 120U);
  EXPECT_EQ(window->count, 64U);
  EXPECT_EQ(window->focus, "cm93MQ");

  // A number that is missing, negative or not one is absent.
  EXPECT_EQ(Taken<WindowReport>("modlockwindow duel scores 5")->count, std::nullopt);
  EXPECT_EQ(Taken<WindowReport>("modlockwindow duel scores -1 5")->first, std::nullopt);
  EXPECT_EQ(Taken<WindowReport>("modlockwindow duel scores a 5")->first, std::nullopt);
}

TEST(Reports, ReadsAGameAction) {
  // A word past the phase makes the phase unreadable.
  const auto action = Taken<GameActionReport>("modlockgame duel 1 3");
  ASSERT_TRUE(action);
  EXPECT_EQ(action->action, 1U);
  EXPECT_EQ(action->phase, 3U);
  EXPECT_EQ(Taken<GameActionReport>("modlockgame duel 1 3 1")->phase, std::nullopt);
}

TEST(Reports, ReadsAnOverlay) {
  EXPECT_EQ(Taken<OverlayReport>("modlockoverlay duel 6")->overlay, 6U);
  EXPECT_EQ(Taken<OverlayReport>("modlockoverlay duel chat")->overlay, std::nullopt);
}

TEST(Reports, ReadsAPlacement) {
  // The screen, the HUD and then each measured node.
  const auto placement = Taken<PlacementReport>(
      "modlockplacement duel 2520 1080 300 0 1920 1080 bar 0 -5 40 8 map 1 2 3 4");
  ASSERT_TRUE(placement);
  EXPECT_EQ(placement->screen.width, 2520);
  EXPECT_EQ(placement->hud.x, 300);
  EXPECT_EQ(placement->hud.height, 1080);
  ASSERT_EQ(placement->boxes.size(), 2U);
  EXPECT_EQ(placement->boxes[0].name, "bar");
  EXPECT_EQ(placement->boxes[0].box.y, -5);
  EXPECT_EQ(placement->boxes[1].box.height, 4);

  // A box cut short lacks its last numbers.
  const auto cut = Taken<PlacementReport>("modlockplacement duel 1 1 0 0 1 1 bar 0 0 4");
  ASSERT_EQ(cut->boxes.size(), 1U);
  EXPECT_EQ(cut->boxes[0].box.height, std::nullopt);
}

TEST(Reports, ReadsALanguageAndALeaveForEveryMod) {
  // Neither names a mod, so Dispatch leaves both.
  ASSERT_TRUE(ReadLanguage("modlocklang pt-BR"));
  EXPECT_EQ(ReadLanguage("modlocklang pt-BR")->tag, "pt-BR");
  EXPECT_FALSE(ReadLanguage("modlocklanguage pt-BR"));
  EXPECT_TRUE(ReadLeave("modlockleave"));
  EXPECT_FALSE(ReadLeave("modlockleaves"));
  const auto ignore = [](const auto&) {
    FAIL();
  };
  EXPECT_EQ(Dispatch("modlocklang pt-BR", "duel", ignore), std::nullopt);
  EXPECT_EQ(Dispatch("modlockleave", "duel", ignore), std::nullopt);
}

TEST(Reports, TellsAnotherModsReportFromAnotherCommand) {
  // A report for another mod, or without its words, is no report of this
  // mod's. Any other line may still be a command.
  const auto ignore = [](const auto&) {
    FAIL();
  };
  for (const char* line :
       {"modlockpress race ready", "modlockpress duel", "modlockwindow duels a"}) {
    EXPECT_EQ(Dispatch(line, "duel", ignore), false) << line;
  }
  for (const char* line : {"", "/restart", "modlockpress", "modlockpresses duel ready", "say hi"}) {
    EXPECT_EQ(Dispatch(line, "duel", ignore), std::nullopt) << line;
  }
}

}  // namespace
}  // namespace modlock::wasm::reports
