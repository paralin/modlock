#include "modlock/gameinterop/modifier_slots.h"

#include <algorithm>
#include <map>
#include <numeric>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

#include "gtest/gtest.h"

namespace {

using modlock::gameinterop::ModifierKind;
using modlock::gameinterop::ModifierSlots;

const int kHero = 0;

ModifierKind Kind(uint32_t subclass, const void* property = &kHero) {
  return {property, subclass};
}

// Server gives out slots as the game does: the one freed last, or a new one.
// With fixed set, ModifierSlots chooses.
struct Server {
  explicit Server(bool fixed) : fixed(fixed) {}

  // Added is the modifier in a slot.
  struct Added {
    ModifierKind kind;
    int serial;
  };

  int32_t Add(const ModifierKind& kind) {
    // Choose and take a slot as the hook and the game do.
    std::optional<size_t> at;
    if (!free.empty()) {
      at = fixed ? slots.Choose(kind, free, now) : free.size() - 1;
    }
    const int32_t slot = at ? free[*at] : size++;
    if (at) {
      free.erase(free.begin() + static_cast<ptrdiff_t>(*at));
    }
    slots.Assign(slot, kind, !at);
    held[slot] = {kind, ++serial};
    return slot;
  }

  void Remove(int32_t slot) {
    ASSERT_EQ(held.erase(slot), 1u);
    free.push_back(slot);
    slots.Free(slot, now);
  }

  bool fixed;
  ModifierSlots slots;
  float now = 100;
  int32_t size = 0;
  int serial = 0;
  std::vector<int32_t> free;
  std::map<int32_t, Added> held;
};

// Client applies the table as the game's client does: slot by slot, it removes
// the modifier it recorded there when the serial differs, then refreshes one of
// the new modifier's kind or creates it.
struct Client {
  void Update(const Server& server) {
    for (int32_t slot = 0; slot < server.size; ++slot) {
      const auto entry = server.held.find(slot);
      const int serial = entry == server.held.end() ? 0 : entry->second.serial;
      if (recorded[slot] == serial) {
        continue;
      }
      std::erase_if(live, [&](const auto& each) { return each.serial == recorded[slot]; });
      recorded[slot] = serial;
      if (serial != 0 && !Has(entry->second.kind)) {
        live.push_back(entry->second);
      }
    }
  }

  bool Has(const ModifierKind& kind) const {
    return std::ranges::any_of(live, [&](const auto& each) { return each.kind == kind; });
  }

