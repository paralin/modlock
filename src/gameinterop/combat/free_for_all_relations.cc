#include "modlock/gameinterop/free_for_all_relations.h"

#include <algorithm>
#include <array>
#include <cstdint>
#include <cstring>
#include <iostream>
#include <iterator>
#include <span>
#include <string_view>
#include <utility>

#if defined(_WIN32)
#include <safetyhook.hpp>

#include "gameinterop/combat/attack_sites.h"
#endif

#include "gameinterop/code_site.h"
#include "gameinterop/combat/free_for_all_hero.h"
#include "gameinterop/hero_pair.h"
#include "gameinterop/list_entry.h"
#include "gameinterop/live_memory.h"
#include "gameinterop/result_list.h"
#include "modlock/gameinterop/ability_modifier.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/player_squads.h"

namespace modlock::gameinterop {
namespace {

#if defined(_WIN32)
// Classifier results for a hero target: kFriendlyHero when it shares the
// observer's team, kEnemyHero otherwise. Callers mask the result with the
// target types an ability accepts.
constexpr uint32_t kFriendlyHero = 0x1;
constexpr uint32_t kEnemyHero = 0x100;

// Target types an ability names for friendly units (the low six bits) and for
// enemy units, as the query filter reads them.
constexpr uint32_t kFriendlyTypes = 0x3f;
constexpr uint32_t kEnemyTypes = 0x13f00;

// QueryFilter is the head of the trace filter an ability's area query builds:
// the collision layers it visits and the ones it skips.
struct QueryFilter {
  void* vtable;
  uint64_t include;
  uint64_t exclude;
};

// Each team's own collision layer; the team table holds the same bits.
constexpr uint64_t TeamLayer(int team) {
  return team == 2 ? 0x80000000ull : team == 3 ? 0x100000000ull : 0;
}

bool g_enabled = false;
safetyhook::InlineHook* g_classify = nullptr;
safetyhook::InlineHook* g_filter = nullptr;
safetyhook::InlineHook* g_collision = nullptr;
safetyhook::InlineHook* g_check = nullptr;

// The CBaseEntity fields a pair is decided from, set before the hooks that tell
// teammates apart.
size_t g_team_offset = 0;
size_t g_owner_offset = 0;

// g_caster is the entity whose target check is running on this thread. The
// classifier is given only a team number, and this tells it who asks.
thread_local void* g_caster = nullptr;

int TeamOf(void* entity) {
  return static_cast<const uint8_t*>(entity)[g_team_offset];
}

// IsHero asks the game's own classifier, which calls a hero friendly to its
// own team.
bool IsHero(void* entity) {
  return g_classify->call<uint32_t>(entity, static_cast<uint32_t>(TeamOf(entity))) == kFriendlyHero;
}

// EntityAt returns the entity whose handle is stored offset bytes into object,
// or null.
void* EntityAt(const void* object, size_t offset) {
  const auto entities = ResolveLiveEntitySystem();
  if (!entities) {
    return nullptr;
  }
  uint32_t handle = kInvalidEHandleIndex;
  std::memcpy(&handle, static_cast<const uint8_t*>(object) + offset, sizeof(handle));
  return EntityInstance(*entities, handle);
}

void* OwnerOf(void* entity) {
  return EntityAt(entity, g_owner_offset);
}

// SlotOf returns the slot of the player whose hero this is. The hero's owner is
// its controller, also while the hero is dead, and a controller's entity index
// is one past its slot.
int32_t SlotOf(void* hero) {
  uint32_t owner = kInvalidEHandleIndex;
  std::memcpy(&owner, static_cast<const uint8_t*>(hero) + g_owner_offset, sizeof(owner));
  return owner == kInvalidEHandleIndex ? -1 : static_cast<int32_t>(EntityIndexOf(owner)) - 1;
}

bool Allied(void* hero, void* other) {
  return HasSquads() && SameSquad(SlotOf(hero), SlotOf(other));
}

constexpr HeroLookup kGameLookup{&IsHero, &OwnerOf, &TeamOf, &Allied};

uint32_t ClassifyThunk(void* target, uint32_t team) {
  const auto kind = g_classify->call<uint32_t>(target, team);
  if (!g_enabled || kind != kFriendlyHero) {
    return kind;
  }

  // Of the caster's own team, only the caster, its squad and their summons are
  // its friends.
  switch (PairOf(g_caster, target, static_cast<int>(team), kGameLookup)) {
    case HeroPair::kSelf:
    case HeroPair::kAllies:
      return kFriendlyHero;
    case HeroPair::kRivals:
      return kEnemyHero;
    case HeroPair::kNone:
      break;
  }

  // A caller that knows only a team number cannot tell a hero from its rivals.
  // Neither can a question about a team the caster is not on, which the game
  // may ask inside a check. Every teammate then answers as both.
  return kFriendlyHero | kEnemyHero;
}

uint32_t CheckThunk(void* caster, void* target, uint32_t types, uint32_t flags) {
  // A check can run inside another one, so give the outer caster back.
  void* const outer = std::exchange(g_caster, caster);
  const auto result = g_check->call<uint32_t>(caster, target, types, flags);
  g_caster = outer;
  return result;
}

// PairNow returns how free-for-all pairs attacker with target on its own team.
// Either may be null.
HeroPair PairNow(void* attacker, void* target) {
  return g_enabled && target != nullptr ? PairOf(attacker, target, TeamOf(target), kGameLookup)
                                        : HeroPair::kNone;
}

bool IsRival(void* attacker, void* target) {
  return PairNow(attacker, target) == HeroPair::kRivals;
}

bool IsSelfOrAlly(void* attacker, void* target) {
  const auto pair = PairNow(attacker, target);
  return pair == HeroPair::kSelf || pair == HeroPair::kAllies;
}

// IsAlly returns whether entity, or the hero behind it, is an ally of attacker.
// Either may be null.
bool IsAlly(void* attacker, void* entity) {
  return PairNow(attacker, HeroBehind(entity, kGameLookup)) == HeroPair::kAllies;
}

// LiftsTeamSkip returns whether free-for-all makes a query visit its own team:
// it names enemy types only, which the stock filter answers by skipping the
// team's layer. A query that names friendly types visits it already.
bool LiftsTeamSkip(int team, uint32_t types) {
  return g_enabled && TeamLayer(team) != 0 && (types & kFriendlyTypes) == 0 &&
         (types & kEnemyTypes) != 0;
}

// HelpsOnly returns whether a query names friendly types only, as a heal does.
bool HelpsOnly(uint32_t types) {
  return (types & kFriendlyTypes) != 0 && (types & kEnemyTypes) == 0;
}

// Wrongly returns whether a query by user for types must not find target. A
// query knows a team number and not who asks, so in free-for-all it finds
// everybody on the team: an attack also the user and its squad, and a heal also
// rivals.
bool Wrongly(void* user, void* target, uint32_t types) {
  if (LiftsTeamSkip(TeamOf(target), types)) {
    return IsSelfOrAlly(user, target);
  }
  return HelpsOnly(types) && IsRival(user, target);
}

// QueryHero returns hero when the stock team skip protected it from a query
// for team, else null.
void* QueryHero(void* hero, int team) {
  return hero != nullptr && TeamOf(hero) == team ? hero : nullptr;
}

// Skipping the team also kept a query's own hero out of it, so a query that
// ignores nobody must ignore that hero once the skip is lifted. Two thunks do
// this where a query starts, before the game picks one of two searches. The
// default one compares each candidate with the ignored entity and uses it for
// nothing else.
//
// The other runs when citadel_use_unit_query_system is off. There the game also
// gives the physics search the ignored entity's owner and attachment group, so
// a rival attached to the hero may be missed too. Stock abilities that name
// their caster get the same there. This is read from the code, not tested.

// kAbilityQueryIgnored is the ignored entity's stack argument at the hook.
constexpr size_t kAbilityQueryIgnored = 0x100;

// AbilityQueryThunk runs where an ability's area query has read its target
// types: RBX is the ability, EBP the team and EAX the types.
void AbilityQueryThunk(safetyhook::Context& context) {
  const auto team = static_cast<int>(context.rbp);
  if (!LiftsTeamSkip(team, static_cast<uint32_t>(context.rax))) {
    return;
  }
  auto** ignored = reinterpret_cast<void**>(context.rsp + kAbilityQueryIgnored);
  if (*ignored == nullptr) {
    auto* caster = OwnerOf(reinterpret_cast<void*>(context.rbx));
    *ignored = QueryHero(HeroBehind(caster, kGameLookup), team);
  }
}

// AbilityTypes returns the target types an ability searches for. The game makes
// the same call just before the hook above, and FF 92 58 0A 00 00 at +0xee of
// team.ability-query-ignored holds the slot. If the slot moves, that signature
// no longer matches, and neither that hook nor any QueryThunk is installed.
uint32_t AbilityTypes(void* ability) {
  constexpr size_t kSlot = 0xa58 / sizeof(void*);
  return (*static_cast<uint32_t (***)(void*)>(ability))[kSlot](ability);
}

// g_aura_types returns the target types an aura searches for.
uint32_t (*g_aura_types)(void* aura) = nullptr;

// g_aura_ability returns the ability an aura came from, or null.
void* (*g_aura_ability)(void* aura) = nullptr;

// AuraQueryThunk runs where the search most auras share is about to look around
// the carrier: RBX is the aura, RAX the carrier, EDI the target types and R9 the
// ignored entity. R9 is always null here, because the instruction before the
// hook is xor r9d, r9d and the signature covers it. The search is for the
// carrier's team, so it ignores the carrier when that is a hero, even where an
// aura deals its own damage. AuraTargetThunk spares the hero that cast it.
void AuraQueryThunk(safetyhook::Context& context) {
  auto* carrier = reinterpret_cast<void*>(context.rax);
  if (carrier == nullptr) {
    return;
  }
  const int team = TeamOf(carrier);
  if (!LiftsTeamSkip(team, static_cast<uint32_t>(context.rdi))) {
    return;
  }
  auto* ability = g_aura_ability(reinterpret_cast<void*>(context.rbx));
  auto* caster = ability != nullptr ? OwnerOf(ability) : nullptr;
  context.r9 = reinterpret_cast<uintptr_t>(QueryHero(AuraHero(carrier, caster, kGameLookup), team));
}

// AuraTargetThunk runs for each target an aura is about to affect, once the
// aura has said whether to leave it out: RBX is the aura, RSI the target and AL
// the answer. Whichever search found the target, an aura that names enemy types
// only leaves out the hero that owns its ability and that hero's squad, and one
// that names friendly types only leaves out rivals. A harmful aura still affects
// a rival that carries it, because the game hurts the enemy an aura was put on.
//
// An aura that deals damage from its own search does not come through here.
void AuraTargetThunk(safetyhook::Context& context) {
  if (!g_enabled) {
    return;
  }

  auto* aura = reinterpret_cast<void*>(context.rbx);
  auto* target = reinterpret_cast<void*>(context.rsi);
  auto* ability = g_aura_ability(aura);
  if (ability != nullptr && Wrongly(OwnerOf(ability), target, g_aura_types(aura))) {
    context.rax = 1;
  }
}

void FilterThunk(int team, void* caster, uint32_t types, void* arg, QueryFilter* filter) {
  g_filter->call<void>(team, caster, types, arg, filter);
  if (LiftsTeamSkip(team, types)) {
    const auto layer = TeamLayer(team);
    filter->include |= layer;
    filter->exclude &= ~layer;
  }
}

// g_lifted holds, at its entity index, the handle of each entity that would fly
// through its own team if free-for-all had not lifted that.
std::array<uint32_t, size_t{1} << 15> g_lifted{};

void CollisionThunk(void* entity, bool keep_own_team) {
  g_collision->call<void>(entity, keep_own_team || g_enabled);
  if (g_enabled && !keep_own_team) {
    if (const auto handle = ReferenceHandleOf(entity)) {
      g_lifted[EntityIndexOf(*handle)] = *handle;
    }
  }
}

// A projectile that touched something asks here whether to ignore it: RSI is the
// projectile, R14 what it touched and AL the answer.
constexpr CodeSite kContactSite{"projectile.contact", 0x75,
                                // test al, al; jne rel32
                                "84 C0 0F 85"};

// ContactThunk lets a projectile fly on through its user's squad, where the
// game would not have let it touch the team at all.
void ContactThunk(safetyhook::Context& context) {
  if (!g_enabled || !HasSquads()) {
    return;
  }
  auto* const projectile = reinterpret_cast<void*>(context.rsi);
  const auto handle = ReferenceHandleOf(projectile);
  if (handle && g_lifted[EntityIndexOf(*handle)] == *handle &&
      IsAlly(projectile, reinterpret_cast<void*>(context.r14))) {
    context.rax |= 1;
  }
}

// The game decides who an attack finds in dozens of places, and in some of them
// it knows no more than a team. The two hooks below are where every hit and
// every effect passes, so they keep a squad unhurt whatever found it.

// A hit asks here whether its victim takes damage: RSI is the victim and RDI the
// description of the hit.
constexpr CodeSite kDamageGateSite{"preparation.damage-gate", 7,
                                   // je rel32
                                   "0F 84"};

constexpr uint64_t kZeroFlag = 1u << 6;

// g_attacker_offset is where the description of a hit names its attacker.
size_t g_attacker_offset = 0;

// DamageGateThunk gives an ally's hit the answer of a victim that takes no
// damage.
void DamageGateThunk(safetyhook::Context& context) {
  if (!g_enabled || !HasSquads()) {
    return;
  }
  auto* const attacker = EntityAt(reinterpret_cast<void*>(context.rdi), g_attacker_offset);
  if (IsAlly(attacker, reinterpret_cast<void*>(context.rsi))) {
    context.rflags |= kZeroFlag;
  }
}

safetyhook::InlineHook* g_add_modifier = nullptr;

// Where a modifier property names the entity it belongs to, and a modifier's
// definition says when the game counts it as a debuff.
size_t g_property_owner_offset = 0;
size_t g_debuff_type_offset = 0;

// The ModifierDebuffType_t value for a debuff in any case.
constexpr uint32_t kDebuffAlways = 1;

// IsAbility returns whether entity is an ability or an item, which AbilityTypes
// can ask.
bool IsAbility(void* entity) {
  const auto schema = SchemaClassOfEntity(entity, ReadLive);
  return schema && SchemaClassDerivesFrom(*schema, "CCitadelBaseAbility");
}

// kHelpfulEffects are for the user's side, although their abilities also name
// enemies as targets, and most name nobody else. Nothing in the game's data
// tells these effects from the ability's harm.
constexpr std::string_view kHelpfulEffects[] = {
    "ability_artist_bamboogrove/groveally/buff",
    "ability_baba_hexing_brew/modifier_baba_brew_barrier",
    "ability_bookworm_knightcharge/buff",
    "ability_nurse_leech_therapy/modifier_nurse_leech_therapy_ally",
    "ability_ratking_standard_bearer/modifier_ratking_flag_ally_aura/"
    "ratking_flag_aura_planted_buff",
    "ability_ratking_standard_bearer/modifier_ratking_flag_aura_carry/ratking_flag_aura_buff",
    "drifter_darkness/modifier_drifter_darkness_target/"
    "modifier_drifter_darkness_target_boundary_unit",
};

// EffectReaches returns whether an effect with this definition may reach a hero
// of pair. ability may be null.
//
// The ability's target types decide: one for enemies only does harm, and one
// that names friends is meant to reach them. The definition says whether the
// game counts the effect as a debuff, but it says no for harm too, as for the
// slow of a gaze, so it counts only for an effect without target types.
bool EffectReaches(HeroPair pair, const void* definition, void* ability) {
  if (pair != HeroPair::kAllies && pair != HeroPair::kRivals) {
    return true;
  }
  if (const char* name = ReadAt<const char*>(definition, kDefinitionNameOffset);
      name != nullptr &&
      std::ranges::find(kHelpfulEffects, std::string_view(name)) != std::end(kHelpfulEffects)) {
    return pair == HeroPair::kAllies;
  }
  if (pair == HeroPair::kRivals) {
    return true;
  }

  const auto types = ability != nullptr && IsAbility(ability) ? AbilityTypes(ability) : 0;
  if ((types & (kFriendlyTypes | kEnemyTypes)) != 0) {
    return (types & kFriendlyTypes) != 0;
  }
  return ReadAt<uint32_t>(definition, g_debuff_type_offset) != kDebuffAlways;
}

// AddModifierThunk refuses an effect that must not reach its target, as the
// game refuses one on an entity that is going away.
void* AddModifierThunk(void* property, void* caster, uint32_t ability, uint32_t subclass,
                       void* definition, void* values, void* source) {
  if (g_enabled && definition != nullptr) {
    auto* const target = HeroBehind(EntityAt(property, g_property_owner_offset), kGameLookup);
    const auto entities = ResolveLiveEntitySystem();
    if (!EffectReaches(PairNow(caster, target), definition,
                       entities ? EntityInstance(*entities, ability) : nullptr)) {
      return nullptr;
    }
  }
  return g_add_modifier->call<void*>(property, caster, ability, subclass, definition, values,
                                     source);
}

// The hooks below run at the places attack_sites.h lists.

using Context = safetyhook::Context;

// kModifierCaster is where a modifier keeps its caster's handle. A signature
// that needs it covers the game's own read.
constexpr size_t kModifierCaster = 0x38;

void* HeroIn(const Context& context, const attack_sites::Operand& operand) {
  auto* object = reinterpret_cast<void*>(context.*operand.reg);
  switch (operand.holds) {
    case attack_sites::Holds::kHero:
      return object;
    case attack_sites::Holds::kAbility:
      return OwnerOf(object);
    case attack_sites::Holds::kModifier:
      return EntityAt(object, kModifierCaster);
    case attack_sites::Holds::kEntry:
      return ReadEntry(context, context.*operand.reg, operand.path);
    case attack_sites::Holds::kModifierEntry: {
      auto* const modifier = ReadEntry(context, context.*operand.reg, operand.path);
      return modifier != nullptr ? EntityAt(modifier, kModifierCaster) : nullptr;
    }
  }
  return nullptr;
}

template <size_t Row>
void PairThunk(Context& context) {
  constexpr const attack_sites::PairSite& row = attack_sites::kPairSites[Row];
  if (!g_enabled) {
    return;
  }

  auto* attacker = HeroIn(context, row.attacker);
  auto* target = HeroIn(context, row.target);
  auto& decides = context.*row.decides;
  if constexpr (row.answer == attack_sites::Answer::kSpare) {
    if (IsSelfOrAlly(attacker, target)) {
      decides = 1;
    }
  } else if (IsRival(attacker, target)) {
    decides = row.answer == attack_sites::Answer::kDiffer ? decides ^ 0xff : 0;
  }
}

template <size_t Row>
void TraceThunk(Context& context) {
  constexpr const attack_sites::TraceSite& row = attack_sites::kTraceSites[Row];
  if (!g_enabled) {
    return;
  }

  auto* attacker = HeroIn(context, row.attacker);
  if (attacker == nullptr || !IsHero(attacker)) {
    return;
  }
  const auto own = TeamLayer(TeamOf(attacker));
  context.*row.visits |= own;
  if constexpr (row.skips != nullptr) {
    context.*row.skips &= ~own;
  }
}

template <size_t Row>
void SearchThunk(Context& context) {
  constexpr const attack_sites::SearchSite& row = attack_sites::kSearchSites[Row];
  if (!g_enabled) {
    return;
  }

  auto* const list = reinterpret_cast<uint8_t*>(context.*row.frame + row.list);
  auto& count = *reinterpret_cast<int32_t*>(list);
  if (count <= 0) {
    return;
  }

  auto* user = HeroBehind(HeroIn(context, row.user), kGameLookup);
  if (user == nullptr) {
    return;
  }
  // An ability that names friendly types too means to find its user.
  if constexpr (row.types != nullptr) {
    if (!LiftsTeamSkip(TeamOf(user), static_cast<uint32_t>(context.*row.types))) {
      return;
    }
  }

  count = DropResults(*reinterpret_cast<void**>(list + 8), count, row.stride,
                      [user](void* entry) { return IsSelfOrAlly(user, EntityAt(entry, 0)); });
}

// kQueryStride is the size of an entry in a query's results, which starts with
// a handle.
constexpr size_t kQueryStride = 12;

// QueryThunk takes everybody a query must not find out of its results. An
// ability that shares its shots or its ticks among its targets would spend some
// on its own caster or on an ally, whom they never hurt.
template <size_t Row>
void QueryThunk(Context& context) {
  constexpr const attack_sites::QuerySite& row = attack_sites::kQuerySites[Row];
  if (!g_enabled) {
    return;
  }

  auto* const list = *reinterpret_cast<uint8_t**>(context.rsp + row.results);
  auto& count = *reinterpret_cast<int32_t*>(list);
  if (count <= 0) {
    return;
  }

  auto* const ability = reinterpret_cast<void*>(context.*row.ability);
  auto* const user = HeroBehind(OwnerOf(ability), kGameLookup);
  if (user == nullptr) {
    return;
  }
  const auto types = AbilityTypes(ability);
  count = DropResults(*reinterpret_cast<void**>(list + 8), count, kQueryStride,
                      [user, types](void* entry) {
                        auto* const found = EntityAt(entry, 0);
                        return found != nullptr && Wrongly(user, found, types);
                      });
}

// Each of these has the thunk of each row.
constexpr auto kPairThunks = []<size_t... Row>(std::index_sequence<Row...>) {
  return std::array<safetyhook::MidHookFn, sizeof...(Row)>{&PairThunk<Row>...};
}(std::make_index_sequence<std::size(attack_sites::kPairSites)>{});
constexpr auto kTraceThunks = []<size_t... Row>(std::index_sequence<Row...>) {
  return std::array<safetyhook::MidHookFn, sizeof...(Row)>{&TraceThunk<Row>...};
}(std::make_index_sequence<std::size(attack_sites::kTraceSites)>{});
constexpr auto kSearchThunks = []<size_t... Row>(std::index_sequence<Row...>) {
  return std::array<safetyhook::MidHookFn, sizeof...(Row)>{&SearchThunk<Row>...};
}(std::make_index_sequence<std::size(attack_sites::kSearchSites)>{});
constexpr auto kQueryThunks = []<size_t... Row>(std::index_sequence<Row...>) {
  return std::array<safetyhook::MidHookFn, sizeof...(Row)>{&QueryThunk<Row>...};
}(std::make_index_sequence<std::size(attack_sites::kQuerySites)>{});

constexpr CodeSite kAbilityQuerySite{"team.ability-query-ignored", 0xf4,
                                     // mov rcx, [rip+?]; mov edx, eax; cmp byte [rcx+0x58], 0
                                     "48 8B 0D ?? ?? ?? ?? 8B D0 80 79 58 00"};
constexpr CodeSite kAuraQuerySite{"team.aura-query", 0xb3,
                                  // mov qword [rsp+0x40], 0; movaps xmm2, xmm6
                                  "48 C7 44 24 40 00 00 00 00 0F 28 D6"};
constexpr CodeSite kAuraTargetSite{"team.aura-targets", 0x20,
                                   // test al, al; jne rel8; mov r9b, 1
                                   "84 C0 75 ?? 41 B1 01"};
constexpr CodeSite kAuraAbilitySite{"team.aura-types", 0x17,
                                    // call rel32; test rax, rax
                                    "E8 ?? ?? ?? ?? 48 85 C0"};

// ResolveSite returns a site's address, or an error when the game's code there
// is not what the hook was written for.
std::expected<uint8_t*, std::string> ResolveSite(const ModuleImage& server, const CodeSite& site) {
  auto match = ResolveSignature(server, site.id);
  if (!match) {
    return std::unexpected(match.error());
  }
  return SiteAddress(site, static_cast<uint8_t*>(*match));
}
#endif

}  // namespace

bool IsFreeForAllHero(void* entity) {
#if defined(_WIN32)
  // Without the team field nobody can be told apart.
  return g_enabled && g_team_offset != 0 && entity != nullptr && IsHero(entity);
#else
  (void)entity;
  return false;
#endif
}

bool IsSquadOwn(void* shooter, void* entity) {
#if defined(_WIN32)
  if (!g_enabled || g_team_offset == 0 || shooter == nullptr || entity == nullptr ||
      TeamOf(shooter) != TeamOf(entity)) {
    return false;
  }
  auto* const hero = HeroBehind(entity, kGameLookup);
  return hero != nullptr && IsSelfOrAlly(shooter, hero);
#else
  (void)shooter;
  (void)entity;
  return false;
#endif
}

struct FreeForAllRelations::Impl {
#if defined(_WIN32)
  safetyhook::InlineHook classify;
  safetyhook::InlineHook filter;
  safetyhook::InlineHook collision;
  // The rest tell one teammate from another. Each is empty when the game does
  // not support it.
  safetyhook::InlineHook check;
  std::array<safetyhook::MidHook, std::size(attack_sites::kPairSites)> pairs;
  std::array<safetyhook::MidHook, std::size(attack_sites::kTraceSites)> traces;
  std::array<safetyhook::MidHook, std::size(attack_sites::kSearchSites)> searches;
  safetyhook::MidHook ability_query;
  std::array<safetyhook::MidHook, std::size(attack_sites::kQuerySites)> queries;
  safetyhook::MidHook aura_query;
  safetyhook::MidHook aura_target;
  safetyhook::MidHook contact;
  safetyhook::MidHook damage_gate;
  safetyhook::InlineHook add_modifier;

