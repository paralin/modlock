#include "src/gameinterop/own_shot_guard.h"

#include <gtest/gtest.h>

#include <array>
#include <cstring>

namespace modlock::gameinterop {
namespace {

constexpr uint32_t kNobody = 0xffffffff;
constexpr uint32_t kShooter = 0x1230bb7;
constexpr uint64_t kTeamLayer = 0x80000000;

// Built is the entity a bullet ignores after the guard sees it built.
uint32_t Built(uint64_t excluded, uint32_t ignored = kNobody, size_t flag = 0) {
  std::array<unsigned char, 0x150> bullet{};
  std::array<unsigned char, 0x140> shot{};
  std::memcpy(bullet.data() + 0x18, &ignored, sizeof(ignored));
  std::memcpy(shot.data() + 0x4, &kShooter, sizeof(kShooter));
  if (flag != 0) {
    bullet[flag] = 1;
  }
  IgnoreShooter(bullet.data(), shot.data(), excluded);
  std::memcpy(&ignored, bullet.data() + 0x18, sizeof(ignored));
  return ignored;
}

TEST(OwnShotGuardTest, FriendlyFireBulletIgnoresItsShooter) {
  EXPECT_EQ(Built(0), kShooter);
}

TEST(OwnShotGuardTest, OtherBulletsStayAsTheGameMadeThem) {
  // A bullet that skips its shooter's team, one that already ignores an
  // entity, one that seeks allies and one that skips no team by design.
  EXPECT_EQ(Built(kTeamLayer), kNobody);
  EXPECT_EQ(Built(0, 0x42), 0x42u);
  EXPECT_EQ(Built(0, kNobody, 0xd3), kNobody);
  EXPECT_EQ(Built(0, kNobody, 0x130), kNobody);
}

}  // namespace
}  // namespace modlock::gameinterop
