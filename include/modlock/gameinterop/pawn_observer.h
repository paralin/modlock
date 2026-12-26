#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <expected>
#include <functional>
#include <map>
#include <optional>
#include <span>
#include <string>
#include <vector>

#include "modlock/export.h"
#include "modlock/gameinterop/ability_definitions.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/game_symbols.h"
#include "modlock/gameinterop/player_selection.h"
#include "modlock/stamina_evidence.h"

namespace modlock::gameinterop {

// UpgradeLowWord, UpgradeBits and PackUpgradeInfo split and recombine an
// ability's packed upgrade_info word (low 16 bits + high 16 upgrade bits).
constexpr uint32_t UpgradeLowWord(uint32_t upgrade_info) { return upgrade_info & 0xffffu; }
constexpr uint32_t UpgradeBits(uint32_t upgrade_info) { return upgrade_info >> 16; }
constexpr uint32_t PackUpgradeInfo(uint32_t low_word, uint32_t bits) {
  return (low_word & 0xffffu) | (bits << 16);
}

class NativeDamage;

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

// ScoreLayout carries the schema-resolved offsets of the owning
// controller's inline PlayerDataGlobal_t scoreboard counters: the struct's
// offset inside CCitadelPlayerController and each int32 counter inside it.
// Resolved as one capability; absent schema never disables the other fields.
struct ScoreLayout {
  size_t player_data_global = 0;
  size_t hero_damage = 0;
  size_t hero_healing = 0;
  size_t self_healing = 0;
  size_t kills = 0;
  size_t deaths = 0;
  size_t assists = 0;
  size_t last_hits = 0;
  size_t denies = 0;
  size_t net_worth = 0;
};

// ScoreTotals preserves the raw native scoreboard counters, without
// interpreting overkill, shields or effective healing.
struct ScoreTotals {
  int32_t hero_damage = 0;
  int32_t hero_healing = 0;
  int32_t self_healing = 0;
  int32_t kills = 0;
  int32_t deaths = 0;
  int32_t assists = 0;
  int32_t last_hits = 0;
  int32_t denies = 0;
  int32_t net_worth = 0;
  friend bool operator==(const ScoreTotals&, const ScoreTotals&) = default;
};

// MovementLayout carries optional schema-resolved offsets for direct movement
// fields. Missing offsets remain absent instead of using guessed layout data.
struct MovementLayout {
  std::optional<size_t> abs_velocity;
  std::optional<size_t> ground_entity;
  std::optional<size_t> modifier_property;
  std::optional<size_t> modifier_state_mask;
};

// EntityLayout carries the schema-resolved field offsets the observer reads:
// CBasePlayerController::m_hPawn on the controller, then
// CBaseEntity::m_CBodyComponent, CBodyComponent::m_pSceneNode, and
// CGameSceneNode::m_vecAbsOrigin down the pawn's origin chain. Hero ID is
// inline in CCitadelHeroComponent::m_spawnedHero; team and health belong to
// CBaseEntity. These are observed values, not evidence of command dispatch.
// The stamina resource floats sit behind the pawn's inline ability component
// (AbilityResource_t); only the latch pair carries network metadata.
struct StaminaLayout {
  size_t current = 0;
  size_t max = 0;
  size_t latch_time = 0;
  size_t latch_value = 0;
};

struct EntityLayout {
  size_t pawn_handle = 0;
  // Hero selection must never pass the generic observer pawn to SelectHero.
  std::optional<size_t> hero_pawn_handle;
  size_t body_component = 0;
  size_t scene_node = 0;
  size_t abs_origin = 0;
  std::optional<MovementLayout> movement;
  size_t hero_id = 0;
  // Optional m_loadingHero of the same component: the hero the game has
  // accepted for the pawn and still spawns. It moves to hero_id once spawned.
  std::optional<size_t> loading_hero_id;
  size_t team = 0;
  size_t health = 0;
  size_t max_health = 0;
  size_t level = 0;
  size_t eye_angles = 0;
  size_t camera_angles = 0;
  // Optional CNetworkViewOffsetVector field on CBaseModelEntity.
  std::optional<size_t> view_offset;
  // Optional controller-relative m_ePlayState, which the stock join leaves at
  // EPlayerChoosingHero while the player picks a hero.
  std::optional<size_t> play_state;
  // Optional inline EGold/EAbilityPoints/EAbilityUnlocks currency prefix.
  std::optional<size_t> currencies;
  // Optional EGold element of m_nSpentCurrencies, the souls the hero has spent.
  std::optional<size_t> spent_souls;
  // Optional controller-relative PlayerDataGlobal_t scoreboard counters.
  std::optional<ScoreLayout> score;
  // Optional controller-relative m_nHeroID and m_nPreGameHeroID of
  // PlayerDataGlobal_t, which the client reads for its own hero's record.
  std::optional<size_t> player_hero_id;
  std::optional<size_t> pregame_hero_id;
  // Optional pawn-relative native stamina resource floats (AbilityResource_t
  // behind the inline ability component). Only the latch pair carries network
  // metadata; the plain floats are schema-resolved values the engine mutates
  // locally.
  std::optional<StaminaLayout> stamina;
};

// AbilitySlotNumbers are the numbers the running build gives a hero's ability and
// item slots, its EAbilitySlots_t. A game update can move them, so a host reads
// them from the schema by name; the defaults are game build 6938's. The movement
// abilities sit in fixed slots, active items fill a range, and every passive
// item and triggered ability shares one unbound slot.
struct AbilitySlotNumbers {
  uint16_t first_active_item = 4;
  uint16_t last_active_item = 8;
  uint16_t zip_line = 10;
  uint16_t mantle = 11;
  uint16_t jump = 13;
  uint16_t slide = 14;
  uint16_t unbound = 24;

