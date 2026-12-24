#include <gtest/gtest.h>

#include <filesystem>
#include <fstream>
#include <map>

#include "wasm/core/locales.h"
#include "wasm/ui/ui.h"

namespace modlock::wasm {
namespace {

TEST(LocalesTest, NormalizeSteamAndBcp47) {
  EXPECT_EQ(NormalizeLocale("english"), "en");
  EXPECT_EQ(NormalizeLocale("Spanish"), "es");
  EXPECT_EQ(NormalizeLocale("latam"), "es-419");
  EXPECT_EQ(NormalizeLocale("japanese"), "ja");
  EXPECT_EQ(NormalizeLocale("schinese"), "zh-Hans");
  EXPECT_EQ(NormalizeLocale("brazilian"), "pt-BR");
  EXPECT_EQ(NormalizeLocale("pt_br"), "pt-BR");
  EXPECT_EQ(NormalizeLocale("zh-hans"), "zh-Hans");
  EXPECT_EQ(NormalizeLocale("../en"), "");
  EXPECT_EQ(NormalizeLocale(""), "");
}

TEST(LocalesTest, AbsentDirectoryIsEmptyCatalog) {
  const auto dir = std::filesystem::temp_directory_path() / "modlock_locales_empty_test";
  std::filesystem::remove_all(dir);
  std::filesystem::create_directories(dir);
  auto loaded = LocaleCatalog::Load(dir);
  ASSERT_TRUE(loaded.has_value());
  EXPECT_TRUE(loaded->Empty());
  EXPECT_FALSE(loaded->HasKey("#welcome.heading"));
  EXPECT_EQ(
      loaded->Resolve("es", "#welcome.heading", std::map<std::string, std::string>{}, "Welcome"),
      "Welcome");
  std::filesystem::remove_all(dir);
}

TEST(LocalesTest, FallbackChainAndInterpolation) {
  const auto dir = std::filesystem::temp_directory_path() / "modlock_locales_fallback_test";
  std::filesystem::remove_all(dir);
  std::filesystem::create_directories(dir / "locales");
  {
    std::ofstream f(dir / "locales" / "en.json");
    f << R"({"welcome.heading": "Welcome", "welcome.step": "Step {step} of {s:total}"})";
  }
  {
    std::ofstream f(dir / "locales" / "es.json");
    f << R"({"welcome.heading": "Bienvenido", "welcome.step": "Paso {step} de {s:total}"})";
  }
  {
    std::ofstream f(dir / "locales" / "ja.json");
    f << R"({"welcome.heading": "\u3088\u3046\u3053\u305d"})";
  }

  auto loaded = LocaleCatalog::Load(dir);
  ASSERT_TRUE(loaded.has_value());
  EXPECT_FALSE(loaded->Empty());
  EXPECT_TRUE(loaded->HasKey("#welcome.heading"));
  EXPECT_FALSE(loaded->HasKey("#Citadel_HeroName_Haze"));

  const std::map<std::string, std::string> vars = {{"step", "2"}, {"total", "3"}};
  // Exact match
  EXPECT_EQ(loaded->Resolve("es", "#welcome.heading", vars), "Bienvenido");
  EXPECT_EQ(loaded->Resolve("ja", "#welcome.heading", vars), "ようこそ");
  // Region-to-base fallback (es-419 -> es)
  EXPECT_EQ(loaded->Resolve("es-419", "#welcome.step", vars), "Paso 2 de 3");
  // Missing key in ja falls back to en
  EXPECT_EQ(loaded->Resolve("ja", "#welcome.step", vars), "Step 2 of 3");
  // Unknown language falls back to en
  EXPECT_EQ(loaded->Resolve("fr", "#welcome.heading", vars), "Welcome");
  // Missing key everywhere falls back to caller fallback
  EXPECT_EQ(loaded->Resolve("ja", "#missing.key", vars, "Fallback"), "Fallback");

  std::filesystem::remove_all(dir);
}

TEST(LocalesTest, UiTreesResolvesModTokensAndPreservesStockTokens) {
  const auto dir = std::filesystem::temp_directory_path() / "modlock_locales_ui_test";
  std::filesystem::remove_all(dir);
  std::filesystem::create_directories(dir / "locales");
  {
    std::ofstream f(dir / "locales" / "en.json");
    f << R"({"welcome.heading": "Welcome", "welcome.tip": "Press {key}"})";
  }
  {
    std::ofstream f(dir / "locales" / "es.json");
    f << R"({"welcome.heading": "Bienvenido", "welcome.tip": "Pulsa {key}"})";
  }
  {
    std::ofstream f(dir / "locales" / "ja.json");
    f << R"({"welcome.heading": "ようこそ"})";
  }

  auto loaded = LocaleCatalog::Load(dir);
  ASSERT_TRUE(loaded.has_value());

  UiTrees trees;
  trees.SetLocales(&*loaded);

  ui::Change change;
  change.set_reset(true);
  auto* root = change.add_set();
  root->set_id("");
  root->set_kind(ui::KIND_PANEL);
  root->add_children("heading");
  root->add_children("hero");

  auto* heading = change.add_set();
  heading->set_id("heading");
  heading->set_kind(ui::KIND_LABEL);
  heading->set_token("#welcome.heading");
  heading->set_tooltip("#welcome.tip");
  (*heading->mutable_variables())["key"] = "F";

  auto* hero = change.add_set();
  hero->set_id("hero");
  hero->set_kind(ui::KIND_LABEL);
  hero->set_token("#Citadel_HeroName_Haze");

  // Apply in Spanish: mod token resolves & clears token; stock token stays intact.
  std::optional<ui::Change> stamped;
  ASSERT_TRUE(trees.Apply(1, change, &stamped, "es").has_value());
  ASSERT_TRUE(stamped.has_value());
  ASSERT_EQ(stamped->set_size(), 3);
  EXPECT_EQ(stamped->set(1).text(), "Bienvenido");
  EXPECT_TRUE(stamped->set(1).token().empty());
  EXPECT_EQ(stamped->set(1).tooltip(), "Pulsa F");
  EXPECT_EQ(stamped->set(2).token(), "#Citadel_HeroName_Haze");
  EXPECT_TRUE(stamped->set(2).text().empty());

  // Switch player 1 to Japanese: Relocalize emits only the mod-token node,
  // with heading in Japanese and missing tooltip falling back to English.
  auto reloc = trees.Relocalize(1, "ja");
  ASSERT_TRUE(reloc.has_value());
  ASSERT_EQ(reloc->set_size(), 1);
  EXPECT_EQ(reloc->set(0).id(), "heading");
  EXPECT_EQ(reloc->set(0).text(), "ようこそ");
  EXPECT_EQ(reloc->set(0).tooltip(), "Press F");

  std::filesystem::remove_all(dir);
}

}  // namespace
}  // namespace modlock::wasm
