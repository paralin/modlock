// Contract tests for what mods may log: a mod that logs or prints without end
// adds a bounded amount to the server's log, the log says that lines were left
// out, and an ordinary mod loses nothing.
#include <chrono>
#include <iostream>
#include <string>
#include <string_view>

#include "gtest/gtest.h"
#include "modlock/wasm_host.h"
#include "wasm/runtime/mod_log.h"

namespace {

using modlock::PluginContext;
using modlock::WasmHost;
using modlock::WasmHostObserver;
using modlock::wasm::LogBudget;
using modlock::wasm::ModLog;
using Outcome = modlock::wasm::LogBudget::Outcome;

// Heard counts the bytes of the lines and failures an observer hears.
class Heard final : public WasmHostObserver {
 public:
  void Started(std::string_view, const std::filesystem::path&, bool) override {}

  void Logged(std::string_view, std::string_view text) override { bytes += text.size(); }

  void Failed(std::string_view, std::string_view error) override { failure = error; }

  void Ui(std::string_view, int32_t, const modlock::wasm::ui::Change&) override {}

  size_t bytes = 0;
  std::string failure;
};

// Count returns how often part appears in text.
size_t Count(std::string_view text, std::string_view part) {
  size_t count = 0;
  for (auto at = text.find(part); at != std::string_view::npos; at = text.find(part, at + 1)) {
    ++count;
  }
  return count;
}

TEST(LogBudget, PausesOnceAndResumesAfterAMinute) {
  // The burst is spent, and only the first text left out says so.
  LogBudget budget(100, 10);
  const auto began = LogBudget::Clock::now();
  EXPECT_EQ(budget.Spend(100, began), Outcome::kKept);
  EXPECT_EQ(budget.Spend(1, began), Outcome::kPaused);
  EXPECT_EQ(budget.Spend(1, began + std::chrono::seconds(30)), Outcome::kLeftOut);

  // A minute's worth ends the pause, and the count covers it.
  EXPECT_EQ(budget.Spend(1, began + std::chrono::seconds(61)), Outcome::kResumed);
  EXPECT_EQ(budget.TakeLeftOut(), 2u);
  EXPECT_EQ(budget.Spend(1, began + std::chrono::seconds(61)), Outcome::kKept);

  // A long silence earns no more than the burst.
  EXPECT_EQ(budget.Spend(101, began + std::chrono::hours(9)), Outcome::kPaused);
}

TEST(ModLog, CutsALongLineBeforeAWholeCharacter) {
  // The cut falls inside the two bytes of the last character, which goes.
  ModLog log;
  testing::internal::CaptureStderr();
  const auto kept = log.Line("mod", std::string(ModLog::kLineBytes - 1, 'x') + "\u00e9");
  const auto written = testing::internal::GetCapturedStderr();
  ASSERT_TRUE(kept);
  EXPECT_TRUE(kept->ends_with("x [2 more bytes left out]"));
  EXPECT_EQ(written, "[mod] " + *kept + "\n");
}

// The mod logs and prints twice its budget. Its lines, its prints and its
// observers share one budget, and the reason it stops is still logged.
TEST(WasmHost, AModThatLogsWithoutEndAddsABoundedAmount) {
  for (const std::string_view method : {"log", "print"}) {
    // Load the mod that floods the log.
    SCOPED_TRACE(method);
    WasmHost host({});
    Heard heard;
    host.Observe(&heard);
    auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true});
    ASSERT_TRUE(plugin) << plugin.error();
    ASSERT_TRUE((*plugin)->Start());

    // An ordinary amount is kept whole.
    testing::internal::CaptureStderr();
    ASSERT_TRUE(host.Call("extension-go", "flood", method, "100000"));
    auto written = testing::internal::GetCapturedStderr();
    EXPECT_EQ(Count(written, std::string(1000, 'x') + "\n"), 100u);

    // Twice the budget adds no more than the budget, and says so once.
    testing::internal::CaptureStderr();
    for (int i = 0; i < 8; ++i) {
      ASSERT_TRUE(host.Call("extension-go", "flood", method, "1000000"));
    }
    written = testing::internal::GetCapturedStderr();
    EXPECT_GT(written.size(), ModLog::kBurst / 2);
    EXPECT_LT(written.size(), ModLog::kBurst * 1.1);
    EXPECT_LT(heard.bytes, ModLog::kBurst * 1.1);
    EXPECT_EQ(Count(written, "so its lines are left out"), 1u);

    // The reason the mod stops is in the log and reaches the observer.
    testing::internal::CaptureStderr();
    EXPECT_FALSE(host.Call("extension-go", "crash", "now", ""));
    written = testing::internal::GetCapturedStderr();
    EXPECT_EQ(Count(written, "[extension-go] stopped: "), 1u);
    EXPECT_TRUE(heard.failure.starts_with("stopped: "));
    (*plugin)->Stop();
    host.Unobserve(&heard);
  }
}

}  // namespace
