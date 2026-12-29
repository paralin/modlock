// Contract test for the compiled module cache: a later engine maps what an
// earlier one compiled, a corrupt entry is compiled again and replaced, and
// engines with other settings keep their own entries.
#include "wasm/runtime/module_cache.h"

#include <array>
#include <cstdint>
#include <filesystem>
#include <fstream>
#include <string>
#include <vector>
#include <wasmtime.hh>

#include "gtest/gtest.h"

namespace modlock::wasm {
namespace {

namespace fs = std::filesystem;

// kAnswer is a module exporting f, which returns 7.
constexpr std::array<uint8_t, 34> kAnswer = {
    0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
    // Type section: one function type, no parameters, one i32 result.
    0x01, 0x05, 0x01, 0x60, 0x00, 0x01, 0x7f,
    // Function section: one function of type 0.
    0x03, 0x02, 0x01, 0x00,
    // Export section: "f" is function 0.
    0x07, 0x05, 0x01, 0x01, 0x66, 0x00, 0x00,
    // Code section: no locals, i32.const 7, end.
    0x0a, 0x06, 0x01, 0x04, 0x00, 0x41, 0x07, 0x0b};

// kAnswerImmediate is where kAnswer keeps the constant it returns.
constexpr size_t kAnswerImmediate = 32;

// FreshDirectory returns an empty directory named for the test.
fs::path FreshDirectory(const std::string& name) {
  const auto directory = fs::path(::testing::TempDir()) / ("module_cache_" + name);
  fs::remove_all(directory);
  return directory;
}

// Entries lists the entries in directory.
std::vector<fs::path> Entries(const fs::path& directory) {
  std::vector<fs::path> entries;
  for (const auto& file : fs::directory_iterator(directory)) {
    if (file.path().extension() == ".cwasm") {
      entries.push_back(file.path());
    }
  }
  return entries;
}

// Answer instantiates module with engine and returns what f returns.
int32_t Answer(wasmtime::Engine& engine, const wasmtime::Module& module) {
  // Instantiate the module and call f.
  wasmtime::Store store(engine);
  auto context = store.context();
  auto instance = wasmtime::Instance::create(context, module, {}).unwrap();
  auto f = std::get<wasmtime::Func>(*instance.get(context, "f"));
  return f.call(context, std::vector<wasmtime::Val>{}).unwrap()[0].i32();
}

TEST(ModuleCache, MapsWhatAnEarlierEngineCompiled) {
  // The first engine compiles the module and writes its entry.
  const auto directory = FreshDirectory("hit");
  wasmtime::Engine first;
  ModuleCache first_cache(first, directory);
  auto compiled = first_cache.Load(kAnswer);
  ASSERT_TRUE(compiled.has_value()) << compiled.error();
  EXPECT_EQ(compiled->origin, ModuleCache::Origin::kCompiled);
  ASSERT_EQ(Entries(directory).size(), 1u);

  // A second engine with the same settings, as in the next process, maps the
  // entry without compiling, and the mapped module runs.
  wasmtime::Engine second;
  ModuleCache second_cache(second, directory);
  auto mapped = second_cache.Load(kAnswer);
  ASSERT_TRUE(mapped.has_value()) << mapped.error();
  EXPECT_EQ(mapped->origin, ModuleCache::Origin::kMapped);
  EXPECT_EQ(Answer(second, mapped->module), 7);
  EXPECT_EQ(Entries(directory).size(), 1u);
}

TEST(ModuleCache, CompilesAgainOverACorruptEntry) {
  // Write the entry.
  const auto directory = FreshDirectory("corrupt");
  wasmtime::Engine engine;
  ModuleCache cache(engine, directory);
  ASSERT_TRUE(cache.Load(kAnswer).has_value());
  const auto entries = Entries(directory);
  ASSERT_EQ(entries.size(), 1u);

  // Overwrite it with bytes Wasmtime cannot map.
  std::ofstream(entries[0], std::ios::binary | std::ios::trunc) << "not a compiled module";

  // The corrupt entry is a miss: the load compiles a module that runs.
  auto compiled = cache.Load(kAnswer);
  ASSERT_TRUE(compiled.has_value()) << compiled.error();
  EXPECT_EQ(compiled->origin, ModuleCache::Origin::kCompiled);
  EXPECT_EQ(Answer(engine, compiled->module), 7);

  // Its entry replaced the corrupt one, so the next engine maps it.
  wasmtime::Engine next;
  ModuleCache next_cache(next, directory);
  auto mapped = next_cache.Load(kAnswer);
  ASSERT_TRUE(mapped.has_value()) << mapped.error();
  EXPECT_EQ(mapped->origin, ModuleCache::Origin::kMapped);
  EXPECT_EQ(Entries(directory), entries);
}

TEST(ModuleCache, MissesForAnEngineWithOtherSettings) {
  // A default engine writes its entry.
  const auto directory = FreshDirectory("settings");
  wasmtime::Engine plain;
  ModuleCache plain_cache(plain, directory);
  ASSERT_TRUE(plain_cache.Load(kAnswer).has_value());

  // An engine that consumes fuel compiles different code, so it neither maps
  // the default engine's entry nor replaces it.
  wasmtime::Config config;
  config.consume_fuel(true);
  wasmtime::Engine fueled(std::move(config));
  ModuleCache fueled_cache(fueled, directory);
  auto loaded = fueled_cache.Load(kAnswer);
  ASSERT_TRUE(loaded.has_value()) << loaded.error();
  EXPECT_EQ(loaded->origin, ModuleCache::Origin::kCompiled);
  EXPECT_EQ(Entries(directory).size(), 2u);

  // Each engine then maps its own entry.
  EXPECT_EQ(fueled_cache.Load(kAnswer)->origin, ModuleCache::Origin::kMapped);
  EXPECT_EQ(plain_cache.Load(kAnswer)->origin, ModuleCache::Origin::kMapped);
}

TEST(ModuleCache, KeepsTheMostRecentlyUsedEntries) {
  // Fill the directory past its bound with modules that differ in their
  // answer; the first module is used again before the last few are written.
  const auto directory = FreshDirectory("bound");
  wasmtime::Engine engine;
  ModuleCache cache(engine, directory);
  auto module = kAnswer;
  for (uint8_t i = 0; i < ModuleCache::kKeptEntries + 2; ++i) {
    module[kAnswerImmediate] = i;
    ASSERT_TRUE(cache.Load(module).has_value());
    if (i == ModuleCache::kKeptEntries - 2) {
      module[kAnswerImmediate] = 0;
      ASSERT_EQ(cache.Load(module)->origin, ModuleCache::Origin::kMapped);
    }
  }

  // The directory holds the bound, and the module used again is among them.
  EXPECT_EQ(Entries(directory).size(), ModuleCache::kKeptEntries);
  module[kAnswerImmediate] = 0;
  EXPECT_EQ(cache.Load(module)->origin, ModuleCache::Origin::kMapped);
}

}  // namespace
}  // namespace modlock::wasm
