#include "own_shot_guard.h"

#include <cstring>
#include <utility>

#include "live_memory.h"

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
  IgnoreShooter(reinterpret_cast<void*>(context.rdi), reinterpret_cast<const void*>(context.r14),
                context.rcx);
}
#endif

}  // namespace

void IgnoreShooter(void* bullet, const void* shot, uint64_t excluded) {
  auto* fields = static_cast<unsigned char*>(bullet);
  if (excluded != 0 || fields[kBulletSeeksAllies] != 0 || fields[kBulletSkipsNoTeam] != 0) {
    return;
  }
  const auto ignored = ReadAt<uint32_t>(fields, kBulletIgnored);
  if (ignored == kNoEntity) {
    std::memcpy(fields + kBulletIgnored, static_cast<const unsigned char*>(shot) + kShotShooter,
                sizeof(ignored));
  }
}

struct OwnShotGuard::Impl {
#if defined(_WIN32)
  safetyhook::MidHook hook;

  ~Impl() {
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
  return OwnShotGuard(std::move(impl));

#else
  // Other platforms have no native server.
  (void)server;
  return std::unexpected("the own shot guard requires the Windows host");
#endif
}

}  // namespace modlock::gameinterop
