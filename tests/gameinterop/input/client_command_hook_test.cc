// A changeteam is routed in place only when the command has exactly the SDK's
// CCommand shape, so a different layout or command is left as the player sent
// it instead of written through.
#include "modlock/gameinterop/client_command_hook.h"

#include <gtest/gtest.h>

#include <algorithm>
#include <cstddef>
#include <cstring>
#include <string>
#include <string_view>

namespace modlock::gameinterop {
namespace {

// CommandVector mirrors CUtlVectorFixedGrowable<T, N> in the x64 SDK.
template <typename T, size_t N>
struct CommandVector {
  int32_t count = 0;
  T* data = nullptr;
  int32_t allocated = 0;
  int32_t grow = 0;
  T fixed[N]{};
};

// FakeCommand mirrors CCommand, tokenized on spaces as the engine stores it.
struct FakeCommand {
  int32_t argv0_size = 0;
  CommandVector<char, 512> text;
  CommandVector<char, 512> words;
  CommandVector<char*, 64> args;

  explicit FakeCommand(std::string_view line) {
    // Store the line, then each word with its terminator.
    std::memcpy(text.fixed, line.data(), line.size());
    text.count = static_cast<int32_t>(line.size() + 1);
    text.data = text.fixed;
    words.data = words.fixed;
    args.data = args.fixed;
    size_t start = 0;
    while (start < line.size()) {
      const auto end = std::min(line.find(' ', start), line.size());
      args.fixed[args.count++] = words.fixed + words.count;
      std::memcpy(words.fixed + words.count, line.data() + start, end - start);
      words.count += static_cast<int32_t>(end - start + 1);
      if (start == 0) {
        argv0_size = static_cast<int32_t>(std::min(end + 1, line.size()));
      }
      start = end + 1;
    }
  }

  std::string Line() const { return text.fixed; }

  std::string Arg(int index) const { return args.fixed[index]; }
};

static_assert(offsetof(FakeCommand, text) == 8);
static_assert(offsetof(FakeCommand, words) == 544);
static_assert(offsetof(FakeCommand, args) == 1080);

bool Read(const void* source, void* out, size_t size) {
  std::memcpy(out, source, size);
  return true;
}

bool Write(void* target, const void* source, size_t size) {
  std::memcpy(target, source, size);
  return true;
}

TEST(RouteTeamArgument, RewritesOnlyAPlayingSideOfChangeteam) {
  // A choice for side 2 goes to side 3 in both the text and the argument.
  FakeCommand chosen("changeteam 2");
  ASSERT_TRUE(RouteTeamArgument(&chosen, 3, Read, Write));
  EXPECT_EQ(chosen.Line(), "changeteam 3");
  EXPECT_EQ(chosen.Arg(1), "3");

  // The name's case does not matter.
  FakeCommand upper("ChangeTeam 3");
  ASSERT_TRUE(RouteTeamArgument(&upper, 2, Read, Write));
  EXPECT_EQ(upper.Arg(1), "2");

  // Anything else is left as sent: another command, spectating, an extra
  // argument or a longer side.
  for (const auto* line : {"selecthero 2", "changeteam 1", "changeteam 2 3", "changeteam 23"}) {
    FakeCommand other(line);
    EXPECT_FALSE(RouteTeamArgument(&other, 3, Read, Write)) << line;
    EXPECT_EQ(other.Line(), line);
  }

  // So is a route off the playing sides, and an argument count that does not
  // match the layout.
  FakeCommand spectate("changeteam 2");
  EXPECT_FALSE(RouteTeamArgument(&spectate, 1, Read, Write));
  EXPECT_EQ(spectate.Arg(1), "2");
  FakeCommand shifted("changeteam 2");
  shifted.args.count = 9;
  EXPECT_FALSE(RouteTeamArgument(&shifted, 3, Read, Write));
  EXPECT_EQ(shifted.Arg(1), "2");

  // A failed read writes nothing.
  FakeCommand unreadable("changeteam 2");
  EXPECT_FALSE(
      RouteTeamArgument(&unreadable, 3, [](const void*, void*, size_t) { return false; }, Write));
  EXPECT_EQ(unreadable.Line(), "changeteam 2");
}

}  // namespace
}  // namespace modlock::gameinterop