  // IsActiveItem reports whether slot holds an active item.
  constexpr bool IsActiveItem(uint16_t slot) const {
    return slot >= first_active_item && slot <= last_active_item;
  }
};

// kLastSignatureSlot is the last of the hero's four ability keys, which start
// at slot 0.
inline constexpr uint16_t kLastSignatureSlot = 3;

struct AbilityLayout {
  size_t component = 0;
  size_t handles = 0;  // Inline pawn component plus m_vecAbilities.
  size_t owner = 0;
  size_t subclass = 0;
  size_t slot = 0;
  std::optional<size_t> consecutive_wall_jumps;
  std::optional<size_t> current_wall_normal;
  std::optional<size_t> wall_contact_position;
  std::optional<size_t> wall_jump_normal_used;
  std::optional<size_t> wall_jump_facing;
  std::optional<size_t> last_time_on_zipline;
  std::optional<size_t> channeling;
  std::optional<size_t> sliding;
  std::optional<size_t> mantle_start_time;
  size_t upgrade_info = 0;
  size_t charges = 0;
  size_t cooldown_end = 0;
  size_t cooldown_start = 0;
  size_t charge_recharge_start = 0;
  size_t charge_recharge_end = 0;
  AbilitySlotNumbers slots;
};

struct AbilityUpgrade {
  uint32_t subclass_id;
  uint16_t slot;
  uint32_t upgrade_info;
};

struct ItemTarget {
  uint32_t subclass_id;
  uint32_t upgrade_info;
  // slot is absent for older facts that did not observe placement.
  std::optional<uint16_t> slot;
};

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

// PawnObserver resolves the connected human player each frame through the
// addressed engine contracts: occupancy and xuid from ConnectionTracker's
// engine-reported ClientPutInServer/ClientDisconnect lifecycle (no unproven
// vtable call), the controller at entity index slot+1 through the
// CEntitySystem::GetEntityIdentity chunk table, and m_hPawn resolved through the
// GetRefEHandle serial proof.
//
// No entity scan, no signature scan, and no retained engine pointer: every
// slot call walks from the controller to its pawn again, so a call made
// outside Observe still reaches the slot's current pawn.
//
// Session identity (slot, xuid) survives missed frames. Only a confirmed
// disconnect or a generation change clears it, and ConnectionTracker's engine
// generation is carried unchanged into every sample, which one-shot placement
// keys to.
class MODLOCK_API PawnObserver {
 public:
  // kSessionSlot is the default observed slot; a plugin may observe any claimed
  // client slot.
  static constexpr int32_t kSessionSlot = 0;

