#include "src/gameinterop/list_entry.h"

#include <gtest/gtest.h>

#include <cstddef>

namespace modlock::gameinterop {
namespace {

struct Registers {
  uintptr_t rdi;
  uintptr_t r15;
};

struct Hit {
  void* surface;
  void* entity;
};

struct Hits {
  uint64_t count;
  Hit* list;
};

uintptr_t Address(const void* object) {
  return reinterpret_cast<uintptr_t>(object);
}

constexpr int32_t kEntity = offsetof(Hit, entity);

TEST(ListEntryTest, AnOffsetPicksTheEntry) {
  int first = 0;
  int second = 0;
  Hit list[] = {{nullptr, &first}, {nullptr, &second}};
  const Hits hits{2, list};

  constexpr EntryPath<Registers> path{offsetof(Hits, list), &Registers::r15, kEntity};
  EXPECT_EQ(ReadEntry(Registers{0, 0}, Address(&hits), path), &first);
  EXPECT_EQ(ReadEntry(Registers{0, sizeof(Hit)}, Address(&hits), path), &second);
}

TEST(ListEntryTest, WithoutAnOffsetTheBaseIsTheEntry) {
  int entity = 0;
  const Hit hit{nullptr, &entity};

  constexpr EntryPath<Registers> path{.field = kEntity};
  EXPECT_EQ(ReadEntry(Registers{0, 7}, Address(&hit), path), &entity);
}

TEST(ListEntryTest, NothingThereIsNull) {
  Hit list[] = {{&list, nullptr}};
  const Hits hits{1, list};
  const Hits empty{0, nullptr};

  constexpr EntryPath<Registers> indexed{offsetof(Hits, list), &Registers::r15, kEntity};
  constexpr EntryPath<Registers> direct{.field = kEntity};
  EXPECT_EQ(ReadEntry(Registers{}, Address(&hits), indexed), nullptr);
  EXPECT_EQ(ReadEntry(Registers{}, Address(&list[0]), direct), nullptr);
  EXPECT_EQ(ReadEntry(Registers{0, sizeof(Hit)}, Address(&empty), indexed), nullptr);
  EXPECT_EQ(ReadEntry(Registers{}, 0, indexed), nullptr);
  EXPECT_EQ(ReadEntry(Registers{}, 0, direct), nullptr);
}

}  // namespace
}  // namespace modlock::gameinterop
