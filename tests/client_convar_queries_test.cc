// Contract tests for client console variable queries: the mailbox keeps each
// reply with the query and connection that asked, Decode accepts only a whole
// clc_RespondCvarValue, and the hero preselect falls back to the game's
// picker on every failure.
#include <chrono>
#include <cstdint>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

#include "gtest/gtest.h"
#include "modlock/gameinterop/client_convar_queries.h"
#include "src/gameinterop/engine/convar.pb.h"
#include "wasm/convar_queries.h"
#include "wasm/hero_preselect.h"

namespace {

using modlock::gameinterop::ClientConvarQueries;
using modlock::gameinterop::ConvarFailure;
using modlock::gameinterop::ConvarMailbox;
using modlock::gameinterop::ConvarOutcome;
using modlock::gameinterop::ConvarReply;
using modlock::gameinterop::ConvarStatus;
using modlock::wasm::ConvarAsker;
using modlock::wasm::HeroPreselect;
using modlock::wasm::ModConvarQueries;
using Clock = std::chrono::steady_clock;

constexpr int32_t kSlot = 2;
constexpr uint32_t kGeneration = 7;

ConvarMailbox::GenerationOf Connected(uint32_t generation) {
  return [generation](int32_t) { return std::optional<uint32_t>(generation); };
}

ConvarReply Reply(int32_t cookie, std::string value,
                  ConvarStatus status = ConvarStatus::kValue) {
  return ConvarReply{cookie, status, std::string(HeroPreselect::kConvar), std::move(value)};
}

TEST(ConvarMailbox, AReplyEndsItsQueryOnce) {
  ConvarMailbox mailbox;
  const auto now = Clock::now();
  ASSERT_TRUE(mailbox.Ask(1, kSlot, kGeneration, now + std::chrono::seconds(5)));
  EXPECT_FALSE(mailbox.Take(1, now, Connected(kGeneration)));

  // Another slot's reply and a second reply are dropped.
  EXPECT_FALSE(mailbox.Deliver(kSlot + 1, Reply(1, "3")));
  EXPECT_TRUE(mailbox.Deliver(kSlot, Reply(1, "3")));
  EXPECT_FALSE(mailbox.Deliver(kSlot, Reply(1, "4")));

  const auto outcome = mailbox.Take(1, now, Connected(kGeneration));
  ASSERT_TRUE(outcome && *outcome);
  EXPECT_EQ((*outcome)->value, "3");
  EXPECT_EQ(mailbox.Size(), 0u);
}

TEST(ConvarMailbox, EachQueryHasItsOwnDeadline) {
  ConvarMailbox mailbox;
  const auto now = Clock::now();
  ASSERT_TRUE(mailbox.Ask(1, kSlot, kGeneration, now + std::chrono::seconds(1)));
  ASSERT_TRUE(mailbox.Ask(2, kSlot, kGeneration, now + std::chrono::seconds(9)));
  const auto later = now + std::chrono::seconds(2);
  const auto first = mailbox.Take(1, later, Connected(kGeneration));
  ASSERT_TRUE(first);
  EXPECT_EQ(*first, std::unexpected(ConvarFailure::kTimeout));
  EXPECT_FALSE(mailbox.Take(2, later, Connected(kGeneration)));
}

TEST(ConvarMailbox, AReplyForAnEarlierConnectionIsNotTheNewPlayers) {
  // The asked player left and another took the slot; their reply must not
  // count for the newcomer.
  ConvarMailbox mailbox;
  const auto now = Clock::now();
  ASSERT_TRUE(mailbox.Ask(1, kSlot, kGeneration, now + std::chrono::seconds(5)));
  ASSERT_TRUE(mailbox.Deliver(kSlot, Reply(1, "3")));
  const auto outcome = mailbox.Take(1, now, Connected(kGeneration + 1));
  ASSERT_TRUE(outcome);
  EXPECT_EQ(*outcome, std::unexpected(ConvarFailure::kLeft));
}

TEST(ConvarMailbox, TheBoundDropsExpiredQueriesFirst) {
  ConvarMailbox mailbox;
  const auto now = Clock::now();
  for (int32_t cookie = 1; cookie <= static_cast<int32_t>(ConvarMailbox::kMaxQueries); ++cookie) {
    ASSERT_TRUE(mailbox.Ask(cookie, kSlot, kGeneration, now - std::chrono::seconds(1)));
  }
  EXPECT_FALSE(mailbox.Ask(1, kSlot, kGeneration, now + std::chrono::seconds(5)));
  EXPECT_TRUE(mailbox.Ask(1000, kSlot, kGeneration, now + std::chrono::seconds(5)));
  EXPECT_EQ(mailbox.Size(), 1u);
}

std::vector<uint8_t> Framed(const modlock::gameinterop::engine::RespondCvarValue& message) {
  const auto body = message.SerializeAsString();
  std::vector<uint8_t> bytes{static_cast<uint8_t>(body.size())};
  bytes.insert(bytes.end(), body.begin(), body.end());
  return bytes;
}

TEST(ClientConvarQueries, DecodeReadsAWholeReply) {
  modlock::gameinterop::engine::RespondCvarValue message;
  message.set_cookie(5);
  message.set_status_code(0);
  message.set_name(std::string(HeroPreselect::kConvar));
  message.set_value("13");
  const auto reply = ClientConvarQueries::Decode(Framed(message));
  ASSERT_TRUE(reply);
  EXPECT_EQ(reply->cookie, 5);
  EXPECT_EQ(reply->status, ConvarStatus::kValue);
  EXPECT_EQ(reply->value, "13");
}

TEST(ClientConvarQueries, DecodeRefusesWhatIsNotAReply) {
  modlock::gameinterop::engine::RespondCvarValue message;
  message.set_status_code(0);
  EXPECT_FALSE(ClientConvarQueries::Decode(Framed(message))) << "no cookie";
  message.set_cookie(5);
  message.set_status_code(4);
  EXPECT_FALSE(ClientConvarQueries::Decode(Framed(message))) << "unknown status";
  message.set_status_code(0);
  message.set_value("\xff");
  EXPECT_FALSE(ClientConvarQueries::Decode(Framed(message))) << "value not UTF-8";
  message.set_value("15");
  auto bytes = Framed(message);
  bytes.push_back(0);
  EXPECT_FALSE(ClientConvarQueries::Decode(bytes)) << "length past the prefix";
  EXPECT_FALSE(ClientConvarQueries::Decode({})) << "empty";
}

// FakeQueries answers the preselect from a mailbox the test fills.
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
              if (auto asked = mailbox.Ask(cookie, slot, kGeneration, now + timeout);
                  !asked) {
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

TEST(HeroPreselect, AnAnswerBeforeTheSideSelectsTheHero) {
  FakeQueries fake;
  const auto queries = fake.Bind();
  HeroPreselect preselect;
  EXPECT_FALSE(preselect.Choosing(kSlot, kGeneration, queries));
  EXPECT_EQ(fake.mailbox.Size(), 1u);
  ASSERT_TRUE(fake.mailbox.Deliver(kSlot, Reply(1, "13")));
  EXPECT_FALSE(preselect.Choosing(kSlot, kGeneration, queries));
  EXPECT_EQ(preselect.Seated(kSlot, kGeneration, queries), 13u);
  EXPECT_EQ(fake.asked_for, std::vector<std::string>{std::string(HeroPreselect::kConvar)});

  // The preselect is done: the connection is not asked again.
  EXPECT_FALSE(preselect.Choosing(kSlot, kGeneration, queries));
  EXPECT_EQ(fake.next, 2);
}

TEST(HeroPreselect, EveryFailureLeavesThePicker) {
  // No answer by the time the player reaches their side.
  {
    FakeQueries fake;
    const auto queries = fake.Bind();
    HeroPreselect preselect;
    preselect.Choosing(kSlot, kGeneration, queries);
    EXPECT_FALSE(preselect.Seated(kSlot, kGeneration, queries));
    EXPECT_EQ(fake.forgotten, std::vector<int32_t>{1});
  }
  // A refused, garbled or zero answer.
  for (const auto& reply : {Reply(1, "13", ConvarStatus::kProtected), Reply(1, "atlas"),
                            Reply(1, "0"), Reply(1, "13 ")}) {
    FakeQueries fake;
    const auto queries = fake.Bind();
    HeroPreselect preselect;
    preselect.Choosing(kSlot, kGeneration, queries);
    ASSERT_TRUE(fake.mailbox.Deliver(kSlot, reply));
    preselect.Choosing(kSlot, kGeneration, queries);
    EXPECT_FALSE(preselect.Seated(kSlot, kGeneration, queries)) << reply.value;
  }
  // The query times out, and a send that fails is not retried.
  {
    FakeQueries fake;
    const auto queries = fake.Bind();
    HeroPreselect preselect;
    preselect.Choosing(kSlot, kGeneration, queries);
    fake.now += HeroPreselect::kTimeout;
    EXPECT_TRUE(preselect.Choosing(kSlot, kGeneration, queries));
    EXPECT_FALSE(preselect.Seated(kSlot, kGeneration, queries));
  }
  {
    FakeQueries fake;
    fake.send_fails = true;
    const auto queries = fake.Bind();
    HeroPreselect preselect;
    EXPECT_TRUE(preselect.Choosing(kSlot, kGeneration, queries));
    EXPECT_FALSE(preselect.Choosing(kSlot, kGeneration, queries));
    EXPECT_FALSE(preselect.Seated(kSlot, kGeneration, queries));
  }
}

TEST(HeroPreselect, ANewConnectionStartsOver) {
  // The asked player leaves; the next one in the slot gets their own query,
  // and the old answer never reaches them.
  FakeQueries fake;
  const auto queries = fake.Bind();
  HeroPreselect preselect;
  preselect.Choosing(kSlot, kGeneration - 1, queries);
  ASSERT_TRUE(fake.mailbox.Deliver(kSlot, Reply(1, "13")));
  preselect.Choosing(kSlot, kGeneration, queries);
  EXPECT_EQ(fake.forgotten, std::vector<int32_t>{1});
  EXPECT_FALSE(preselect.Seated(kSlot, kGeneration, queries));

  preselect.Choosing(kSlot, kGeneration, queries);
  preselect.Leave(kSlot, &queries);
  EXPECT_TRUE(preselect.Empty());
}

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