  // EntitySystemFn resolves the live CGameEntitySystem (production:
  // ResolveLiveEntitySystem).
  //
  // SlotStateFn reports the engine lifecycle state for one slot (production:
  // ConnectionTracker::StateForSlot).
  //
  // LayoutFn resolves EntityLayout through the game's schema system.
  using EntitySystemFn = std::function<std::expected<void*, std::string>()>;
  using SlotStateFn = std::function<ConnectionTracker::SlotState(int32_t)>;
  using LayoutFn = std::function<std::expected<EntityLayout, std::string>()>;

  struct Seams {
    EntitySystemFn entity_system;
    SlotStateFn slot_state;
    LayoutFn layout;
    std::function<std::expected<AbilityLayout, std::string>()> ability_layout;
    std::function<std::optional<int32_t>(void*)> effective_max_health;
    // Zero means the native ability has no charges; unavailable is an error.
    std::function<std::expected<int32_t, std::string>(void*)> max_charges;
    // Prepare resolves, ahead of any pawn, what a pawn's first sample would
    // otherwise find in the server module: its max health slot and its
    // upgrade bonus layout.
    std::function<void()> prepare;
    // HeroPawn reports whether a live pawn is a hero pawn, the class that
    // carries every hero field the observer reads. A spectator's observer
    // pawn ends where the shared pawn base does, so those fields lie past
    // it. Without this seam no pawn is a hero.
    std::function<bool(void*)> hero_pawn;
  };

  // LiveSeams builds the production seams against the mapped game modules;
  // they report errors while those modules are absent.
  static Seams LiveSeams(bool movement_enabled = false);

  // Tests inject fakes over recorded memory fixtures; production uses the
  // default seams.
  PawnObserver();
  explicit PawnObserver(Seams seams, bool movement_enabled = false);

  struct Sample {
    // MovementState contains only available direct engine fields. An invalid
    // or unavailable field is absent without hiding independent exact fields.
    struct MovementState {
      std::optional<std::array<float, 3>> abs_velocity;
      std::optional<uint32_t> ground_entity_handle;
      std::optional<bool> grounded_by_handle;
      bool sliding = false;
      bool mantling = false;
      bool climbing = false;
      bool dashing = false;
      std::optional<uint32_t> mantle_ability_handle;
      std::optional<float> mantle_start_time;
      // The owned innate jump ability and its game-authored sequence counter.
      // Absence is unavailable evidence, never a zero count.
      std::optional<uint32_t> jump_ability_handle;
      std::optional<int8_t> consecutive_wall_jumps;
      // The Jump ability's wall state, as the game keeps it. The current
      // normal holds the last wall touched and is not cleared on release.
      // WallContactPosition is the pawn position when the ability last found
      // a wall it could jump off; it stops following the pawn once no wall
      // qualifies. WallJumpNormalUsed is the normal the last wall jump used,
      // and WallJumpFacing is EWallJumpFacing (0 when not on a wall).
      std::optional<std::array<float, 3>> current_wall_normal;
      std::optional<std::array<float, 3>> wall_contact_position;
      std::optional<std::array<float, 3>> wall_jump_normal_used;
      std::optional<uint16_t> wall_jump_facing;
      // LastTimeOnZipline is the simulation time the pawn last rode a zipline.
      std::optional<float> last_time_on_zipline;
    };