  std::map<int32_t, int> recorded;
  std::vector<Server::Added> live;
};

// Trial is one recorded on a server and a client: a hero lost its modifiers and
// got others in the same frame. A letter names a kind.
struct Trial {
  const char* name;
  // taken are the kinds in the order they left, and slots their slots. A dot is
  // a slot that was free before.
  std::string_view taken;
  std::vector<int32_t> slots;
  // given are the kinds in the order they came.
  std::string_view given;
  // lost are those the client then lacked.
  std::string_view lost;
};

const Trial kTrials[] = {
    {"reset-0ms-1",
     "abcdefghij",
     {311, 310, 315, 316, 317, 318, 319, 320, 321, 322},
     "abcdefghij",
     "fghij"},
    {"clear-0ms-1", "abcdefgh", {315, 316, 317, 318, 319, 320, 321, 322}, "abcdefgh", "efgh"},
    {"later-build-1",
     "....abcdefghij",
     {326, 325, 324, 323, 321, 322, 310, 311, 316, 315, 318, 317, 320, 319},
     "abcdefgiklmnop",
     "abegi"},
    {"reset-0ms-2",
     "abcdefghij",
     {326, 325, 324, 323, 321, 322, 310, 311, 316, 315},
     "abcdefghij",
     "abcdf"},
    {"clear-0ms-2", "abcdefgh", {324, 323, 321, 322, 310, 311, 316, 315}, "abcdefgh", "abcd"},
    {"later-build-2",
     "....abcdefghij",
     {319, 320, 317, 318, 316, 315, 325, 326, 323, 324, 322, 321, 311, 310},
     "abcdefgiklmnop",
     "abcdf"},
    {"reset-0ms-3",
     "abcdefghij",
     {319, 320, 317, 318, 316, 315, 325, 326, 323, 324},
     "abcdefghij",
     "eghij"},
    {"clear-0ms-3", "abcdefgh", {317, 318, 316, 315, 325, 326, 323, 324}, "abcdefgh", "efgh"},
    {"later-build-3",
     "....abcdefghij",
     {310, 311, 321, 322, 323, 324, 320, 319, 318, 317, 315, 316, 326, 325},
     "abcdefgiklmnop",
     "cdei"},
    {"only-medic-bullets", "abcd", {310, 311, 321, 322}, "abcd", "cd"},
    {"only-crackshot", "abcd", {310, 311, 321, 322}, "abcd", "cd"},
    {"only-lifestrike-gauntlets", "abc", {310, 311, 321}, "abc", "c"},
    {"only-acolytes-glove", "abc", {310, 311, 321}, "abc", "c"},
    {"only-soaring-spirit", "abc", {310, 311, 321}, "abc", "c"},
    {"only-melee-rebuttal", "abc", {310, 311, 321}, "abc", "c"},
    {"new-items-1",
     "abcdefghij",
     {310, 311, 321, 322, 323, 324, 320, 319, 318, 317},
     "abklmnop",
     ""},
    {"keep-shared-1", "....ab", {310, 311, 317, 318, 324, 319}, "cdefgh", ""},
    {"new-items-2",
     "abcdefghij",
     {310, 311, 317, 318, 324, 319, 320, 323, 322, 321},
     "abklmnop",
     ""},
    {"keep-shared-2", "....ab", {310, 311, 321, 322, 319, 323}, "cdefgh", ""},
    {"in-a-row-1",
     "abcdefghij",
     {310, 311, 321, 322, 319, 323, 320, 324, 318, 317},
     "abcdefghij",
     "dfhij"},
    {"in-a-row-2",
     "abcdefghij",
     {317, 318, 324, 320, 323, 319, 322, 321, 311, 310},
     "abcdefghij",
     "abceg"},
    {"in-a-row-3",
     "abcdefghij",
     {310, 311, 321, 322, 319, 323, 320, 324, 318, 317},
     "abcdefghij",
     "dfhij"},
    {"in-a-row-4",
     "abcdefghij",
     {317, 318, 324, 320, 323, 319, 322, 321, 311, 310},
     "abcdefghij",
     "abceg"},
};

// Lost plays trial and returns the given kinds that the client lacks.
std::string Lost(const Trial& trial, bool fixed) {
  // Hold every slot below 330, with the trial's kinds in theirs.
  Server server(fixed);
  std::map<int32_t, ModifierKind> kinds;
  for (size_t at = 0; at < trial.slots.size(); ++at) {
    kinds[trial.slots[at]] = Kind(trial.taken[at] == '.' ? 1000u : trial.taken[at]);
  }
  for (int32_t slot = 0; slot < 330; ++slot) {
    server.Add(kinds.contains(slot) ? kinds[slot] : Kind(2000u + static_cast<uint32_t>(slot)));
  }

  // Free the dots long before the trial.
  for (size_t at = 0; at < trial.slots.size(); ++at) {
    if (trial.taken[at] == '.') {
      server.Remove(trial.slots[at]);
    }
  }
  server.now += 10;
  Client client;
  client.Update(server);

  // Take the kinds, give the others and send one update.
  for (size_t at = 0; at < trial.slots.size(); ++at) {
    if (trial.taken[at] != '.') {
      server.Remove(trial.slots[at]);
    }
  }
  for (const char kind : trial.given) {
    server.Add(Kind(static_cast<uint32_t>(kind)));
  }
  client.Update(server);
  std::string lost;
  for (const char kind : trial.given) {
    if (!client.Has(Kind(static_cast<uint32_t>(kind)))) {
      lost += kind;
    }
  }
  return lost;
}

TEST(ModifierSlotsTest, TheGamesOrderLosesWhatTheRecordedClientLost) {
  for (const Trial& trial : kTrials) {
    EXPECT_EQ(Lost(trial, false), trial.lost) << trial.name;
  }
}

TEST(ModifierSlotsTest, NoRecordedTrialLosesAModifier) {
  for (const Trial& trial : kTrials) {
    EXPECT_EQ(Lost(trial, true), "") << trial.name;
  }
}

TEST(ModifierSlotsTest, AKindReturnsToItsSlotAndAnotherLeavesItAlone) {
  Server server(true);
  const int32_t first = server.Add(Kind(1));
  const int32_t second = server.Add(Kind(2));
  server.Remove(first);
  server.Remove(second);

  // Another kind, and the same kind on another entity, get a new slot.
  const int other = 0;
  EXPECT_EQ(server.Add(Kind(3)), 2);
  EXPECT_EQ(server.Add(Kind(1, &other)), 3);
  EXPECT_EQ(server.Add(Kind(1)), first);
  EXPECT_EQ(server.Add(Kind(2)), second);
}

TEST(ModifierSlotsTest, TwoCopiesOfAKindReturnToTheirTwoSlots) {
  Server server(true);
  const int32_t first = server.Add(Kind(1));
  const int32_t second = server.Add(Kind(1));
  server.Remove(first);
  server.Remove(second);
  EXPECT_EQ(server.Add(Kind(1)), second);
  EXPECT_EQ(server.Add(Kind(1)), first);
  EXPECT_EQ(server.Add(Kind(1)), 2);
}

TEST(ModifierSlotsTest, AfterItsTimeAKeptSlotGoesWhereTheGameWouldGiveIt) {
  // Nothing refers to the entity, so its end changes nothing.
  Server server(true);
  for (uint32_t kind = 1; kind <= 3; ++kind) {
    server.Add(Kind(kind));
  }
  server.Remove(1);
  server.Remove(0);
  server.now += ModifierSlots::kKept;
  EXPECT_EQ(server.Add(Kind(9)), 0);
  EXPECT_EQ(server.Add(Kind(9)), 1);
}

TEST(ModifierSlotsTest, WithNothingFreedRecentlyTheSlotsAreTheGames) {
  // Five modifiers live at a time, each for longer than a slot is kept.
  Server game(false);
  Server fixed(true);
  for (uint32_t kind = 1; kind < 2000; ++kind) {
    for (Server* server : {&game, &fixed}) {
      server->now += 2;
      if (server->held.size() == 5) {
        auto oldest = server->held.begin();
        std::advance(oldest, kind % 5);
        server->Remove(oldest->first);
        server->now += 2;
      }
      server->Add(Kind(kind % 7));
    }
    ASSERT_EQ(game.held.rbegin()->first, fixed.held.rbegin()->first);
    ASSERT_EQ(game.free, fixed.free);
  }
  EXPECT_EQ(game.size, fixed.size);
}

TEST(ModifierSlotsTest, TheTableGrowsByNoMoreThanItsLimit) {
  // Ever new kinds that come and go within one frame.
  Server server(true);
  for (uint32_t kind = 1; kind < 20000; ++kind) {
    server.Remove(server.Add(Kind(kind)));
  }
  EXPECT_EQ(server.size, static_cast<int32_t>(ModifierSlots::kGrowth) + 1);

  // From there the game's choice stands.
  const int32_t last = server.free.back();
  EXPECT_EQ(server.Add(Kind(30000)), last);
}

TEST(ModifierSlotsTest, ALargeTableIsLeftToTheGame) {
  ModifierSlots slots;
  slots.Assign(static_cast<int32_t>(ModifierSlots::kFull) - 1, Kind(1), true);
  const std::vector<int32_t> free{7, 3};
  slots.Free(7, 5);
  slots.Free(3, 5);
  EXPECT_EQ(slots.Choose(Kind(9), free, 5), 1u);
}

TEST(ModifierSlotsTest, OneChoiceLooksAtALimitedNumberOfSlots) {
  // The kind's own slot is too far back, so the game's choice stands.
  ModifierSlots slots;
  std::vector<int32_t> free(ModifierSlots::kScanned + 1);
  std::iota(free.begin(), free.end(), 0);
  for (const int32_t slot : free) {
    slots.Assign(slot, Kind(static_cast<uint32_t>(slot)), true);
    slots.Free(slot, 5);
  }
  EXPECT_EQ(slots.Choose(Kind(0), free, 5), free.size() - 1);
  EXPECT_EQ(slots.Choose(Kind(1), free, 5), 1u);
}

TEST(ModifierSlotsTest, TwelveHeroesChangeBuildsInOneFrame) {
  // Each has 26 modifiers, and each build shares half of the one before.
  constexpr uint32_t kEach = 26;
  const int heroes[12] = {};
  for (const bool fixed : {false, true}) {
    Server server(fixed);
    Client client;
    size_t lost = 0;
    for (uint32_t round = 0; round < 8; ++round) {
      std::vector<int32_t> taken;
      for (const auto& [slot, each] : server.held) {
        taken.push_back(slot);
      }
      for (const int32_t slot : taken) {
        server.Remove(slot);
      }
      for (const int& hero : heroes) {
        for (uint32_t at = 0; at < kEach; ++at) {
          server.Add(Kind(round * kEach / 2 + at, &hero));
        }
      }
      client.Update(server);
      lost += server.held.size() - client.live.size();
      server.now += 30;
    }
    if (fixed) {
      EXPECT_EQ(lost, 0u);
      EXPECT_LE(server.size, static_cast<int32_t>(12 * kEach + ModifierSlots::kGrowth));
    } else {
      EXPECT_GT(lost, 0u);
    }
  }
}

TEST(ModifierSlotsTest, ANewWorldStartsOver) {
  // The clock and the table both begin again.
  Server server(true);
  for (uint32_t kind = 1; kind < 20000; ++kind) {
    server.Remove(server.Add(Kind(kind)));
  }
  server.now = 1;
  server.size = 0;
  server.free.clear();
  server.Remove(server.Add(Kind(1)));
  EXPECT_EQ(server.Add(Kind(2)), 1);
  EXPECT_EQ(server.Add(Kind(1)), 0);
}

}  // namespace
