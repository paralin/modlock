#include "gameinterop/own_shot_guard.h"

#include <array>
#include <cstring>
#include <iostream>
#include <utility>

#include "gameinterop/code_site.h"
#include "gameinterop/combat/free_for_all_hero.h"
#include "gameinterop/live_memory.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/player_squads.h"

#if defined(_WIN32)
#include <safetyhook.hpp>
#endif

namespace modlock::gameinterop {
namespace {

constexpr uint32_t kNoEntity = 0xffffffff;

// The shot description the game builds a bullet from, and the bullet itself.
constexpr size_t kShotShooter = 0x4;
constexpr size_t kBulletIgnored = 0x18;
constexpr size_t kBulletSeeksAllies = 0xd3;
constexpr size_t kBulletSkipsNoTeam = 0x130;

#if defined(_WIN32)
safetyhook::MidHook* g_hook = nullptr;

// BeforeSkip runs at the store of the layers a new bullet skips: RDI is the
// bullet, R14 the shot and RCX the layers, 0 for none.
void BeforeSkip(safetyhook::Context& context) {
  const auto* shot = reinterpret_cast<const void*>(context.r14);

  // Only a shot that skips a team needs to know who fired it.
  bool free_for_all = false;
  if (context.rcx != 0) {
    const auto entities = ResolveLiveEntitySystem();
    free_for_all = entities && IsFreeForAllHero(
                                   EntityInstance(*entities, ReadAt<uint32_t>(shot, kShotShooter)));
  }
  context.rcx =
      SkippedLayers(reinterpret_cast<void*>(context.rdi), shot, context.rcx, free_for_all);
}

constexpr CodeSite kTraceSite{"bullet.trace-filter", 0x13,
                              // movss [rbp+0x28], xmm8
                              "F3 44 0F 11 45 28"};

constexpr size_t kBulletShooter = 0x10;

// The filter of a trace: its vtable, and whether the trace asks it about each
// entity.
constexpr size_t kFilterAsks = 0x40;

using ShouldHitFn = bool (*)(void* filter, void* entity);

// g_shooter fired the bullet this thread traces next, in a match with squads.
thread_local void* g_shooter = nullptr;

// g_filter is the vtable of a filter that spares the shooter's squad: the
// destructor, then the question about an entity. The game makes the filter on
// its stack and drops it without a virtual call, but the destructor stays the
// game's in case it ever does.
std::array<void*, 2> g_filter{};

bool SparesSquad(void*, void* entity) {
  return !IsSquadOwn(g_shooter, entity);
}

// BeforeTrace runs for each step of a bullet's flight: RSI is the bullet and R8
// the filter of the trace about to run.
void BeforeTrace(safetyhook::Context& context) {
  if (!HasSquads()) {
    return;
  }
  const auto* bullet = reinterpret_cast<const uint8_t*>(context.rsi);
  if (bullet[kBulletSeeksAllies] != 0) {
    return;
  }
  const auto entities = ResolveLiveEntitySystem();
  auto* const shooter =
      entities ? EntityInstance(*entities, ReadAt<uint32_t>(bullet, kBulletShooter)) : nullptr;
  if (shooter == nullptr) {
    return;
  }
  g_shooter = shooter;
  auto* const filter = reinterpret_cast<uint8_t*>(context.r8);
  const auto* stock = ReadAt<void* const*>(filter);
  if (g_filter[0] == nullptr) {
    g_filter = {stock[0], reinterpret_cast<void*>(static_cast<ShouldHitFn>(&SparesSquad))};
  }
  WriteAt(filter, 0, static_cast<const void*>(g_filter.data()));
  filter[kFilterAsks] = 1;
}
#endif

}  // namespace

uint64_t SkippedLayers(void* bullet, const void* shot, uint64_t excluded, bool free_for_all) {
  auto* fields = static_cast<unsigned char*>(bullet);
  if (fields[kBulletSeeksAllies] != 0 || fields[kBulletSkipsNoTeam] != 0) {
    return excluded;
  }
  if (excluded != 0 && !free_for_all) {
    return excluded;
  }

  // Nothing else keeps this bullet off its shooter.
  const auto ignored = ReadAt<uint32_t>(fields, kBulletIgnored);
  if (ignored == kNoEntity) {
    std::memcpy(fields + kBulletIgnored, static_cast<const unsigned char*>(shot) + kShotShooter,
                sizeof(ignored));
  }
  return 0;
}

struct OwnShotGuard::Impl {
#if defined(_WIN32)
  safetyhook::MidHook hook;
  safetyhook::MidHook trace;

  ~Impl() {
    trace.reset();
    if (g_hook != &hook) {
      return;
    }
    hook.reset();
    g_hook = nullptr;
  }
#endif
};

OwnShotGuard::OwnShotGuard(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

OwnShotGuard::OwnShotGuard(OwnShotGuard&&) noexcept = default;
OwnShotGuard& OwnShotGuard::operator=(OwnShotGuard&&) noexcept = default;
OwnShotGuard::~OwnShotGuard() = default;

std::expected<OwnShotGuard, std::string> OwnShotGuard::Install(const ModuleImage& server) {
#if defined(_WIN32)
  // Install once.
  if (g_hook) {
    return std::unexpected("own shot guard is already installed");
  }

  // Create the hook disabled, so a failure leaves the game stock.
  auto target = ResolveSignature(server, "bullet.skip-layers");
  if (!target) {
    return std::unexpected(target.error());
  }
  auto hook = safetyhook::create_mid(*target, &BeforeSkip, safetyhook::MidHook::StartDisabled);
  if (!hook) {
    return std::unexpected("own shot guard hook creation failed");
  }

  // Publish the hook and enable it.
  auto impl = std::make_unique<Impl>();
  impl->hook = std::move(hook);
  g_hook = &impl->hook;
  if (auto enabled = impl->hook.enable(); !enabled) {
    return std::unexpected("own shot guard hook activation failed");
  }

  // The rest of free-for-all works without the second hook.
  const auto traced = [&]() -> std::expected<void, std::string> {
    auto match = ResolveSignature(server, kTraceSite.id);
    if (!match) {
      return std::unexpected(match.error());
    }
    auto site = SiteAddress(kTraceSite, static_cast<uint8_t*>(*match));
    if (!site) {
      return std::unexpected(site.error());
    }
    impl->trace = safetyhook::create_mid(*site, &BeforeTrace);
    if (!impl->trace) {
      return std::unexpected(std::string(kTraceSite.id) + " hook creation failed");
    }
    return {};
  }();
  ReportLoss(std::cerr, traced, "a squad stops and takes its own bullets");
  return OwnShotGuard(std::move(impl));

#else
  // Other platforms have no native server.
  (void)server;
  return std::unexpected("the own shot guard requires the Windows host");
#endif
}

}  // namespace modlock::gameinterop
