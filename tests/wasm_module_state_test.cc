// Checks that a module keeps its collections in the containers of
// core/lifetime.h, which make it decide when each value ends.
#include <gtest/gtest.h>

#include <filesystem>
#include <fstream>
#include <iterator>
#include <regex>
#include <set>
#include <string>
#include <vector>

namespace {

// kOwnHooks are the modules that release their collections in After hooks,
// because releasing one entry depends on the others or reaches into another
// part.
const std::set<std::string> kOwnHooks{"Cues", "ModifierHolds", "Seating", "StepModel"};

// Declarations returns the text of the class body that starts at open, without
// comments, nested classes and function bodies.
std::string Declarations(const std::string& source, size_t open) {
  // Drop the comments, so a brace or a semicolon in one does not count.
  static const std::regex comment("//[^\n]*");
  const auto text = std::regex_replace(source.substr(open), comment, "");

  // Keep what stands directly in the body, and end each nested block as a
  // statement.
  std::string body;
  int depth = 0;
  for (const char c : text) {
    if (c == '}' && --depth == 0) {
      break;
    }
    if (depth == 1) {
      body += c;
    }
    if (c == '{') {
      ++depth;
    }
  }
  return body;
}

// PlainCollections returns "Class member" for each standard collection that a
// class deriving from Module in source keeps as a plain member.
std::vector<std::string> PlainCollections(const std::string& source) {
  static const std::regex module(R"((?:class|struct)\s+(\w+)[^;{]*:[^;{]*\bModule\b[^;{]*\{)");
  static const std::regex member(
      R"((?:^|[;:}{])\s*(?:mutable\s+)?std::(?:unordered_)?(?:multi)?(?:map|set|vector|deque|list)<[^;{}]*>\s*(\w+)\s*(?=[;={]))");
  std::vector<std::string> found;
  for (std::sregex_iterator match(source.begin(), source.end(), module), end; match != end;
       ++match) {
    const auto name = (*match)[1].str();
    const auto body =
        Declarations(source, static_cast<size_t>(match->position() + match->length()) - 1);
    for (std::sregex_iterator field(body.begin(), body.end(), member); field != end; ++field) {
      found.push_back(name + " " + (*field)[1].str());
    }
  }
  return found;
}

TEST(ModuleState, TheCheckFindsPlainCollections) {
  const std::string source = R"(
class Kept final : public Module, public Calls {
 public:
  std::vector<int> Take() { return {}; }
  std::map<int, int> Read(int key);
  // std::set<int> old_;
 private:
  struct Inner { std::set<int> inside_; };
  PerSlot<std::set<int>, kLife> held_{*this};
  std::map<int, std::set<int>> plain_;
  std::unordered_map<int,
                     int>
      wrapped_;
  std::vector<int> queue_{};
  std::map<int, std::function<void()>> calls_ = {};
};
class Other { std::set<int> free_; };
)";
  EXPECT_EQ(PlainCollections(source), (std::vector<std::string>{"Kept plain_", "Kept wrapped_",
                                                                "Kept queue_", "Kept calls_"}));
}

TEST(ModuleState, ModulesHoldTheirCollections) {
  int modules = 0;
  for (const auto& entry : std::filesystem::recursive_directory_iterator(MODLOCK_WASM_SOURCES)) {
    // Skip generated code, which has no modules.
    const auto path = entry.path().filename().string();
    if ((!path.ends_with(".h") && !path.ends_with(".cc")) || path.contains(".pb.") ||
        path.contains(".gen.")) {
      continue;
    }
    std::ifstream file(entry.path());
    const std::string source(std::istreambuf_iterator<char>(file), {});
    modules += source.contains("public Module") ? 1 : 0;
    for (const auto& found : PlainCollections(source)) {
      const auto name = found.substr(0, found.find(' '));
      EXPECT_TRUE(kOwnHooks.contains(name))
          << found << " can outlive its mod: hold it in PerSlot, PerEntity or Single";
    }
  }
  EXPECT_GE(modules, 16);
}

}  // namespace
