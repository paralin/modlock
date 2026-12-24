#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <expected>
#include <functional>
#include <optional>
#include <string>

#include "modlock/export.h"
#include "modlock/gameinterop/game_symbols.h"

// The game's own functions that act on a hero pawn, its wallet, its items and
// its abilities.
namespace modlock::gameinterop {

// AbilityChargeSlots identifies the native charge queries used by HeroRefresh.
struct AbilityChargeSlots {
  size_t has_charges;
  size_t max_charges;
};

// ResolveAbilityChargeSlots decodes charge queries from the native refresh loop.
// The module must contain exactly one matching loop with aligned virtual calls.
[[nodiscard]] MODLOCK_API std::expected<AbilityChargeSlots, std::string> ResolveAbilityChargeSlots(
    const ModuleImage& server);

using SetMoveType = void (*)(void*, uint8_t, uint8_t);

// ResolvePreparationMovement verifies the native input and damage gates and
// resolves SetMoveType. The server module must outlive calls through the result.
[[nodiscard]] MODLOCK_API std::expected<SetMoveType, std::string> ResolvePreparationMovement(
    const ModuleImage& server);

// TeleportClientCamera uses the engine teleport helper that also sends
// SetClientCameraAngles to the owning client. Its velocity is zeroed.
using TeleportClientCamera = void (*)(void*, void*, const float*, const float*);
[[nodiscard]] MODLOCK_API std::expected<TeleportClientCamera, std::string>
ResolveTeleportClientCamera(const ModuleImage& server);

// WarpOntoZipline is the zipline ability's warp_onto_zipline: it puts the
// ability's hero on lane's zipline at the nearest point within the ability's
// reach of origin, or on any lane's when lane has none in reach, facing
// forward, or the zipline when forward is zero. The intro lasts its own
// duration plus extra_intro seconds. It reports whether the hero rides.
using WarpOntoZipline = bool (*)(void* ability, int32_t lane, const float* origin,
                                 const float* forward, float extra_intro);
[[nodiscard]] MODLOCK_API std::expected<WarpOntoZipline, std::string> ResolveWarpOntoZipline(
    const ModuleImage& server);

// PawnMotion holds the absolute-state setters the inner Teleport calls.
// Calling them directly moves an entity continuously: a Teleport every frame
// hides an animated hero model.
struct PawnMotion {
  void (*set_origin)(void*, const float*);
  void (*set_angles)(void*, const float*);
  void (*set_velocity)(void*, const float*);
};

[[nodiscard]] MODLOCK_API std::expected<PawnMotion, std::string> ResolvePawnMotion(
    const ModuleImage& server);

// RestorePawnHealth restores the network health fields and requests replication.
// The calculated maximum remains owned by engine progression and modifiers.
// A zero network maximum is valid for pawns with a calculated maximum.
[[nodiscard]] MODLOCK_API bool RestorePawnHealth(void* pawn, int32_t health,
                                                 int32_t network_max_health);
// RestorePawnLevel restores the schema-checked level and requests replication.
// The game's own progression undoes it within a frame when the pawn's souls
// are outside the level's band; PawnObserver::HoldLevelSouls moves them in.
[[nodiscard]] MODLOCK_API bool RestorePawnLevel(void* pawn, int32_t level);
// RestorePawnSpentSouls restores the pawn's total souls spent and requests
// replication. The game counts spent and unspent souls together toward a
// level, so this moves a hero's level progress without touching its wallet.
[[nodiscard]] MODLOCK_API bool RestorePawnSpentSouls(void* pawn, int32_t spent);
// RestorePawnUpgradeBonuses restores the weapon, armor and tech bonuses of the
// pawn's existing upgrade bonus modifier and notifies replication. It fails
// when the pawn has no such modifier or the running build's layout is not
// located.
[[nodiscard]] MODLOCK_API std::expected<void, std::string> RestorePawnUpgradeBonuses(
    void* pawn, const std::array<float, 3>& values);
// ReadPawnUpgradeBonuses reads the same three bonuses, or nothing when they
// cannot be read.
[[nodiscard]] MODLOCK_API std::optional<std::array<float, 3>> ReadPawnUpgradeBonuses(void* pawn);

using ModifyCurrency = void (*)(void*, uint32_t, int32_t, uint32_t, uint8_t, uint8_t, uint8_t,
                                void*, void*);
MODLOCK_API std::expected<ModifyCurrency, std::string> ResolveModifyCurrency(
    const ModuleImage& server);

// RequiredSouls returns the souls the pawn's hero needs to reach level, from
// the hero data's level table, clamped to the hero's last level. It returns
// zero when the pawn has no hero.
using RequiredSouls = int32_t (*)(void* pawn, int32_t level);
MODLOCK_API std::expected<RequiredSouls, std::string> ResolveRequiredSouls(
    const ModuleImage& server);

using SetUpgradeBits = void (*)(void* ability, uint32_t bits);
MODLOCK_API std::expected<SetUpgradeBits, std::string> ResolveSetUpgradeBits(
    const ModuleImage& server);

// CreateAbility retains the native slot binding while it is held. Explicit
// main slots 0 to 3 override the allocator's category filter for this creation;
// other game allocations retain their normal slot selection. extra is an
// optional KeyValues3 node merged into the ability's spawn keyvalues.
// upgrade carries the initial upgrade bits in its low word.
// Creators borrow the server module and must be released before it unloads.
using CreateAbility = std::function<void*(void* component, void* definition, uint16_t slot,
                                          uint64_t upgrade, bool flag, void* extra)>;
MODLOCK_API std::expected<CreateAbility, std::string> ResolveCreateAbility(
    const ModuleImage& server);

struct MODLOCK_API ItemFunctions {
  using Add = void* (*)(void* pawn, const char* name, uint64_t upgrade, void* extra);
  using Remove = void (*)(void* component, void* item, uint8_t flag);
  using SwapSlots = void (*)(void* component, uint16_t first, uint16_t second);
  Add add = nullptr;
  Remove remove = nullptr;
  SetUpgradeBits set_bits = nullptr;
  SwapSlots swap_slots = nullptr;
  static std::expected<ItemFunctions, std::string> Resolve(const ModuleImage& server);
};

// ImbueFunctions are the checks and calls the giveitem cheat makes to imbue
// an ability with an item: the item definition's imbue effects, which are
// nonzero only for an imbuing item, the ability's check that it accepts the
// item, by both definitions, then the item's imbue. They resolve apart from
// ItemFunctions, so a game update that breaks imbues leaves giving items
// working.
struct MODLOCK_API ImbueFunctions {
  using Accepts = bool (*)(void* ability_definition, void* item_definition);
  using Imbue = void (*)(void* item, void* ability);
  Accepts accepts = nullptr;
  Imbue imbue = nullptr;
  // Effects is the offset of the uint32 m_TargetAbilityEffectsToApply in an
  // ability definition.
  uint32_t effects = 0;
  static std::expected<ImbueFunctions, std::string> Resolve(const ModuleImage& server,
                                                            void* schema);
};

// TrainFunctions is the game's own training of one ability, the call a held
// upgrade key with an ability key makes on the server. An untrained ability
// trains for an ability unlock, and a trained one buys its next tier for
// ability points. When the game refuses, it changes nothing and plays the
// player's refusal sound. It reports nothing, so callers read the ability
// back. It takes the ability itself, so it trains whatever ability the hero
// holds, not the hero's own ability for the slot.
struct MODLOCK_API TrainFunctions {
  using TrainOrUpgrade = void (*)(void* pawn, void* ability);
  TrainOrUpgrade train_or_upgrade = nullptr;
  static std::expected<TrainFunctions, std::string> Resolve(const ModuleImage& server);
};

// BuyFunctions is the shop's own purchase, CCitadelPlayerPawn::BuyItem, which
// the buyitem command calls. It applies the shop's rules, charges the souls
// and returns the item, or null when the shop refuses.
struct MODLOCK_API BuyFunctions {
  using Buy = void* (*)(void* pawn, const char* name, uint32_t flags, uint8_t source);
  Buy buy = nullptr;
  static std::expected<BuyFunctions, std::string> Resolve(const ModuleImage& server);
};

// kShopBuyFlags are the checks the buyitem command asks BuyItem for.
inline constexpr uint32_t kShopBuyFlags = 7;

// kShopSources counts the purchase sources BuyItem takes; the buyitem command
// passes 0 for any other.
inline constexpr uint32_t kShopSources = 22;

}  // namespace modlock::gameinterop
