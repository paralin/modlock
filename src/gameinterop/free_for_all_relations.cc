#include "modlock/gameinterop/free_for_all_relations.h"

#include <array>
#include <cstdint>
#include <cstring>
#include <iostream>
#include <iterator>
#include <utility>

#if defined(_WIN32)
#include <safetyhook.hpp>
#endif

#include "code_site.h"
#include "free_for_all_hero.h"
#include "hero_pair.h"
#include "list_entry.h"
#include "modlock/gameinterop/entity_abi.h"
#include "result_list.h"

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

constexpr HeroLookup kGameLookup{&IsHero, &OwnerOf, &TeamOf};

uint32_t ClassifyThunk(void* target, uint32_t team) {
  const auto kind = g_classify->call<uint32_t>(target, team);
  if (!g_enabled || kind != kFriendlyHero) {
    return kind;
  }

  // Of the caster's own team, only the caster and its summons are its friends.
  switch (PairOf(g_caster, target, static_cast<int>(team), kGameLookup)) {
    case HeroPair::kSelf:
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

// IsRival returns whether free-for-all makes target, a hero on attacker's team,
// its rival. Either may be null.
bool IsRival(void* attacker, void* target) {
  return g_enabled && target != nullptr &&
         PairOf(attacker, target, TeamOf(target), kGameLookup) == HeroPair::kRivals;
}

// LiftsTeamSkip returns whether free-for-all makes a query visit its own team:
// it names enemy types only, which the stock filter answers by skipping the
// team's layer. A query that names friendly types visits it already.
bool LiftsTeamSkip(int team, uint32_t types) {
  return g_enabled && TeamLayer(team) != 0 && (types & kFriendlyTypes) == 0 &&
         (types & kEnemyTypes) != 0;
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
// no longer matches and neither hook is installed.
uint32_t AbilityTypes(void* ability) {
  constexpr size_t kSlot = 0xa58 / sizeof(void*);
  return (*static_cast<uint32_t (***)(void*)>(ability))[kSlot](ability);
}

// Where an ability's area query returns, these stack arguments still name the
// ignored entity and the list of results: a count, and at +8 the entries, which
// start with a handle.
constexpr size_t kAbilityQueryResults = 0x108;
constexpr size_t kAbilityQueryStride = 12;

// AbilityResultsThunk runs where an ability's area query is about to return:
// RBX is the ability and EBP the team. A query has room for one ignored entity,
// and some abilities name their projectile there. The hero then comes out of
// the results instead.
void AbilityResultsThunk(safetyhook::Context& context) {
  if (!g_enabled) {
    return;
  }

  auto* const list = *reinterpret_cast<uint8_t**>(context.rsp + kAbilityQueryResults);
  auto& count = *reinterpret_cast<int32_t*>(list);
  if (count <= 0) {
    return;
  }

  auto* const ability = reinterpret_cast<void*>(context.rbx);
  const auto team = static_cast<int>(context.rbp);
  auto* const user = QueryHero(HeroBehind(OwnerOf(ability), kGameLookup), team);
  if (user == nullptr || user == *reinterpret_cast<void**>(context.rsp + kAbilityQueryIgnored) ||
      !LiftsTeamSkip(team, AbilityTypes(ability))) {
    return;
  }
  count = DropResults(*reinterpret_cast<void**>(list + 8), count, kAbilityQueryStride,
                      [user](void* entry) { return EntityAt(entry, 0) == user; });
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
// only leaves out the hero that owns its ability. It still affects a rival that
// carries it, because the game hurts the enemy an aura was put on.
//
// An aura that deals damage from its own search does not come through here.
void AuraTargetThunk(safetyhook::Context& context) {
  if (!g_enabled) {
    return;
  }

  auto* aura = reinterpret_cast<void*>(context.rbx);
  auto* target = reinterpret_cast<void*>(context.rsi);
  if (!LiftsTeamSkip(TeamOf(target), g_aura_types(aura))) {
    return;
  }

  // IsHero takes the classifier's lock, so it is asked last, and only about a
  // target the ability belongs to.
  auto* ability = g_aura_ability(aura);
  if (ability != nullptr && Belongs(OwnerOf(ability), target, kGameLookup) && IsHero(target)) {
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

void CollisionThunk(void* entity, bool keep_own_team) {
  g_collision->call<void>(entity, keep_own_team || g_enabled);
}

// Some attacks decide for themselves who is on the attacker's team, past every
// check above. kPairSites has a row for each place that asks about two heroes,
// and kTraceSites one for each trace that names the teams it visits. When a
// game update moves one, the log names what the match loses, and its signature
// and its row are all there is to mend.

using Context = safetyhook::Context;
using Register = uintptr_t Context::*;

// Holds is what a register points at: a hero, an ability it owns, a modifier it
// cast, or the start of the path to a hero that no register holds.
enum class Holds { kHero, kAbility, kModifier, kEntry };

struct Operand {
  Register reg;
  Holds holds = Holds::kHero;
  // For kEntry. A signature covers the game's own read along the same path.
  EntryPath<Context> path = {};
};

// kModifierCaster is where a modifier keeps its caster's handle. A signature
// that needs it covers the game's own read.
constexpr size_t kModifierCaster = 0x38;

// Answer is what PairThunk makes of the register that decides. The game reads
// that value for nothing but this decision.
enum class Answer {
  // For rivals. The low byte is one of two teams about to be compared: make
  // them differ.
  kDiffer,
  // For rivals. The register is a friend's yes, or whom the game is about to
  // ask about: clear it, because nobody is a friend of null.
  kClear,
  // For an attacker that found itself. The register is null unless the game has
  // a reason to spare the target: give it one.
  kSpare,
};

struct PairSite {
  CodeSite site;
  Operand attacker;
  Operand target;
  Register decides;
  Answer answer;
  const char* loss;
};

constexpr PairSite kPairSites[] = {
    // cmp [rsi+?], al
    {{"team.melee-compare", 0, "38 86"},
     {&Context::rdi},
     {&Context::rsi},
     &Context::rax,
     Answer::kDiffer,
     "melee does not hurt a rival"},
    // cmp bl, [rax+?]
    {{"team.uppercut-search", 0x10, "3A 98"},
     {&Context::rax},
     {&Context::rdi},
     &Context::rbx,
     Answer::kDiffer,
     "Bebop's uppercut leaves out rivals"},
    // cmp [rsi+?], al
    {{"team.uppercut-damage", 0xb0, "38 86"},
     {&Context::rbx},
     {&Context::rsi},
     &Context::rax,
     Answer::kDiffer,
     "Bebop's uppercut does not hurt a rival"},
    // cmp bl, [rax+?]
    {{"team.uppercut-toss", 0xf, "3A 98"},
     {&Context::rax},
     {&Context::rsi},
     &Context::rbx,
     Answer::kDiffer,
     "Bebop's uppercut tosses a rival like a friend"},
    // mov rcx, r10; call r11
    {{"team.uppercut-landing", 0x7f, "49 8B CA 41 FF D3"},
     {&Context::rdx},
     {&Context::r10},
     &Context::rdx,
     Answer::kClear,
     "Bebop's uppercut leaves no debuff on a rival"},
    // test rax, rax; jne rel32
    {{"team.uppercut-blast", 0x24, "48 85 C0 0F 85"},
     {&Context::rsi, Holds::kModifier},
     {&Context::r14},
     &Context::rax,
     Answer::kSpare,
     "Bebop's uppercut may hurt Bebop where its target lands"},
    // cmp [rdi+?], al
    {{"team.sticky-bomb-compare", 0x6d, "38 87"},
     {&Context::rdx},
     {&Context::rdi},
     &Context::rax,
     Answer::kDiffer,
     "Bebop's bomb does not hurt a rival"},
    // mov rdx, [r14]; mov rcx, r14; movzx r12d, al
    {{"team.hook-friend", 0xf, "49 8B 16 49 8B CE 44 0F B6 E0"},
     {&Context::r15, Holds::kAbility},
     {&Context::r14},
     &Context::rax,
     Answer::kClear,
     "Bebop's hook misses a rival"},
    // cmp bl, [rax+?]
    {{"team.hook-target", 0x7e, "3A 98"},
     {&Context::rsi, Holds::kModifier},
     {&Context::rax},
     &Context::rbx,
     Answer::kDiffer,
     "Bebop's hook does not hurt a rival"},
    // mov rdx, rax; mov rcx, rsi; call rbx
    {{"team.hook-states", 0x12, "48 8B D0 48 8B CE FF D3"},
     {&Context::rsi},
     {&Context::rax},
     &Context::rax,
     Answer::kClear,
     "Bebop's hook pulls a rival like a friend"},
    // cmp sil, [rax+?]
    {{"team.ice-beam-hits", 0x2e, "40 3A B0"},
     {&Context::rax},
     {&Context::rbp, Holds::kEntry, {0x750, &Context::r15, 8}},
     &Context::rsi,
     Answer::kDiffer,
     "Kelvin's beam does not hurt a rival"},
    // cmp bl, [rax+?]
    {{"team.flame-hits", 0x1a, "3A 98"},
     {&Context::rax},
     {&Context::rdi, Holds::kEntry, {.field = 8}},
     &Context::rbx,
     Answer::kDiffer,
     "Deadman Danny's flames hardly hurt a rival"},
    // cmp bl, [rax+?]
    {{"team.bomb-hit", 0x17, "3A 98"},
     {&Context::rax},
     {&Context::rdi, Holds::kEntry, {.field = 0x20}},
     &Context::rbx,
     Answer::kDiffer,
     "The Doorman's bomb does not hurt a rival it touches"},
    // cmp bl, [rax+?]
    {{"team.bomb-blast", 0xf, "3A 98"},
     {&Context::rax},
     {&Context::rdi},
     &Context::rbx,
     Answer::kDiffer,
     "The Doorman's bomb does not hurt a rival when it explodes"},
    // cmp bl, [rax+?]
    {{"team.flashbang-blast", 0xf, "3A 98"},
     {&Context::rax},
     {&Context::rdi},
     &Context::rbx,
     Answer::kDiffer,
     "Venator's flashbang burns a rival, but its blast does not hurt him"},
    // call rel32; cmp [rax+?], bl
    {{"team.static-charge-blast", 0x20, "E8 ?? ?? ?? ?? 38 98"},
     {&Context::rax},
     {&Context::rsi},
     &Context::rbx,
     Answer::kDiffer,
     "Seven's static charge does not hurt the rival that carries it"},
    // cmp bl, [rax+?]
    {{"team.cart-hit", 0x22, "3A 98"},
     {&Context::rax},
     {&Context::r13},
     &Context::rbx,
     Answer::kDiffer,
     "The Doorman's cart does not hurt a rival"},
    // cmp [rbx+?], al
    {{"team.time-wall-target", 0x34, "38 83"},
     {&Context::r8},
     {&Context::rbx},
     &Context::rax,
     Answer::kDiffer,
     "Paradox's wall does not affect a rival"},
    // mov rcx, r13; call rel32
    {{"team.life-drain-target", 0x16, "49 8B CD E8"},
     {&Context::r13, Holds::kAbility},
     {&Context::rcx},
     &Context::r12,
     Answer::kDiffer,
     "Lady Geist cannot drain a rival"},
    // call rel32; mov rcx, r14; movzx r12d, [rax+?]
    {{"team.life-drain-tick", 0x15, "E8 ?? ?? ?? ?? 49 8B CE 44 0F B6 A0"},
     {&Context::r14, Holds::kModifier},
     {&Context::rax},
     &Context::r15,
     Answer::kDiffer,
     "Lady Geist's drain gives a rival her health"},
    // cmp edx, -1; je rel8
    {{"team.life-drain-heal", 0x17, "83 FA FF 74"},
     {&Context::rdi, Holds::kModifier},
     {&Context::rax},
     &Context::r10,
     Answer::kDiffer,
     "Lady Geist gets no health from draining a rival"},
    // cmp edx, -1; je rel8
    {{"team.life-drain-beam", 0x1a, "83 FA FF 74"},
     {&Context::rdi, Holds::kModifier},
     {&Context::rax},
     &Context::r10,
     Answer::kDiffer,
     "the beam of Lady Geist's drain on a rival flows the wrong way"},
};

// TraceSite is where an attack that belongs to a hero sets up a trace. The game
// lists the enemy teams' collision layers to visit, and may list the attacker's
// own to skip. The trace ignores the attacker, and the game checks what it hits
// against the ability's target types, which drops the team's troopers and
// summons.
struct TraceSite {
  CodeSite site;
  Operand attacker;
  // A register whose bits join the layers visited.
  Register visits;
  // A register whose bits join the layers skipped, or null.
  Register skips;
  const char* loss;
};

constexpr TraceSite kTraceSites[] = {
    // mov rcx, r14; or rbx, 2
    {{"team.strike-layers", 0x1b, "49 8B CE 48 83 CB 02"},
     {&Context::r14, Holds::kAbility},
     &Context::rbx,
     nullptr,
     "Lash's ground strike does not hurt a rival"},
    // or [rbp-8], rax; or rcx, rdx
    {{"team.lunge-layers", 0x2e, "48 09 45 F8 48 0B CA"},
     {&Context::rsi, Holds::kAbility},
     &Context::rax,
     &Context::rcx,
     "Apollo's lunge does not hurt a rival"},
    // or rbx, rax; mov byte [rsp+0x78], 3
    {{"team.dash-layers", 0x5f, "48 0B D8 C6 44 24 78 03"},
     {&Context::r15, Holds::kAbility},
     &Context::rbx,
     nullptr,
     "Shiv's dash does not hurt a rival"},
};

// SearchSite is where an ability has just searched an area by itself, without a
// word about its own user. Lifting the team skip makes such a search find the
// user, so the row takes that hero out of the results. Whom the game told the
// search to ignore stays ignored.
//
// The list is a count, and at +8 the address of the entries. An entry starts
// with the entity's handle.
struct SearchSite {
  CodeSite site;
  Operand user;
  // The register and the offset from it that lead to the list on the stack.
  Register frame;
  int32_t list;
  size_t stride;
  // Holds the target types the search named, or null when it always names enemy
  // types only.
  Register types;
  const char* loss;
};

constexpr SearchSite kSearchSites[] = {
    // cmp [rbp-0x10], r15d; je rel32
    {{"team.pulse-search", 0x1f, "44 39 7D F0 0F 84"},
     {&Context::r14, Holds::kAbility},
     &Context::rbp,
     -0x10,
     12,
     &Context::rdi,
     "Torment Pulse finds its own user"},
    // mov rcx, rsi; call rel32
    {{"team.pulse-grenade-search", 0x24, "48 8B CE E8"},
     {&Context::rsi, Holds::kModifier},
     &Context::rbp,
     -0x60,
     4,
     nullptr,
     "Paradox's grenade finds Paradox"},
    // movsd xmm0, [rbx+?]
    {{"team.scrap-grenade-search", 0x30, "F2 0F 10 83"},
     {&Context::rbx, Holds::kAbility},
     &Context::rbp,
     -0x70,
     4,
     nullptr,
     "Rat King's grenade flies back to Rat King"},
};

void* HeroIn(const Context& context, const Operand& operand) {
  auto* object = reinterpret_cast<void*>(context.*operand.reg);
  switch (operand.holds) {
    case Holds::kHero:
      return object;
    case Holds::kAbility:
      return OwnerOf(object);
    case Holds::kModifier:
      return EntityAt(object, kModifierCaster);
    case Holds::kEntry:
      return ReadEntry(context, context.*operand.reg, operand.path);
  }
  return nullptr;
}

template <size_t Row>
void PairThunk(Context& context) {
  constexpr const PairSite& row = kPairSites[Row];
  if (!g_enabled) {
    return;
  }

  auto* attacker = HeroIn(context, row.attacker);
  auto* target = HeroIn(context, row.target);
  auto& decides = context.*row.decides;
  if constexpr (row.answer == Answer::kSpare) {
    if (attacker != nullptr && attacker == target) {
      decides = 1;
    }
  } else if (IsRival(attacker, target)) {
    decides = row.answer == Answer::kDiffer ? decides ^ 0xff : 0;
  }
}

template <size_t Row>
void TraceThunk(Context& context) {
  constexpr const TraceSite& row = kTraceSites[Row];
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
  constexpr const SearchSite& row = kSearchSites[Row];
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
                      [user](void* entry) { return EntityAt(entry, 0) == user; });
}

// Each of these has the thunk of each row.
constexpr auto kPairThunks = []<size_t... Row>(std::index_sequence<Row...>) {
  return std::array<safetyhook::MidHookFn, sizeof...(Row)>{&PairThunk<Row>...};
}(std::make_index_sequence<std::size(kPairSites)>{});
constexpr auto kTraceThunks = []<size_t... Row>(std::index_sequence<Row...>) {
  return std::array<safetyhook::MidHookFn, sizeof...(Row)>{&TraceThunk<Row>...};
}(std::make_index_sequence<std::size(kTraceSites)>{});
constexpr auto kSearchThunks = []<size_t... Row>(std::index_sequence<Row...>) {
  return std::array<safetyhook::MidHookFn, sizeof...(Row)>{&SearchThunk<Row>...};
}(std::make_index_sequence<std::size(kSearchSites)>{});

constexpr CodeSite kAbilityQuerySite{"team.ability-query-ignored", 0xf4,
                                     // mov rcx, [rip+?]; mov edx, eax; cmp byte [rcx+0x58], 0
                                     "48 8B 0D ?? ?? ?? ?? 8B D0 80 79 58 00"};
constexpr CodeSite kAbilityResultsSite{"team.ability-query-results", 0x1d,
                                       // lea r11, [rsp+0xd0]; mov rbx, [r11+0x18]
                                       "4C 8D 9C 24 D0 00 00 00 49 8B 5B 18"};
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

struct FreeForAllRelations::Impl {
#if defined(_WIN32)
  safetyhook::InlineHook classify;
  safetyhook::InlineHook filter;
  safetyhook::InlineHook collision;
  // The rest tell one teammate from another. Each is empty when the game does
  // not support it.
  safetyhook::InlineHook check;
  std::array<safetyhook::MidHook, std::size(kPairSites)> pairs;
  std::array<safetyhook::MidHook, std::size(kTraceSites)> traces;
  std::array<safetyhook::MidHook, std::size(kSearchSites)> searches;
  safetyhook::MidHook ability_query;
  safetyhook::MidHook ability_results;
  safetyhook::MidHook aura_query;
  safetyhook::MidHook aura_target;

  ~Impl() {
    if (g_classify != &classify) {
      return;
    }
    g_enabled = false;
    aura_target.reset();
    aura_query.reset();
    ability_results.reset();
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
    g_aura_types = nullptr;
    g_aura_ability = nullptr;
  }

  // InstallCheck adds its hook after the classifier is hooked, or returns why
  // the game stays without it.
  std::expected<void, std::string> InstallCheck(const ModuleImage& server);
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

// ResolvePairFields finds the entity fields a pair is decided from.
std::expected<void, std::string> ResolvePairFields() {
  auto schema = ResolveSchemaSystem();
  if (!schema) {
    return std::unexpected(schema.error());
  }
  const SchemaOffset fields[] = {
      {"CBaseEntity", "m_iTeamNum", 1, &g_team_offset},
      {"CBaseEntity", "m_hOwnerEntity", 4, &g_owner_offset},
  };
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
  const auto fields = ResolvePairFields();
  const auto report = [&](const std::expected<void, std::string>& installed, const char* loss) {
    ReportLoss(std::cerr, installed, loss);
  };
  report(fields ? impl->InstallCheck(server) : fields,
         "an ability may hit its own caster or help a rival");

  const auto install = [&](const auto& rows, const auto& thunks, auto& hooks) {
    InstallRows(rows, std::cerr, [&](size_t row) {
      return fields ? InstallAt(server, rows[row].site, thunks[row], hooks[row]) : fields;
    });
  };
  install(kPairSites, kPairThunks, impl->pairs);
  install(kTraceSites, kTraceThunks, impl->traces);
  install(kSearchSites, kSearchThunks, impl->searches);
  const auto query =
      fields ? InstallAt(server, kAbilityQuerySite, &AbilityQueryThunk, impl->ability_query)
             : fields;
  report(query, "an ability's area may hit its own caster");
  report(query ? InstallAt(server, kAbilityResultsSite, &AbilityResultsThunk, impl->ability_results)
               : query,
         "a projectile's blast may hit its own caster");
  const auto auras = fields ? ResolveAuraReads(server) : fields;
  report(auras ? InstallAt(server, kAuraQuerySite, &AuraQueryThunk, impl->aura_query) : auras,
         "an aura may hit its own carrier");
  report(auras ? InstallAt(server, kAuraTargetSite, &AuraTargetThunk, impl->aura_target) : auras,
         "an aura may hit its own caster");
  return FreeForAllRelations(std::move(impl));

#else
  // Other platforms have no native server.
  (void)server;
  return std::unexpected("free-for-all relations require the Windows host");
#endif
}

}  // namespace modlock::gameinterop
