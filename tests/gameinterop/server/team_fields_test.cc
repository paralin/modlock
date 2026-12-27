#include "src/gameinterop/team_fields.h"

#include <gtest/gtest.h>

#include <algorithm>
#include <cstdint>
#include <cstring>
#include <optional>
#include <vector>

namespace modlock::gameinterop {
namespace {

// Encoded builds an entity the way the engine lays one out: one block of
// paths, one of bit positions, and the bits.
class Encoded {
 public:
  // Bits appends a field that takes the low count bits of value.
  Encoded& Bits(FieldPath path, uint32_t value, int count) {
    paths_.push_back(PackPath(path));
    starts_.push_back(bits_);
    for (int bit = 0; bit < count; ++bit, ++bits_) {
      if (bits_ % 8 == 0) {
        data_.push_back(0);
      }
      data_.back() |= static_cast<uint8_t>(((value >> bit) & 1) << (bits_ % 8));
    }
    return *this;
  }

  // Entity returns the block the engine passes around.
  const void* Entity() {
    path_list_ = {0, static_cast<uint32_t>(paths_.size())};
    path_list_.insert(path_list_.end(), paths_.begin(), paths_.end());
    start_list_ = {0};
    start_list_.insert(start_list_.end(), starts_.begin(), starts_.end());
    Put(SerializedFields::kPathsOffset, path_list_.data());
    Put(SerializedFields::kStartsOffset, start_list_.data());
    Put(SerializedFields::kDataOffset, data_.data());
    Put(SerializedFields::kCountOffset, static_cast<int32_t>(paths_.size()));
    Put(SerializedFields::kBitsOffset, bits_);
    return block_;
  }

  const std::vector<uint32_t>& Paths() const { return paths_; }

 private:
  template <typename Value>
  void Put(size_t offset, Value value) {
    std::memcpy(block_ + offset, &value, sizeof(value));
  }

