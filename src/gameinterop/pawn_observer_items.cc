#include <algorithm>
#include <cstring>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/native_memory.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "pawn_observer_internal.h"
#include "try.h"

namespace modlock::gameinterop {

std::expected<TeleportClientCamera, std::string> ResolveTeleportClientCamera(
    const ModuleImage& server) {
  // The first receiver is unused. The helper teleports its second argument,
  // then sends user message 321 with all three camera axes to that pawn's client.
  MODLOCK_TRY(address, ResolveSignature(server, "pawn.teleport-client-camera"));
  return reinterpret_cast<TeleportClientCamera>(*address);
}

std::expected<WarpOntoZipline, std::string> ResolveWarpOntoZipline(const ModuleImage& server) {
  MODLOCK_TRY(address, ResolveSignature(server, "ability.warp-onto-zipline"));
  return reinterpret_cast<WarpOntoZipline>(*address);
}

std::expected<PawnMotion, std::string> ResolvePawnMotion(const ModuleImage& server) {
  // Resolve the three setters, or fail at the first missing one.
  PawnMotion motion{};
  const SignatureCall signatures[] = {
      {"entity.set-abs-origin", &motion.set_origin},
      {"entity.set-abs-angles", &motion.set_angles},
      {"entity.set-abs-velocity", &motion.set_velocity},
  };
  MODLOCK_CHECK(ResolveSignatures(server, signatures));
  return motion;
}

std::expected<ItemFunctions, std::string> ItemFunctions::Resolve(const ModuleImage& server) {
  // Resolve the item add, remove and slot swap functions.
  ItemFunctions functions{};
  const SignatureCall signatures[] = {
      {"pawn.add-item", &functions.add},
      {"ability.remove-item", &functions.remove},
      {"ability.swap-item-slots", &functions.swap_slots},
  };
  MODLOCK_CHECK(ResolveSignatures(server, signatures));

  // Resolve the upgrade bits setter.
  MODLOCK_TRY(bits, ResolveSetUpgradeBits(server));
  functions.set_bits = *bits;
  return functions;
}

std::expected<ImbueFunctions, std::string> ImbueFunctions::Resolve(const ModuleImage& server,
                                                                   void* schema) {
  ImbueFunctions functions{};
  MODLOCK_TRY(effects, SchemaFieldOf(schema, "server.dll", "CitadelAbilityVData",
                                     "m_TargetAbilityEffectsToApply"));
  functions.effects = static_cast<uint32_t>(effects->offset);
  const SignatureCall signatures[] = {
      {"ability.accepts-imbue", &functions.accepts},
      {"item.imbue", &functions.imbue},
  };
  MODLOCK_CHECK(ResolveSignatures(server, signatures));
  return functions;
}

std::expected<TrainFunctions, std::string> TrainFunctions::Resolve(const ModuleImage& server) {
  TrainFunctions functions{};
  const SignatureCall signatures[] = {
      {"pawn.train-or-upgrade-ability", &functions.train_or_upgrade},
  };
  MODLOCK_CHECK(ResolveSignatures(server, signatures));
  return functions;
}

std::expected<BuyFunctions, std::string> BuyFunctions::Resolve(const ModuleImage& server) {
  BuyFunctions functions{};
  const SignatureCall signatures[] = {
      {"pawn.buy-item", &functions.buy},
  };
  MODLOCK_CHECK(ResolveSignatures(server, signatures));
  return functions;
}

std::expected<PawnObserver::Ability, std::string> PawnObserver::TrainAbility(
    int32_t slot, uint16_t target, const TrainFunctions& functions) {
  // Find the live ability the hero holds in the target slot.
  if (target > kLastSignatureSlot) {
    return std::unexpected("training targets an ability slot from 0 to 3");
  }
  if (!functions.train_or_upgrade) {
    return std::unexpected("the game's ability training is unavailable");
  }
  MODLOCK_TRY(here, Locate(slot));
  MODLOCK_TRY(before, AbilitiesOf(*here));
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
  MODLOCK_TRY(after, PinnedAbilities(slot, *here));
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
  MODLOCK_TRY(item, definitions.Find(subclass_id));
  MODLOCK_TRY(owned, CurrentAbilitiesForSlot(slot));
  const auto ability = std::ranges::find(*owned, target, &Ability::slot);
  if (ability == owned->end()) {
    return std::unexpected("the hero has no ability in that slot");
  }
  MODLOCK_TRY(accepting, definitions.Find(ability->subclass_id));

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
  MODLOCK_TRY(ability, ImbueTarget(slot, subclass_id, target, definitions, imbue));
  MODLOCK_TRY(granted, GrantItem(slot, subclass_id, definitions, functions));

  // Imbue the ability with the granted item.
  MODLOCK_CHECK(ImbueOwned(slot, granted->handle, ability->handle, imbue));
  return *granted;
}

std::expected<PawnObserver::Ability, std::string> PawnObserver::BuyItem(
    int32_t slot, uint32_t subclass_id, std::optional<uint16_t> target, uint8_t source,
    const AbilityDefinitions& definitions, const BuyFunctions& functions,
    const ImbueFunctions* imbue) {
  // Buy only an enabled item, and check an imbue before anything is spent.
  MODLOCK_TRY(definition, definitions.Find(subclass_id));
  if (definition->disabled || !definition->name.starts_with("upgrade_") || !functions.buy) {
    return std::unexpected("enabled native item and the shop's purchase required");
  }
  std::optional<Ability> ability;
  if (target) {
    if (imbue == nullptr) {
      return std::unexpected("the game's imbue is unavailable");
    }
    MODLOCK_TRY(accepting, ImbueTarget(slot, subclass_id, *target, definitions, *imbue));
    ability = *accepting;
  }

  // The shop sells the item under its own rules, charging the souls, or refuses.
  MODLOCK_TRY(here, Locate(slot));
  if (functions.buy(here->pawn, definition->name.c_str(), kShopBuyFlags, source) == nullptr) {
    return std::unexpected("the shop refused " + definition->name);
  }
  MODLOCK_TRY(after, PinnedAbilities(slot, *here));
  const auto bought = std::ranges::find(*after, subclass_id, &Ability::subclass_id);
  if (bought == after->end()) {
    return std::unexpected("the shop sold " + definition->name + " but the hero does not own it");
  }

  // Imbue the chosen ability with the bought item.
  if (ability) {
    MODLOCK_CHECK(ImbueOwned(slot, bought->handle, ability->handle, *imbue));
  }
  return *bought;
}

std::expected<PawnObserver::Ability, std::string> PawnObserver::GrantItem(
    int32_t slot, uint32_t subclass_id, const AbilityDefinitions& definitions,
    const ItemFunctions& functions) {
  // Grant only an enabled item the pawn does not own.
  MODLOCK_TRY(definition, definitions.Find(subclass_id));
  if (definition->disabled || !definition->name.starts_with("upgrade_") || !functions.add) {
    return std::unexpected("enabled native item and grant function required");
  }

  // Return the item when the located pawn already owns it.
  MODLOCK_TRY(here, Locate(slot));
  MODLOCK_TRY(before, AbilitiesOf(*here));
  const auto existing = std::ranges::find(*before, subclass_id, &Ability::subclass_id);
  if (existing != before->end()) {
    return *existing;
  }

  // The engine owns the returned pointer. Only the subsequent owned-ability
  // observation establishes the grant and its actual inventory slot.
  functions.add(here->pawn, definition->name.c_str(), 0, nullptr);
  MODLOCK_TRY(after, PinnedAbilities(slot, *here));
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

std::expected<void, std::string> PawnObserver::ReconcileItems(int32_t slot,
                                                              std::span<const ItemTarget> targets,
                                                              const AbilityDefinitions& definitions,
                                                              const ItemFunctions& functions) {
  // Check the functions and every target's definition and slot.
  if (!functions.add || !functions.remove || !functions.set_bits) {
    return std::unexpected("engine item functions are unavailable");
  }
  if (targets.size() > 64) {
    return std::unexpected("too many replay items");
  }
  MODLOCK_TRY(slots, SlotNumbers());
  std::vector<std::string> names;
  std::vector<uint16_t> active_slots;
  for (const auto& target : targets) {
    // Each item must be an enabled, unique upgrade with a valid slot.
    MODLOCK_TRY(definition, definitions.Find(target.subclass_id));
    if (definition->disabled || !definition->name.starts_with("upgrade_")) {
      return std::unexpected("replay item is not an enabled upgrade definition");
    }
    if (std::find(names.begin(), names.end(), definition->name) != names.end()) {
      return std::unexpected("duplicate replay item definition");
    }
    if (target.slot && *target.slot != slots->unbound) {
      if (!slots->IsActiveItem(*target.slot)) {
        return std::unexpected("invalid replay item slot");
      }
      if (!functions.swap_slots) {
        return std::unexpected("engine item slot swap is unavailable");
      }
      if (std::find(active_slots.begin(), active_slots.end(), *target.slot) != active_slots.end()) {
        return std::unexpected("duplicate replay active item slot");
      }
      active_slots.push_back(*target.slot);
    }
    names.push_back(std::move(definition->name));
  }

  // Read the located pawn's items.
  MODLOCK_TRY(here, Locate(slot));
  const auto read_items = [&]() -> std::expected<std::vector<Ability>, std::string> {
    // Keep the owned abilities that are items.
    MODLOCK_TRY(owned, PinnedAbilities(slot, *here));
    std::vector<Ability> items;
    for (const auto& ability : *owned) {
      MODLOCK_TRY(definition, definitions.Find(ability.subclass_id));
      if (definition->name.starts_with("upgrade_")) {
        items.push_back(ability);
      }
    }
    return items;
  };
  MODLOCK_TRY(items, read_items());

  // Remove each item no target keeps, and each whose low word differs.
  std::vector<uint32_t> kept;
  std::vector<Ability> removals;
  for (const auto& item : *items) {
    const auto target = std::find_if(targets.begin(), targets.end(), [&](const auto& t) {
      return t.subclass_id == item.subclass_id;
    });
    if (target == targets.end() ||
        std::find(kept.begin(), kept.end(), item.subclass_id) != kept.end()) {
      removals.push_back(item);
    } else if ((item.upgrade_info & 0xffff) != (target->upgrade_info & 0xffff)) {
      // Only a fresh grant sets the packed low word; replace the item.
      removals.push_back(item);
    } else {
      kept.push_back(item.subclass_id);
    }
  }
  for (const auto& removal : removals) {
    // Find the item again.
    MODLOCK_CHECK(items = read_items());
    const auto found = std::find_if(items->begin(), items->end(), [&](const auto& item) {
      return item.handle == removal.handle && item.subclass_id == removal.subclass_id;
    });
    if (found == items->end()) {
      return std::unexpected("item changed before removal");
    }
    auto* identity = IdentityOfHandle(here->entity_list, found->handle);
    if (!identity) {
      return std::unexpected("item expired before removal");
    }

    // Remove it and check that it left.
    functions.remove(static_cast<unsigned char*>(here->pawn) + ability_layout_->component,
                     InstanceOf(identity), 0);
    MODLOCK_CHECK(items = read_items());
    if (std::any_of(items->begin(), items->end(),
                    [&](const auto& item) { return item.handle == removal.handle; })) {
      return std::unexpected("engine item removal did not change the loadout");
    }
  }

  // Grant each missing target and apply its upgrades.
  for (size_t i = 0; i < targets.size(); ++i) {
    // Grant the item unless it is owned.
    MODLOCK_CHECK(items = read_items());
    const auto matches = [&](const auto& item) {
      return item.subclass_id == targets[i].subclass_id;
    };
    if (std::none_of(items->begin(), items->end(), matches)) {
      // The returned pointer is borrowed engine storage. Ownership readback,
      // rather than that pointer, determines whether the grant took effect.
      // The upgrade value's low word holds the initial upgrade bits and its
      // high dword the packed low word of m_nUpgradeInfo.
      const uint64_t upgrade =
          (uint64_t{targets[i].upgrade_info & 0xffffu} << 32) | (targets[i].upgrade_info >> 16);
      functions.add(here->pawn, names[i].c_str(), upgrade, nullptr);
      MODLOCK_CHECK(items = read_items());
    }

    // Then apply its upgrades.
    if (std::count_if(items->begin(), items->end(), matches) != 1) {
      return std::unexpected("engine item grant did not produce one owned item");
    }
    const auto& item = *std::find_if(items->begin(), items->end(), matches);
    const AbilityUpgrade upgrade{item.subclass_id, item.slot, targets[i].upgrade_info};
    MODLOCK_CHECK(ApplyAbilityUpgrades(slot, std::span(&upgrade, 1), functions.set_bits));
  }

  // Move each item to its target slot.
  for (const auto& target : targets) {
    // Find each slotted item.
    if (!target.slot) {
      continue;
    }
    MODLOCK_CHECK(items = read_items());
    const auto found = std::find_if(items->begin(), items->end(), [&](const auto& item) {
      return item.subclass_id == target.subclass_id;
    });
    if (found == items->end()) {
      return std::unexpected("item disappeared before slot restoration");
    }

    // Swap it into its slot unless it is there.
    if (found->slot == *target.slot) {
      continue;
    }
    if (!slots->IsActiveItem(found->slot) || *target.slot == slots->unbound) {
      return std::unexpected("item active/passive slot class differs from replay");
    }
    const auto handle = found->handle;
    functions.swap_slots(static_cast<unsigned char*>(here->pawn) + ability_layout_->component,
                         found->slot, *target.slot);

    // Check that the swap held.
    MODLOCK_CHECK(items = read_items());
    if (std::none_of(items->begin(), items->end(), [&](const auto& item) {
          return item.handle == handle && item.subclass_id == target.subclass_id &&
                 item.slot == *target.slot;
        })) {
      return std::unexpected("engine item slot swap did not persist");
    }
  }

  // Confirm the final loadout.
  MODLOCK_CHECK(items = read_items());
  if (items->size() != targets.size()) {
    return std::unexpected("restored item count differs");
  }
  for (const auto& target : targets) {
    if (std::count_if(items->begin(), items->end(), [&](const auto& item) {
          return item.subclass_id == target.subclass_id &&
                 item.upgrade_info == target.upgrade_info &&
                 (!target.slot || item.slot == *target.slot);
        }) != 1) {
      return std::unexpected("restored item identity or upgrade readback differs");
    }
  }
  return {};
}

}  // namespace modlock::gameinterop
