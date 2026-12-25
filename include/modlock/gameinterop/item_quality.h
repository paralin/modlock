#pragma once

#include <cstddef>
#include <cstdint>
#include <expected>
#include <span>
#include <string>

#include "modlock/export.h"
#include "modlock/gameinterop/ability_definitions.h"
#include "modlock/gameinterop/pawn_observer.h"

namespace modlock::gameinterop {

// ItemQuality is which of the game's better versions of an item one is. They
// are independent: an item that is both has the bonuses of both, and a
// standard item is neither.
struct ItemQuality {
  bool enhanced = false;
  bool corrupted = false;

  bool operator==(const ItemQuality&) const = default;
};

// ItemQualities reads and composes the qualities the game keeps among an
// item's upgrade bits. The bits' values and the item data come from the game's
// schema by name, so a game update that moves them needs no change here. The
// item definitions it takes are the current engine registry's.
class MODLOCK_API ItemQualities {
 public:
  static std::expected<ItemQualities, std::string> Resolve(void* schema);

  // Of returns the quality an item with these upgrade bits has.
  ItemQuality Of(uint32_t bits) const;

  // With returns bits with their quality replaced and every other bit kept.
  uint32_t With(uint32_t bits, ItemQuality quality) const;

  // Offered returns the qualities the game has a version of item for. For
  // corrupted it follows the game's own check of what a player may corrupt.
  std::expected<ItemQuality, std::string> Offered(const AbilityDefinitions::Definition& item) const;

  // Carried returns the quality that item, which a hero has just bought, takes
  // from the components it was built from, as far as the game offers it.
  // before and after are the hero's abilities on either side of the purchase.
  // An item the shop sold only to make room is not a component.
  std::expected<ItemQuality, std::string> Carried(const PawnObserver::Ability& item,
                                                  std::span<const PawnObserver::Ability> before,
                                                  std::span<const PawnObserver::Ability> after,
                                                  const AbilityDefinitions& definitions) const;

 private:
  uint32_t enhanced_ = 0;
  uint32_t corrupted_ = 0;
  uint32_t no_tier_ = 0;
  // The rest are offsets in an item's definition: of the lists of what each
  // version adds, of the tier the Broker sells a Christmas item in, which is
  // no_tier_ for any other item, and of the items it is built from.
  size_t upgrades_ = 0;
  size_t corrupted_upgrades_ = 0;
  size_t corrupted_modifiers_ = 0;
  size_t christmas_tier_ = 0;
  size_t components_ = 0;
};

}  // namespace modlock::gameinterop
