// Contract tests for client console variable queries: the mailbox keeps each
// reply with the query and connection that asked, and Decode accepts only a
// whole clc_RespondCvarValue.
#include "modlock/gameinterop/client_convar_queries.h"

#include <chrono>
#include <cstdint>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

#include "gtest/gtest.h"
#include "src/gameinterop/engine/convar.pb.h"

namespace {

using modlock::gameinterop::ClientConvarQueries;
using modlock::gameinterop::ConvarClient;
using modlock::gameinterop::ConvarFailure;
using modlock::gameinterop::ConvarMailbox;
using modlock::gameinterop::ConvarOutcome;
using modlock::gameinterop::ConvarReply;
using modlock::gameinterop::ConvarStatus;
using Clock = std::chrono::steady_clock;

constexpr int32_t kSlot = 2;
constexpr uint32_t kGeneration = 7;
constexpr std::string_view kConvar = "citadel_hideout_hero_id";

ConvarMailbox::ClientOf Connected(uint32_t generation, bool silent = false) {
  return [generation, silent](int32_t) {
    return std::optional<ConvarClient>(ConvarClient{generation, silent});
  };
}

ConvarReply Reply(int32_t cookie, std::string value, ConvarStatus status = ConvarStatus::kValue) {
  return ConvarReply{cookie, status, std::string(kConvar), std::move(value)};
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

TEST(ConvarMailbox, AStalledClientsSilenceDoesNotCount) {
  // A client stalled in its first map load answers once it resumes, so the
  // time it spends silent must not run out its query.
  ConvarMailbox mailbox;
  const auto now = Clock::now();
  ASSERT_TRUE(mailbox.Ask(1, kSlot, kGeneration, now + std::chrono::seconds(10)));
  EXPECT_FALSE(mailbox.Take(1, now, Connected(kGeneration)));
  for (int second = 1; second <= 30; ++second) {
    EXPECT_FALSE(mailbox.Take(1, now + std::chrono::seconds(second), Connected(kGeneration, true)));
  }

  // Talking again, it has its ten seconds from the end of the stall.
  EXPECT_FALSE(mailbox.Take(1, now + std::chrono::seconds(39), Connected(kGeneration)));
  const auto ended = mailbox.Take(1, now + std::chrono::seconds(40), Connected(kGeneration));
  ASSERT_TRUE(ended);
  EXPECT_EQ(*ended, std::unexpected(ConvarFailure::kTimeout));
}

TEST(ConvarMailbox, AClientDroppedWhileSilentHasLeft) {
  // The net channel drops a client that stays silent; its query ends then.
  ConvarMailbox mailbox;
  const auto now = Clock::now();
  ASSERT_TRUE(mailbox.Ask(1, kSlot, kGeneration, now + std::chrono::seconds(10)));
  EXPECT_FALSE(mailbox.Take(1, now, Connected(kGeneration, true)));
  EXPECT_FALSE(mailbox.Take(1, now + std::chrono::seconds(15), Connected(kGeneration, true)));
  const auto ended = mailbox.Take(1, now + std::chrono::seconds(20),
                                  [](int32_t) { return std::optional<ConvarClient>(); });
  ASSERT_TRUE(ended);
  EXPECT_EQ(*ended, std::unexpected(ConvarFailure::kLeft));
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
  message.set_name(std::string(kConvar));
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

}  // namespace
