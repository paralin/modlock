// Contract tests for the combat-event decoder seam: byte fixtures prove the
// damage, heal, shield, ability and prop break payloads decode into their documented fields, that
// invalid memory and impossible values surface as decode failures instead of zero-filled successes,
// and that an absent attacker is carried raw rather than fabricated. The hook owner itself is
// Windows-only; these tests run wherever the host test suite runs.
#include "modlock/gameinterop/combat_events.h"

#include <gtest/gtest.h>

#include <algorithm>
#include <array>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <functional>
#include <limits>
#include <span>
#include <string>
#include <vector>

namespace {

using modlock::gameinterop::BoundedReader;
using modlock::gameinterop::DamageResultOffsets;
using modlock::gameinterop::DecodeAbilityExecuted;
using modlock::gameinterop::DecodeDamageTaken;
using modlock::gameinterop::DecodeHealed;
using modlock::gameinterop::DecodePropBroken;
using modlock::gameinterop::DescribeInteractionObject;
using modlock::gameinterop::InteractionEvent;
using modlock::gameinterop::InteractionKind;
using modlock::gameinterop::InteractionOffsets;

constexpr DamageResultOffsets kOffsets{8, 12, 16};

// RegionReader serves decoder reads out of named fixture regions, mirroring
// how the native payload references a separate result allocation. A read is
// valid only when the whole object lies inside a single region.
class RegionReader {
 public:
  explicit RegionReader(std::initializer_list<std::pair<const void*, size_t>> regions) {
    for (const auto& region : regions) {
      regions_.emplace_back(static_cast<const unsigned char*>(region.first), region.second);
    }
  }

  bool Read(const void* source, void* out, size_t bytes) const {
    for (const auto& region : regions_) {
      const auto* begin = region.first;
      const auto* from = static_cast<const unsigned char*>(source);
      if (from >= begin && from + bytes <= begin + region.second) {
        std::memcpy(out, from, bytes);
        return true;
      }
    }
    return false;
  }

