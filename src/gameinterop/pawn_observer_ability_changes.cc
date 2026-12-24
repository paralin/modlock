#include <algorithm>
#include <span>
#include <vector>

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

// FindSame returns the ability in owned that target reads, still in its slot,
// or null.
const PawnObserver::Ability* FindSame(std::span<const PawnObserver::Ability> owned,
                                      const PawnObserver::Ability& target) {
  const auto found = std::ranges::find_if(owned, [&](const auto& ability) {
    return ability.handle == target.handle && ability.subclass_id == target.subclass_id &&
           ability.slot == target.slot;
  });
  return found == owned.end() ? nullptr : &*found;
}

// SameTimers reports whether two abilities hold the same charges and timers.
bool SameTimers(const PawnObserver::Ability& a, const PawnObserver::Ability& b) {
  return a.charges == b.charges && a.cooldown_start == b.cooldown_start &&
         a.cooldown_end == b.cooldown_end && a.charge_recharge_start == b.charge_recharge_start &&
         a.charge_recharge_end == b.charge_recharge_end;
}

// MatchUpgrades returns the handle of the one owned ability each upgrade
// names. It fails for an upgrade that names none, several or one named
// before, or whose low word differs on a build that cannot set it.
std::expected<std::vector<uint32_t>, std::string> MatchUpgrades(
    std::span<const AbilityUpgrade> upgrades, std::span<const PawnObserver::Ability> owned) {
  std::vector<uint32_t> handles;
  for (const auto& target : upgrades) {
    const auto matches = [&target](const PawnObserver::Ability& ability) {
      return ability.subclass_id == target.subclass_id && ability.slot == target.slot;
    };
    if (std::ranges::count_if(owned, matches) != 1) {
      return std::unexpected("upgrade target does not uniquely match an owned ability");
    }
    const auto& ability = *std::ranges::find_if(owned, matches);
    if (UpgradeLowWord(ability.upgrade_info) != UpgradeLowWord(target.upgrade_info) &&
        !UpgradeLowWordSetter()) {
      return std::unexpected("upgrade packed low word differs; setter cannot restore it");
    }
    if (std::ranges::contains(handles, ability.handle)) {
      return std::unexpected("duplicate ability upgrade target");
    }
    handles.push_back(ability.handle);
  }
  return handles;
}

}  // namespace

std::expected<SetUpgradeBits, std::string> ResolveSetUpgradeBits(const ModuleImage& server) {
  auto address = ResolveSignature(server, "ability.set-upgrade-bits");
  if (!address) {
    return std::unexpected(address.error());
  }
  return reinterpret_cast<SetUpgradeBits>(*address);
}

class PawnObserver::AbilityChange {
 public:
  explicit AbilityChange(HeldPawn pawn) : pawn_(pawn) {}

  // Create gives the pawn target's ability in target's slot unless it has it.
  std::expected<void, std::string> Create(const AbilityUpgrade& target,
                                          const AbilityDefinitions& definitions,
                                          const CreateAbility& create);

  // Upgrade gives the ability with handle, which target names, the upgrades
  // target holds.
  std::expected<void, std::string> Upgrade(uint32_t handle, const AbilityUpgrade& target,
                                           SetUpgradeBits set_bits);

  // CheckTimers checks every target against the owned abilities.
  std::expected<void, std::string> CheckTimers(std::span<const Ability> targets,
                                               std::span<const Ability> owned) const;

  // SetTimers gives an ability the charges and timers of target and returns
  // the pawn's abilities as last read.
  std::expected<std::vector<Ability>, std::string> SetTimers(const Ability& target);

 private:
  HeldPawn pawn_;
};

