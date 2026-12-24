// Contract tests for a mod's client console variable queries: each ends once
// with its outcome.
#include <chrono>
#include <cstdint>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

#include "gtest/gtest.h"
#include "modlock/gameinterop/client_convar_queries.h"
#include "wasm/players/convar_queries.h"

namespace {

using modlock::gameinterop::ConvarClient;
using modlock::gameinterop::ConvarMailbox;
using modlock::gameinterop::ConvarReply;
using modlock::gameinterop::ConvarStatus;
using modlock::wasm::ConvarAsker;
using modlock::wasm::ModConvarQueries;
using Clock = std::chrono::steady_clock;

constexpr int32_t kSlot = 2;
constexpr uint32_t kGeneration = 7;

ConvarMailbox::ClientOf Connected(uint32_t generation) {
  return [generation](int32_t) {
    return std::optional<ConvarClient>(ConvarClient{generation, false});
  };
}

ConvarReply Reply(int32_t cookie, std::string value, ConvarStatus status = ConvarStatus::kValue) {
  return ConvarReply{cookie, status, "citadel_hideout_hero_id", std::move(value)};
}

// FakeQueries answers a mod's queries from a mailbox the test fills.
struct FakeQueries {
  ConvarMailbox mailbox;
  int32_t next = 1;
  bool send_fails = false;
  std::vector<int32_t> forgotten;
  std::vector<std::string> asked_for;
  Clock::time_point now = Clock::now();

  ConvarAsker Bind() {
    return {[this](int32_t slot, std::string_view name,
                   std::chrono::milliseconds timeout) -> std::expected<int32_t, std::string> {
              asked_for.emplace_back(name);
              if (send_fails) {
                return std::unexpected("no sender");
              }
              const auto cookie = next++;
              if (auto asked = mailbox.Ask(cookie, slot, kGeneration, now + timeout); !asked) {
                return std::unexpected(asked.error());
              }
              return cookie;
            },
            [this](int32_t cookie) { return mailbox.Take(cookie, now, Connected(kGeneration)); },
            [this](int32_t cookie) {
              forgotten.push_back(cookie);
              mailbox.Forget(cookie);
            }};
  }
};

TEST(ModConvarQueries, EachQueryEndsOnceWithItsOutcome) {
  // A mod's queries end out of order, each with the event its outcome maps
  // to, and only once.
  FakeQueries fake;
  const auto asker = fake.Bind();
  ModConvarQueries queries;
  const std::chrono::seconds wait{5};
  const auto answered = queries.Start(asker, kSlot, "a", wait);
  const auto refused = queries.Start(asker, kSlot, "b", wait);
  const auto waiting = queries.Start(asker, kSlot, "c", wait);
  ASSERT_TRUE(answered && refused && waiting);
  EXPECT_TRUE(queries.Take(asker).empty());

  ASSERT_TRUE(fake.mailbox.Deliver(kSlot, Reply(2, "", ConvarStatus::kNotFound)));
  ASSERT_TRUE(fake.mailbox.Deliver(kSlot, Reply(1, "13")));
  const auto ended = queries.Take(asker);
  ASSERT_EQ(ended.size(), 2u);
  EXPECT_EQ(ended[0].query(), *answered);
  EXPECT_EQ(ended[0].player(), kSlot);
  EXPECT_EQ(ended[0].value(), "13");
  EXPECT_EQ(ended[0].miss(), modlock::wasm::players::CONVAR_MISS_NONE);
  EXPECT_EQ(ended[1].query(), *refused);
  EXPECT_EQ(ended[1].miss(), modlock::wasm::players::CONVAR_MISS_REFUSED);
  EXPECT_TRUE(queries.Take(asker).empty());

  // The last one times out.
  fake.now += wait;
  const auto timed_out = queries.Take(asker);
  ASSERT_EQ(timed_out.size(), 1u);
  EXPECT_EQ(timed_out[0].query(), *waiting);
  EXPECT_EQ(timed_out[0].miss(), modlock::wasm::players::CONVAR_MISS_TIMEOUT);
  EXPECT_TRUE(queries.Empty());

  // A player who left ends theirs as left.
  const auto left = ModConvarQueries::Answered(
      4, kSlot, std::unexpected(modlock::gameinterop::ConvarFailure::kLeft));
  EXPECT_EQ(left.miss(), modlock::wasm::players::CONVAR_MISS_LEFT);
  EXPECT_TRUE(left.value().empty());
}

TEST(ModConvarQueries, AStoppedModsQueriesAreForgotten) {
  // A query the host cannot send is refused at once; the waiting ones are
  // forgotten when the mod stops, so their replies are dropped.
  FakeQueries fake;
  const auto asker = fake.Bind();
  ModConvarQueries queries;
  ASSERT_TRUE(queries.Start(asker, kSlot, "a", std::chrono::seconds(5)));
  fake.send_fails = true;
  EXPECT_FALSE(queries.Start(asker, kSlot, "b", std::chrono::seconds(5)));
  queries.Drop(&asker);
  EXPECT_TRUE(queries.Empty());
  EXPECT_EQ(fake.forgotten, std::vector<int32_t>{1});
  EXPECT_FALSE(fake.mailbox.Deliver(kSlot, Reply(1, "13")));
}

}  // namespace
