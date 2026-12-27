// Contract tests for the content addon a compiled mod's top-level code sees. A
// compiled mod runs that code while its module loads, before the mod starts, so
// {addon} must already stand for the addon of the build that loads.
#include <string>
#include <string_view>
#include <vector>

#include "gtest/gtest.h"
#include "tests/wasm/runtime/instance_fixture.h"
#include "wasm/plugin/wasm_plugin.h"

namespace {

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

// AddonTest runs builds of one mod whose top-level code asks what {addon} is.
class AddonTest : public ::testing::Test {
 protected:
  AddonTest() {
    mods_.extensions["watch"] = [this](std::string_view, std::string_view, std::string_view) {
      seen_.push_back(Addon());
      return std::string();
    };
  }

  // Of returns the build of the mod's version, running the module in text.
  static Build Of(const std::string& version, std::string_view text) {
    Build build{.name = "lift", .module = Wat(text)};
    build.manifest.set_slug("lift");
    build.manifest.set_version(version);
    return build;
  }

  // Load loads the first build and starts it, as the host does.
  void Load(Build build) {
    auto instance = plugin_.Instantiate(build.module, build.manifest);
    ASSERT_TRUE(instance) << instance.error();
    plugin_.Attach(std::move(*instance), std::move(build));
    ASSERT_TRUE(plugin_.Start());
  }

  std::string Addon() const { return plugin_.WithAddon("{addon}"); }

  Mods mods_;
  WasmPlugin plugin_{mods_, "lift", "lift", PluginContext{.check_only = true}};
  // seen_ is what {addon} was each time a build's top-level code asked.
  std::vector<std::string> seen_;
};

TEST_F(AddonTest, TopLevelCodeSeesItsOwnBuildsAddon) {
  // The first load names the addon before the module runs.
  ASSERT_NO_FATAL_FAILURE(Load(Of("1", kLoads)));
  EXPECT_EQ(seen_, (std::vector<std::string>{"lift-1"}));

  // A reload names the new build's.
  const auto reloaded = plugin_.Reload(Of("2", kLoads));
  ASSERT_TRUE(reloaded) << reloaded.error();
  EXPECT_EQ(seen_, (std::vector<std::string>{"lift-1", "lift-2"}));
  EXPECT_EQ(Addon(), "lift-2");

  // A restart names the running build's again.
  plugin_.RequestRestart(false);
  plugin_.Tick();
  EXPECT_EQ(seen_, (std::vector<std::string>{"lift-1", "lift-2", "lift-2"}));
  plugin_.Stop();
}

TEST_F(AddonTest, ABuildThatDoesNotLoadLeavesTheRunningBuildsAddon) {
  ASSERT_NO_FATAL_FAILURE(Load(Of("1", kLoads)));
  EXPECT_FALSE(plugin_.Reload(Of("2", kFails)));
  EXPECT_EQ(seen_, (std::vector<std::string>{"lift-1", "lift-2"}));
  EXPECT_EQ(Addon(), "lift-1");
  plugin_.Stop();
}

}  // namespace
