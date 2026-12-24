#include "gameinterop/entity_list.h"

#include <gtest/gtest.h>

#include <array>
#include <cstddef>
#include <cstdint>
#include <vector>

#include "gameinterop/memory_access.h"
#include "modlock/gameinterop/entity_abi.h"

namespace modlock::gameinterop {
namespace {

// EntityListTest fills the second and last chunks of a system's list and
// leaves the others missing.
class EntityListTest : public ::testing::Test {
 protected:
  static constexpr uint32_t kSecond = kMaxEntitiesInList;
  static constexpr uint32_t kLast = (kMaxEntityLists - 1) * kMaxEntitiesInList;

  // Entity is an instance as far as the list reads one.
  using Entity = std::array<std::byte, 0x40>;

  EntityListTest() {
    WriteAt(system.data(), kEntityListOffset + sizeof(void*), second.data());
    WriteAt(system.data(), kEntityListOffset + (kMaxEntityLists - 1) * sizeof(void*), last.data());
  }

  // Put places entity at index with serial, and returns its handle.
  uint32_t Put(Entity& entity, uint32_t index, uint32_t serial, uint32_t flags = 0) {
    auto* identity = Slot(index);
    const uint32_t handle = index | serial << kSerialShift;
    WriteAt(identity, kIdentityInstanceOffset, entity.data());
    WriteAt(identity, kIdentityEHandleOffset, handle);
    WriteAt(identity, kIdentityFlagsOffset, flags);
    WriteAt(entity.data(), kIdentityOffset, identity);
    return handle;
  }

  unsigned char* Slot(uint32_t index) {
    return (index < kLast ? second.data() : last.data()) +
           index % kMaxEntitiesInList * kIdentitySize;
  }

  unsigned char* List() { return EntityListOf(system.data()); }

  alignas(16) std::array<std::byte, kEntityListOffset + kMaxEntityLists * sizeof(void*)> system{};
  std::vector<unsigned char> second = std::vector<unsigned char>(kSecond * kIdentitySize);
  std::vector<unsigned char> last = std::vector<unsigned char>(kSecond * kIdentitySize);
  Entity a{};
  Entity b{};
};

TEST_F(EntityListTest, FindsEntitiesAcrossChunksByIndexAndHandle) {
  // Place one entity in each chunk.
  const auto first = Put(a, kSecond, 3);
  const auto final = Put(b, kLast + kMaxEntitiesInList - 1, 5);

  // Each reader finds both.
  EXPECT_EQ(IdentityOfIndex(List(), kSecond), Slot(kSecond));
  EXPECT_EQ(IdentityOfHandle(List(), first), Slot(kSecond));
  EXPECT_EQ(EntityInstance(system.data(), first), a.data());
  EXPECT_EQ(EntityInstance(system.data(), final), b.data());
  EXPECT_EQ(EntityInstances(system.data()), (std::vector<void*>{a.data(), b.data()}));
}

TEST_F(EntityListTest, FindsNothingInAMissingChunkOrPastTheList) {
  EXPECT_EQ(IdentitySlot(List(), 0), nullptr);
  EXPECT_EQ(IdentityOfIndex(List(), 0), nullptr);
  EXPECT_EQ(EntityInstance(system.data(), 1 << kSerialShift), nullptr);
  EXPECT_EQ(IdentitySlot(List(), kMaxEntitiesInList * kMaxEntityLists), nullptr);
  EXPECT_EQ(InstanceOf(nullptr), nullptr);
  EXPECT_EQ(EntityInstance(system.data(), kInvalidEHandleIndex), nullptr);
  EXPECT_EQ(EntityInstance(nullptr, 1), nullptr);
  EXPECT_TRUE(EntityInstances(nullptr).empty());
}

TEST_F(EntityListTest, RefusesAStaleHandleOnceItsIndexIsReused) {
  const auto stale = Put(a, kSecond + 7, 3);
  const auto fresh = Put(b, kSecond + 7, 4);
  EXPECT_EQ(EntityInstance(system.data(), stale), nullptr);
  EXPECT_EQ(EntityInstance(system.data(), fresh), b.data());
  EXPECT_EQ(EntityInstances(system.data()), std::vector<void*>{b.data()});
}

TEST_F(EntityListTest, RefusesASlotItsEntityDoesNotPointBackAt) {
  // The entity moved to another slot, and left a copy of its old one.
  Put(a, kSecond + 1, 3);
  Put(a, kSecond + 2, 3);
  EXPECT_EQ(IdentityOfIndex(List(), kSecond + 1), nullptr);
  EXPECT_EQ(EntityInstances(system.data()), std::vector<void*>{a.data()});

  // The slot carries another slot's index.
  WriteAt(Slot(kSecond + 2), kIdentityEHandleOffset, kSecond | 3 << kSerialShift);
  EXPECT_EQ(IdentityOfIndex(List(), kSecond + 2), nullptr);
  EXPECT_TRUE(EntityInstances(system.data()).empty());
}

TEST_F(EntityListTest, FindsADeletingEntityByIndexOnly) {
  const auto handle = Put(a, kSecond, 3, kEfDeleteFlags);
  EXPECT_EQ(IdentityOfIndex(List(), kSecond), Slot(kSecond));
  EXPECT_EQ(IdentityOfHandle(List(), handle), nullptr);
  EXPECT_EQ(EntityInstance(system.data(), handle), nullptr);
  EXPECT_TRUE(EntityInstances(system.data()).empty());
}

}  // namespace
}  // namespace modlock::gameinterop