  std::vector<uint32_t> paths_;
  std::vector<int32_t> starts_;
  std::vector<uint8_t> data_;
  int32_t bits_ = 0;
  std::vector<uint32_t> path_list_;
  std::vector<int32_t> start_list_;
  alignas(8) uint8_t block_[0x40] = {};
};

constexpr TeamLayout kHero{.team = 3};
constexpr TeamLayout kTeam{.team = 3,
                           .minimap = 7,
                           .entity = 2,
                           .entity_team = 3,
                           .visible = 4,
                           .health = 5,
                           .x = 0,
                           .y = 1};

bool NoRival(uint32_t) {
  return false;
}

// Seen returns the number a client reads for path: from the view's bits when
// it has any, and from the shared ones otherwise.
std::optional<uint32_t> Seen(Encoded& entity, const ViewedFields& view, FieldPath path) {
  const SerializedFields fields(entity.Entity());
  const auto at = std::ranges::find(entity.Paths(), PackPath(path)) - entity.Paths().begin();
  return ReadFieldNumber(view.data.empty() ? fields.Data() : view.data,
                         fields.At(static_cast<size_t>(at)));
}

// Hero is a pawn whose team starts between bytes.
Encoded Hero(uint32_t team) {
  Encoded hero;
  hero.Bits({1}, 1, 1).Bits({3}, team, 8).Bits({5}, 0x2a, 8);
  return hero;
}

TEST(TeamFieldsTest, EachClientSeesARivalOnTheOtherTeam) {
  auto hero = Hero(2);
  const SerializedFields fields(hero.Entity());
  ViewedFields rivals;
  ViewedFields own;
  EXPECT_TRUE(ViewTeams(fields, hero.Paths(), kHero, 2, true, false, NoRival, rivals));
  EXPECT_FALSE(ViewTeams(fields, hero.Paths(), kHero, 2, false, false, NoRival, own));

  // The rival's client and the hero's own read different teams from one
  // encoding, and nothing else moves.
  EXPECT_EQ(Seen(hero, rivals, {3}), 3u);
  EXPECT_EQ(Seen(hero, own, {3}), 2u);
  EXPECT_EQ(Seen(hero, rivals, {1}), 1u);
  EXPECT_EQ(Seen(hero, rivals, {5}), 0x2au);
}

TEST(TeamFieldsTest, ARivalOnTheOtherTeamStaysThere) {
  auto hero = Hero(3);
  ViewedFields view;
  EXPECT_FALSE(ViewTeams(SerializedFields(hero.Entity()), hero.Paths(), kHero, 2, true, true,
                         NoRival, view));
}

TEST(TeamFieldsTest, AnEnteringRivalSendsTheTeamTheBaselineHeld) {
  auto hero = Hero(2);
  const SerializedFields fields(hero.Entity());
  const std::vector<uint32_t> chosen = {PackPath({5})};
  ViewedFields view;
  EXPECT_TRUE(ViewTeams(fields, chosen, kHero, 2, true, true, NoRival, view));
  EXPECT_EQ(view.paths, (std::vector<uint32_t>{PackPath({3}), PackPath({5})}));
  EXPECT_EQ(Seen(hero, view, {3}), 3u);

  // A client that already holds the entity holds the right team.
  EXPECT_FALSE(ViewTeams(fields, chosen, kHero, 2, true, false, NoRival, view));
}

// Minimap is a team entity whose list holds the entities at 70 and 71. The
// list's size stands before its entries, and a position before the entity it
// belongs to, as the engine sends them.
Encoded Minimap() {
  Encoded team;
  team.Bits({3}, 2, 8).Bits({7}, 2, 8);
  for (int entry = 0; entry < 2; ++entry) {
    team.Bits({7, entry, 0}, 0x51, 8)
        .Bits({7, entry, 1}, 0x22, 8)
        .Bits({7, entry, 2}, 0x0180u | static_cast<uint32_t>(((70 + entry) * 2) & 0x7f), 16)
        .Bits({7, entry, 3}, 4, 8)
        .Bits({7, entry, 4}, 1, 1)
        .Bits({7, entry, 5}, 0x01c8, 16);
  }
  return team;
}

TEST(TeamFieldsTest, ARivalsMinimapEntryHasNoPosition) {
  auto team = Minimap();
  const SerializedFields fields(team.Entity());
  ViewedFields view;
  ASSERT_TRUE(ViewTeams(
      fields, team.Paths(), kTeam, 2, false, false, [](uint32_t index) { return index == 71; },
      view));
  EXPECT_EQ(Seen(team, view, {3}), 2u);
  EXPECT_EQ(Seen(team, view, {7, 0, 0}), 0x51u);
  EXPECT_EQ(Seen(team, view, {7, 0, 4}), 1u);

  EXPECT_EQ(Seen(team, view, {7, 1, 2}), 142u);
  EXPECT_EQ(Seen(team, view, {7, 1, 3}), 6u);
  for (const int field : {0, 1, 4, 5}) {
    EXPECT_EQ(Seen(team, view, {7, 1, field}), 0u) << field;
  }
}

TEST(TeamFieldsTest, ARivalsMoveAloneHasNoPosition) {
  auto team = Minimap();
  const SerializedFields fields(team.Entity());
  const std::vector<uint32_t> chosen = {PackPath({7, 0, 0}), PackPath({7, 1, 0})};
  ViewedFields view;
  ASSERT_TRUE(ViewTeams(
      fields, chosen, kTeam, 2, false, false, [](uint32_t index) { return index == 71; }, view));
  EXPECT_TRUE(view.paths.empty());
  EXPECT_EQ(Seen(team, view, {7, 0, 0}), 0x51u);
  EXPECT_EQ(Seen(team, view, {7, 1, 0}), 0u);
}

TEST(TeamFieldsTest, AnEntryThatChangesItsEntityIsSentWhole) {
  auto team = Minimap();
  const SerializedFields fields(team.Entity());
  const std::vector<uint32_t> chosen = {PackPath({7, 1, 2})};
  ViewedFields view;
  ASSERT_TRUE(ViewTeams(fields, chosen, kTeam, 2, false, false, NoRival, view));
  EXPECT_EQ(view.paths, std::vector<uint32_t>(team.Paths().end() - 6, team.Paths().end()));
}

TEST(TeamFieldsTest, AnEnteringListIsSentWhole) {
  auto team = Minimap();
  const SerializedFields fields(team.Entity());
  const std::vector<uint32_t> chosen = {PackPath({7}), PackPath({7, 0, 2}), PackPath({7, 1, 2})};
  ViewedFields view;
  ASSERT_TRUE(ViewTeams(
      fields, chosen, kTeam, 2, false, true, [](uint32_t index) { return index == 71; }, view));
  EXPECT_EQ(view.paths, team.Paths());
  EXPECT_EQ(Seen(team, view, {7}), 2u);
  EXPECT_EQ(Seen(team, view, {7, 0, 0}), 0x51u);
  EXPECT_EQ(Seen(team, view, {7, 1, 0}), 0u);
}

TEST(TeamFieldsTest, AnEnteringListTheEngineKeepsBackStaysBack) {
  auto team = Minimap();
  const SerializedFields fields(team.Entity());
  ViewedFields view;

  // The engine chose only the team, and then nothing at all.
  EXPECT_FALSE(ViewTeams(
      fields, {{PackPath({3})}}, kTeam, 3, false, true, [](uint32_t) { return true; }, view));
  EXPECT_TRUE(view.paths.empty());
  ASSERT_TRUE(ViewTeams(fields, {}, kTeam, 3, false, true, [](uint32_t) { return true; }, view));
  EXPECT_EQ(view.paths, std::vector<uint32_t>{PackPath({3})});
}

TEST(TeamFieldsTest, AnEmptyListSendsItsSizeAlone) {
  Encoded team;
  team.Bits({3}, 2, 8).Bits({7}, 0, 8);
  ViewedFields view;
  EXPECT_FALSE(ViewTeams(
      SerializedFields(team.Entity()), team.Paths(), kTeam, 2, false, true,
      [](uint32_t) { return true; }, view));
}

TEST(TeamFieldsTest, AListThatGrewKeepsItsSize) {
  auto team = Minimap();
  const SerializedFields fields(team.Entity());
  std::vector<uint32_t> chosen = {PackPath({7})};
  for (int field = 0; field < 6; ++field) {
    chosen.push_back(PackPath({7, 1, field}));
  }
  ViewedFields view;
  ASSERT_TRUE(ViewTeams(
      fields, chosen, kTeam, 2, false, false, [](uint32_t index) { return index == 71; }, view));
  EXPECT_TRUE(view.paths.empty());
  EXPECT_EQ(Seen(team, view, {7}), 2u);
  EXPECT_EQ(Seen(team, view, {7, 1, 0}), 0u);
}

// kPlayers and kPawns are the lists of a team entity between its team and its
// score.
constexpr int kPlayers = 4;
constexpr int kPawns = 5;

// Players is a team entity with two players, whose handles take three bytes and
// four. Its score starts between bytes.
Encoded Players() {
  Encoded team;
  team.Bits({3}, 2, 8)
      .Bits({kPlayers}, 2, 8)
      .Bits({kPlayers, 0}, 0x018081, 24)
      .Bits({kPlayers, 1}, 0x03a88082, 32)
      .Bits({kPawns}, 1, 8)
      .Bits({kPawns, 0}, 0x018081, 24)
      .Bits({6}, 1, 1)
      .Bits({8}, 0x2a, 8);
  return team;
}

// Handle is the server's handle of an entity.
constexpr uint32_t Handle(uint32_t index, uint32_t serial) {
  return index | serial << 15;
}

// Received is an entity as a client reads it, by the engine's own layout.
class Received {
 public:
  explicit Received(ListedFields& listed) {
    listed.Install(block_);
    fields_.emplace(block_);
  }

