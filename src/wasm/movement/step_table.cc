//go:build deps_only

#include "wasm/movement/step_table.h"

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
                         .step = std::move(step),
                         .born = ++born_});
  }
  Rescope();
  return {};
}

void StepTable::Scope(const void* game, std::string mod, Serves serves) {
  // Remove, replace or add the game's scope.
  auto found = std::ranges::find(games_, game, &Game::game);
  if (!serves) {
    if (found == games_.end()) {
      return;
    }
    games_.erase(found);
  } else if (found != games_.end()) {
    found->mod = std::move(mod);
    found->serves = std::move(serves);
  } else {
    games_.push_back(
        {.game = game, .mod = std::move(mod), .serves = std::move(serves), .born = ++born_});
  }
  Rescope();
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
  // Read each scope's players once: the steppers', oldest first, each as old
  // as its mod's scope, then the limited games'.
  struct Scoped {
    const std::string* mod;
    uint64_t served;
    const Handler* step;
    uint64_t born;
  };

  std::vector<Scoped> scopes;
  scopes.reserve(steppers_.size() + games_.size());
  for (const auto& stepper : steppers_) {
    const auto game = std::ranges::find(games_, stepper.mod, &Game::mod);
    scopes.push_back({&stepper.mod, Served(stepper.serves), &stepper.step,
                      game != games_.end() ? game->born : stepper.born});
  }
  for (const auto& game : games_) {
    scopes.push_back({&game.mod, Served(game.serves), nullptr, game.born});
  }

  // Give each slot the newest step of the newest game among the narrowest
  // scopes serving it; that game without a step leaves the game's own
  // movement.
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const uint64_t bit = uint64_t{1} << slot;
    const Handler* step = nullptr;
    int narrowest = gameinterop::kMaxPlayerSlots + 1;
    uint64_t newest = 0;
    for (const auto& scope : scopes) {
      const int width = std::popcount(scope.served);
      if ((scope.served & bit) == 0 || width > narrowest) {
        continue;
      }
      if (width < narrowest || scope.born > newest) {
        narrowest = width;
        newest = scope.born;
        step = scope.step;
      } else if (scope.born == newest && scope.step) {
        step = scope.step;
      }
    }
    slots_[slot] = step;
  }

  // Warn of two scopes that share players without one holding the other.
  for (size_t i = 0; i < scopes.size(); ++i) {
    for (size_t j = i + 1; j < scopes.size(); ++j) {
      const uint64_t shared = scopes[i].served & scopes[j].served;
      if (shared != 0 && shared != scopes[i].served && shared != scopes[j].served) {
        warn_(*scopes[i].mod + " and " + *scopes[j].mod +
              " both serve some players, and neither serves all of the other's");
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
