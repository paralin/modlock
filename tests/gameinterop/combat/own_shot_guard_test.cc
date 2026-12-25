#include "src/gameinterop/own_shot_guard.h"

#include <gtest/gtest.h>

#include <array>
#include <cstring>

namespace modlock::gameinterop {
namespace {

constexpr uint32_t kNobody = 0xffffffff;
constexpr uint32_t kShooter = 0x1230bb7;
constexpr uint64_t kTeamLayer = 0x80000000;

// Bullet is what the guard makes of a bullet the game builds.
struct Bullet {
  uint64_t skipped;
  uint32_t ignored;
  bool operator==(const Bullet&) const = default;
};

Bullet Built(uint64_t excluded, bool free_for_all, uint32_t ignored = kNobody, size_t flag = 0) {
  std::array<unsigned char, 0x150> bullet{};
  std::array<unsigned char, 0x140> shot{};
  std::memcpy(bullet.data() + 0x18, &ignored, sizeof(ignored));
  std::memcpy(shot.data() + 0x4, &kShooter, sizeof(kShooter));
  if (flag != 0) {
    bullet[flag] = 1;
  }
  const auto skipped = SkippedLayers(bullet.data(), shot.data(), excluded, free_for_all);
  std::memcpy(&ignored, bullet.data() + 0x18, sizeof(ignored));
  return {skipped, ignored};
}

TEST(OwnShotGuardTest, FriendlyFireBulletIgnoresItsShooter) {
  EXPECT_EQ(Built(0, false), (Bullet{0, kShooter}));
  EXPECT_EQ(Built(0, true), (Bullet{0, kShooter}));
}

TEST(OwnShotGuardTest, FreeForAllHeroReachesItsTeamWithoutFriendlyFire) {
  EXPECT_EQ(Built(kTeamLayer, true), (Bullet{0, kShooter}));
  EXPECT_EQ(Built(kTeamLayer, true, 0x42), (Bullet{0, 0x42}));
}

TEST(OwnShotGuardTest, OtherBulletsStayAsTheGameMadeThem) {
  // A bullet that skips its shooter's team, one that already ignores an
  // entity, one that seeks allies and one that skips no team by design.
  EXPECT_EQ(Built(kTeamLayer, false), (Bullet{kTeamLayer, kNobody}));
  EXPECT_EQ(Built(0, false, 0x42), (Bullet{0, 0x42}));
  for (const bool free_for_all : {false, true}) {
    EXPECT_EQ(Built(0, free_for_all, kNobody, 0xd3), (Bullet{0, kNobody}));
    EXPECT_EQ(Built(0, free_for_all, kNobody, 0x130), (Bullet{0, kNobody}));
  }
}

}  // namespace
}  // namespace modlock::gameinterop