    int32_t slot = 0;
    double x = 0;
    double y = 0;
    double z = 0;
    uint64_t steam_id = 0;
    uint32_t session_generation = 0;
    uint32_t pawn_handle = 0;
    // Pawn is the engine's pawn behind pawn_handle, borrowed for the frame
    // that observed it.
    void* pawn = nullptr;
    // Stamina is exact cumulative expenditure, not resource-bar depletion.
    std::optional<modlock::StaminaEvidence> stamina_evidence;
    // HeadshotCount is the number of distinct attributed head hits consumed
    // for this pawn during the current observed frame.
    uint32_t headshot_count = 0;
    std::optional<MovementState> movement;
    uint32_t hero_id = 0;
    uint8_t team = 0;
    int32_t health = 0;
    int32_t max_health = 0;
    int32_t level = 0;
    std::optional<std::array<int32_t, 3>> currencies;
    // SpentSouls is the total souls the hero has spent. Native progression
    // counts it with the wallet's souls.
    std::optional<int32_t> spent_souls;
    std::array<float, 3> eye_angles{};
    std::array<float, 3> camera_angles{};
    std::optional<std::array<float, 3>> eye_position;
    bool is_bot = false;
    // Native GetMaxHealth result; absent when unavailable, never the network base.
    std::optional<int32_t> effective_max_health;
    std::optional<std::array<float, 3>> upgrade_bonuses;
    // Raw native scoreboard counters from the owning controller; absent when
    // the schema capability did not resolve.
    std::optional<ScoreTotals> score;

    // Observed native stamina resource; absent when the schema capability did
    // not resolve or the values are not finite. Never a fabricated default.
    struct Stamina {
      float current;
      float max;
      friend bool operator==(const Stamina&, const Stamina&) = default;
    };

    std::optional<Stamina> stamina;
  };

  // Observe resolves this frame's sample for the requested client slot, or nullopt while
  // the slot is empty, the schema layout failed, or the pawn is not live
  // yet.
  std::optional<Sample> Observe(int32_t slot = kSessionSlot);

  // Invalidate drops the current world's schema layout and pending pawn requests. The next
  // observation resolves a fresh world layout.
  void Invalidate();

  // Prepare resolves the world's layout and the module lookups a first
  // sample needs, so a world's first pawn costs a frame no more than later
  // ones. Call it at map load; a failure is left for Observe to report.
  void Prepare();

  // PawnForSlot returns the pawn Observe would select for slot now, or nullptr
  // while the slot is empty, the pawn is not live, or no layout is resolved.
  // The pointer is borrowed: any engine call can destroy the pawn.
  void* PawnForSlot(int32_t slot) const;

  // PawnHandleForSlot returns the entity handle of the pawn PawnForSlot
  // returns, or no value when there is none. A handle stays safe to hold
  // across engine calls, unlike the pointer.
  std::optional<uint32_t> PawnHandleForSlot(int32_t slot) const;

  // SlotOfPawn returns the connected player slot whose controller selects
  // the pawn handle names, as Observe would, or no value when no player's
  // does, such as for a trooper, a structure or a stale handle. It reads
  // only controllers, never the entity handle names, and costs one
  // controller read per connected player.
  std::optional<int32_t> SlotOfPawn(uint32_t handle) const;

  // CurrentOriginForSlot reads the scene-node origin of the pawn PawnForSlot
  // returns, or no value when there is none.
  std::optional<std::array<float, 3>> CurrentOriginForSlot(int32_t slot) const;

  // SetEyeAngles applies recorded aim to a hero pawn and requests native
  // replication. It uses the schema layout Observe resolved, so it works on any
  // live pawn of the world last observed.
  std::expected<void, std::string> SetEyeAngles(void* pawn, const std::array<float, 3>& angles);