std::expected<void, std::string> PawnObserver::AbilityChange::Create(
    const AbilityUpgrade& target, const AbilityDefinitions& definitions,
    const CreateAbility& create) {
  // Skip an ability already owned in its slot.
  const auto matches = [&target](const Ability& ability) {
    return ability.subclass_id == target.subclass_id && ability.slot == target.slot;
  };
  auto owned = pawn_.Abilities();
  if (!owned) {
    return std::unexpected(owned.error());
  }
  if (std::ranges::any_of(*owned, matches)) {
    return {};
  }

  // Otherwise the slot must be free and the definition an enabled ability.
  if (target.slot != pawn_.Layout().slots.unbound &&
      std::ranges::contains(*owned, target.slot, &Ability::slot)) {
    return std::unexpected("replay ability slot contains another definition");
  }
  if (!create) {
    return std::unexpected("native ability creation unavailable");
  }
  const auto definition = definitions.Find(target.subclass_id);
  if (!definition) {
    return std::unexpected(definition.error());
  }
  if (definition->disabled || definition->IsItem()) {
    return std::unexpected("replay ability is not an enabled non-item definition");
  }

  // Create it and check that it landed.
  create(pawn_.Component(), definition->native_definition_pointer, target.slot, 0, true, nullptr);
  owned = pawn_.Abilities();
  if (!owned) {
    return std::unexpected(owned.error());
  }
  if (std::ranges::count_if(*owned, matches) != 1) {
    return std::unexpected("native ability creation did not publish the requested owner and slot");
  }
  return {};
}

std::expected<void, std::string> PawnObserver::AbilityChange::Upgrade(uint32_t handle,
                                                                      const AbilityUpgrade& target,
                                                                      SetUpgradeBits set_bits) {
  // A setter can update other abilities, so find this one again.
  const auto owned = pawn_.Abilities();
  if (!owned) {
    return std::unexpected(owned.error());
  }
  const auto found = std::ranges::find_if(*owned, [&](const Ability& ability) {
    return ability.handle == handle && ability.subclass_id == target.subclass_id &&
           ability.slot == target.slot;
  });
  if (found == owned->end()) {
    return std::unexpected("upgrade target changed during apply");
  }
  if (found->upgrade_info == target.upgrade_info) {
    return {};
  }

  // Set the low word if it differs, then the bits.
  if (UpgradeLowWord(found->upgrade_info) != UpgradeLowWord(target.upgrade_info)) {
    const auto set_low_word = UpgradeLowWordSetter();
    if (!set_low_word) {
      return std::unexpected("upgrade target changed during apply");
    }
    void* entity = pawn_.Entity(handle);
    if (!entity) {
      return std::unexpected("upgrade target expired during apply");
    }
    set_low_word(entity, UpgradeLowWord(target.upgrade_info));
  }
  void* entity = pawn_.Entity(handle);
  if (!entity) {
    return std::unexpected("upgrade target expired during apply");
  }
  set_bits(entity, UpgradeBits(target.upgrade_info));
  return {};
}

std::expected<void, std::string> PawnObserver::AbilityChange::CheckTimers(
    std::span<const Ability> targets, std::span<const Ability> owned) const {
  for (size_t i = 0; i < targets.size(); ++i) {
    // Each target must be valid, unique, owned and replicable.
    const auto& target = targets[i];
    const float timers[] = {target.cooldown_start, target.cooldown_end,
                            target.charge_recharge_start, target.charge_recharge_end};
    if (target.charges < 0 || !AllFinite(timers)) {
      return std::unexpected("invalid ability timer target");
    }
    if (std::ranges::contains(targets.first(i), target.handle, &Ability::handle)) {
      return std::unexpected("duplicate ability timer target");
    }
    if (!FindSame(owned, target)) {
      return std::unexpected("timer target does not match an owned ability");
    }
    if (!CanNotifyEntityStateChanged(pawn_.Entity(target.handle))) {
      return std::unexpected("ability replication notification is unavailable");
    }
  }
  return {};
}