  const SerializedFields& Fields() const { return *fields_; }

  std::optional<uint32_t> At(FieldPath path) const {
    const auto paths = fields_->Paths();
    const auto at = std::ranges::find(paths, PackPath(path));
    return at == paths.end()
               ? std::nullopt
               : ReadFieldNumber(fields_->Data(),
                                 fields_->At(static_cast<size_t>(at - paths.begin())));
  }

  // List returns the entries of a list, or nothing when the size it is sent
  // with is not the number of its entries.
  std::optional<std::vector<uint32_t>> List(int root) const {
    std::vector<uint32_t> entries;
    for (int entry = 0; const auto value = At({root, entry}); ++entry) {
      entries.push_back(*value);
    }
    if (At({root}) != entries.size()) {
      return std::nullopt;
    }
    return entries;
  }

 private:
  alignas(8) uint8_t block_[0x40] = {};
  std::optional<SerializedFields> fields_;
};

using Handles = std::vector<uint32_t>;

TEST(TeamFieldsTest, AListIsSentWithOtherPlayers) {
  auto team = Players();
  const SerializedFields fields(team.Entity());
  const std::vector<uint8_t> shared(fields.Data().begin(), fields.Data().end());
  const Handles fewer = {Handle(2, 0x1d)};
  const Handles more = {Handle(1, 1), Handle(9, 0x3ff), Handle(0x3fff, 0)};
  const HandleList lists[] = {{kPlayers, fewer}, {kPawns, more}};
  ListedFields listed;
  ASSERT_TRUE(listed.Replace(fields, team.Paths(), lists, false));

  const Received received(listed);
  EXPECT_EQ(received.List(kPlayers), (Handles{SentHandle(fewer[0])}));
  EXPECT_EQ(received.List(kPawns),
            (Handles{SentHandle(more[0]), SentHandle(more[1]), SentHandle(more[2])}));
  EXPECT_TRUE(std::ranges::equal(listed.Chosen(), received.Fields().Paths()));
  EXPECT_TRUE(std::ranges::is_sorted(received.Fields().Paths()));

  // The fields around the lists keep their values, and so do the shared bits.
  EXPECT_EQ(received.At({3}), 2u);
  EXPECT_EQ(received.At({6}), 1u);
  EXPECT_EQ(received.At({8}), 0x2au);
  EXPECT_TRUE(std::ranges::equal(fields.Data(), shared));
}

TEST(TeamFieldsTest, AChangeToOneEntrySendsTheWholeList) {
  auto team = Players();
  const SerializedFields fields(team.Entity());
  const std::vector<uint32_t> chosen = {PackPath({kPlayers, 1}), PackPath({8})};
  const Handles players = {Handle(2, 5), Handle(3, 6)};
  const HandleList lists[] = {{kPlayers, players}, {kPawns, {}}};
  ListedFields listed;
  ASSERT_TRUE(listed.Replace(fields, chosen, lists, false));
  EXPECT_TRUE(std::ranges::equal(
      listed.Chosen(), std::vector<uint32_t>{PackPath({kPlayers}), PackPath({kPlayers, 0}),
                                             PackPath({kPlayers, 1}), PackPath({8})}));

  // The engine chose nothing of the other list, so the client keeps its own.
  EXPECT_EQ(Received(listed).List(kPawns), (Handles{SentHandle(Handle(1, 1))}));
}

TEST(TeamFieldsTest, AnEnteringTeamSendsAListTheBaselineHeld) {
  Encoded team;
  team.Bits({3}, 3, 8).Bits({kPlayers}, 0, 8).Bits({kPawns}, 0, 8).Bits({8}, 0x2a, 8);
  const SerializedFields fields(team.Entity());
  const std::vector<uint32_t> chosen = {PackPath({3})};
  const Handles players = {Handle(1, 6)};
  const HandleList lists[] = {{kPlayers, players}, {kPawns, {}}};
  ListedFields listed;
  ASSERT_TRUE(listed.Replace(fields, chosen, lists, true));
  EXPECT_TRUE(std::ranges::equal(
      listed.Chosen(), std::vector<uint32_t>{PackPath({3}), PackPath({kPlayers}),
                                             PackPath({kPlayers, 0}), PackPath({kPawns})}));
  const Received received(listed);
  EXPECT_EQ(received.List(kPlayers), (Handles{SentHandle(players[0])}));
  EXPECT_EQ(received.List(kPawns), Handles());
}

TEST(TeamFieldsTest, AListTheEngineDidNotChooseStaysAsItIs) {
  auto team = Players();
  const HandleList lists[] = {{kPlayers, {}}, {-1, {}}};
  ListedFields listed;
  EXPECT_FALSE(listed.Replace(SerializedFields(team.Entity()), {{PackPath({8})}}, lists, false));
}

TEST(TeamFieldsTest, AChoiceOutsideTheEncodedFieldsReplacesNoList) {
  auto team = Players();
  const SerializedFields fields(team.Entity());
  const HandleList lists[] = {{kPlayers, {}}, {kPawns, {}}};
  ListedFields listed;

  // Path 7 is not encoded, and the score after it must not be lost.
  const std::vector<uint32_t> chosen = {PackPath({kPlayers}), PackPath({7}), PackPath({8})};
  EXPECT_FALSE(listed.Replace(fields, chosen, lists, false));
  EXPECT_FALSE(listed.Replace(fields, chosen, lists, true));
}

TEST(TeamFieldsTest, AMinimapStillHidesARivalBesideOtherPlayers) {
  // The minimap stands before the players here, as the engine sends it.
  Encoded team;
  team.Bits({0}, 1, 8)
      .Bits({0, 0, 0}, 0x51, 8)
      .Bits({0, 0, 2}, 0x018e, 16)
      .Bits({0, 0, 4}, 1, 1)
      .Bits({1}, 2, 8)
      .Bits({2}, 1, 8)
      .Bits({2, 0}, 0x018081, 24);
  constexpr TeamLayout kLayout{.team = 1,
                               .minimap = 0,
                               .entity = 2,
                               .entity_team = 3,
                               .visible = 4,
                               .health = 5,
                               .x = 0,
                               .y = 1,
                               .controllers = 2};
  const HandleList lists[] = {{kLayout.controllers, {}}};
  ListedFields listed;
  ASSERT_TRUE(listed.Replace(SerializedFields(team.Entity()), team.Paths(), lists, false));
  const Received received(listed);
  ViewedFields view;
  ASSERT_TRUE(ViewTeams(
      received.Fields(), listed.Chosen(), kLayout, 2, false, false,
      [](uint32_t index) { return index == 71; }, view));
  const auto at = [&](FieldPath path) {
    const auto paths = received.Fields().Paths();
    return ReadFieldNumber(view.data,
                           received.Fields().At(static_cast<size_t>(
                               std::ranges::find(paths, PackPath(path)) - paths.begin())));
  };
  EXPECT_EQ(at({0, 0, 0}), 0u);
  EXPECT_EQ(at({0, 0, 4}), 0u);
  EXPECT_EQ(at({2}), 0u);
}

TEST(TeamFieldsTest, ANumberKeepsTheLengthItTook) {
  std::vector<uint8_t> data(4);
  const SerializedFields::Range range{3, 16};
  EXPECT_TRUE(WriteFieldNumber(data, range, 300));
  EXPECT_EQ(ReadFieldNumber(data, range), 300u);
  EXPECT_TRUE(WriteFieldNumber(data, range, 0));
  EXPECT_EQ(ReadFieldNumber(data, range), 0u);
  EXPECT_FALSE(WriteFieldNumber(data, {3, 8}, 300));
  EXPECT_FALSE(WriteFieldNumber(data, {30, 8}, 1));
}

}  // namespace
}  // namespace modlock::gameinterop
