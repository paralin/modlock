#pragma once

#include <cstddef>
#include <cstdint>
#include <optional>

// Where the running build keeps the fields a PawnObserver reads.
namespace modlock::gameinterop {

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

// StaminaLayout carries the pawn-relative offsets of the stamina resource, an
// AbilityResource_t inside the pawn's inline ability component. Only the latch
// pair carries network metadata; the engine changes the plain floats locally.
struct StaminaLayout {
  size_t current = 0;
  size_t max = 0;
  size_t latch_time = 0;
  size_t latch_value = 0;
};

// EntityLayout carries the schema-resolved field offsets the observer reads:
// CBasePlayerController::m_hPawn on the controller, then
// CBaseEntity::m_CBodyComponent, CBodyComponent::m_pSceneNode, and
// CGameSceneNode::m_vecAbsOrigin down the pawn's origin chain. Hero ID is
// inline in CCitadelHeroComponent::m_spawnedHero; team and health belong to
// CBaseEntity. These are observed values, not evidence of command dispatch.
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
  // Optional m_nNoSpawnHeroID of the same component, which the game takes for
  // the hero of a pawn that has neither of the other two.
  std::optional<size_t> no_spawn_hero_id;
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

// An ability's m_nUpgradeInfo packs two words: the bits of the upgrades it
// holds, above a low word that a grant sets and the bits' setter leaves alone.
constexpr uint32_t UpgradeBits(uint32_t upgrade_info) {
  return upgrade_info >> 16;
}

constexpr uint32_t UpgradeLowWord(uint32_t upgrade_info) {
  return upgrade_info & 0xffff;
}

constexpr uint32_t PackUpgradeInfo(uint32_t low_word, uint32_t bits) {
  return low_word | (bits << 16);
}

// AbilityLayout carries the schema-resolved offsets of a pawn's ability list,
// which are relative to the pawn, and of the fields each ability holds.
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

}  // namespace modlock::gameinterop