  struct Ability {
    uint32_t handle;
    uint32_t subclass_id;
    uint16_t slot;
    uint32_t upgrade_info = 0;
    int32_t charges = 0;
    float cooldown_end = 0;
    // Timer endpoints are absolute simulation seconds, including inactive zero values.
    float cooldown_start = 0;
    float charge_recharge_start = 0;
    float charge_recharge_end = 0;
    std::optional<int8_t> consecutive_wall_jumps;
    std::optional<std::array<float, 3>> current_wall_normal;
    std::optional<std::array<float, 3>> wall_contact_position;
    std::optional<std::array<float, 3>> wall_jump_normal_used;
    std::optional<uint16_t> wall_jump_facing;
    std::optional<float> last_time_on_zipline;
    bool channeling = false;
    bool sliding = false;
    std::optional<float> mantle_start_time;
  };

  // SelectPlayer puts a player on team, as hero on a playing team or as a
  // spectator. The game can refuse a hero, such as one another player holds
  // while duplicates are off. Then it fails, and a player who had a hero keeps
  // it and their team. On success the pawn holds hero, spawned or loading. It
  // reborrows the connected controller after every native callback.
  std::expected<void, std::string> SelectPlayer(int32_t slot, uint64_t steam_id,
                                                uint32_t generation, int32_t team,
                                                const HeroChoice& hero,
                                                const PlayerSelectionCalls& calls);

  // ControllerOfSlot returns the slot's controller and the entity list that
  // resolves its handles.
  std::expected<std::pair<unsigned char*, unsigned char*>, std::string> ControllerOfSlot(
      int32_t slot);

  // ControllerTeam returns the team number a player's controller replicates:
  // 0 until the player joins a team, 1 for spectators, 2 and 3 for the sides.
  // It is empty when the slot has no controller.
  std::optional<uint8_t> ControllerTeam(int32_t slot);

  // SeatForChoice joins a player with no playing team to team 2 or 3 as the
  // game's own changeteam does: it changes the team, creates the hero pawn
  // and leaves the player choosing a hero. The client leaves the team screen;
  // the caller opens its picker or selects a hero. With assigned true it also
  // corrects a player on another team who has not selected a hero yet.
  // Otherwise an existing playing team returns false without changing it.
  std::expected<bool, std::string> SeatForChoice(int32_t slot, uint64_t steam_id,
                                                 uint32_t generation, int32_t team,
                                                 const PlayerSelectionCalls& calls,
                                                 bool assigned = false);

  // RespawnPlayer requests native respawn only for this connection's dead hero pawn.
  // A pawn without a hero, the game's placeholder before a hero is selected, is refused,
  // and so is one whose hero still loads. A pawn left on another team than its
  // controller first joins the controller's, keeping its hero.
  // Subsequent observation establishes readiness; the native call may replace the pawn.
  std::expected<void, std::string> RespawnPlayer(int32_t slot, uint32_t generation,
                                                 RespawnPawn respawn,
                                                 const ChangeTeamKeepingHero& change_team);

  // MovePlayer moves this connection's hero, living or dead, to team 2 or 3
  // in place. The hero keeps its hero, abilities, items, health and place; a
  // dead hero stays dead until it respawns on the new team.
  std::expected<void, std::string> MovePlayer(int32_t slot, uint32_t generation, int32_t team,
                                              ChangeTeamKeepingHero change_team);

  // EliminatePlayer requests native death on the currently observed connection.
  // The session retains round eligibility independently of native respawn state.
  std::expected<void, std::string> EliminatePlayer(int32_t slot, uint32_t generation,
                                                   const NativeDamage& damage);

  // CameraPawnForSlot returns the pawn whose observer services aim the
  // player's camera. A spectator's camera is its own pawn. A player with a
  // living hero gets a camera of its own while the hero stays in the world,
  // until ReturnToHero.
  std::expected<void*, std::string> CameraPawnForSlot(int32_t slot,
                                                      const PlayerSelectionCalls& calls);

  // ReturnToHero binds a player whose camera is bound in place of their living
  // hero back to it, whichever connection bound the camera, and returns the
  // handle of the camera to remove, or zero when there is none. Only a camera
  // this observer recorded is returned for removal, never the game's own.
  std::expected<uint32_t, std::string> ReturnToHero(int32_t slot,
                                                    const PlayerSelectionCalls& calls);