std::expected<std::vector<PawnObserver::Ability>, std::string>
PawnObserver::AbilityChange::SetTimers(const Ability& target) {
  // Skip an ability whose timers already match.
  auto owned = pawn_.Abilities();
  if (!owned) {
    return owned;
  }
  const auto* found = FindSame(*owned, target);
  if (!found) {
    return std::unexpected("ability identity changed during timer restoration");
  }
  if (SameTimers(*found, target)) {
    return owned;
  }

  // Write its charges and timers and replicate them.
  const auto& layout = pawn_.Layout();
  void* entity = pawn_.Entity(target.handle);
  WriteAt(entity, layout.charges, target.charges);
  WriteAt(entity, layout.cooldown_start, target.cooldown_start);
  WriteAt(entity, layout.cooldown_end, target.cooldown_end);
  WriteAt(entity, layout.charge_recharge_start, target.charge_recharge_start);
  WriteAt(entity, layout.charge_recharge_end, target.charge_recharge_end);
  if (!NotifyEntityStateChanged(entity)) {
    return std::unexpected("ability replication notification is unavailable");
  }

  // Read them back.
  owned = pawn_.Abilities();
  if (!owned) {
    return owned;
  }
  const auto* verified = FindSame(*owned, target);
  if (!verified || !SameTimers(*verified, target)) {
    return std::unexpected("ability timer readback differs");
  }
  return owned;
}

std::expected<void, std::string> PawnObserver::ReconcileAbilities(
    int32_t slot, std::span<const AbilityUpgrade> targets, const AbilityDefinitions& definitions,
    CreateAbility create, SetUpgradeBits set_bits) {
  // Each bound slot is unique; unbound abilities are distinct by definition,
  // since many triggered abilities may share the unbound slot.
  const auto slots = SlotNumbers();
  if (!slots) {
    return std::unexpected(slots.error());
  }
  for (size_t i = 0; i < targets.size(); ++i) {
    const auto& target = targets[i];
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
  AbilityChange change(HeldPawn(*this, slot, *here));
  for (const auto& target : targets) {
    if (auto created = change.Create(target, definitions, create); !created) {
      return created;
    }
  }
  return ApplyAbilityUpgrades(slot, targets, set_bits);
}

std::expected<void, std::string> PawnObserver::ApplyAbilityUpgrades(
    int32_t slot, std::span<const AbilityUpgrade> upgrades, SetUpgradeBits set_bits) {
  // Check every upgrade against the owned abilities before applying any.
  if (!set_bits) {
    return std::unexpected("engine upgrade setter is unavailable");
  }
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  const auto owned = AbilitiesOf(*here);
  if (!owned) {
    return std::unexpected(owned.error());
  }
  const auto handles = MatchUpgrades(upgrades, *owned);
  if (!handles) {
    return std::unexpected(handles.error());
  }

  // Apply each upgrade.
  const HeldPawn pawn(*this, slot, *here);
  AbilityChange change(pawn);
  for (size_t i = 0; i < upgrades.size(); ++i) {
    if (auto applied = change.Upgrade((*handles)[i], upgrades[i], set_bits); !applied) {
      return applied;
    }
  }

  // Include the final setter in the ownership check before returning success.
  if (const auto after = pawn.Abilities(); !after) {
    return std::unexpected(after.error());
  }
  return {};
}

std::expected<void, std::string> PawnObserver::ApplyAbilityTimers(
    int32_t slot, std::span<const Ability> targets) {
  // Check every target before writing any.
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  auto owned = AbilitiesOf(*here);
  if (!owned) {
    return std::unexpected(owned.error());
  }
  AbilityChange change(HeldPawn(*this, slot, *here));
  if (auto valid = change.CheckTimers(targets, *owned); !valid) {
    return valid;
  }
  for (const auto& target : targets) {
    owned = change.SetTimers(target);
    if (!owned) {
      return std::unexpected(owned.error());
    }
  }

  // Confirm the batch held after the last write.
  for (const auto& target : targets) {
    const auto* held = FindSame(*owned, target);
    if (!held || !SameTimers(*held, target)) {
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
  const HeldPawn pawn(*this, slot, *here);
  for (auto& target : *targets) {
    // Check that the ability is still owned.
    auto current = pawn.Abilities();
    if (!current) {
      return std::unexpected(current.error());
    }
    if (!FindSame(*current, target)) {
      return std::unexpected("ability changed before reading its charge maximum");
    }

    // Read its charge maximum and check ownership again.
    const auto maximum = seams_.max_charges(pawn.Entity(target.handle));
    if (!maximum) {
      return std::unexpected(maximum.error());
    }
    current = pawn.Abilities();
    if (!current || !FindSame(*current, target)) {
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
