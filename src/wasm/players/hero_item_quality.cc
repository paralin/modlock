//go:build deps_only

#include <algorithm>
#include <span>
#include <utility>

#include "modlock/gameinterop/entity_abi.h"
#include "wasm/core/services.h"
#include "wasm/players/heroes.h"

// The quality of a hero's items, and keeping it as the shop builds them into
// bigger ones.
namespace modlock::wasm {

std::expected<uint32_t, std::string> Heroes::WithQuality(
    const abilities::AbilityOptions& request, const gameinterop::PawnObserver::Ability& ability,
    uint32_t bits) {
  // A request without a quality leaves the bits as they are.
  if (!request.has_enhanced() && !request.has_corrupted()) {
    return bits;
  }

  // Find the item and the versions the game has of it.
  auto definitions = services_.abilities();
  if (!definitions) {
    return std::unexpected(definitions.error());
  }
  const auto item = (*definitions)->Find(ability.subclass_id);
  if (!item) {
    return std::unexpected(item.error());
  }
  if (!item->IsItem()) {
    return std::unexpected(item->name + " is not an item, so it has no quality");
  }
  auto qualities = services_.Qualities();
  if (!qualities) {
    return std::unexpected(qualities.error());
  }
  const auto offered = (*qualities)->Offered(*item);
  if (!offered) {
    return std::unexpected(offered.error());
  }

  // Refuse a version the game lacks, which would only mark the item.
  if (request.enhanced() && !offered->enhanced) {
    return std::unexpected("the game has no enhanced " + item->name);
  }
  if (request.corrupted() && !offered->corrupted) {
    return std::unexpected("the game has no corrupted " + item->name);
  }

  // Change what the request names.
  auto quality = (*qualities)->Of(bits);
  if (request.has_enhanced()) {
    quality.enhanced = request.enhanced();
  }
  if (request.has_corrupted()) {
    quality.corrupted = request.corrupted();
  }
  return (*qualities)->With(bits, quality);
}

std::expected<void, std::string> Heroes::SetUpgrades(
    int32_t slot, const gameinterop::PawnObserver::Ability& ability, uint32_t bits) {
  auto items = services_.items();
  if (!items) {
    return std::unexpected(items.error());
  }
  const gameinterop::AbilityUpgrade upgrade{
      .subclass_id = ability.subclass_id,
      .slot = ability.slot,
      .upgrade_info =
          gameinterop::PackUpgradeInfo(gameinterop::UpgradeLowWord(ability.upgrade_info), bits),
  };
  return players_.Observer().ApplyAbilityUpgrades(slot, std::span(&upgrade, 1), (*items)->set_bits);
}

std::expected<void, std::string> Heroes::KeepItemQuality(
    const abilities::KeepItemQualityRequest& request) {
  // Stop keeping it.
  if (request.has_active() && !request.active()) {
    kept_.Forget(request.player());
    return {};
  }

  // Keeping needs the qualities, and the shop's purchases reported.
  if (auto qualities = services_.Qualities(); !qualities) {
    return std::unexpected(qualities.error());
  }
  if (auto purchases = services_.Purchases(); !purchases) {
    return purchases;
  }
  kept_.Hold(request.player());
  return {};
}

void Heroes::Buying(void* pawn) {
  // Note only what a hero whose items keep their quality holds.
  selling_.reset();
  if (kept_.Empty()) {
    return;
  }
  const auto handle = gameinterop::ReferenceHandleOf(pawn);
  const auto slot = handle ? players_.Observer().SlotOfPawn(*handle) : std::nullopt;
  if (!slot || !kept_.Contains(*slot)) {
    return;
  }
  if (auto held = players_.Observer().CurrentAbilitiesForSlot(*slot)) {
    selling_ = std::move(*held);
  }
}

void Heroes::Bought(void* pawn, void* item) {
  // Only a purchase that Buying noted, and that the shop made, can carry one.
  const auto before = std::exchange(selling_, std::nullopt);
  if (!before || item == nullptr) {
    return;
  }
  const auto handle = gameinterop::ReferenceHandleOf(pawn);
  const auto slot = handle ? players_.Observer().SlotOfPawn(*handle) : std::nullopt;
  const auto qualities = services_.Qualities();
  const auto definitions = services_.abilities();
  if (!slot || !qualities || !definitions) {
    return;
  }

  // Find the new item among what the hero holds now.
  const auto after = players_.Observer().CurrentAbilitiesForSlot(*slot);
  if (!after) {
    return;
  }
  const auto sold =
      gameinterop::ReferenceHandleOf(item).value_or(gameinterop::kInvalidEHandleIndex);
  const auto bought = std::ranges::find(*after, sold, &gameinterop::PawnObserver::Ability::handle);
  if (bought == after->end()) {
    return;
  }

  // Add its components' quality to its own.
  const auto carried = (*qualities)->Carried(*bought, *before, *after, **definitions);
  if (!carried) {
    services_.Report("an item lost its quality", carried.error());
    return;
  }
  const auto bits = gameinterop::UpgradeBits(bought->upgrade_info);
  const auto own = (*qualities)->Of(bits);
  const auto kept = (*qualities)
                        ->With(bits, {.enhanced = own.enhanced || carried->enhanced,
                                      .corrupted = own.corrupted || carried->corrupted});
  if (kept == bits) {
    return;
  }
  if (auto set = SetUpgrades(*slot, *bought, kept); !set) {
    services_.Report("an item lost its quality", set.error());
  }
}

}  // namespace modlock::wasm
