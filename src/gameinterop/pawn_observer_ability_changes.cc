#include <algorithm>
#include <cmath>
#include <cstring>
#include <span>

#include "live_memory.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "pawn_observer_internal.h"

namespace modlock::gameinterop {

namespace {

// UpgradeLowWordSetter resolves the engine setter for m_nUpgradeInfo's low
// word once; builds before game build 6711 have none.
using SetUpgradeLowWord = void (*)(void* ability, uint32_t value);

SetUpgradeLowWord UpgradeLowWordSetter() {
#if defined(_WIN32)
  static const SetUpgradeLowWord setter = []() -> SetUpgradeLowWord {
    const auto server = MappedModuleImage::ForModule(L"server.dll");
    if (!server) {
      return nullptr;
    }
    const auto address = ResolveSignature(*server, "ability.set-upgrade-low-word");
    return address ? reinterpret_cast<SetUpgradeLowWord>(*address) : nullptr;
  }();
  return setter;
#else
  return nullptr;
#endif
}

}  // namespace

std::expected<SetUpgradeBits, std::string> ResolveSetUpgradeBits(const ModuleImage& server) {
  auto address = ResolveSignature(server, "ability.set-upgrade-bits");
  if (!address) {
    return std::unexpected(address.error());
  }
  return reinterpret_cast<SetUpgradeBits>(*address);
}

std::expected<void, std::string> PawnObserver::ReconcileAbilities(
    int32_t slot, std::span<const AbilityUpgrade> targets, const AbilityDefinitions& definitions,
    CreateAbility create, SetUpgradeBits set_bits) {
  const auto slots = SlotNumbers();
  if (!slots) {
    return std::unexpected(slots.error());
  }

  // Each bound slot is unique; unbound abilities are distinct by definition.
  for (size_t i = 0; i < targets.size(); ++i) {
    const auto& target = targets[i];
    // Many triggered abilities may share the unbound slot.
    const bool repeated = std::ranges::any_of(targets.first(i), [&](const auto& previous) {
      return previous.slot == target.slot &&
             (target.slot != slots->unbound || previous.subclass_id == target.subclass_id);
    });
    if (target.slot > slots->unbound || slots->IsActiveItem(target.slot) || repeated) {
      return std::unexpected("invalid or duplicate replay ability slot");
    }
  }

  // Create each target the pawn lacks, then apply the upgrades.
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  for (const auto& target : targets) {
    // Skip an ability already owned in its slot.
    auto owned = PinnedAbilities(slot, *here);
    if (!owned) {
      return std::unexpected(owned.error());
    }
    const auto existing = std::ranges::find_if(*owned, [&](const auto& ability) {
      return ability.subclass_id == target.subclass_id && ability.slot == target.slot;
    });
    if (existing != owned->end()) {
      continue;
    }

    // Otherwise the slot must be free and the definition an enabled ability.
    if (target.slot != slots->unbound &&
        std::ranges::find(*owned, target.slot, &Ability::slot) != owned->end()) {
      return std::unexpected("replay ability slot contains another definition");
    }
    if (!create) {
      return std::unexpected("native ability creation unavailable");
    }
    const auto definition = definitions.Find(target.subclass_id);
    if (!definition) {
      return std::unexpected(definition.error());
    }
    if (definition->disabled || definition->name.starts_with("upgrade_")) {
      return std::unexpected("replay ability is not an enabled non-item definition");
    }

    // Create it and check that it landed.
    create(static_cast<unsigned char*>(here->pawn) + ability_layout_->component,
           definition->native_definition_pointer, target.slot, 0, true, nullptr);
    owned = PinnedAbilities(slot, *here);
    if (!owned) {
      return std::unexpected(owned.error());
    }
    if (std::ranges::count_if(*owned, [&](const Ability& ability) {
          return ability.slot == target.slot && ability.subclass_id == target.subclass_id;
        }) != 1) {
      return std::unexpected(
          "native ability creation did not publish the requested owner and slot");
    }
  }
  return ApplyAbilityUpgrades(slot, targets, set_bits);
}

std::expected<void, std::string> PawnObserver::ApplyAbilityUpgrades(
    int32_t slot, std::span<const AbilityUpgrade> upgrades, SetUpgradeBits set_bits) {
  // Each upgrade must match one owned ability, and a changed low word needs its setter.
  if (!set_bits) {
    return std::unexpected("engine upgrade setter is unavailable");
  }
  const auto set_low_word = UpgradeLowWordSetter();
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  auto owned = AbilitiesOf(*here);
  if (!owned) {
    return std::unexpected(owned.error());
  }
  std::vector<uint32_t> handles;
  for (const auto& target : upgrades) {
    // Each upgrade matches one owned ability, once.
    const auto matches = [&](const Ability& ability) {
      return ability.subclass_id == target.subclass_id && ability.slot == target.slot;
    };
    if (std::count_if(owned->begin(), owned->end(), matches) != 1) {
      return std::unexpected("upgrade target does not uniquely match an owned ability");
    }
    const auto& ability = *std::find_if(owned->begin(), owned->end(), matches);
    if ((ability.upgrade_info & 0xffff) != (target.upgrade_info & 0xffff) && !set_low_word) {
      return std::unexpected("upgrade packed low word differs; setter cannot restore it");
    }
    if (std::find(handles.begin(), handles.end(), ability.handle) != handles.end()) {
      return std::unexpected("duplicate ability upgrade target");
    }
    handles.push_back(ability.handle);
  }

  // Apply each upgrade.
  for (size_t i = 0; i < upgrades.size(); ++i) {
    // A setter can update other abilities. Revalidate ownership after every
    // engine call, without retaining any borrowed entity pointer across it.
    owned = PinnedAbilities(slot, *here);
    if (!owned) {
      return std::unexpected(owned.error());
    }
    const auto& target = upgrades[i];
    const auto found = std::find_if(owned->begin(), owned->end(), [&](const Ability& ability) {
      return ability.handle == handles[i] && ability.subclass_id == target.subclass_id &&
             ability.slot == target.slot;
    });
    if (found == owned->end()) {
      return std::unexpected("upgrade target changed during apply");
    }
    if (found->upgrade_info == target.upgrade_info) {
      continue;
    }

    // Set the low word if it differs, then the bits.
    auto* identity = IdentityOfHandle(here->entity_list, found->handle);
    if (!identity) {
      return std::unexpected("upgrade target expired during apply");
    }
    if ((found->upgrade_info & 0xffff) != (target.upgrade_info & 0xffff)) {
      if (!set_low_word) {
        return std::unexpected("upgrade target changed during apply");
      }
      set_low_word(InstanceOf(identity), target.upgrade_info & 0xffff);
    }
    set_bits(InstanceOf(identity), target.upgrade_info >> 16);
  }

  // Include the final setter in the ownership check before returning success.
  owned = PinnedAbilities(slot, *here);
  if (!owned) {
    return std::unexpected(owned.error());
  }
  return {};
}

std::expected<void, std::string> PawnObserver::ApplyAbilityTimers(
    int32_t slot, std::span<const Ability> targets) {
  // Match targets by identity and by timers.
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  auto owned = AbilitiesOf(*here);
  if (!owned) {
    return std::unexpected(owned.error());
  }
  const auto matches = [](const Ability& actual, const Ability& target) {
    return actual.handle == target.handle && actual.subclass_id == target.subclass_id &&
           actual.slot == target.slot;
  };
  const auto timers_match = [](const Ability& actual, const Ability& target) {
    return actual.charges == target.charges && actual.cooldown_start == target.cooldown_start &&
           actual.cooldown_end == target.cooldown_end &&
           actual.charge_recharge_start == target.charge_recharge_start &&
           actual.charge_recharge_end == target.charge_recharge_end;
  };

  // Check every target before writing any.
  std::vector<uint32_t> handles;
  for (const auto& target : targets) {
    // Each target must be valid, unique, owned and replicable.
    if (target.charges < 0 || !std::isfinite(target.cooldown_start) ||
        !std::isfinite(target.cooldown_end) || !std::isfinite(target.charge_recharge_start) ||
        !std::isfinite(target.charge_recharge_end)) {
      return std::unexpected("invalid ability timer target");
    }
    if (std::find(handles.begin(), handles.end(), target.handle) != handles.end()) {
      return std::unexpected("duplicate ability timer target");
    }
    handles.push_back(target.handle);
    if (std::none_of(owned->begin(), owned->end(),
                     [&](const auto& a) { return matches(a, target); })) {
      return std::unexpected("timer target does not match an owned ability");
    }
    auto* identity = IdentityOfHandle(here->entity_list, target.handle);
    if (!CanNotifyEntityStateChanged(InstanceOf(identity))) {
      return std::unexpected("ability replication notification is unavailable");
    }
  }

  // Write each target's timers and read them back.
  for (const auto& target : targets) {
    // Skip a target whose timers already match.
    owned = PinnedAbilities(slot, *here);
    if (!owned) {
      return std::unexpected(owned.error());
    }
    const auto found = std::find_if(owned->begin(), owned->end(),
                                    [&](const auto& a) { return matches(a, target); });
    if (found == owned->end()) {
      return std::unexpected("ability identity changed during timer restoration");
    }
    if (timers_match(*found, target)) {
      continue;
    }

    // Find the ability's entity.
    auto* identity = IdentityOfHandle(here->entity_list, target.handle);
    auto* entity = static_cast<unsigned char*>(InstanceOf(identity));
    const auto& layout = *ability_layout_;

    // Write its charges and timers and replicate them.
    std::memcpy(entity + layout.charges, &target.charges, sizeof(target.charges));
    std::memcpy(entity + layout.cooldown_start, &target.cooldown_start,
                sizeof(target.cooldown_start));
    std::memcpy(entity + layout.cooldown_end, &target.cooldown_end, sizeof(target.cooldown_end));
    std::memcpy(entity + layout.charge_recharge_start, &target.charge_recharge_start,
                sizeof(target.charge_recharge_start));
    std::memcpy(entity + layout.charge_recharge_end, &target.charge_recharge_end,
                sizeof(target.charge_recharge_end));
    if (!NotifyEntityStateChanged(entity)) {
      return std::unexpected("ability replication notification is unavailable");
    }

    // Read them back.
    owned = PinnedAbilities(slot, *here);
    if (!owned) {
      return std::unexpected(owned.error());
    }
    const auto verified = std::find_if(owned->begin(), owned->end(),
                                       [&](const auto& a) { return matches(a, target); });
    if (verified == owned->end() || !timers_match(*verified, target)) {
      return std::unexpected("ability timer readback differs");
    }
  }

  // Confirm the batch held after the last write.
  for (const auto& target : targets) {
    if (std::none_of(owned->begin(), owned->end(), [&](const auto& actual) {
          return matches(actual, target) && timers_match(actual, target);
        })) {
      return std::unexpected("ability timers changed during batch restoration");
    }
  }
  return {};
}

std::expected<std::vector<PawnObserver::Ability>, std::string> PawnObserver::FreshAbilityTargets(
    int32_t slot) {
  // Read the owned abilities and the charge reader.
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  auto targets = AbilitiesOf(*here);
  if (!targets) {
    return std::unexpected(targets.error());
  }
  if (!seams_.max_charges) {
    return std::unexpected("native ability charge reader unavailable");
  }

  // Each fresh ability has full charges and no cooldown.
  for (auto& target : *targets) {
    // Check that the ability is still owned.
    auto current = PinnedAbilities(slot, *here);
    if (!current) {
      return std::unexpected(current.error());
    }
    const auto matches = [&](const Ability& value) {
      return value.handle == target.handle && value.subclass_id == target.subclass_id &&
             value.slot == target.slot;
    };
    if (std::none_of(current->begin(), current->end(), matches)) {
      return std::unexpected("ability changed before reading its charge maximum");
    }

    // Read its charge maximum and check ownership again.
    auto* identity = IdentityOfHandle(here->entity_list, target.handle);
    auto maximum = seams_.max_charges(InstanceOf(identity));
    if (!maximum) {
      return std::unexpected(maximum.error());
    }
    current = PinnedAbilities(slot, *here);
    if (!current || std::none_of(current->begin(), current->end(), matches)) {
      return std::unexpected("ability ownership changed while reading its charge maximum");
    }

    // Restore full charges and clear the timers.
    if (*maximum < 0) {
      return std::unexpected("native ability charge maximum is negative");
    }
    target.charges = *maximum;
    target.cooldown_start = target.cooldown_end = 0;
    target.charge_recharge_start = target.charge_recharge_end = 0;
  }
  return targets;
}

}  // namespace modlock::gameinterop
