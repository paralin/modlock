// Contract tests for players' mod settings: each kind accepts only its own
// values in canonical form, a missing or refused default falls back to the
// kind's first value, and a settings file keeps values across hosts.
#include "modlock/wasm_settings.h"

#include <filesystem>
#include <fstream>
#include <iterator>
#include <string>

#if !defined(_WIN32)
#include <sys/resource.h>
#include <unistd.h>

#include <csignal>
#endif

#include "gtest/gtest.h"
#include "wasm/core/settings.h"

namespace {

using modlock::wasm::Canonical;
using modlock::wasm::DefaultValue;
using modlock::wasm::settings::Setting;

TEST(Settings, AcceptsEachKindsValues) {
  // A choice accepts only its listed values.
  Setting layout;
  layout.set_kind(Setting::KIND_CHOICE);
  layout.add_choices()->set_value("corner");
  layout.add_choices()->set_value("center");
  EXPECT_EQ(Canonical(layout, "center"), "center");
  EXPECT_FALSE(Canonical(layout, "top"));

  // A switch accepts only true and false.
  Setting muted;
  muted.set_kind(Setting::KIND_SWITCH);
  EXPECT_EQ(Canonical(muted, "true"), "true");
  EXPECT_FALSE(Canonical(muted, "1"));

  // A number must lie within the bounds and on a step from min.
  Setting scale;
  scale.set_kind(Setting::KIND_NUMBER);
  scale.set_min(0.5);
  scale.set_max(2);
  scale.set_step(0.25);

  // A number prints in canonical form; one off a step, out of range or malformed is refused.
  EXPECT_EQ(Canonical(scale, "1.50"), "1.5");
  EXPECT_FALSE(Canonical(scale, "1.6"));
  EXPECT_FALSE(Canonical(scale, "3"));
  EXPECT_FALSE(Canonical(scale, "1.5x"));
}

TEST(Settings, DefaultsToTheDeclaredOrFirstValue) {
  // Set up a choice of two.
  Setting layout;
  layout.set_kind(Setting::KIND_CHOICE);
  layout.add_choices()->set_value("corner");
  layout.add_choices()->set_value("center");

  // A choice defaults to its declared value when listed, else to its first.
  EXPECT_EQ(DefaultValue(layout), "corner");
  layout.set_default_value("center");
  EXPECT_EQ(DefaultValue(layout), "center");
  layout.set_default_value("top");
  EXPECT_EQ(DefaultValue(layout), "corner");

  // A switch defaults to off.
  Setting muted;
  muted.set_kind(Setting::KIND_SWITCH);
  EXPECT_EQ(DefaultValue(muted), "false");

  // A number defaults to its minimum.
  Setting scale;
  scale.set_kind(Setting::KIND_NUMBER);
  scale.set_min(0.5);
  scale.set_max(2);
  EXPECT_EQ(DefaultValue(scale), "0.5");
}

TEST(FileSettings, KeepsValuesAcrossHosts) {
  // Store values in one host and read them in the next.
  const auto path = std::filesystem::path(testing::TempDir()) / "modlock-settings-test.json";
  std::filesystem::remove(path);
  {
    modlock::FileSettings settings(path);
    EXPECT_FALSE(settings.Value("hud", 7, "layout"));
    settings.Store("hud", 7, "layout", "corner");
    settings.Store("hud", 7, "layout", "center");
    settings.Store("hud", 8, "layout", "corner");
  }
  modlock::FileSettings settings(path);
  EXPECT_EQ(settings.Value("hud", 7, "layout"), "center");
  EXPECT_EQ(settings.Value("hud", 8, "layout"), "corner");
  EXPECT_FALSE(settings.Value("other", 7, "layout"));
  std::filesystem::remove(path);
}

// SettingsFile gives each case an empty directory for one settings file.
class SettingsFile : public ::testing::Test {
 protected:
  void SetUp() override {
    dir = std::filesystem::path(testing::TempDir()) /
          (std::string("modlock-") + testing::UnitTest::GetInstance()->current_test_info()->name());
    std::filesystem::remove_all(dir);
    std::filesystem::create_directories(dir);
    path = dir / "settings.json";
  }

