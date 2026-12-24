// Contract tests for a mod's restart offer: who may ask for a restart, when a
// hold delays it, and how often the players hear of a mod's trouble.
#include <gtest/gtest.h>

#include <chrono>

#include "wasm/plugin/restart_offer.h"

namespace modlock::wasm {
namespace {

using std::chrono::seconds;

constexpr RestartOffer::Clock::time_point kNow{std::chrono::hours(1)};

TEST(RestartOfferTest, PlayersMayAskOnlyWhileARestartIsOffered) {
  RestartOffer offer;
  EXPECT_FALSE(offer.Ask(kNow));

  // A slow event offers one until its window ends.
  offer.Slow(kNow);
  EXPECT_FALSE(offer.Ask(kNow + RestartOffer::kSlowWindow));
  EXPECT_FALSE(offer.Asked());
  EXPECT_TRUE(offer.Ask(kNow + RestartOffer::kSlowWindow - seconds(1)));
  EXPECT_TRUE(offer.Ready(true));

  // A withdrawn offer is gone.
  offer.Withdraw();
  EXPECT_FALSE(offer.Ask(kNow));
}

TEST(RestartOfferTest, AStoppedModOffersItsRestartUntilOneIsAsked) {
  RestartOffer offer;
  EXPECT_TRUE(offer.Stop());
  EXPECT_TRUE(offer.Stopped());

  // A later slow event does not put a deadline on it.
  offer.Slow(kNow);
  EXPECT_TRUE(offer.Ask(kNow + std::chrono::hours(24)));
  EXPECT_FALSE(offer.Stopped());

  // A mod that stops again still runs the restart already asked for.
  EXPECT_FALSE(offer.Stop());
  EXPECT_TRUE(offer.Asked());
}

TEST(RestartOfferTest, AHoldDelaysARequestUnlessItIsForced) {
  RestartOffer offer;
  EXPECT_TRUE(offer.Request(false, true));
  EXPECT_TRUE(offer.Asked());
  EXPECT_FALSE(offer.Ready(true));
  EXPECT_TRUE(offer.Ready(false));

  // A player cannot hurry it, and force can.
  EXPECT_FALSE(offer.Ask(kNow));
  EXPECT_FALSE(offer.Request(true, true));
  EXPECT_TRUE(offer.Ready(true));

  // A later request does not put a due restart back behind the hold.
  EXPECT_FALSE(offer.Request(false, true));
  EXPECT_TRUE(offer.Ready(true));
}

TEST(RestartOfferTest, WarnsOnceAPeriod) {
  RestartOffer offer;
  EXPECT_TRUE(offer.WarnDue(kNow));
  offer.Warned(kNow);
  EXPECT_FALSE(offer.WarnDue(kNow + RestartOffer::kWarnPeriod - seconds(1)));
  EXPECT_TRUE(offer.WarnDue(kNow + RestartOffer::kWarnPeriod));
}

}  // namespace
}  // namespace modlock::wasm
