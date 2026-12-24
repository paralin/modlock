// Projectile contact contracts cover the translation of projectile.contact's
// unpacked arguments into the impact a mod reads, and the trace offsets its
// callers point those arguments at.
#include <cstddef>
#include <cstdint>
#include <optional>

#include "gameinterop/native_trace_layout.h"
#include "gtest/gtest.h"

namespace {

using modlock::gameinterop::GameTrace;
using modlock::gameinterop::ProjectileContact;
using modlock::gameinterop::ReadProjectileContact;
using modlock::gameinterop::TraceVector;

// Every 6909 caller of projectile.contact passes end, normal and attributes
// as these offsets into one GameTrace.
static_assert(offsetof(GameTrace, end) == 0x84);
static_assert(offsetof(GameTrace, normal) == 0x90);
static_assert(offsetof(GameTrace, attributes) == 0x50);

TEST(ProjectileContactTest, ImpactStrikesAtTheContactEnd) {
  // Lay out a trace as a caller does and pass its unpacked fields.
  GameTrace trace;
  trace.start = {1, 2, 3};
  trace.end = {10, 20, 30};
  trace.normal = {0, 0, 1};
  const auto& end =
      *reinterpret_cast<const TraceVector*>(reinterpret_cast<const std::byte*>(&trace) + 0x84);
  const auto& normal =
      *reinterpret_cast<const TraceVector*>(reinterpret_cast<const std::byte*>(&trace) + 0x90);

  const auto impact =
      ReadProjectileContact({.end = end, .normal = normal, .entity_handle = 0x1234u});

  EXPECT_EQ(impact.position, (TraceVector{10, 20, 30}));
  EXPECT_EQ(impact.end, (TraceVector{10, 20, 30}));
  EXPECT_EQ(impact.start, (TraceVector{10, 20, 30}));
  EXPECT_EQ(impact.exact_position, (TraceVector{10, 20, 30}));
  EXPECT_EQ(impact.normal, (TraceVector{0, 0, 1}));
  EXPECT_EQ(impact.entity_handle, std::optional<std::uint32_t>{0x1234u});
  EXPECT_TRUE(impact.DidHit());
}

TEST(ProjectileContactTest, WorldContactHasNoEntity) {
  const auto impact = ReadProjectileContact({.end = {4, 5, 6}, .normal = {1, 0, 0}});

  EXPECT_EQ(impact.position, (TraceVector{4, 5, 6}));
  EXPECT_FALSE(impact.entity_handle.has_value());
  EXPECT_TRUE(impact.DidHit());
}

}  // namespace
