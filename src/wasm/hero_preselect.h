#pragma once

// HeroPreselect gives a player who joins through the team screen the hero
// they last chose in their hideout. While the player chooses a side, it asks
// their client for citadel_hideout_hero_id; when the player reaches the side
// with no hero, the hero the client answered is the one to select. A missing,
// late, refused or garbled answer leaves the player on the game's own hero
// picker, as without the preselect.
//
// Each slot moves through these states, keyed by its connection generation:
//
//   none --Choosing, query sent--> asked --answer with a hero--> answered
//   asked --no hero, failure or timeout--> done
//   asked, answered --Seated--> done (answered returns its hero)
//   any --Leave, Clear or a new generation--> none
//
// A query that cannot be sent also ends in done, so each connection is asked
// at most once. Everything runs on the engine thread.

#include <charconv>
#include <chrono>
#include <cstdint>
#include <expected>
#include <map>
#include <optional>
#include <string>
#include <string_view>
#include <variant>

#include "modlock/gameinterop/client_convar_queries.h"
#include "wasm/convar_queries.h"

namespace modlock::wasm {

class HeroPreselect {
 public:
  // kConvar is the client variable that holds the hideout's hero.
  static constexpr std::string_view kConvar = "citadel_hideout_hero_id";

  // kTimeout is how long a query waits for its answer.
  static constexpr std::chrono::milliseconds kTimeout{10'000};

  // Choosing runs each frame while the player in slot, on generation, is on
  // the team screen. It asks their client once and then reads the answer.
  // It returns why the preselect ended without a hero, once, for the log.
  std::optional<std::string> Choosing(int32_t slot, uint32_t generation,
                                      const ConvarAsker& queries) {
    auto& entry = Current(slot, generation, queries);
    if (std::holds_alternative<None>(entry.state)) {
      auto cookie = queries.ask(slot, kConvar, kTimeout);
      if (!cookie) {
        entry.state = Done{};
        return "the hideout hero query was not sent: " + cookie.error();
      }
      entry.state = Asked{*cookie};
      return std::nullopt;
    }
    const auto* asked = std::get_if<Asked>(&entry.state);
    if (asked == nullptr) {
      return std::nullopt;
    }
    auto outcome = queries.take(asked->cookie);
    if (!outcome) {
      return std::nullopt;
    }
    if (!*outcome) {
      entry.state = Done{};
      return outcome->error() == gameinterop::ConvarFailure::kTimeout
                 ? std::optional<std::string>("the hideout hero query timed out")
                 : std::nullopt;
    }
    const auto hero = ParseHero(**outcome);
    if (!hero) {
      entry.state = Done{};
      return std::nullopt;
    }
    entry.state = Answered{*hero};
    return std::nullopt;
  }

  // Seated ends the preselect of the player in slot, on generation, who
  // reached their side, and returns the hero their client answered, if it
  // answered in time.
  std::optional<uint32_t> Seated(int32_t slot, uint32_t generation, const ConvarAsker& queries) {
    auto& entry = Current(slot, generation, queries);
    std::optional<uint32_t> hero;
    if (const auto* asked = std::get_if<Asked>(&entry.state)) {
      queries.forget(asked->cookie);
    } else if (const auto* answered = std::get_if<Answered>(&entry.state)) {
      hero = answered->hero;
    }
    entry.state = Done{};
    return hero;
  }

  // Leave drops the slot's preselect and its query.
  void Leave(int32_t slot, const ConvarAsker* queries) {
    const auto found = slots_.find(slot);
    if (found == slots_.end()) {
      return;
    }
    ForgetQuery(found->second, queries);
    slots_.erase(found);
  }

  // Clear drops every preselect and its query.
  void Clear(const ConvarAsker* queries) {
    for (auto& [slot, entry] : slots_) {
      ForgetQuery(entry, queries);
    }
    slots_.clear();
  }

  // Empty reports whether no slot has a preselect, so nothing needs the
  // queries to forget.
  [[nodiscard]] bool Empty() const { return slots_.empty(); }

  // ParseHero reads a positive hero id from an answer that carries a value.
  static std::optional<uint32_t> ParseHero(const gameinterop::ConvarReply& reply) {
    if (reply.status != gameinterop::ConvarStatus::kValue) {
      return std::nullopt;
    }
    uint32_t hero = 0;
    const auto* end = reply.value.data() + reply.value.size();
    const auto [stop, error] = std::from_chars(reply.value.data(), end, hero);
    if (error != std::errc{} || stop != end || hero == 0) {
      return std::nullopt;
    }
    return hero;
  }

 private:
  struct None {};

  struct Asked {
    int32_t cookie;
  };

  struct Answered {
    uint32_t hero;
  };

  struct Done {};

  struct Entry {
    uint32_t generation = 0;
    std::variant<None, Asked, Answered, Done> state;
  };

  // Current returns the slot's entry for generation, starting over when the
  // slot holds an earlier connection's.
  Entry& Current(int32_t slot, uint32_t generation, const ConvarAsker& queries) {
    auto [found, added] = slots_.try_emplace(slot, Entry{generation, None{}});
    if (!added && found->second.generation != generation) {
      ForgetQuery(found->second, &queries);
      found->second = Entry{generation, None{}};
    }
    return found->second;
  }

  static void ForgetQuery(const Entry& entry, const ConvarAsker* queries) {
    if (const auto* asked = std::get_if<Asked>(&entry.state); asked && queries) {
      queries->forget(asked->cookie);
    }
  }

  std::map<int32_t, Entry> slots_;
};

}  // namespace modlock::wasm
