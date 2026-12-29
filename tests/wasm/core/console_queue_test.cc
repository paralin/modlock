// Contract tests for the console lines mods send: a line is reported just
// before it runs, waits for the first world, and is never reported when it
// does not run.
#include "wasm/core/console_queue.h"

#include <gtest/gtest.h>

#include <expected>
#include <string>
#include <string_view>
#include <vector>

namespace modlock::wasm {
namespace {

using Events = std::vector<std::string>;

// ConsoleQueueTest records what a queue reports and runs, in order.
class ConsoleQueueTest : public ::testing::Test {
 protected:
  ConsoleQueueTest() {
    console_.Listen([this](std::string_view mod, std::string_view line) {
      events_.push_back(std::string(mod) + " sends " + std::string(line));
    });
  }

  Events events_;
  // open_ is false while the console is missing, and takes_ while it takes no
  // lines.
  bool open_ = true;
  bool takes_ = true;
  ConsoleQueue console_{[this]() -> std::expected<ConsoleQueue::Run, std::string> {
    if (!open_) {
      return std::unexpected("no console");
    }
    return [this](const std::string& line) {
      events_.push_back("runs " + line);
      return takes_;
    };
  }};
};

TEST_F(ConsoleQueueTest, ALineIsReportedForItsModJustBeforeItRuns) {
  EXPECT_TRUE(console_.Start().empty());
  EXPECT_TRUE(console_.Send("first", "sv_gravity 400"));
  EXPECT_TRUE(console_.Send("second", "sv_gravity 800; ai_disabled 1"));
  EXPECT_EQ(events_, (Events{"first sends sv_gravity 400", "runs sv_gravity 400",
                             "second sends sv_gravity 800; ai_disabled 1",
                             "runs sv_gravity 800; ai_disabled 1"}));
}

TEST_F(ConsoleQueueTest, ALineBeforeTheFirstWorldIsReportedWhenItRuns) {
  // The queue keeps the lines without asking whether their mods still run.
  EXPECT_TRUE(console_.Send("first", "sv_gravity 400"));
  EXPECT_TRUE(console_.Send("second", "ai_disabled 1"));
  EXPECT_EQ(events_, Events{});
  EXPECT_TRUE(console_.Start().empty());
  const Events ran{"first sends sv_gravity 400", "runs sv_gravity 400",
                   "second sends ai_disabled 1", "runs ai_disabled 1"};
  EXPECT_EQ(events_, ran);

  // A later world runs nothing again.
  EXPECT_TRUE(console_.Start().empty());
  EXPECT_EQ(events_, ran);
}

TEST_F(ConsoleQueueTest, ALineThatDoesNotRunIsNotReported) {
  // A refused line fails at once, before the first world too, and takes every
  // command beside it along.
  const auto early = console_.Send("mod", "exec server.cfg");
  ASSERT_FALSE(early);
  EXPECT_EQ(early.error(), "exec is an engine file control, which a mod may not run");
  EXPECT_TRUE(console_.Start().empty());
  EXPECT_FALSE(console_.Send("mod", "sv_gravity 400; exec server.cfg"));

  // Neither is a line for a console that is missing.
  open_ = false;
  const auto missing = console_.Send("mod", "sv_gravity 400");
  ASSERT_FALSE(missing);
  EXPECT_EQ(missing.error(), "no console");
  EXPECT_EQ(events_, Events{});
}

TEST_F(ConsoleQueueTest, StartReturnsWhyWaitingLinesDidNotRun) {
  EXPECT_TRUE(console_.Send("mod", "sv_gravity 400"));
  takes_ = false;
  EXPECT_EQ(console_.Start(), Events{"the server console is unavailable"});
}

}  // namespace
}  // namespace modlock::wasm
