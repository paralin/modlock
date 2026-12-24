#include "modlock/gameinterop/free_for_all_relations.h"

#include <cstdint>
#include <cstring>
#include <iostream>
#include <span>
#include <utility>

#if defined(_WIN32)
#include <safetyhook.hpp>
#endif

#include "code_bytes.h"
#include "free_for_all_hero.h"
#include "hero_pair.h"
#include "modlock/gameinterop/entity_abi.h"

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

// The CBaseEntity fields a pair is decided from, set before the check and melee
// hooks.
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

void* OwnerOf(void* entity) {
  const auto entities = ResolveLiveEntitySystem();
  if (!entities) {
    return nullptr;
  }
  uint32_t handle = kInvalidEHandleIndex;
  std::memcpy(&handle, static_cast<const uint8_t*>(entity) + g_owner_offset, sizeof(handle));
  return EntityInstance(*entities, handle);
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

// MeleeThunk runs where a melee hit compares its attacker's team in AL with its
// target's, and does no damage when they match. RDI is the attacking hero and
// RSI the target. The game loads EAX again before it reads it, so a changed AL
// reaches this comparison alone.
void MeleeThunk(safetyhook::Context& context) {
  auto* target = reinterpret_cast<void*>(context.rsi);
  const int team = static_cast<uint8_t>(context.rax);
  if (!g_enabled || team != TeamOf(target)) {
    return;
  }
  if (PairOf(reinterpret_cast<void*>(context.rdi), target, team, kGameLookup) ==
      HeroPair::kRivals) {
    context.rax ^= 0xff;
  }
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

// g_aura_ability returns the ability an aura came from, or null.
void* (*g_aura_ability)(void* aura) = nullptr;

// AuraQueryThunk runs where an aura is about to search around its carrier: RBX
// is the aura, RAX the carrier, EDI the target types and R9 the ignored
// entity. R9 is always null here, because the instruction before the hook is
// xor r9d, r9d and the signature covers it. One query ignores one entity, so an
// aura that a rival carries can still reach the hero that cast it.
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

// CodeSite is a place inside a game function: a signature, the offset from its
// first byte and the instructions there.
struct CodeSite {
  const char* id;
  size_t offset;
  std::span<const int16_t> code;
};

// mov rcx, [rip+?]; mov edx, eax; cmp byte [rcx+0x58], 0
constexpr int16_t kAbilityQueryCode[] = {0x48, 0x8b, 0x0d, kAnyByte, kAnyByte, kAnyByte, kAnyByte,
                                         0x8b, 0xd0, 0x80, 0x79,     0x58,     0x00};
// mov qword [rsp+0x40], 0; movaps xmm2, xmm6
constexpr int16_t kAuraQueryCode[] = {0x48, 0xc7, 0x44, 0x24, 0x40, 0x00,
                                      0x00, 0x00, 0x00, 0x0f, 0x28, 0xd6};
// call rel32; test rax, rax
constexpr int16_t kAuraAbilityCode[] = {0xe8,     kAnyByte, kAnyByte, kAnyByte,
                                        kAnyByte, 0x48,     0x85,     0xc0};
// cmp [rsi+?], al
constexpr int16_t kMeleeCode[] = {0x38, 0x86};

constexpr CodeSite kMeleeSite{"team.melee-compare", 0, kMeleeCode};
constexpr CodeSite kAbilityQuerySite{"team.ability-query-ignored", 0xf4, kAbilityQueryCode};
constexpr CodeSite kAuraQuerySite{"team.aura-query", 0xb3, kAuraQueryCode};
constexpr CodeSite kAuraAbilitySite{"team.aura-query", 0x47, kAuraAbilityCode};

// ResolveSite returns a site's address, or an error when the game's code there
// is not what the hook was written for.
std::expected<uint8_t*, std::string> ResolveSite(const ModuleImage& server, const CodeSite& site) {
  auto match = ResolveSignature(server, site.id);
  if (!match) {
    return std::unexpected(match.error());
  }
  auto* address = static_cast<uint8_t*>(*match) + site.offset;
  if (!CodeMatches(address, site.code)) {
    return std::unexpected(std::string(site.id) + " has other code at its hook");
  }
  return address;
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
  safetyhook::MidHook melee;
  safetyhook::MidHook ability_query;
  safetyhook::MidHook aura_query;

  ~Impl() {
    if (g_classify != &classify) {
      return;
    }
    g_enabled = false;
    aura_query.reset();
    ability_query.reset();
    melee.reset();
    check.reset();
    collision.reset();
    filter.reset();
    classify.reset();
    g_classify = nullptr;
    g_filter = nullptr;
    g_collision = nullptr;
    g_check = nullptr;
    g_aura_ability = nullptr;
  }

  // InstallCheck and InstallAuraQuery add their hook after the classifier is
  // hooked, or return why the game stays without it.
  std::expected<void, std::string> InstallCheck(const ModuleImage& server);
  std::expected<void, std::string> InstallAuraQuery(const ModuleImage& server);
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

}  // namespace

std::expected<void, std::string> FreeForAllRelations::Impl::InstallAuraQuery(
    const ModuleImage& server) {
  auto call = ResolveSite(server, kAuraAbilitySite);
  if (!call) {
    return std::unexpected(call.error());
  }

  // A rel32 call counts from the instruction after its five bytes.
  int32_t distance = 0;
  std::memcpy(&distance, *call + 1, sizeof(distance));
  g_aura_ability = reinterpret_cast<void* (*)(void*)>(*call + 5 + distance);
  return InstallAt(server, kAuraQuerySite, &AuraQueryThunk, aura_query);
}

namespace {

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
  const auto report = [](const std::expected<void, std::string>& installed, const char* loss) {
    if (!installed) {
      std::cerr << "[modlock] free-for-all: " << installed.error() << "; " << loss << "\n";
    }
  };
  report(fields ? impl->InstallCheck(server) : fields,
         "an ability may hit its own caster or help a rival");
  report(fields ? InstallAt(server, kMeleeSite, &MeleeThunk, impl->melee) : fields,
         "melee does not hurt a hero on the same team");
  report(fields ? InstallAt(server, kAbilityQuerySite, &AbilityQueryThunk, impl->ability_query)
                : fields,
         "an ability's area may hit its own caster");
  report(fields ? impl->InstallAuraQuery(server) : fields, "an aura may hit its own caster");
  return FreeForAllRelations(std::move(impl));

#else
  // Other platforms have no native server.
  (void)server;
  return std::unexpected("free-for-all relations require the Windows host");
#endif
}

}  // namespace modlock::gameinterop