  // WatchingSlots lists the players watching through a camera of their own.
  std::vector<int32_t> WatchingSlots() const;

  // SetPreparationFrozen holds input, native movement, and damage on the current
  // pawn. Release restores the acquired pawn's movement mode and damage setting.
  std::expected<void, std::string> SetPreparationFrozen(int32_t slot, bool frozen);

  // AdjustCurrency adds delta of one currency to the slot's wallet, or spends
  // -delta: 0 is souls, 1 ability points and 2 ability unlocks, as Sample's
  // currencies holds them. A spend larger than the balance fails without
  // changing it. A visible soul grant plays the native pickup feedback; a
  // silent one does not.
  std::expected<Sample, std::string> AdjustCurrency(int32_t slot, uint32_t currency, int32_t delta,
                                                    bool silent, ModifyCurrency modify);
  // HoldLevelSouls brings the slot's souls into the band in which the game's
  // own progression keeps the hero at level: from the souls the level needs
  // up to, not including, those the next level needs. Progression counts the
  // wallet and the souls spent, less starting_souls (the game's starting gold
  // convar), and raises the level one step per frame while it passes the next
  // level's amount, and it never lowers one. A hero already in the band is
  // left alone. A hero above the band loses wallet souls first and spent souls
  // only when the wallet cannot cover it; one below gains wallet souls. The
  // result is the observed hero, or an error that leaves the level for the
  // caller to report.
  std::expected<Sample, std::string> HoldLevelSouls(int32_t slot, int32_t level,
                                                    int32_t starting_souls, RequiredSouls required,
                                                    ModifyCurrency modify);
  // PrepareStartingSouls grants the shortfall to the selected starting wallet.
  // Existing funds and purchases survive; native progression owns earned levels.
  std::expected<Sample, std::string> PrepareStartingSouls(int32_t slot, int32_t souls,
                                                          ModifyCurrency modify);

  // ResetStartingSouls replaces the current build through native hero reset and
  // applies the exact starting wallet through native currency progression. A
  // level counts the wallet and the spent souls less the game's starting gold,
  // which the reset leaves in the wallet. When souls is less than that, the
  // starting gold is booked as spent, so that souls count toward the level in
  // full.
  std::expected<Sample, std::string> ResetStartingSouls(int32_t slot, int32_t souls,
                                                        ModifyCurrency modify, ResetHeroPawn reset);

  // PrepareAbilityPoints grants enough unspent currency to unlock and fully
  // upgrade all four abilities. The caller applies it once per fresh hero pawn.
  std::expected<Sample, std::string> PrepareAbilityPoints(int32_t slot, ModifyCurrency modify);

  // Reads the slot's owned ability handles, including items. Every nonempty
  // handle must resolve with the current serial and point back to this pawn.
  // Missing schema or incomplete ownership returns an error, never a partial
  // loadout. Empty handle slots are omitted; no engine pointer escapes.
  std::expected<std::vector<Ability>, std::string> CurrentAbilitiesForSlot(int32_t slot);

  // SlotNumbers returns the running build's ability and item slot numbers, resolving
  // them on the first call.
  std::expected<AbilitySlotNumbers, std::string> SlotNumbers();

  // Validates every target against the pawn's owned handles before applying.
  // The engine setter owns upgrade effects and replication. Its ABI writes
  // the packed high word only; a differing low word is refused, not overwritten.
  std::expected<void, std::string> ApplyAbilityUpgrades(int32_t slot,
                                                        std::span<const AbilityUpgrade> upgrades,
                                                        SetUpgradeBits set_bits);

  // ReconcileAbilities creates missing abilities through the native component
  // and applies their recorded upgrade masks. Existing slots must agree with
  // the requested definitions; ownership is reborrowed after each engine call.
  std::expected<void, std::string> ReconcileAbilities(int32_t slot,
                                                      std::span<const AbilityUpgrade> targets,
                                                      const AbilityDefinitions& definitions,
                                                      CreateAbility create,
                                                      SetUpgradeBits set_bits);

