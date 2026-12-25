#include "src/gameinterop/code_site.h"

#include <gtest/gtest.h>

#include <sstream>
#include <vector>

namespace modlock::gameinterop {
namespace {

struct Row {
  CodeSite site;
  const char* loss;
};

TEST(CodeSiteTest, ARowWithOtherCodeFailsAlone) {
  uint8_t code[] = {0x90, 0x38, 0x86, 0x48, 0x3a, 0x98};
  constexpr Row rows[] = {
      {{"first", 1, "38 86"}, "the first attack misses"},
      {{"moved", 1, "3A 98"}, "the second attack misses"},
      {{"third", 4, "3A 98"}, "the third attack misses"},
  };

  std::vector<uint8_t*> hooked;
  std::ostringstream log;
  InstallRows(rows, log, [&](size_t row) -> std::expected<void, std::string> {
    auto address = SiteAddress(rows[row].site, code);
    if (!address) {
      return std::unexpected(address.error());
    }
    hooked.push_back(*address);
    return {};
  });

  EXPECT_EQ(hooked, (std::vector<uint8_t*>{code + 1, code + 4}));
  EXPECT_EQ(log.str(),
            "[modlock] free-for-all: moved has other code at its hook; the second attack misses\n");
}

}  // namespace
}  // namespace modlock::gameinterop