  ~Impl() {
    if (g_classify != &classify) {
      return;
    }
    g_enabled = false;
    add_modifier.reset();
    damage_gate.reset();
    contact.reset();
    aura_target.reset();
    aura_query.reset();
    for (auto& query : queries) {
      query.reset();
    }
    ability_query.reset();
    for (auto& search : searches) {
      search.reset();
    }
    for (auto& trace : traces) {
      trace.reset();
    }
    for (auto& pair : pairs) {
      pair.reset();
    }
    check.reset();
    collision.reset();
    filter.reset();
    classify.reset();
    g_classify = nullptr;
    g_filter = nullptr;
    g_collision = nullptr;
    g_check = nullptr;
    g_add_modifier = nullptr;
    g_aura_types = nullptr;
    g_aura_ability = nullptr;
  }

  // InstallCheck adds its hook after the classifier is hooked, or returns why
  // the game stays without it.
  std::expected<void, std::string> InstallCheck(const ModuleImage& server);
  // InstallAddModifier does the same for the hook on every new effect.
  std::expected<void, std::string> InstallAddModifier(const ModuleImage& server);
#endif
};

#if defined(_WIN32)
std::expected<void, std::string> FreeForAllRelations::Impl::InstallCheck(
    const ModuleImage& server) {
  auto address = ResolveSignature(server, "team.check-target");
  if (!address) {
    return std::unexpected(address.error());
  }
  auto hook = safetyhook::create_inline(*address, reinterpret_cast<void*>(&CheckThunk),
                                        safetyhook::InlineHook::StartDisabled);
  if (!hook) {
    return std::unexpected("team.check-target hook creation failed");
  }
  check = std::move(hook);
  g_check = &check;
  if (auto enabled = check.enable(); !enabled) {
    return std::unexpected("team.check-target hook activation failed");
  }
  return {};
}

std::expected<void, std::string> FreeForAllRelations::Impl::InstallAddModifier(
    const ModuleImage& server) {
  auto address = ResolveSignature(server, "modifier.add");
  if (!address) {
    return std::unexpected(address.error());
  }
  auto hook = safetyhook::create_inline(*address, reinterpret_cast<void*>(&AddModifierThunk),
                                        safetyhook::InlineHook::StartDisabled);
  if (!hook) {
    return std::unexpected("modifier.add hook creation failed");
  }
  add_modifier = std::move(hook);
  g_add_modifier = &add_modifier;
  if (auto enabled = add_modifier.enable(); !enabled) {
    return std::unexpected("modifier.add hook activation failed");
  }
  return {};
}

namespace {

// InstallAt hooks the middle of a function, or returns why the game stays
// without the hook.
std::expected<void, std::string> InstallAt(const ModuleImage& server, const CodeSite& site,
                                           safetyhook::MidHookFn thunk,
                                           safetyhook::MidHook& installed) {
  auto address = ResolveSite(server, site);
  if (!address) {
    return std::unexpected(address.error());
  }
  auto hook = safetyhook::create_mid(*address, thunk, safetyhook::MidHook::StartDisabled);
  if (!hook) {
    return std::unexpected(std::string(site.id) + " hook creation failed");
  }
  installed = std::move(hook);
  if (auto enabled = installed.enable(); !enabled) {
    return std::unexpected(std::string(site.id) + " hook activation failed");
  }
  return {};
}

// ResolveAuraReads finds what the aura thunks call.
std::expected<void, std::string> ResolveAuraReads(const ModuleImage& server) {
  auto types = ResolveSignature(server, kAuraAbilitySite.id);
  if (!types) {
    return std::unexpected(types.error());
  }
  auto call = ResolveSite(server, kAuraAbilitySite);
  if (!call) {
    return std::unexpected(call.error());
  }

  // A rel32 call counts from the instruction after its five bytes.
  int32_t distance = 0;
  std::memcpy(&distance, *call + 1, sizeof(distance));
  g_aura_ability = reinterpret_cast<void* (*)(void*)>(*call + 5 + distance);
  g_aura_types = reinterpret_cast<uint32_t (*)(void*)>(*types);
  return {};
}

// ResolveFields finds where the server keeps each of fields.
std::expected<void, std::string> ResolveFields(std::span<const SchemaOffset> fields) {
  auto schema = ResolveSchemaSystem();
  if (!schema) {
    return std::unexpected(schema.error());
  }
  return ResolveSchemaOffsets(*schema, "server.dll", fields);
}

}  // namespace
#endif

FreeForAllRelations::FreeForAllRelations(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

FreeForAllRelations::FreeForAllRelations(FreeForAllRelations&&) noexcept = default;
FreeForAllRelations& FreeForAllRelations::operator=(FreeForAllRelations&&) noexcept = default;
FreeForAllRelations::~FreeForAllRelations() = default;

void FreeForAllRelations::SetEnabled(bool enabled) {
#if defined(_WIN32)
  g_enabled = enabled;
#else
  (void)enabled;
#endif
}

std::expected<FreeForAllRelations, std::string> FreeForAllRelations::Install(
    const ModuleImage& server) {
#if defined(_WIN32)
  // Install once.
  if (g_classify) {
    return std::unexpected("free-for-all relations are already installed");
  }

  // Resolve every target and create each hook disabled, so a failure leaves
  // the game stock.
  struct Target {
    const char* id;
    void* thunk;
    safetyhook::InlineHook Impl::* hook;
  };

  const Target targets[] = {
      {"team.classify-target", reinterpret_cast<void*>(&ClassifyThunk), &Impl::classify},
      {"team.ability-query-filter", reinterpret_cast<void*>(&FilterThunk), &Impl::filter},
      {"team.collision", reinterpret_cast<void*>(&CollisionThunk), &Impl::collision},
  };
  auto impl = std::make_unique<Impl>();
  for (const auto& target : targets) {
    auto address = ResolveSignature(server, target.id);
    if (!address) {
      return std::unexpected(address.error());
    }
    auto hook =
        safetyhook::create_inline(*address, target.thunk, safetyhook::InlineHook::StartDisabled);
    if (!hook) {
      return std::unexpected(std::string(target.id) + " hook creation failed");
    }
    (*impl).*target.hook = std::move(hook);
  }

  // Publish the thunk state and enable.
  g_classify = &impl->classify;
  g_filter = &impl->filter;
  g_collision = &impl->collision;
  for (const auto& target : targets) {
    if (auto enabled = ((*impl).*target.hook).enable(); !enabled) {
      return std::unexpected(std::string(target.id) + " hook activation failed");
    }
  }

  // Telling teammates apart is an addition: without it free-for-all still
  // runs, and the log says what the match loses.
  const SchemaOffset pair[] = {
      {"CBaseEntity", "m_iTeamNum", 1, &g_team_offset},
      {"CBaseEntity", "m_hOwnerEntity", 4, &g_owner_offset},
  };
  const auto fields = ResolveFields(pair);
  const auto report = [&](const std::expected<void, std::string>& installed, const char* loss) {
    ReportLoss(std::cerr, installed, loss);
  };
  report(fields ? impl->InstallCheck(server) : fields,
         "an ability may hit its own caster or help a rival");

  const auto install = [&](const std::expected<void, std::string>& ready, const auto& rows,
                           const auto& thunks, auto& hooks) {
    InstallRows(rows, std::cerr, [&](size_t row) {
      return ready ? InstallAt(server, rows[row].site, thunks[row], hooks[row]) : ready;
    });
  };
  install(fields, attack_sites::kPairSites, kPairThunks, impl->pairs);
  install(fields, attack_sites::kTraceSites, kTraceThunks, impl->traces);
  install(fields, attack_sites::kSearchSites, kSearchThunks, impl->searches);
  const auto query =
      fields ? InstallAt(server, kAbilityQuerySite, &AbilityQueryThunk, impl->ability_query)
             : fields;
  report(query, "an ability's area may hit its own caster");
  install(query, attack_sites::kQuerySites, kQueryThunks, impl->queries);
  const auto auras = fields ? ResolveAuraReads(server) : fields;
  report(auras ? InstallAt(server, kAuraQuerySite, &AuraQueryThunk, impl->aura_query) : auras,
         "an aura may hit its own carrier");
  report(auras ? InstallAt(server, kAuraTargetSite, &AuraTargetThunk, impl->aura_target) : auras,
         "an aura may hit its own caster");

  report(fields ? InstallAt(server, kContactSite, &ContactThunk, impl->contact) : fields,
         "a squad's projectiles stop at the squad");
  const SchemaOffset hit[] = {{"CTakeDamageInfo", "m_hAttacker", 4, &g_attacker_offset}};
  const auto hits = fields ? ResolveFields(hit) : fields;
  report(hits ? InstallAt(server, kDamageGateSite, &DamageGateThunk, impl->damage_gate) : hits,
         "an area attack may hurt a squad");
  const SchemaOffset effect[] = {
      {"CModifierProperty", "m_hOwner", 4, &g_property_owner_offset},
      {"CModifierVData", "m_eDebuffType", 4, &g_debuff_type_offset},
  };
  const auto effects = fields ? ResolveFields(effect) : fields;
  report(effects ? impl->InstallAddModifier(server) : effects,
         "an area attack may stun or slow a squad, and some help reaches rivals");
  return FreeForAllRelations(std::move(impl));

#else
  // Other platforms have no native server.
  (void)server;
  return std::unexpected("free-for-all relations require the Windows host");
#endif
}

}  // namespace modlock::gameinterop
