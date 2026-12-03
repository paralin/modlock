#pragma once

// Client console variable queries as the mods and the host's own modules use
// them. ConvarAsker is the narrow face of gameinterop::ClientConvarQueries
// that its users need, so tests can answer for a client. ModConvarQueries
// numbers one mod's queries and turns each outcome into the event the mod
// receives. Everything runs on the engine's frame thread.

#include <chrono>
#include <cstdint>
#include <expected>
#include <functional>
#include <map>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

#include "modlock/gameinterop/client_convar_queries.h"
#include "src/wasm/players/players.pb.h"

namespace modlock::wasm {

// ConvarAsker sends a query for one console variable of the human in a slot
// and returns its cookie, takes a query's outcome, or forgets a query.
struct ConvarAsker {
  std::function<std::expected<int32_t, std::string>(int32_t slot, std::string_view name,
                                                    std::chrono::milliseconds timeout)>
      ask;
  std::function<std::optional<gameinterop::ConvarOutcome>(int32_t cookie)> take;
  std::function<void(int32_t cookie)> forget;

  // Of binds an asker to the host's installed queries, which outlive it.
  static ConvarAsker Of(gameinterop::ClientConvarQueries& queries) {
    return {[&queries](int32_t slot, std::string_view name, std::chrono::milliseconds timeout) {
              return queries.Query(slot, name, timeout);
            },
            [&queries](int32_t cookie) { return queries.Take(cookie); },
            [&queries](int32_t cookie) { queries.Forget(cookie); }};
  }
};

// ModConvarQueries holds one mod's waiting queries by the number the mod
// knows each by, from StartConvarQuery until a frame delivers its
// ConvarAnswered event or the mod stops.
class ModConvarQueries {
 public:
  // Start asks the human in slot for name and returns the query's number. A
  // query that cannot be sent is refused here and never answered.
  [[nodiscard]] std::expected<uint64_t, std::string> Start(const ConvarAsker& asker, int32_t slot,
                                                           std::string_view name,
                                                           std::chrono::milliseconds timeout) {
    auto cookie = asker.ask(slot, name, timeout);
    if (!cookie) {
      return std::unexpected(cookie.error());
    }
    const auto query = next_++;
    waiting_.emplace(query, Waiting{*cookie, slot});
    return query;
  }

  // Take returns the events of the queries that ended, in the order they
  // started, and forgets those queries.
  [[nodiscard]] std::vector<players::ConvarAnsweredEvent> Take(const ConvarAsker& asker) {
    std::vector<players::ConvarAnsweredEvent> ended;
    for (auto it = waiting_.begin(); it != waiting_.end();) {
      auto outcome = asker.take(it->second.cookie);
      if (!outcome) {
        ++it;
        continue;
      }
      ended.push_back(Answered(it->first, it->second.slot, *outcome));
      it = waiting_.erase(it);
    }
    return ended;
  }

  // Drop forgets every waiting query without an event, as when the mod
  // stops. Without an asker the host's queries were never installed, so
  // nothing waits there.
  void Drop(const ConvarAsker* asker) {
    if (asker) {
      for (const auto& [query, waiting] : waiting_) {
        asker->forget(waiting.cookie);
      }
    }
    waiting_.clear();
  }

  // Empty reports whether no query waits, so a frame need not ask.
  [[nodiscard]] bool Empty() const { return waiting_.empty(); }

  // Answered is the event that ends query, asked of slot, with outcome.
  static players::ConvarAnsweredEvent Answered(uint64_t query, int32_t slot,
                                               const gameinterop::ConvarOutcome& outcome) {
    players::ConvarAnsweredEvent event;
    event.set_query(query);
    event.set_player(slot);
    if (!outcome) {
      event.set_miss(outcome.error() == gameinterop::ConvarFailure::kLeft
                         ? players::CONVAR_MISS_LEFT
                         : players::CONVAR_MISS_TIMEOUT);
    } else if (outcome->status != gameinterop::ConvarStatus::kValue) {
      event.set_miss(players::CONVAR_MISS_REFUSED);
    } else {
      event.set_value(outcome->value);
    }
    return event;
  }

 private:
  struct Waiting {
    int32_t cookie = 0;
    int32_t slot = 0;
  };

  std::map<uint64_t, Waiting> waiting_;
  uint64_t next_ = 1;
};

}  // namespace modlock::wasm
