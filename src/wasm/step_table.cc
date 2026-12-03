//go:build deps_only

#include "wasm/step_table.h"

#include <algorithm>
#include <bit>
#include <iostream>
#include <utility>

namespace modlock::wasm {

namespace {

// kEveryone holds every player slot's bit.
constexpr uint64_t kEveryone = ~uint64_t{0};

static_assert(gameinterop::kMaxPlayerSlots == 64, "a slot's bit fits one uint64_t");

}  // namespace

StepTable::StepTable(Warn warn) : warn_(std::move(warn)) {
  if (!warn_) {
    warn_ = [](std::string_view line) {
      std::cerr << "mod movement: " << line << '\n';
    };
  }
}

std::expected<void, std::string> StepTable::Set(const void* owner, std::string mod, Serves serves,
                                                Handler step) {
  // Removing the owner's stepper always succeeds.
  auto found = std::ranges::find(steppers_, owner, &Stepper::owner);
  if (!step) {
    if (found != steppers_.end()) {
      steppers_.erase(found);
      Rescope();
    }
    return {};
  }

  // Two steps for every player have no players of their own.
  if (Served(serves) == kEveryone) {
    for (const auto& stepper : steppers_) {
      if (stepper.owner != owner && Served(stepper.serves) == kEveryone) {
        return std::unexpected(stepper.mod + "'s movement already moves every player");
      }
    }
  }

  // Replace the owner's stepper in place, or add it as the newest.
  if (found != steppers_.end()) {
    found->mod = std::move(mod);
    found->serves = std::move(serves);
    found->step = std::move(step);
  } else {
    steppers_.push_back({.owner = owner,
                         .mod = std::move(mod),
                         .serves = std::move(serves),
                         .step = std::move(step)});
  }
  Rescope();
  return {};
}

uint64_t StepTable::Served(const Serves& serves) {
  // Read the scope once per slot.
  uint64_t served = 0;
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    if (serves(slot)) {
      served |= uint64_t{1} << slot;
    }
  }
  return served;
}

void StepTable::Rescope() {
  // Read each stepper's players once.
  std::vector<uint64_t> served;
  served.reserve(steppers_.size());
  for (const auto& stepper : steppers_) {
    served.push_back(Served(stepper.serves));
  }

  // Give each slot the narrowest stepper serving it, the newer on a tie.
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const uint64_t bit = uint64_t{1} << slot;
    const Handler* step = nullptr;
    int narrowest = gameinterop::kMaxPlayerSlots + 1;
    for (size_t i = 0; i < steppers_.size(); ++i) {
      const int width = std::popcount(served[i]);
      if ((served[i] & bit) != 0 && width <= narrowest) {
        step = &steppers_[i].step;
        narrowest = width;
      }
    }
    slots_[slot] = step;
  }

  // Warn of two scopes that share players without one holding the other.
  for (size_t i = 0; i < steppers_.size(); ++i) {
    for (size_t j = i + 1; j < steppers_.size(); ++j) {
      const uint64_t shared = served[i] & served[j];
      if (shared != 0 && shared != served[i] && shared != served[j]) {
        warn_(steppers_[i].mod + " and " + steppers_[j].mod +
              " both move some players, and neither serves all of the other's");
      }
    }
  }
}

bool StepTable::Step(gameinterop::MovementCall& call) const {
  // A slot outside the table, as no player's, keeps the game's movement.
  if (!gameinterop::IsPlayerSlot(call.slot)) {
    return false;
  }
  const auto* step = slots_[call.slot];
  return step && (*step)(call);
}

}  // namespace modlock::wasm
