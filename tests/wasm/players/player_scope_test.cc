// Contract tests for the players a mod serves: a mod limited to some players
// rules only their hits, and the schema-generated policy table gates every Host
// call by reach and player slot.
#include "wasm/players/player_scope.h"

#include <cstdint>
#include <optional>
#include <set>
#include <string>
#include <string_view>

#include "google/protobuf/descriptor.h"
#include "gtest/gtest.h"
#include "wasm/host_service.gen.h"

namespace modlock::wasm {
namespace {

using Contact = PlayerScope::Contact;

// Limited returns the scope of a mod that serves the players in slots 1 and 2.
PlayerScope Limited(bool world = false) {
  PlayerScope scope;
  scope.Limit({.players = std::set<int32_t>{1, 2}, .world = world});
  return scope;
}

// Named returns a call of method with an encoded request.
Call Named(std::string_view method, std::string request = {}) {
  Call call;
  call.set_method(method);
  call.set_request(std::move(request));
  return call;
}

// ForPlayer returns a call of method about the player in slot.
Call ForPlayer(std::string_view method, int32_t slot) {
  players::PlayerRequest request;
  request.set_player(slot);
  return Named(method, request.SerializeAsString());
}

TEST(PlayerScope, LimitedScopeRulesOnlyItsPlayersHits) {
  // A limited scope hears hits among its players, blocks hits that cross to
  // another player, and leaves others' hits alone. A hit with one player,
  // such as on a trooper or from a hazard, follows that player.
  PlayerScope scope;
  scope.Limit({.players = std::set<int32_t>{1, 2}, .apart = true});
  EXPECT_EQ(scope.Hit(1, 2), Contact::kHear);
  EXPECT_EQ(scope.Hit(1, 1), Contact::kHear);
  EXPECT_EQ(scope.Hit(1, 3), Contact::kBlock);
  EXPECT_EQ(scope.Hit(3, 2), Contact::kBlock);
  EXPECT_EQ(scope.Hit(3, 4), Contact::kPass);
  EXPECT_EQ(scope.Hit(1, std::nullopt), Contact::kHear);
  EXPECT_EQ(scope.Hit(std::nullopt, 2), Contact::kHear);
  EXPECT_EQ(scope.Hit(3, std::nullopt), Contact::kPass);
  EXPECT_EQ(scope.Hit(std::nullopt, std::nullopt), Contact::kPass);
  EXPECT_EQ(scope.Apart(), 0b110u);
  EXPECT_FALSE(scope.World());

  // An unlimited scope hears every hit and holds the world, and apart means
  // nothing without players to keep apart.
  scope.Limit({.apart = true});
  EXPECT_EQ(scope.Hit(3, 4), Contact::kHear);
  EXPECT_EQ(scope.Hit(std::nullopt, std::nullopt), Contact::kHear);
  EXPECT_EQ(scope.Apart(), 0u);
  EXPECT_TRUE(scope.World());
}

TEST(PlayerScope, OnlyAModThatHoldsTheWorldRemapsInput) {
  // RemapInput changes the buttons of every player on the server.
  const auto remap = Named("RemapInput");
  EXPECT_EQ(Limited().Refuse(remap),
            "this mod serves only some players and may not call RemapInput");
  EXPECT_EQ(Limited(true).Refuse(remap), "");
  EXPECT_EQ(PlayerScope().Refuse(remap), "");
}

TEST(PlayerScope, AnyModSetsItsOwnTeamSeating) {
  // SetTeamSeating rules which team the mod's own players join.
  const auto seating = Named("SetTeamSeating");
  EXPECT_EQ(Limited().Refuse(seating), "");
  EXPECT_EQ(Limited(true).Refuse(seating), "");
  EXPECT_EQ(PlayerScope().Refuse(seating), "");
}

TEST(PlayerScope, RefusesTheCallsThatChangeTheServer) {
  // These calls and no others need the world.
  const std::set<std::string_view> server = {
      "ServerCommand", "SetFreeForAll",  "BlockInput",  "Pause",  "HoldMatchClock",
      "StartRift",     "ClearMap",       "RestoreNpcs", "AddBot", "SilenceVoice",
      "HideCues",      "RemoveEntities", "RemapInput"};
  for (const auto& policy : kCallPolicies) {
    const auto refused = Limited().Refuse(Named(policy.method));
    EXPECT_EQ(refused.contains("serves only some players"), server.contains(policy.method))
        << policy.method;
    EXPECT_EQ(Limited(true).Refuse(Named(policy.method)).contains("serves only some players"),
              false)
        << policy.method;
  }
}

TEST(PlayerScope, EveryCallOfTheServiceHasAPolicy) {
  // The table covers the service, and a call's players field is the one that
  // names slots, so no call skips the check.
  const auto* host =
      google::protobuf::DescriptorPool::generated_pool()->FindServiceByName("modlock.wasm.Host");
  ASSERT_NE(host, nullptr);
  EXPECT_EQ(static_cast<size_t>(host->method_count()), std::size(kCallPolicies));
  for (int i = 0; i < host->method_count(); ++i) {
    const auto* method = host->method(i);
    const auto* policy = PolicyOf(method->name());
    ASSERT_NE(policy, nullptr) << method->name();
    std::string named;
    for (const auto* name : {"player", "players"}) {
      const auto* field = method->input_type()->FindFieldByName(name);
      if (field && field->cpp_type() == google::protobuf::FieldDescriptor::CPPTYPE_INT32) {
        EXPECT_EQ(named, "") << method->name() << " names players twice";
        named = name;
      }
    }
    EXPECT_EQ(policy->players.empty() ? policy->unchecked : policy->players, named)
        << method->name();
  }
}

TEST(PlayerScope, RefusesACallAboutAPlayerItDoesNotServe) {
  // Slot 2 is the mod's, slot 3 is not and -1 names no player.
  const auto scope = Limited();
  EXPECT_EQ(scope.Refuse(ForPlayer("Pawn", 2)), "");
  EXPECT_EQ(scope.Refuse(ForPlayer("Pawn", -1)), "");
  EXPECT_EQ(scope.Refuse(ForPlayer("Pawn", 3)), "this mod does not serve the player Pawn names");
  EXPECT_EQ(PlayerScope().Refuse(ForPlayer("Pawn", 3)), "");

  // The world does not add players.
  EXPECT_NE(Limited(true).Refuse(ForPlayer("Pawn", 3)), "");
}

TEST(PlayerScope, LeavesWhatItCannotReadToTheHost) {
  // The host refuses a malformed request and an unknown method itself.
  EXPECT_EQ(Limited().Refuse(Named("Pawn", "\xff")), "");
  EXPECT_EQ(Limited().Refuse(Named("NoSuchCall")), "");
}

TEST(PlayerScope, HearsOnlyEventsAboutItsPlayers) {
  // A command names its player; a world event names none.
  const auto command = [](int32_t slot) {
    CommandEvent event;
    event.set_player(slot);
    return Named("Command", event.SerializeAsString());
  };
  EXPECT_TRUE(Limited().Hears(command(1)));
  EXPECT_FALSE(Limited().Hears(command(3)));
  EXPECT_TRUE(PlayerScope().Hears(command(3)));
  EXPECT_TRUE(Limited().Hears(Named("World")));
}

}  // namespace
}  // namespace modlock::wasm
