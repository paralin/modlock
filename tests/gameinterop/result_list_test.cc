#include "src/gameinterop/result_list.h"

#include <gtest/gtest.h>

#include <array>

namespace modlock::gameinterop {
namespace {

uint32_t Handle(const void* entry) {
  uint32_t handle = 0;
  std::memcpy(&handle, entry, sizeof(handle));
  return handle;
}

TEST(ResultListTest, DropsOneAndKeepsTheOrder) {
  std::array<uint32_t, 4> handles{5, 7, 9, 11};
  const auto left = DropResults(handles.data(), 4, sizeof(uint32_t),
                                [](const void* entry) { return Handle(entry) == 7; });
  EXPECT_EQ(left, 3);
  EXPECT_EQ(handles[0], 5u);
  EXPECT_EQ(handles[1], 9u);
  EXPECT_EQ(handles[2], 11u);
}

TEST(ResultListTest, MovesAWholeEntry) {
  struct Hit {
    uint32_t handle;
    float distances[2];
  };

  std::array<Hit, 3> hits{{{7, {1, 2}}, {9, {3, 4}}, {7, {5, 6}}}};
  const auto left = DropResults(hits.data(), 3, sizeof(Hit),
                                [](const void* entry) { return Handle(entry) == 7; });
  EXPECT_EQ(left, 1);
  EXPECT_EQ(hits[0].handle, 9u);
  EXPECT_EQ(hits[0].distances[0], 3);
  EXPECT_EQ(hits[0].distances[1], 4);
}

TEST(ResultListTest, AnEmptyListIsNotRead) {
  EXPECT_EQ(DropResults(nullptr, 0, sizeof(uint32_t), [](const void*) { return true; }), 0);
}

}  // namespace
}  // namespace modlock::gameinterop
