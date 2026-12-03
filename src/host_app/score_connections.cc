#include "host_app/score_connections.h"

#include <random>
#include <utility>

#include "src/wasm/scores/scores.pb.h"

namespace modlock::host_app {

namespace {

using wasm::scores::BoardQuery;
using wasm::scores::MatchReport;
using wasm::scores::ScoreConnection;
using wasm::scores::ScoreReport;

// NewProof returns 32 random bytes as 64 hex digits.
std::string NewProof() {
  constexpr std::string_view kDigits = "0123456789abcdef";
  std::random_device random;
  std::string proof;
  proof.reserve(64);
  for (int word = 0; word < 8; ++word) {
    auto bits = static_cast<uint32_t>(random());
    for (int digit = 0; digit < 8; ++digit, bits >>= 4) {
      proof += kDigits[bits & 0xf];
    }
  }
  return proof;
}

}  // namespace

ScoreConnections::ScoreConnections(Seats seats) : seats_(std::move(seats)) {}

std::expected<std::string, std::string> ScoreConnections::Answer(std::string_view method,
                                                                 std::string_view payload) {
  if (method != "Bind") {
    return std::unexpected("start score reports and board reads with StartServiceCall");
  }

  // Bind a connection whose player holds its slot, once.
  ScoreConnection connection;
  if (!connection.ParseFromArray(payload.data(), static_cast<int>(payload.size()))) {
    return std::unexpected("the score connection is malformed");
  }
  if (!Holds(connection, connection.slot())) {
    return std::unexpected("this host does not serve the score connection");
  }
  auto& proof = issued_[{connection.slot(), connection.steam_id(), connection.generation()}];
  if (proof.empty()) {
    proof = NewProof();
  }
  connection.set_proof(proof);
  return connection.SerializeAsString();
}

std::expected<void, std::string> ScoreConnections::Check(std::string_view method,
                                                         std::string_view payload) const {
  const auto size = static_cast<int>(payload.size());
  if (method == "Report") {
    // A report needs its player's and each teammate's bound connection.
    ScoreReport report;
    if (!report.ParseFromArray(payload.data(), size)) {
      return std::unexpected("the scores Report request is malformed");
    }
    if (!Bound(report.connection(), report.player())) {
      return std::unexpected("the report needs the connection that earned the score");
    }
    for (const auto& teammate : report.teammates()) {
      if (!Bound(teammate.connection(), teammate.player())) {
        return std::unexpected("the report needs each teammate's connection");
      }
    }
    return {};
  }
  if (method == "Match") {
    // A match needs each participant's bound connection.
    MatchReport match;
    if (!match.ParseFromArray(payload.data(), size)) {
      return std::unexpected("the scores Match request is malformed");
    }
    for (const auto& place : match.places()) {
      if (!Bound(place.connection(), place.player())) {
        return std::unexpected("the match needs each participant's connection");
      }
    }
    return {};
  }
  if (method == "Read") {
    // A read names its viewer and teammates by their live connections.
    BoardQuery query;
    if (!query.ParseFromArray(payload.data(), size)) {
      return std::unexpected("the scores Read request is malformed");
    }
    if (query.has_player() && !Holds(query.connection(), query.player())) {
      return std::unexpected("the board read needs its viewer's connection");
    }
    for (const auto& teammate : query.teammates()) {
      if (!Holds(teammate.connection(), teammate.player())) {
        return std::unexpected("the board read needs each teammate's connection");
      }
    }
    return {};
  }
  return std::unexpected(
      "the scores service takes Bind directly and starts Report, Match "
      "and Read, not " +
      std::string(method));
}

bool ScoreConnections::Holds(const ScoreConnection& connection, int32_t slot) const {
  if (connection.slot() != slot) {
    return false;
  }
  const auto seat = seats_(slot);
  return seat && seat->steam_id != 0 && seat->steam_id == connection.steam_id() &&
         seat->generation == connection.generation();
}

bool ScoreConnections::Bound(const ScoreConnection& connection, int32_t slot) const {
  if (connection.slot() != slot || connection.proof().empty()) {
    return false;
  }
  const auto found = issued_.find({slot, connection.steam_id(), connection.generation()});
  return found != issued_.end() && found->second == connection.proof();
}

}  // namespace modlock::host_app
