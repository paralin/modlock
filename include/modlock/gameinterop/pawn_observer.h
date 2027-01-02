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
#include <utility>
#include <vector>

#include "modlock/export.h"
#include "modlock/gameinterop/ability_definitions.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/pawn_functions.h"
#include "modlock/gameinterop/pawn_layout.h"
#include "modlock/gameinterop/player_selection.h"
#include "modlock/stamina_evidence.h"

namespace modlock::gameinterop {

class NativeDamage;

// AbilityUpgrade is the upgrade state one owned ability should hold.
struct AbilityUpgrade {
  uint32_t subclass_id;
  uint16_t slot;
  uint32_t upgrade_info;
};

// ItemTarget is one item a pawn should own, and its upgrades.
struct ItemTarget {
  uint32_t subclass_id;
  uint32_t upgrade_info;
  // slot is absent for older facts that did not observe placement.
  std::optional<uint16_t> slot;
};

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
    // PlayerController reports whether a live entity is a player's controller.
    // A slot's entity index alone does not tell: a server for fewer than
    // kMaxPlayerSlots players gives the indexes after its last player to other
    // entities. Without this seam no entity is a controller.
    std::function<bool(void*)> player_controller;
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
    // Currencies holds EGold, EAbilityPoints, EAbilityUnlocks and
    // EDeathPenaltyGold (unsecured souls) when resolved.
    std::optional<std::array<int32_t, 4>> currencies;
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

    // Same reports whether other reads the same ability in the same slot.
    bool Same(const Ability& other) const {
      return handle == other.handle && subclass_id == other.subclass_id && slot == other.slot;
    }

    // SameTimers reports whether other holds the same charges and timers.
    bool SameTimers(const Ability& other) const {
      return charges == other.charges && cooldown_start == other.cooldown_start &&
             cooldown_end == other.cooldown_end &&
             charge_recharge_start == other.charge_recharge_start &&
             charge_recharge_end == other.charge_recharge_end;
    }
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
  // -delta: 0 is souls, 1 ability points, 2 ability unlocks and 3 unsecured
  // souls, as Sample's currencies holds them. A spend larger than the balance
  // fails without changing it. A visible soul grant plays the native pickup
  // feedback; a silent one does not.
  std::expected<Sample, std::string> AdjustCurrency(int32_t slot, uint32_t currency, int32_t delta,
                                                    bool silent, ModifyCurrency modify);

  // AdjustUnsecuredSouls adds delta unsecured souls to the slot, or removes
  // -delta. When keep_total is false, total souls change by delta alongside
  // unsecured souls; when keep_total is true, only unsecured souls change,
  // converting secured souls to unsecured or securing them back.
  std::expected<Sample, std::string> AdjustUnsecuredSouls(int32_t slot, int32_t delta, bool silent,
                                                          bool keep_total, ModifyCurrency modify);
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
  // PlayerJoin takes one player through SelectPlayer or SeatForChoice, and
  // AbilityChange and ItemChange take a HeldPawn through a change to its
  // abilities or its items.
  class PlayerJoin;
  class HeldPawn;
  class AbilityChange;
  class ItemChange;

  // A successful creation may precede controller-handle publication. Never
  // create another actor while that connection is awaiting its first pawn.
  struct PendingSelection {
    uint64_t steam_id;
    uint32_t generation;
    int32_t team;
    friend bool operator==(const PendingSelection&, const PendingSelection&) = default;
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
  // ResolveHeroLayout resolves the layout for a call that needs a player's
  // hero pawn, whose field is optional.
  std::expected<void, std::string> ResolveHeroLayout();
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

  // ReadSample reads what Observe reports of the pawn it located for slot, or
  // nullopt while its pose is not finite.
  std::optional<Sample> ReadSample(int32_t slot, const Located& here, const void* controller,
                                   const ConnectionTracker::SlotState& connection);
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
  // RebindCamera binds slot's controller to the camera recorded for it, and
  // returns that camera, or null when it is gone or the game keeps another.
  void* RebindCamera(int32_t slot, unsigned char* controller, unsigned char* entity_list,
                     const PlayerSelectionCalls& calls);
  // SpawnCamera spawns a camera for slot, whose hero is hero, and records it.
  std::expected<void*, std::string> SpawnCamera(int32_t slot, unsigned char* controller,
                                                uint32_t hero, const PlayerSelectionCalls& calls);
  // PinnedAbilities reads the abilities of the pawn before still selects.
  std::expected<std::vector<Ability>, std::string> PinnedAbilities(int32_t slot,
                                                                   const Located& before);

  Seams seams_;
  bool movement_enabled_ = false;
  bool offsets_ok_ = false;
  bool degradation_logged_ = false;
  EntityLayout layout_{};
  bool trace_slot_occupied_ = false;
  std::optional<AbilityLayout> ability_layout_;
};

}  // namespace modlock::gameinterop
