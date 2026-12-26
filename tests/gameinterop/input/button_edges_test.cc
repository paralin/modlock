// A press reaches a mod once, however often the client sends its command and
// however many commands arrive together.
#include "modlock/gameinterop/button_edges.h"

#include <gtest/gtest.h>

#include <array>
#include <cstdint>
#include <initializer_list>
#include <string>

namespace modlock::gameinterop {
namespace {

constexpr uint64_t kReload = 1ull << 13;
constexpr uint64_t kItem = 1ull << 40;

using State = std::array<uint64_t, 3>;

// The button states of the game's EInButtonState, for one button.
constexpr State kUp{0, 0, 0};
constexpr State kDown{kItem, 0, 0};
constexpr State kDownUp{0, kItem, 0};
constexpr State kUpDown{kItem, kItem, 0};
constexpr State kUpDownUp{0, 0, kItem};
constexpr State kDownUpDown{kItem, 0, kItem};

struct Command {
  int32_t number;
  State state;
};

// Changes folds commands and spells what they changed: d for a press, u for a
// release, and t for a tap within one command.
std::string Changes(std::initializer_list<Command> commands) {
  ButtonEdges edges;
  std::string changes;
  for (const auto& [number, state] : commands) {
    const auto [pressed, released] = edges.Fold(1, number, state);
    if (pressed || released) {
      changes += pressed && released ? 't' : pressed ? 'd' : 'u';
    }
  }
  return changes;
}

TEST(ButtonEdges, ReportsAPressAndItsReleaseOnce) {
  EXPECT_EQ(Changes({{1, kUp}, {2, kUpDown}, {3, kDown}, {4, kDown}, {5, kDownUp}, {6, kUp}}),
            "du");
}

TEST(ButtonEdges, SkipsCommandsThatArriveAgain) {
  // Each packet repeats the commands of the last one.
  EXPECT_EQ(Changes({{1, kUp},
                     {2, kUpDown},
                     {1, kUp},
                     {2, kUpDown},
                     {3, kDown},
                     {2, kUpDown},
                     {3, kDown},
                     {4, kDownUp},
                     {3, kDown},
                     {4, kDownUp},
                     {5, kUp}}),
            "du");
}

TEST(ButtonEdges, ReadsAChangeRepeatedInTheNextCommandsAsOne) {
  EXPECT_EQ(Changes({{1, kUp},
                     {2, kUpDown},
                     {3, kUpDown},
                     {4, kUpDown},
                     {5, kDown},
                     {6, kDownUp},
                     {7, kDownUp},
                     {8, kUpDownUp},
                     {9, kUpDownUp}}),
            "dut");
}

TEST(ButtonEdges, FindsAChangeWhoseCommandWasLost) {
  EXPECT_EQ(Changes({{1, kUp}, {4, kDown}, {9, kUp}}), "du");
}

TEST(ButtonEdges, KeepsQuickPressesApart) {
  EXPECT_EQ(Changes({{1, kUpDown}, {2, kDownUp}, {3, kUpDown}, {4, kDownUp}}), "dudu");
  EXPECT_EQ(Changes({{1, kUpDown}, {2, kDown}, {3, kDownUpDown}, {4, kDownUp}}), "ddu");
  EXPECT_EQ(Changes({{1, kUpDownUp}, {2, kUp}, {3, kUpDownUp}}), "tt");
}

TEST(ButtonEdges, StartsAfreshWhenAClientCountsFromTheStart) {
  EXPECT_EQ(Changes({{5000, kUpDown}, {5001, kDown}, {1, kUp}, {2, kUpDown}, {3, kDownUp}}), "ddu");
}

TEST(ButtonEdges, ReportsNothingForAButtonThatWasDownAtFirst) {
  EXPECT_EQ(Changes({{70, kDown}, {71, kDownUp}}), "u");
}

TEST(ButtonEdges, TellsButtonsApart) {
  ButtonEdges edges;
  edges.Fold(1, 1, {kReload, kReload, 0});
  const auto change = edges.Fold(1, 2, {kItem, kReload | kItem, 0});
  EXPECT_EQ(change.pressed, kItem);
  EXPECT_EQ(change.released, kReload);
}

TEST(ButtonEdges, StartsAfreshForTheNextConnectionInTheSlot) {
  // The first player leaves with the button down at command 100. The next one
  // counts from less than that, and presses the button in their third command.
  ButtonEdges edges;
  edges.Fold(1, 99, kUp);
  edges.Fold(1, 100, kUpDown);
  EXPECT_EQ(edges.Fold(2, 1, kUp).released, 0u);
  EXPECT_EQ(edges.Fold(2, 2, kUp).pressed, 0u);
  EXPECT_EQ(edges.Fold(2, 3, kUpDown).pressed, kItem);
  EXPECT_EQ(edges.Fold(2, 4, kDownUp).released, kItem);
}

}  // namespace
}  // namespace modlock::gameinterop
