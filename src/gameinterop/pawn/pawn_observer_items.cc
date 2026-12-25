#include <algorithm>
#include <span>
#include <string>
#include <utility>
#include <vector>

#include "gameinterop/entities/entity_list.h"
#include "gameinterop/pawn/pawn_observer_internal.h"
#include "modlock/gameinterop/native_memory.h"
#include "modlock/gameinterop/pawn_observer.h"

namespace modlock::gameinterop {

namespace {

// kMaxItems bounds the items one restore may ask for.
constexpr size_t kMaxItems = 64;

// CheckItems returns the definition name of every target's item. Each must be
// an enabled item, asked for once, with an active slot of its own or none.
std::expected<std::vector<std::string>, std::string> CheckItems(
    std::span<const ItemTarget> targets, const AbilityDefinitions& definitions,
    const AbilitySlotNumbers& slots, bool can_swap) {
  std::vector<std::string> names;
  std::vector<uint16_t> active;
  for (const auto& target : targets) {
    // Check the item.
    auto definition = definitions.Find(target.subclass_id);
    if (!definition) {
      return std::unexpected(definition.error());
    }
    if (definition->disabled || !definition->IsItem()) {
      return std::unexpected("replay item is not an enabled upgrade definition");
    }
    if (std::ranges::contains(names, definition->name)) {
      return std::unexpected("duplicate replay item definition");
    }
    names.push_back(std::move(definition->name));

    // Check its slot.
    if (!target.slot || *target.slot == slots.unbound) {
      continue;
    }
    if (!slots.IsActiveItem(*target.slot)) {
      return std::unexpected("invalid replay item slot");
    }
    if (!can_swap) {
      return std::unexpected("engine item slot swap is unavailable");
    }
    if (std::ranges::contains(active, *target.slot)) {
      return std::unexpected("duplicate replay active item slot");
    }
    active.push_back(*target.slot);
  }
  return names;
}

// Replaced returns the items to remove: each that no target names, each copy
// after the first, and each whose upgrade low word differs from its target's,
// which only a fresh grant sets.
std::vector<PawnObserver::Ability> Replaced(std::span<const PawnObserver::Ability> items,
                                            std::span<const ItemTarget> targets) {
  std::vector<uint32_t> kept;
  std::vector<PawnObserver::Ability> replaced;
  for (const auto& item : items) {
    const auto target = std::ranges::find(targets, item.subclass_id, &ItemTarget::subclass_id);
    if (target != targets.end() && !std::ranges::contains(kept, item.subclass_id) &&
        UpgradeLowWord(item.upgrade_info) == UpgradeLowWord(target->upgrade_info)) {
      kept.push_back(item.subclass_id);
    } else {
      replaced.push_back(item);
    }
  }
  return replaced;
}

}  // namespace

std::expected<PawnObserver::Ability, std::string> PawnObserver::TrainAbility(
    int32_t slot, uint16_t target, const TrainFunctions& functions) {
  // Find the live ability the hero holds in the target slot.
  if (target > kLastSignatureSlot) {
    return std::unexpected("training targets an ability slot from 0 to 3");
  }
  if (!functions.train_or_upgrade) {
    return std::unexpected("the game's ability training is unavailable");
  }
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  const auto before = AbilitiesOf(*here);
  if (!before) {
    return std::unexpected(before.error());
  }
  const auto ability = std::ranges::find(*before, target, &Ability::slot);
  if (ability == before->end()) {
    return std::unexpected("the hero has no ability in that slot");
  }
  void* entity = InstanceOf(IdentityOfHandle(here->entity_list, ability->handle));
  if (entity == nullptr) {
    return std::unexpected("the ability is no longer live");
  }

  // The game trains or upgrades it, or refuses and changes nothing.
  functions.train_or_upgrade(here->pawn, entity);
  const auto after = PinnedAbilities(slot, *here);
  if (!after) {
    return std::unexpected(after.error());
  }
  const auto trained = std::ranges::find(*after, ability->handle, &Ability::handle);
  if (trained == after->end()) {
    return std::unexpected("the ability left the hero while training");
  }
  if (trained->upgrade_info == ability->upgrade_info) {
    return std::unexpected(
        "the game refused: no unlock or ability points to spend, learning prevented, or no tier "
        "left");
  }
  return *trained;
}

std::expected<PawnObserver::Ability, std::string> PawnObserver::ImbueTarget(
    int32_t slot, uint32_t subclass_id, uint16_t target, const AbilityDefinitions& definitions,
    const ImbueFunctions& imbue) {
  // Find the item and the ability in the target slot.
  if (target > kLastSignatureSlot) {
    return std::unexpected("an imbue targets an ability slot from 0 to 3");
  }
  const auto item = definitions.Find(subclass_id);
  if (!item) {
    return std::unexpected(item.error());
  }
  const auto owned = CurrentAbilitiesForSlot(slot);
  if (!owned) {
    return std::unexpected(owned.error());
  }
  const auto ability = std::ranges::find(*owned, target, &Ability::slot);
  if (ability == owned->end()) {
    return std::unexpected("the hero has no ability in that slot");
  }
  const auto accepting = definitions.Find(ability->subclass_id);
  if (!accepting) {
    return std::unexpected(accepting.error());
  }

  // The item must imbue, and the ability accept it.
  uint32_t effects = 0;
  if (!ReadNative(static_cast<unsigned char*>(item->native_definition_pointer) + imbue.effects,
                  &effects, sizeof(effects)) ||
      effects == 0) {
    return std::unexpected(item->name + " does not imbue an ability");
  }
  if (!imbue.accepts(accepting->native_definition_pointer, item->native_definition_pointer)) {
    return std::unexpected(item->name + " cannot imbue " + accepting->name);
  }
  return *ability;
}

std::expected<void, std::string> PawnObserver::ImbueOwned(int32_t slot, uint32_t item,
                                                          uint32_t ability,
                                                          const ImbueFunctions& imbue) {
  void* item_entity = AbilityInstance(slot, item);
  void* ability_entity = AbilityInstance(slot, ability);
  if (item_entity == nullptr || ability_entity == nullptr) {
    return std::unexpected("the item or the ability is no longer live");
  }
  imbue.imbue(item_entity, ability_entity);
  return {};
}

std::expected<PawnObserver::Ability, std::string> PawnObserver::GrantImbuingItem(
    int32_t slot, uint32_t subclass_id, uint16_t target, const AbilityDefinitions& definitions,
    const ItemFunctions& functions, const ImbueFunctions& imbue) {
  // The ability must accept the item before the hero gets it.
  const auto ability = ImbueTarget(slot, subclass_id, target, definitions, imbue);
  if (!ability) {
    return std::unexpected(ability.error());
  }
  auto granted = GrantItem(slot, subclass_id, definitions, functions);
  if (!granted) {
    return std::unexpected(granted.error());
  }

  // Imbue the ability with the granted item.
  if (auto imbued = ImbueOwned(slot, granted->handle, ability->handle, imbue); !imbued) {
    return std::unexpected(imbued.error());
  }
  return *granted;
}

std::expected<PawnObserver::Ability, std::string> PawnObserver::BuyItem(
    int32_t slot, uint32_t subclass_id, std::optional<uint16_t> target, uint8_t source,
    const AbilityDefinitions& definitions, const BuyFunctions& functions,
    const ImbueFunctions* imbue) {
  // Buy only an enabled item, and check an imbue before anything is spent.
  const auto definition = definitions.Find(subclass_id);
  if (!definition) {
    return std::unexpected(definition.error());
  }
  if (definition->disabled || !definition->IsItem() || !functions.buy) {
    return std::unexpected("enabled native item and the shop's purchase required");
  }
  std::optional<Ability> ability;
  if (target) {
    if (imbue == nullptr) {
      return std::unexpected("the game's imbue is unavailable");
    }
    auto accepting = ImbueTarget(slot, subclass_id, *target, definitions, *imbue);
    if (!accepting) {
      return std::unexpected(accepting.error());
    }
    ability = *accepting;
  }

  // The shop sells the item under its own rules, charging the souls, or refuses.
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  if (functions.buy(here->pawn, definition->name.c_str(), kShopBuyFlags, source) == nullptr) {
    return std::unexpected("the shop refused " + definition->name);
  }
  const auto after = PinnedAbilities(slot, *here);
  if (!after) {
    return std::unexpected(after.error());
  }
  const auto bought = std::ranges::find(*after, subclass_id, &Ability::subclass_id);
  if (bought == after->end()) {
    return std::unexpected("the shop sold " + definition->name + " but the hero does not own it");
  }

  // Imbue the chosen ability with the bought item.
  if (ability) {
    if (auto imbued = ImbueOwned(slot, bought->handle, ability->handle, *imbue); !imbued) {
      return std::unexpected(imbued.error());
    }
  }
  return *bought;
}

std::expected<PawnObserver::Ability, std::string> PawnObserver::GrantItem(
    int32_t slot, uint32_t subclass_id, const AbilityDefinitions& definitions,
    const ItemFunctions& functions) {
  // Grant only an enabled item the pawn does not own.
  const auto definition = definitions.Find(subclass_id);
  if (!definition) {
    return std::unexpected(definition.error());
  }
  if (definition->disabled || !definition->IsItem() || !functions.add) {
    return std::unexpected("enabled native item and grant function required");
  }

  // Return the item when the located pawn already owns it.
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  const auto before = AbilitiesOf(*here);
  if (!before) {
    return std::unexpected(before.error());
  }
  const auto existing = std::ranges::find(*before, subclass_id, &Ability::subclass_id);
  if (existing != before->end()) {
    return *existing;
  }

  // The engine owns the returned pointer. Only the subsequent owned-ability
  // observation establishes the grant and its actual inventory slot.
  functions.add(here->pawn, definition->name.c_str(), 0, nullptr);
  const auto after = PinnedAbilities(slot, *here);
  if (!after) {
    return std::unexpected(after.error());
  }
  for (const auto& previous : *before) {
    const auto retained = std::ranges::find(*after, previous.handle, &Ability::handle);
    if (retained == after->end() || retained->subclass_id != previous.subclass_id ||
        retained->slot != previous.slot) {
      return std::unexpected("native grant changed an existing ability or item slot");
    }
  }
  const auto granted = std::ranges::find(*after, subclass_id, &Ability::subclass_id);
  if (granted == after->end() || after->size() != before->size() + 1) {
    return std::unexpected("native grant did not produce one owned item");
  }
  return *granted;
}

class PawnObserver::ItemChange {
 public:
  ItemChange(HeldPawn pawn, const AbilityDefinitions& definitions, const ItemFunctions& functions)
      : pawn_(pawn), definitions_(definitions), functions_(functions) {}