  void TearDown() override { std::filesystem::remove_all(dir); }

  static void Write(const std::filesystem::path& file, const std::string& text) {
    std::ofstream(file, std::ios::binary) << text;
  }

  static std::string Read(const std::filesystem::path& file) {
    std::ifstream in(file, std::ios::binary);
    return {std::istreambuf_iterator<char>(in), std::istreambuf_iterator<char>()};
  }

  // Files counts what the directory holds.
  [[nodiscard]] size_t Files() const {
    return static_cast<size_t>(std::distance(std::filesystem::directory_iterator(dir), {}));
  }

  std::filesystem::path dir;
  std::filesystem::path path;
};

TEST_F(SettingsFile, MovesAFileThatDoesNotDecodeAsideAndKeepsEveryEarlierOne) {
  // Cut one file off, and a second one later.
  Write(path, "{\"values\": [{");
  {
    modlock::FileSettings settings(path);
    EXPECT_FALSE(std::filesystem::exists(path));
    settings.Store("hud", 7, "layout", "center");
  }
  Write(path, "cut off again");
  modlock::FileSettings settings(path);

  // Both keep their bytes under their own names, and new values still save.
  EXPECT_EQ(Read(dir / "settings.json.unreadable"), "{\"values\": [{");
  EXPECT_EQ(Read(dir / "settings.json.unreadable.2"), "cut off again");
  settings.Store("hud", 7, "layout", "corner");
  EXPECT_EQ(modlock::FileSettings(path).Value("hud", 7, "layout"), "corner");
}

TEST_F(SettingsFile, LeavesAFileItCannotReadAloneAndKeepsValuesInMemory) {
  // A directory under the file's name exists and never reads as a file, for
  // any user the test runs as.
  std::filesystem::create_directories(path);
  Write(path / "kept", "text");
  modlock::FileSettings settings(path);
  settings.Store("hud", 7, "layout", "center");
  EXPECT_EQ(settings.Value("hud", 7, "layout"), "center");
  EXPECT_EQ(Read(path / "kept"), "text");
  EXPECT_EQ(Files(), 1U);
}

#if !defined(_WIN32)
TEST_F(SettingsFile, NeverReplacesAFileItCannotMoveAside) {
  // A directory no one may write to keeps its files under their names, except
  // from root.
  if (geteuid() == 0) {
    GTEST_SKIP() << "root may write to any directory";
  }
  Write(path, "cut off");
  std::filesystem::permissions(
      dir, std::filesystem::perms::owner_read | std::filesystem::perms::owner_exec);
  modlock::FileSettings settings(path);
  std::filesystem::permissions(dir, std::filesystem::perms::owner_all);

  // A save after the directory opens up still leaves the file alone.
  settings.Store("hud", 7, "layout", "center");
  EXPECT_EQ(Read(path), "cut off");
  EXPECT_EQ(Files(), 1U);
  EXPECT_EQ(settings.Value("hud", 7, "layout"), "center");
}

TEST_F(SettingsFile, KeepsThePreviousFileWhenAWriteRunsOutOfSpace) {
  // Save one value, then let this process write no file past 16 bytes.
  modlock::FileSettings settings(path);
  settings.Store("hud", 7, "layout", "center");
  const auto saved = Read(path);
  ASSERT_GT(saved.size(), 16U);
  rlimit limit{};
  ASSERT_EQ(getrlimit(RLIMIT_FSIZE, &limit), 0);
  const auto ignored = std::signal(SIGXFSZ, SIG_IGN);
  const rlimit small{.rlim_cur = 16, .rlim_max = limit.rlim_max};
  ASSERT_EQ(setrlimit(RLIMIT_FSIZE, &small), 0);
  settings.Store("hud", 7, "layout", "corner");
  setrlimit(RLIMIT_FSIZE, &limit);
  std::signal(SIGXFSZ, ignored);

  // The previous file stays whole with nothing beside it, and the new value
  // stays in memory.
  EXPECT_EQ(Read(path), saved);
  EXPECT_EQ(Files(), 1U);
  EXPECT_EQ(settings.Value("hud", 7, "layout"), "corner");
}
#endif

}  // namespace
