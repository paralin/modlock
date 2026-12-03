#pragma once

#include <cstdint>
#include <expected>
#include <functional>
#include <map>
#include <optional>
#include <string>
#include <string_view>
#include <tuple>

namespace modlock::wasm::scores {
class ScoreConnection;
}  // namespace modlock::wasm::scores

namespace modlock::host_app {

// ScoreConnections vouches for the players a host serves when it passes their
// scores to another computer to rank. Bind gives a mod a proof for a player
// who holds a slot now, and Check passes a report or a match only when each
// connection it names carries the proof Bind gave, and a board read only when
// its viewer and teammates hold their slots now. A proof stays valid after
// its player leaves, so a mod can report a departed player's score. Proofs
// are random and last as long as this object, which serves one host process.
// It is not safe for concurrent use; mods call it from the engine thread.
class ScoreConnections {
 public:
  // Seat is the human who holds a slot now.
  struct Seat {
    uint64_t steam_id = 0;
    uint32_t generation = 0;
  };

  // Seats returns the human who holds slot now, or nothing for an empty
  // slot or a bot.
  using Seats = std::function<std::optional<Seat>(int32_t slot)>;

  explicit ScoreConnections(Seats seats);

  // Answer answers a mod's direct call: Bind returns the ScoreConnection in
  // payload with its proof, the same proof each time for one connection, or
  // an error when its player does not hold its slot. The other methods
  // answer only started calls.
  [[nodiscard]] std::expected<std::string, std::string> Answer(std::string_view method,
                                                               std::string_view payload);

  // Check passes a started Report, Match or Read whose connections hold, and
  // returns why it refuses any other call.
  [[nodiscard]] std::expected<void, std::string> Check(std::string_view method,
                                                       std::string_view payload) const;

 private:
  // Holds reports whether connection names the human who holds slot now.
  [[nodiscard]] bool Holds(const wasm::scores::ScoreConnection& connection, int32_t slot) const;

  // Bound reports whether connection carries the proof Bind gave for slot.
  [[nodiscard]] bool Bound(const wasm::scores::ScoreConnection& connection, int32_t slot) const;

  Seats seats_;
  // issued holds each bound connection's proof by slot, Steam ID and
  // generation.
  std::map<std::tuple<int32_t, uint64_t, uint32_t>, std::string> issued_;
};

}  // namespace modlock::host_app