 private:
  std::vector<std::pair<const unsigned char*, size_t>> regions_;
};

// MemoryReader serves reads from one contiguous buffer.
BoundedReader MemoryReader(const void* base, size_t size) {
  return [base, size](const void* source, void* out, size_t bytes) {
    // Copy only from inside the region.
    const auto* begin = static_cast<const unsigned char*>(base);
    const auto* from = static_cast<const unsigned char*>(source);
    if (from < begin || from + bytes > begin + size) {
      return false;
    }
    std::memcpy(out, from, bytes);
    return true;
  };
}

// FailReader rejects every read: the decoder must surface that, not zeros.
BoundedReader FailReader() {
  return [](const void*, void*, size_t) {
    return false;
  };
}

TEST(DecodeDamageTaken, DecodesTheDocumentedLayout) {
  // Result struct: health_lost at +8, health_before at +12, damage_dealt at
  // +16 (the resolved schema offsets this test pins).
  unsigned char result[32] = {};
  const int32_t health_lost = 37;
  const int32_t health_before = 412;
  const int32_t damage_dealt = 45;
  std::memcpy(result + 8, &health_lost, sizeof(health_lost));
  std::memcpy(result + 12, &health_before, sizeof(health_before));
  std::memcpy(result + 16, &damage_dealt, sizeof(damage_dealt));

  // The payload holds the victim, the attacker and the result pointer.
  unsigned char payload[28] = {};
  const uint32_t victim = 0x0123'4567;
  const uint32_t attacker = 0x89ab'cdef;
  std::memcpy(payload + 0, &victim, sizeof(victim));
  std::memcpy(payload + 4, &attacker, sizeof(attacker));
  const void* result_ptr = result;
  std::memcpy(payload + 16, &result_ptr, sizeof(result_ptr));

  // Decoding reads every field through the reader.
  RegionReader reader({{payload, sizeof(payload)}, {result, sizeof(result)}});
  auto event = DecodeDamageTaken(payload, kOffsets, [&reader](const void* s, void* o, size_t n) {
    return reader.Read(s, o, n);
  });
  ASSERT_TRUE(event.has_value()) << event.error();
  EXPECT_EQ(event->victim_handle, victim);
  EXPECT_EQ(event->attacker_handle, attacker);
  EXPECT_EQ(event->health_lost, health_lost);
  EXPECT_EQ(event->health_before, health_before);
  EXPECT_EQ(event->damage_dealt, damage_dealt);
}

TEST(DecodeDamageTaken, CarriesAnAbsentAttackerRawInsteadOfFabricatingOne) {
  // The result records the health lost.
  unsigned char result[32] = {};
  const int32_t health_lost = 10;
  std::memcpy(result + 8, &health_lost, sizeof(health_lost));

  // The payload names no attacker.
  unsigned char payload[28] = {};
  const uint32_t victim = 0x0123'4567;
  const uint32_t absent_attacker = 0xffffffff;  // the game's invalid handle
  std::memcpy(payload + 0, &victim, sizeof(victim));
  std::memcpy(payload + 4, &absent_attacker, sizeof(absent_attacker));
  const void* result_ptr = result;
  std::memcpy(payload + 16, &result_ptr, sizeof(result_ptr));

  // The attacker decodes as the raw invalid handle.
  RegionReader reader({{payload, sizeof(payload)}, {result, sizeof(result)}});
  auto event = DecodeDamageTaken(payload, kOffsets, [&reader](const void* s, void* o, size_t n) {
    return reader.Read(s, o, n);
  });
  ASSERT_TRUE(event.has_value()) << event.error();
  EXPECT_EQ(event->attacker_handle, absent_attacker);
}

TEST(DecodeDamageTaken, SurfacesANullResultInsteadOfZeroSuccess) {
  // The payload's result pointer is null.
  unsigned char payload[28] = {};
  const void* result_ptr = nullptr;
  std::memcpy(payload + 16, &result_ptr, sizeof(result_ptr));

  // Decoding reports it.
  auto event = DecodeDamageTaken(payload, kOffsets, MemoryReader(payload, sizeof(payload)));
  ASSERT_FALSE(event.has_value());
  EXPECT_NE(event.error().find("null"), std::string::npos) << event.error();
}

TEST(DecodeDamageTaken, SurfacesAFaultingResultPointerAsADecodeFailure) {
  // The payload's result pointer is unreadable.
  unsigned char payload[28] = {};
  const void* result_ptr = reinterpret_cast<const void*>(0xdead'beef'0000'0010);
  std::memcpy(payload + 16, &result_ptr, sizeof(result_ptr));

  // Decoding reports it as unreadable.
  auto event = DecodeDamageTaken(payload, kOffsets, MemoryReader(payload, sizeof(payload)));
  ASSERT_FALSE(event.has_value());
  EXPECT_NE(event.error().find("cannot read"), std::string::npos) << event.error();
}

TEST(DecodeDamageTaken, SurfacesAnUnreadablePayloadInsteadOfZeroSuccess) {
  // A null payload is reported.
  auto event = DecodeDamageTaken(nullptr, kOffsets, FailReader());
  ASSERT_FALSE(event.has_value());
  EXPECT_NE(event.error().find("null"), std::string::npos) << event.error();

  // So is one the reader cannot read.
  unsigned char payload[28] = {};
  auto unreadable = DecodeDamageTaken(payload, kOffsets, FailReader());
  ASSERT_FALSE(unreadable.has_value());
  EXPECT_NE(unreadable.error().find("cannot read"), std::string::npos) << unreadable.error();
}

TEST(DecodeHealed, ReadsTheHealersAndAddsTheLeftoverToTheRequest) {
  // The payload holds the healer, target and ability, the applied heal and
  // the leftover full health refused.
  unsigned char payload[0x18] = {};
  const uint32_t handles[] = {0x0001'0011, 0x0002'0022, 0x0003'0033};
  const int32_t applied = 40;
  const uint32_t leftover = 110;
  std::memcpy(payload, handles, sizeof(handles));
  std::memcpy(payload + 0xC, &applied, sizeof(applied));
  std::memcpy(payload + 0x10, &leftover, sizeof(leftover));

  // Every field decodes, and the request is the whole heal.
  auto event = DecodeHealed(payload, MemoryReader(payload, sizeof(payload)));
  ASSERT_TRUE(event.has_value()) << event.error();
  EXPECT_EQ(event->healer_handle, handles[0]);
  EXPECT_EQ(event->target_handle, handles[1]);
  EXPECT_EQ(event->ability_handle, handles[2]);
  EXPECT_EQ(event->applied, applied);
  EXPECT_EQ(event->requested, 150);
}

TEST(DecodeHealed, RejectsANegativeAppliedValue) {
  // The payload applies a negative heal.
  unsigned char payload[0x18] = {};
  const int32_t applied = -5;
  std::memcpy(payload + 0xC, &applied, sizeof(applied));

  // Decoding refuses it.
  auto event = DecodeHealed(payload, MemoryReader(payload, sizeof(payload)));
  ASSERT_FALSE(event.has_value());
  EXPECT_NE(event.error().find("negative"), std::string::npos) << event.error();
}

TEST(DecodeHealed, SurfacesAnUnreadablePayloadInsteadOfZeroSuccess) {
  auto event = DecodeHealed(nullptr, FailReader());
  ASSERT_FALSE(event.has_value());
  EXPECT_NE(event.error().find("null"), std::string::npos) << event.error();
}

TEST(DecodeShieldDamage, CreditsOwnerRatherThanShieldCasterAndPreservesFraction) {
  // The payload holds three handles and a fractional amount.
  const uint32_t handles[] = {51, 72, 93};
  unsigned char payload[17] = {};
  std::memcpy(payload, handles, sizeof(handles));
  const float amount = 18.25f;
  std::memcpy(payload + 12, &amount, sizeof(amount));

  // The owner is the attacker, and the fraction survives.
  auto value =
      modlock::gameinterop::DecodeShieldDamage(payload, MemoryReader(payload, sizeof(payload)));
  ASSERT_TRUE(value) << value.error();
  EXPECT_EQ(value->attacker_handle, 51u);
  EXPECT_EQ(value->victim_handle, 72u);
  EXPECT_EQ(value->absorbed, amount);

  // An amount that is not a number, or a short payload, is refused.
  const float invalid = std::numeric_limits<float>::quiet_NaN();
  std::memcpy(payload + 12, &invalid, sizeof(invalid));
  EXPECT_FALSE(
      modlock::gameinterop::DecodeShieldDamage(payload, MemoryReader(payload, sizeof(payload))));
  EXPECT_FALSE(modlock::gameinterop::DecodeShieldDamage(payload, MemoryReader(payload, 12)));
}

TEST(DecodeAbilityExecuted, PreservesCasterAbilityAndUntargetedExecution) {
  // The payload holds the caster, the ability and the target.
  unsigned char payload[12] = {};
  const uint32_t caster = 0x0123'4567;
  const uint32_t ability = 0x89ab'cdef;
  const uint32_t target = 0x7654'3210;
  std::memcpy(payload, &caster, sizeof(caster));
  std::memcpy(payload + 4, &ability, sizeof(ability));
  std::memcpy(payload + 8, &target, sizeof(target));

  // All three decode.
  auto event = DecodeAbilityExecuted(payload, MemoryReader(payload, sizeof(payload)));
  ASSERT_TRUE(event) << event.error();
  EXPECT_EQ(event->caster_handle, caster);
  EXPECT_EQ(event->ability_handle, ability);
  EXPECT_EQ(event->target_handle, target);

  // An absent target decodes as the raw invalid handle.
  const uint32_t absent_target = 0xffffffff;
  std::memcpy(payload + 8, &absent_target, sizeof(absent_target));
  event = DecodeAbilityExecuted(payload, MemoryReader(payload, sizeof(payload)));
  ASSERT_TRUE(event) << event.error();
  EXPECT_EQ(event->target_handle, absent_target);
}

TEST(DecodeAbilityExecuted, RejectsMissingOrUnreadablePayload) {
  // No payload, no reader, a failed reader or a short read is refused.
  unsigned char payload[12] = {};
  EXPECT_FALSE(DecodeAbilityExecuted(nullptr, FailReader()));
  EXPECT_FALSE(DecodeAbilityExecuted(payload, {}));
  EXPECT_FALSE(DecodeAbilityExecuted(payload, FailReader()));
  for (size_t readable : {size_t{3}, size_t{7}, size_t{11}}) {
    auto event = DecodeAbilityExecuted(payload, MemoryReader(payload, readable));
    ASSERT_FALSE(event) << readable;
    EXPECT_NE(event.error().find("cannot read"), std::string::npos) << event.error();
  }
}

TEST(Interactions, NameTheActorAndWhereTheObjectStood) {
  // A prop break names the prop, inflictor and breaker; a short payload fails.
  const uint32_t handles[3] = {0x0001'0042, 0x0002'0099, 0x0003'0007};
  auto broken = DecodePropBroken(handles, MemoryReader(handles, sizeof(handles)));
  ASSERT_TRUE(broken) << broken.error();
  EXPECT_EQ(broken->kind, InteractionKind::kPropBroken);
  EXPECT_EQ(broken->object_handle, handles[0]);
  EXPECT_EQ(broken->inflictor_handle, handles[1]);
  EXPECT_EQ(broken->actor_handle, handles[2]);
  EXPECT_FALSE(DecodePropBroken(handles, MemoryReader(handles, 8)));

  // An object holds its subclass, body pointer and vacuum fields; the body
  // points at the scene node that holds its origin.
  constexpr InteractionOffsets offsets{.subclass = 0,
                                       .body = 8,
                                       .scene_node = 0,
                                       .origin = 4,
                                       .vacuum_start_position = 16,
                                       .vacuum_start_time = 28,
                                       .vacuum_target = 32};
  unsigned char node[16] = {};
  const float stands[3] = {10, 20, 30};
  std::memcpy(node + 4, stands, sizeof(stands));
  void* body[1] = {node};
  unsigned char object[36] = {};
  const uint32_t subclass = 0xb47b'47ff;
  const void* body_pointer = body;
  const float vacuumed_from[3] = {-5, 6, 7};
  const float started = 12.5F;
  std::memcpy(object, &subclass, sizeof(subclass));
  std::memcpy(object + 8, &body_pointer, sizeof(body_pointer));
  std::memcpy(object + 16, vacuumed_from, sizeof(vacuumed_from));
  std::memcpy(object + 28, &started, sizeof(started));
  const RegionReader regions(
      {{object, sizeof(object)}, {body, sizeof(body)}, {node, sizeof(node)}});
  const auto read = [&regions](const void* from, void* out, size_t bytes) {
    return regions.Read(from, out, bytes);
  };

  // The prop stands at its origin, with no vacuum.
  ASSERT_TRUE(DescribeInteractionObject(object, offsets, read, *broken));
  EXPECT_EQ(broken->subclass_id, subclass);
  EXPECT_EQ(broken->origin, (std::array<float, 3>{10, 20, 30}));
  EXPECT_FALSE(broken->vacuum_start);

  // A pickup flying to its collector stood where the vacuum began.
  const uint32_t collector = 0x0005'0011;
  std::memcpy(object + 32, &collector, sizeof(collector));
  InteractionEvent pickup{.kind = InteractionKind::kPickupCollected, .actor_handle = collector};
  ASSERT_TRUE(DescribeInteractionObject(object, offsets, read, pickup));
  EXPECT_EQ(pickup.origin, (std::array<float, 3>{-5, 6, 7}));
  EXPECT_EQ(pickup.vacuum_start, started);

  // Another player's vacuum lends this collector neither its start nor time.
  InteractionEvent other{.kind = InteractionKind::kPickupCollected, .actor_handle = 0x0006'0012};
  ASSERT_TRUE(DescribeInteractionObject(object, offsets, read, other));
  EXPECT_EQ(other.origin, (std::array<float, 3>{10, 20, 30}));
  EXPECT_FALSE(other.vacuum_start);

  // An unreadable scene node is an error, not a zero origin.
  const RegionReader no_node({{object, sizeof(object)}, {body, sizeof(body)}});
  EXPECT_FALSE(DescribeInteractionObject(
      object, offsets,
      [&no_node](const void* from, void* out, size_t bytes) {
        return no_node.Read(from, out, bytes);
      },
      *broken));
}

TEST(ProcessDamageContact, ReadsTheWholeHitAndPreservesSuppressionPriority) {
  // The hit's descriptor and payload sit in readable regions.
  using namespace modlock::gameinterop;

  // The descriptor.
  struct Info {
    uint32_t attacker = 11;
    uint32_t ability = 23;
    uint64_t flags = kDamageHeavyMelee;
    float amount = 100;
    uint32_t inflictor = 0x12340027;
    int32_t hit_group = 1;
  } info;

  // The payload, which points at it.
  struct Payload {
    uint32_t victim = 12;
    uint32_t attacker = 11;
    Info* info;
  } payload{12, 11, &info};

  // Both are readable.
  RegionReader regions({{&payload, sizeof(payload)}, {&info, sizeof(info)}});

  // Read and write only inside them.
  const auto read = [&](const void* source, void* out, size_t size) {
    return regions.Read(source, out, size);
  };
  const auto write = [&](void* target, const void* source, size_t size) {
    // Write only inside the descriptor.
    auto* bytes = static_cast<unsigned char*>(target);
    auto* begin = reinterpret_cast<unsigned char*>(&info);
    if (bytes < begin || bytes + size > begin + sizeof(info)) {
      return false;
    }
    std::memcpy(target, source, size);
    return true;
  };

  // Adjustment sees the whole hit and doubles its amount.
  const DamageContactOffsets offsets{offsetof(Info, attacker),  offsetof(Info, flags),
                                     offsetof(Info, amount),    offsetof(Info, ability),
                                     offsetof(Info, inflictor), offsetof(Info, hit_group)};
  int calls = 0;
  const auto adjust = [&](const DamageContactEvent& event, float& amount) {
    // It sees the whole hit.
    EXPECT_EQ(event.attacker_handle, 11);
    EXPECT_EQ(event.victim_handle, 12);
    EXPECT_EQ(event.ability_handle, 23);
    EXPECT_EQ(event.inflictor_handle, 0x12340027);
    EXPECT_EQ(event.hit_group, 1);
    EXPECT_EQ(event.flags, kDamageHeavyMelee);
    EXPECT_EQ(event.amount, amount);

    // Count it and double the amount.
    ++calls;
    amount *= 2;
  };

  // The doubled amount is written back.
  ASSERT_TRUE(ProcessDamageContact(&payload, offsets, read, write, {}, adjust));
  EXPECT_EQ(info.amount, 200);
  EXPECT_EQ(info.flags, kDamageHeavyMelee);

  // Suppression sees the whole hit, including what delivered it.
  const auto suppress = [](const DamageContactEvent& event) {
    EXPECT_EQ(event.inflictor_handle, 0x12340027);
    EXPECT_EQ(event.ability_handle, 23);
    EXPECT_EQ(event.amount, 200);
    return true;
  };
  ASSERT_TRUE(ProcessDamageContact(&payload, offsets, read, write, suppress, adjust));
  EXPECT_EQ(calls, 1);
  EXPECT_EQ(info.amount, 200);
  EXPECT_NE(info.flags & 1, 0);
}

TEST(RuleDamageContact, BlocksAdjustsAndRefusesABadAmount) {
  using namespace modlock::gameinterop;
  const DamageContactEvent hit{.victim_handle = 12, .attacker_handle = 11, .amount = 50};

  // Without a ruling the hit keeps its amount.
  EXPECT_EQ(RuleDamageContact(hit, {}, {}).value(), 50);

  // Only the blocked attacker's hit is blocked, and it is never adjusted.
  int adjusted = 0;
  const auto suppress = [](const DamageContactEvent& event) {
    return event.attacker_handle == 11;
  };
  const auto adjust = [&](const DamageContactEvent&, float& amount) {
    ++adjusted;
    amount *= 2;
  };
  EXPECT_EQ(RuleDamageContact(hit, suppress, adjust).value(), std::nullopt);
  EXPECT_EQ(adjusted, 0);
  auto other = hit;
  other.attacker_handle = 13;
  EXPECT_EQ(RuleDamageContact(other, suppress, adjust).value(), 100);

  // An amount below zero is refused.
  const auto negate = [](const DamageContactEvent&, float& amount) {
    amount = -1;
  };
  EXPECT_FALSE(RuleDamageContact(hit, {}, negate));
}

// Fight stands in for the game's damage pass: it sends a hit through the
// contact, takes the health the descriptor then allows, and decodes the result
// a handler would hear. Like the game, it fills the result of a suppressed hit
// with the health the hit would have cost.
class Fight {
 public:
  using Suppress = std::function<bool(const modlock::gameinterop::DamageContactEvent&)>;

  // Hit deals amount and returns what the hook reads of it.
  modlock::gameinterop::DamageTakenEvent Hit(
      float amount, const Suppress& suppress = {},
      const modlock::gameinterop::AdjustDamage& adjust = {}) {
    // Describe the hit, and let the handlers rule it.
    info_ = {.amount = amount};
    if (suppress || adjust) {
      EXPECT_TRUE(ProcessDamageContact(&payload_, kContact, Reader(), Writer(), suppress, adjust));
    }

    // Report the cost, and take it only when the descriptor lets health change.
    result_ = {.lost = std::min(health, static_cast<int32_t>(info_.amount)),
               .before = health,
               .dealt = static_cast<int32_t>(info_.amount)};
    if ((info_.flags & 1) == 0) {
      health -= result_.lost;
    }
    const auto event = DecodeDamageTaken(&payload_, kResult, Reader());
    EXPECT_TRUE(event) << event.error();
    return event.value_or(modlock::gameinterop::DamageTakenEvent{});
  }

  // health is what the victim has left.
  int32_t health = 100;

 private:
  struct Info {
    uint32_t attacker = 11;
    uint32_t ability = 23;
    uint64_t flags = 0;
    float amount = 0;
  };

  struct Result {
    int32_t lost = 0, before = 0, dealt = 0;
  };

  struct Payload {
    uint32_t victim = 12, attacker = 11;
    Info* info;
    Result* result;
  };

  static constexpr modlock::gameinterop::DamageContactOffsets kContact{
      .attacker = offsetof(Info, attacker),
      .flags = offsetof(Info, flags),
      .amount = offsetof(Info, amount),
      .ability = offsetof(Info, ability)};
  static constexpr DamageResultOffsets kResult{.health_lost = offsetof(Result, lost),
                                               .health_before = offsetof(Result, before),
                                               .damage_dealt = offsetof(Result, dealt),
                                               .ability = offsetof(Info, ability),
                                               .flags = offsetof(Info, flags)};

  BoundedReader Reader() const {
    return [this](const void* source, void* out, size_t size) {
      const RegionReader regions(
          {{&payload_, sizeof(payload_)}, {&info_, sizeof(info_)}, {&result_, sizeof(result_)}});
      return regions.Read(source, out, size);
    };
  }

  static modlock::gameinterop::BoundedWriter Writer() {
    return [](void* target, const void* source, size_t size) {
      std::memcpy(target, source, size);
      return true;
    };
  }

  Info info_;
  Result result_;
  Payload payload_{.info = &info_, .result = &result_};
};

TEST(DamageOutcome, ABlockedHitThatWouldHaveKilledIsNoKill) {
  Fight fight;
  const auto hit = fight.Hit(250, [](const auto&) { return true; });
  EXPECT_EQ(fight.health, 100);
  EXPECT_TRUE(hit.blocked);
  EXPECT_FALSE(hit.Killed());

  // A new hit starts with its own flags.
  const auto next = fight.Hit(30, [](const auto&) { return false; });
  EXPECT_FALSE(next.blocked);
  EXPECT_EQ(next.health_lost, 30);
}

TEST(DamageOutcome, AReducedHitThatNoLongerKillsReportsWhatItTook) {
  Fight fight;
  const auto hit = fight.Hit(250, {}, [](const auto&, float& amount) { amount = 40; });
  EXPECT_EQ(fight.health, 60);
  EXPECT_FALSE(hit.blocked);
  EXPECT_EQ(hit.health_lost, 40);
  EXPECT_EQ(hit.health_before, 100);
  EXPECT_FALSE(hit.Killed());
}

TEST(DamageOutcome, ARaisedHitThatNowKillsIsAKill) {
  Fight fight;
  const auto hit = fight.Hit(40, {}, [](const auto&, float& amount) { amount = 250; });
  EXPECT_EQ(fight.health, 0);
  EXPECT_FALSE(hit.blocked);
  EXPECT_EQ(hit.health_lost, 100);
  EXPECT_EQ(hit.damage_dealt, 250);
  EXPECT_TRUE(hit.Killed());
}

TEST(DamageOutcome, AnOrdinaryLethalHitIsOneKill) {
  Fight fight;
  EXPECT_FALSE(fight.Hit(60, [](const auto&) { return false; }).Killed());
  EXPECT_TRUE(fight.Hit(60, [](const auto&) { return false; }).Killed());

  // A hit on a victim with no health left kills nobody again.
  EXPECT_FALSE(fight.Hit(60, [](const auto&) { return false; }).Killed());
}

TEST(DamageOutcome, AHitNoHandlerJudgedStillReportsAndKills) {
  // A mod's own damage reaches no handler, so nothing marks its descriptor.
  Fight fight;
  const auto hit = fight.Hit(250);
  EXPECT_FALSE(hit.blocked);
  EXPECT_EQ(hit.health_lost, 100);
  EXPECT_TRUE(hit.Killed());
}

TEST(DecodeDamageTaken, RetainsSourceAbilityFromTheNativeDescriptor) {
  // The descriptor names the source ability.
  struct Info {
    uint32_t ability = 47;
  } info;

  // The result.
  struct Result {
    int32_t lost = 10, before = 100, dealt = 10;
  } result;

  // The payload, which points at both.
  struct Payload {
    uint32_t victim = 12, attacker = 11;
    Info* info;
    Result* result;
  } payload{12, 11, &info, &result};

  // Decode it with all three readable.
  RegionReader regions(
      {{&payload, sizeof(payload)}, {&info, sizeof(info)}, {&result, sizeof(result)}});
  auto decoded = DecodeDamageTaken(
      &payload, {0, 4, 8, 0},
      [&](const void* source, void* out, size_t size) { return regions.Read(source, out, size); });
  ASSERT_TRUE(decoded) << decoded.error();
  EXPECT_EQ(decoded->ability_handle, 47);
  EXPECT_EQ(decoded->health_lost, 10);
}

// EnumImage lays out enumerator records the way a module's schema tables do:
// NUL-terminated names, then 16-byte {name pointer, int64 value} records.
class EnumImage : public modlock::gameinterop::ModuleImage {
 public:
  static constexpr std::uintptr_t kBase = 0x180000000;

  void Add(const std::string& name, int64_t value) {
    // Append the name and a record that points at it.
    const size_t at = bytes_.size() + 1;
    bytes_.push_back(0);
    bytes_.insert(bytes_.end(), name.begin(), name.end());
    bytes_.push_back(0);
    records_.push_back({kBase + at, value});
  }

  // Seal appends the aligned records after the names.
  void Seal() {
    while (bytes_.size() % 8 != 0) {
      bytes_.push_back(0xCC);
    }
    for (const auto& [pointer, value] : records_) {
      const size_t at = bytes_.size();
      bytes_.resize(at + 16);
      std::memcpy(bytes_.data() + at, &pointer, 8);
      std::memcpy(bytes_.data() + at + 8, &value, 8);
    }
  }

  std::uintptr_t base() const override { return kBase; }

  std::span<const uint8_t> image_bytes() const override { return bytes_; }

 private:
  std::vector<uint8_t> bytes_;
  std::vector<std::pair<uint64_t, int64_t>> records_;
};

TEST(ModifierEventIndex, ReadsTheRunningGamesValueByName) {
  // Build an enum image.
  EnumImage image;

  // A longer name sharing the prefix must not match.
  image.Add("MODIFIER_EVENT_MELEE_ATTACK_STARTED_LATE", 0x70);
  image.Add("MODIFIER_EVENT_MELEE_ATTACK_STARTED", 0x59);
  image.Add("MODIFIER_EVENT_DAMAGE_TAKEN", 0x18);
  image.Seal();

  // Each name reads its own value; a missing name is refused.
  auto melee =
      modlock::gameinterop::ModifierEventIndex(image, "MODIFIER_EVENT_MELEE_ATTACK_STARTED");
  ASSERT_TRUE(melee) << melee.error();
  EXPECT_EQ(*melee, 0x59u);
  auto damage = modlock::gameinterop::ModifierEventIndex(image, "MODIFIER_EVENT_DAMAGE_TAKEN");
  ASSERT_TRUE(damage) << damage.error();
  EXPECT_EQ(*damage, 0x18u);
  EXPECT_FALSE(modlock::gameinterop::ModifierEventIndex(image, "MODIFIER_EVENT_MISSING"));
}

TEST(ModifierEventIndex, RefusesANameWithoutARecord) {
  // An image names a slide event.
  EnumImage image;
  image.Add("MODIFIER_EVENT_SLIDE", 0x3f);

  // The name exists but no record points at it.
  EnumImage bare;
  bare.Seal();
  image.Seal();
  EXPECT_TRUE(modlock::gameinterop::ModifierEventIndex(image, "MODIFIER_EVENT_SLIDE"));
  EXPECT_FALSE(modlock::gameinterop::ModifierEventIndex(bare, "MODIFIER_EVENT_SLIDE"));
}

}  // namespace