  // ApplyAbilityTimers writes charge counts and absolute destination-clock intervals.
  // Every target must retain the pawn's owned handle, subclass and slot. The entire
  // request is validated before mutation; replication and immediate readback follow
  // each changed entity. Clock rebasing and sustained verification belong to the caller.
  std::expected<void, std::string> ApplyAbilityTimers(int32_t slot,
                                                      std::span<const Ability> targets);

  // AbilityInstance returns the live entity of an ability the player's hero
  // owns, by the handle CurrentAbilitiesForSlot reported, or null when the
  // hero no longer owns it.
  void* AbilityInstance(int32_t slot, uint32_t handle);

  // SetPracticeStamina sets the pawn's native stamina resource to stamina,
  // clamped to the current native maximum, or to that maximum when stamina is
  // absent, and latches the value at the caller's simulation time. It mirrors
  // the installed HeroRefresh modifier's field relationships (current = value,
  // latchValue = value, latchTime = now) without repeating the modifier's
  // incremental +1 refill. Native max and regen rate are retained. The
  // explicit practice caller owns the policy; no exact-replay path calls this.
  // Locates the pawn again after the replication notification.
  std::expected<void, std::string> SetPracticeStamina(int32_t slot, float now,
                                                      std::optional<float> stamina = {});

  // FreshAbilityTargets preserves the owned build, clears cooldown intervals,
  // and obtains full charges from each native ability before any timer write.
  std::expected<std::vector<Ability>, std::string> FreshAbilityTargets(int32_t slot);

  // GrantItem adds one enabled item through native inventory and verifies ownership.
  // An already owned definition is returned without granting another copy. Readback
  // must retain every previous ability and active slot; this never rebuilds a loadout.
  // Callers select component-free items: native upgrade merging is not reversible here.
  std::expected<Ability, std::string> GrantItem(int32_t slot, uint32_t subclass_id,
                                                const AbilityDefinitions& definitions,
                                                const ItemFunctions& functions);

  // GrantImbuingItem grants an imbuing item as GrantItem does and imbues the
  // ability in the hero's signature slot target with it, as giveitem <item>
  // <slot> does. The ability must accept the item before it is granted, so a
  // refused imbue grants nothing. An owned item imbues the ability too.
  std::expected<Ability, std::string> GrantImbuingItem(int32_t slot, uint32_t subclass_id,
                                                       uint16_t target,
                                                       const AbilityDefinitions& definitions,
                                                       const ItemFunctions& functions,
                                                       const ImbueFunctions& imbue);

  // BuyItem buys an item through the shop's own purchase, under its rules and
  // for the souls it charges, with source as the buyitem command passes it.
  // With target, the item must imbue the ability in that signature slot and the
  // ability must accept it before anything is spent; the bought item then
  // imbues it, as buydependentitem does for the hero's own abilities.
  std::expected<Ability, std::string> BuyItem(int32_t slot, uint32_t subclass_id,
                                              std::optional<uint16_t> target, uint8_t source,
                                              const AbilityDefinitions& definitions,
                                              const BuyFunctions& functions,
                                              const ImbueFunctions* imbue);

  // TrainAbility trains or upgrades the ability in the hero's signature slot
  // target, 0 to 3, through the game's own path, which charges the unlock or
  // the ability points. It returns the ability as read back, or why not when
  // the game left its upgrades as they were.
  std::expected<Ability, std::string> TrainAbility(int32_t slot, uint16_t target,
                                                   const TrainFunctions& functions);

  // Converges owned upgrade definitions and masks through engine callbacks.
  // Restores observed active-item slots through the engine slot-table owner.
  // Imbuements, charges and cooldowns have separate restoration operations.
  // Immediate readback is required; sustained restore verification is separate.
  std::expected<void, std::string> ReconcileItems(int32_t slot, std::span<const ItemTarget> targets,
                                                  const AbilityDefinitions& definitions,
                                                  const ItemFunctions& functions);

