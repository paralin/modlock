#pragma once

#include <cstdint>
#include <functional>
#include <map>
#include <utility>

#include "try.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"

namespace modlock::wasm {

// Bots is the bots a mod added, which go when the world ends or the mod stops.
// Another client can take a bot's slot once the bot has left, so each bot is
// known by the connection generation it was added with, and only a bot that
// still holds its slot is ever disconnected.
class Bots {
 public:
  // Disconnect asks the server to disconnect the client in slot.
  using Disconnect = std::function<Result<>(int32_t slot)>;

  // module outlives the bots and releases them.
  Bots(Module& module, Disconnect disconnect)
      : disconnect_(std::move(disconnect)),
        added_(module, [this](int32_t slot, uint32_t& generation) {
          if (Holds(slot, generation) && disconnect_(slot)) {
            departing_[slot] = generation;
          }
        }) {}

  // Add keeps the bot now in slot, in place of an earlier one.
  void Add(int32_t slot);

  // Remove disconnects the bot the mod added in slot. A bot the server cannot
  // disconnect stays the mod's, so the mod can try again.
  Result<> Remove(int32_t slot);

  // Departing reports whether a removed bot still holds its slot. The engine
  // finishes the disconnect of a client it is processing after the call
  // returns, so the slot can stay held for a moment.
  bool Departing();

 private:
  // Holds reports whether the bot added with generation is still in slot.
  static bool Holds(int32_t slot, uint32_t generation);

  Disconnect disconnect_;
  // departing_ maps each removed bot's slot to its generation until the slot
  // empties or another connection takes it.
  std::map<int32_t, uint32_t> departing_;
  // added_ holds each bot's generation. A leave keeps it, because the host
  // also reports a leave for a slot the mod stops serving, whose bot is still
  // connected.
  PerSlot<uint32_t, SlotLife{.leave = kKeep, .world_ending = kUndo, .clear = kUndo}> added_;
};

}  // namespace modlock::wasm