  // Items reads the items the pawn owns now, without its other abilities.
  std::expected<std::vector<Ability>, std::string> Items() const;

  // Remove takes item from the pawn.
  std::expected<void, std::string> Remove(const Ability& item);

  // Grant gives the pawn target's item, whose name is name, unless it has it,
  // and returns the item.
  std::expected<Ability, std::string> Grant(const ItemTarget& target, const std::string& name);

  // Place moves target's item to its slot, when target has one.
  std::expected<void, std::string> Place(const ItemTarget& target);

  // Confirm checks that the pawn owns the targets and nothing else.
  std::expected<void, std::string> Confirm(std::span<const ItemTarget> targets) const;

 private:
  HeldPawn pawn_;
  const AbilityDefinitions& definitions_;
  const ItemFunctions& functions_;
};

std::expected<std::vector<PawnObserver::Ability>, std::string> PawnObserver::ItemChange::Items()
    const {
  auto owned = pawn_.Abilities();
  if (!owned) {
    return owned;
  }
  std::vector<Ability> items;
  for (const auto& ability : *owned) {
    const auto definition = definitions_.Find(ability.subclass_id);
    if (!definition) {
      return std::unexpected(definition.error());
    }
    if (definition->IsItem()) {
      items.push_back(ability);
    }
  }
  return items;
}

std::expected<void, std::string> PawnObserver::ItemChange::Remove(const Ability& item) {
  // Find the item again.
  auto items = Items();
  if (!items) {
    return std::unexpected(items.error());
  }
  const auto found = std::ranges::find(*items, item.handle, &Ability::handle);
  if (found == items->end() || found->subclass_id != item.subclass_id) {
    return std::unexpected("item changed before removal");
  }
  void* entity = pawn_.Entity(item.handle);
  if (!entity) {
    return std::unexpected("item expired before removal");
  }

  // Remove it and check that it left.
  functions_.remove(pawn_.Component(), entity, 0);
  items = Items();
  if (!items) {
    return std::unexpected(items.error());
  }
  if (std::ranges::contains(*items, item.handle, &Ability::handle)) {
    return std::unexpected("engine item removal did not change the loadout");
  }
  return {};
}

std::expected<PawnObserver::Ability, std::string> PawnObserver::ItemChange::Grant(
    const ItemTarget& target, const std::string& name) {
  // Grant the item unless it is owned.
  auto items = Items();
  if (!items) {
    return std::unexpected(items.error());
  }
  if (!std::ranges::contains(*items, target.subclass_id, &Ability::subclass_id)) {
    // The returned pointer is borrowed engine storage. Ownership readback,
    // rather than that pointer, determines whether the grant took effect.
    // The upgrade value's low word holds the initial upgrade bits and its
    // high dword the packed low word of m_nUpgradeInfo.
    const uint64_t upgrade =
        uint64_t{UpgradeLowWord(target.upgrade_info)} << 32 | UpgradeBits(target.upgrade_info);
    functions_.add(pawn_.Pawn(), name.c_str(), upgrade, nullptr);
    items = Items();
    if (!items) {
      return std::unexpected(items.error());
    }
  }
  if (std::ranges::count(*items, target.subclass_id, &Ability::subclass_id) != 1) {
    return std::unexpected("engine item grant did not produce one owned item");
  }
  return *std::ranges::find(*items, target.subclass_id, &Ability::subclass_id);
}

std::expected<void, std::string> PawnObserver::ItemChange::Place(const ItemTarget& target) {
  // Leave an item that has no slot to take or is there already.
  if (!target.slot) {
    return {};
  }
  auto items = Items();
  if (!items) {
    return std::unexpected(items.error());
  }
  const auto found = std::ranges::find(*items, target.subclass_id, &Ability::subclass_id);
  if (found == items->end()) {
    return std::unexpected("item disappeared before slot restoration");
  }
  if (found->slot == *target.slot) {
    return {};
  }

  // Swap it into its slot and check that the swap held.
  const auto& slots = pawn_.Layout().slots;
  if (!slots.IsActiveItem(found->slot) || *target.slot == slots.unbound) {
    return std::unexpected("item active/passive slot class differs from replay");
  }
  const auto handle = found->handle;
  functions_.swap_slots(pawn_.Component(), found->slot, *target.slot);
  items = Items();
  if (!items) {
    return std::unexpected(items.error());
  }
  if (std::ranges::none_of(*items, [&](const auto& item) {
        return item.handle == handle && item.subclass_id == target.subclass_id &&
               item.slot == *target.slot;
      })) {
    return std::unexpected("engine item slot swap did not persist");
  }
  return {};
}

std::expected<void, std::string> PawnObserver::ItemChange::Confirm(
    std::span<const ItemTarget> targets) const {
  const auto items = Items();
  if (!items) {
    return std::unexpected(items.error());
  }
  if (items->size() != targets.size()) {
    return std::unexpected("restored item count differs");
  }
  for (const auto& target : targets) {
    if (std::ranges::count_if(*items, [&](const auto& item) {
          return item.subclass_id == target.subclass_id &&
                 item.upgrade_info == target.upgrade_info &&
                 (!target.slot || item.slot == *target.slot);
        }) != 1) {
      return std::unexpected("restored item identity or upgrade readback differs");
    }
  }
  return {};
}

std::expected<void, std::string> PawnObserver::ReconcileItems(int32_t slot,
                                                              std::span<const ItemTarget> targets,
                                                              const AbilityDefinitions& definitions,
                                                              const ItemFunctions& functions) {
  // Check the functions and every target.
  if (!functions.add || !functions.remove || !functions.set_bits) {
    return std::unexpected("engine item functions are unavailable");
  }
  if (targets.size() > kMaxItems) {
    return std::unexpected("too many replay items");
  }
  const auto slots = SlotNumbers();
  if (!slots) {
    return std::unexpected(slots.error());
  }
  const auto names = CheckItems(targets, definitions, *slots, functions.swap_slots != nullptr);
  if (!names) {
    return std::unexpected(names.error());
  }

  // Remove each item no target keeps.
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  ItemChange change(HeldPawn(*this, slot, *here), definitions, functions);
  const auto items = change.Items();
  if (!items) {
    return std::unexpected(items.error());
  }
  for (const auto& item : Replaced(*items, targets)) {
    if (auto removed = change.Remove(item); !removed) {
      return removed;
    }
  }

  // Grant each missing target and apply its upgrades.
  for (size_t i = 0; i < targets.size(); ++i) {
    const auto item = change.Grant(targets[i], (*names)[i]);
    if (!item) {
      return std::unexpected(item.error());
    }
    const AbilityUpgrade upgrade{item->subclass_id, item->slot, targets[i].upgrade_info};
    if (auto applied = ApplyAbilityUpgrades(slot, std::span(&upgrade, 1), functions.set_bits);
        !applied) {
      return applied;
    }
  }

  // Move each item to its target slot, once every item is there.
  for (const auto& target : targets) {
    if (auto placed = change.Place(target); !placed) {
      return placed;
    }
  }
  return change.Confirm(targets);
}

}  // namespace modlock::gameinterop