 private:
  // A successful creation may precede controller-handle publication. Never
  // create another actor while that connection is awaiting its first pawn.
  struct PendingSelection {
    uint64_t steam_id;
    uint32_t generation;
    int32_t team;
  };

  std::map<int32_t, PendingSelection> pending_selections_;
  // cameras_ holds the handle of each slot's camera while its hero lives on.
  std::map<int32_t, uint32_t> cameras_;

  // Freeze ownership follows the retained pawn, including across a reconnect.
  struct FrozenPawn {
    uint32_t handle;
    uint64_t steam_id;
    uint8_t takes_damage;
    uint8_t move_type;
    uint8_t move_collide;
  };

  std::map<int32_t, FrozenPawn> frozen_pawns_;
  // The loaded server outlives this observer; cache failed bindings as well.
  std::optional<std::expected<SetMoveType, std::string>> preparation_movement_;
  void NoteDegradation(const char* reason);
  // ResolveLayout resolves the schema layout once per world.
  std::expected<void, std::string> ResolveLayout();
  // ObservedPawnHandle returns the handle of the pawn a frame observes for
  // controller: the hero, which stays the player's while the active pawn is a
  // camera, or the active pawn of a spectator, which is usually an observer
  // pawn that HeroPawnOf refuses.
  uint32_t ObservedPawnHandle(const void* controller) const;

  // Located is the pawn a slot's controller selects, with the entity list
  // that resolves its handles, borrowed until the next engine call.
  struct Located {
    void* pawn;
    unsigned char* entity_list;
    uint32_t pawn_handle;
    uint32_t generation;
  };

  // HeroPawnOf resolves the pawn handle names through the serial proof and
  // returns it when it is a hero pawn, or why it is not.
  std::expected<void*, const char*> HeroPawnOf(unsigned char* entity_list, uint32_t handle) const;
  // Locate walks from slot's controller to the hero pawn Observe would
  // select, through HeroPawnOf, without tracing or caching anything.
  std::expected<Located, std::string> Locate(int32_t slot) const;
  // Relocate locates slot again after an engine call and requires the same
  // connection and pawn as before.
  std::expected<Located, std::string> Relocate(int32_t slot, const Located& before) const;
  // AbilitiesOf reads the abilities a located pawn owns.
  std::expected<std::vector<Ability>, std::string> AbilitiesOf(const Located& here);
  // ImbueTarget returns the ability in the hero's signature slot target once
  // the item imbues and the ability accepts it, changing nothing.
  std::expected<Ability, std::string> ImbueTarget(int32_t slot, uint32_t subclass_id,
                                                  uint16_t target,
                                                  const AbilityDefinitions& definitions,
                                                  const ImbueFunctions& imbue);
  // ImbueOwned imbues the hero's ability with its item, both by handle.
  std::expected<void, std::string> ImbueOwned(int32_t slot, uint32_t item, uint32_t ability,
                                              const ImbueFunctions& imbue);
  // PinnedAbilities reads the abilities of the pawn before still selects.
  std::expected<std::vector<Ability>, std::string> PinnedAbilities(int32_t slot,
                                                                   const Located& before);

  // HeroIds are a controller's hero IDs, 0 where the schema lacks one.
  struct HeroIds {
    uint32_t hero = 0;
    uint32_t pregame = 0;
  };

  // ReadHeroIds reads controller's hero IDs, and RestoreHeroIds writes back
  // each nonzero one of ids the controller now holds as 0. The caller notifies.
  HeroIds ReadHeroIds(const unsigned char* controller) const;
  void RestoreHeroIds(unsigned char* controller, const HeroIds& ids) const;

  Seams seams_;
  bool movement_enabled_ = false;
  bool offsets_ok_ = false;
  bool degradation_logged_ = false;
  EntityLayout layout_{};
  bool trace_slot_occupied_ = false;
  std::optional<AbilityLayout> ability_layout_;
};

}  // namespace modlock::gameinterop
