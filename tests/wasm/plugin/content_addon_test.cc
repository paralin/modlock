// Contract tests for what a compiled mod's top-level code reads. A compiled mod
// runs that code while its module loads, before the mod starts, so its files,
// settings, metrics, texts and content addon must already be those of the build
// that loads.
#include <filesystem>
#include <fstream>
#include <map>
#include <string>
#include <string_view>
#include <vector>

#include "gtest/gtest.h"
#include "tests/wasm/runtime/instance_fixture.h"
#include "wasm/plugin/wasm_plugin.h"

namespace {

namespace metrics = modlock::wasm::metrics;
namespace settings = modlock::wasm::settings;

using instance_test::Wat;
using modlock::PluginContext;
using modlock::wasm::Build;
using modlock::wasm::Mods;
using modlock::wasm::WasmPlugin;

// kLoads calls the service "watch" at its top level.
constexpr std::string_view kLoads = R"((module
  (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
  (memory (export "memory") 1)
  (data (i32.const 0) "\0a\0bCallService\12\07\0a\05watch")
  (func (export "_initialize") (drop (call $call (i32.const 0) (i32.const 22))))
  (func (export "modlock_event") (param i32) (result i64) i64.const 0)))";

// kFails calls it too and then traps, so its build never loads.
constexpr std::string_view kFails = R"((module
  (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
  (memory (export "memory") 1)
  (data (i32.const 0) "\0a\0bCallService\12\07\0a\05watch")
  (func (export "_initialize") (drop (call $call (i32.const 0) (i32.const 22))) unreachable)
  (func (export "modlock_event") (param i32) (result i64) i64.const 0)))";

// OwnBuildTest runs builds of one mod whose top-level code reads what its build
// ships and declares.
class OwnBuildTest : public ::testing::Test {
 protected:
  OwnBuildTest() {
    mods_.extensions["watch"] = [this](std::string_view, std::string_view, std::string_view) {
      seen_.push_back(Reads());
      return std::string();
    };
  }

  ~OwnBuildTest() override { std::filesystem::remove_all(root_); }

  // Of returns the build of the mod's version, whose file, setting, metric and
  // text all carry that version.
  Build Of(const std::string& version, std::string_view text) {
    const auto dir = root_ / version;
    std::filesystem::create_directories(dir / "data");
    std::filesystem::create_directories(dir / "locales");
    std::ofstream(dir / "data" / "motd.txt") << "file " << version;
    std::ofstream(dir / "locales" / "en.json") << R"({"motd": "text )" << version << R"("})";
    Build build{.name = "lift", .module = Wat(text), .data = dir / "data"};
    build.manifest.set_slug("lift");
    build.manifest.set_version(version);
    auto* setting = build.manifest.add_settings();
    setting->set_key("speed");
    setting->set_kind(settings::Setting::KIND_NUMBER);
    setting->set_max(9);
    setting->set_default_value(version);
    auto* metric = build.manifest.add_metrics();
    metric->set_name("rides_" + version);
    metric->set_kind(metrics::Metric::KIND_COUNT);
    return build;
  }

  // Load loads the first build and starts it, as the host does.
  void Load(Build build) {
    auto instance = plugin_.Instantiate(build);
    ASSERT_TRUE(instance) << instance.error();
    plugin_.Attach(std::move(*instance), std::move(build));
    ASSERT_TRUE(plugin_.Start());
  }

  // Reads returns what the mod's host calls answer now.
  std::string Reads() {
    const auto file = plugin_.Files().Read("motd.txt");
    std::string reads = file && *file ? **file : "no file";
    reads += ", setting " + plugin_.PlayerSetting(0, "speed").value_or("none");
    for (const std::string version : {"1", "2"}) {
      if (plugin_.AddMetric(0, "rides_" + version, 1, "")) {
        reads += ", metric " + version;
      }
    }
    return reads + ", " +
           plugin_.Locales().Resolve("en", "motd", std::map<std::string, std::string>(),
                                     "no text") +
           ", " + plugin_.WithAddon("{addon}");
  }

  const std::filesystem::path root_ =
      std::filesystem::path(::testing::TempDir()) /
      (std::string("own-build-") + ::testing::UnitTest::GetInstance()->current_test_info()->name());
  Mods mods_;
  WasmPlugin plugin_{mods_, "lift", "lift", PluginContext{.check_only = true}};
  // seen_ is what the mod read each time a build's top-level code ran.
  std::vector<std::string> seen_;
};

constexpr char kFirst[] = "file 1, setting 1, metric 1, text 1, lift-1";
constexpr char kSecond[] = "file 2, setting 2, metric 2, text 2, lift-2";

TEST_F(OwnBuildTest, TopLevelCodeReadsItsOwnBuild) {
  ASSERT_NO_FATAL_FAILURE(Load(Of("1", kLoads)));
  EXPECT_EQ(seen_, (std::vector<std::string>{kFirst}));

  // A reload reads the new build's, though the old one still runs.
  const auto reloaded = plugin_.Reload(Of("2", kLoads));
  ASSERT_TRUE(reloaded) << reloaded.error();
  EXPECT_EQ(seen_, (std::vector<std::string>{kFirst, kSecond}));
  EXPECT_EQ(Reads(), kSecond);

  // A restart reads the running build's again.
  plugin_.RequestRestart(false);
  plugin_.Tick();
  EXPECT_EQ(seen_, (std::vector<std::string>{kFirst, kSecond, kSecond}));
  plugin_.Stop();
}

TEST_F(OwnBuildTest, ABuildThatDoesNotLoadLeavesTheRunningBuilds) {
  ASSERT_NO_FATAL_FAILURE(Load(Of("1", kLoads)));
  EXPECT_FALSE(plugin_.Reload(Of("2", kFails)));
  EXPECT_EQ(seen_, (std::vector<std::string>{kFirst, kSecond}));
  EXPECT_EQ(Reads(), kFirst);
  plugin_.Stop();
}

}  // namespace
