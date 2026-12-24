#pragma once

#include <chrono>
#include <cstddef>
#include <cstdint>
#include <expected>
#include <map>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

#include "src/wasm/ui/ui.pb.h"

namespace modlock::wasm {

// DocumentResult is what one frame settles for a submission: nothing yet, or
// the whole document or why it failed.
using DocumentResult = std::optional<std::expected<std::string, ui::DocumentFailure>>;

// UiDocuments assembles at most one submission per authenticated player,
// across all of the host's mods. It never retains a callback or a player id
// claimed by the client.
class UiDocuments {
 public:
  using Clock = std::chrono::steady_clock;
  static constexpr size_t kLimit = 262144;

  // kDeadline and kBytesPerSecond bound a transfer's life: a fixed start-up
  // allowance and the renderer's pace of four 180-byte frames every 50 ms,
  // so a document of any allowed size has its sending time and the same
  // margin.
  static constexpr auto kDeadline = std::chrono::seconds(20);
  static constexpr size_t kBytesPerSecond = 14400;

  // Take processes a frame for the currently authorized control. A frame that
  // does not belong to the control's current submission settles nothing. The
  // document is returned only after an explicit end with exactly the
  // declared UTF-8 bytes; any other end returns its failure once.
  DocumentResult Take(int32_t slot, uint64_t control, uint64_t& last, std::string_view frame,
                      Clock::time_point now);

  // Cancel discards the in-flight bytes if they belong to this control.
  void Cancel(int32_t slot, uint64_t control);

  // Expire ends the unfinished submissions of controls, keyed by slot, that
  // passed their deadline, and returns their slots. Each mod passes only its
  // own controls, so it hears exactly its own expiries.
  std::vector<int32_t> Expire(Clock::time_point now, const std::map<int32_t, uint64_t>& controls);

 private:
  struct Transfer {
    uint64_t control;
    uint64_t serial;
    size_t total;
    Clock::time_point until;
    std::string bytes;
  };

  // Begin starts the transfer of a document of size bytes, spelled in decimal,
  // unless the player has one in flight or already sent this submission.
  DocumentResult Begin(int32_t slot, uint64_t control, uint64_t serial, uint64_t& last,
                       std::string_view size, Clock::time_point now);

  // Append adds the next part of a transfer's document, and reports whether it
  // was well formed and in order.
  static bool Append(Transfer& transfer, std::string_view part);

  // transfers_ maps each slot to its submission in flight.
  std::map<int32_t, Transfer> transfers_;
};

}  // namespace modlock::wasm
