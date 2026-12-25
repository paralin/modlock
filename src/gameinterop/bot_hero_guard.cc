#include "modlock/gameinterop/bot_hero_guard.h"

#include <iostream>
#include <utility>
#include <vector>

#include "modlock/gameinterop/console_variables.h"

#if defined(_WIN32)
#include <safetyhook.hpp>
#endif

namespace modlock::gameinterop {
namespace {

#if defined(_WIN32)
// g_variables is set while a guard is installed.
ConsoleVariables* g_variables = nullptr;

// ClearSoloCheck runs at the TEST AL,AL that follows a solo bot match check. A
// false result there skips the comparison with the players' heroes, as in any
// other match, and leaves the bots' heroes alone.
void ClearSoloCheck(safetyhook::Context& context) {
  const auto allowed = g_variables->ReadBool("citadel_allow_duplicate_heroes");
  if (allowed && *allowed) {
    context.rax &= ~uintptr_t{0xff};
  }
}

// Check is one place where the game takes a bot's hero for a player.
struct Check {
  const char* signature;
  // when is the moment the game does it.
  const char* when;
};

constexpr Check kChecks[] = {
    {"bot.duplicate-hero-check", "as the bot thinks"},
    {"bot.selected-hero-check", "as the player gets it"},
};

// HookCheck creates and enables the hook on one check.
std::expected<safetyhook::MidHook, std::string> HookCheck(const ModuleImage& server,
                                                          const Check& check) {
  auto target = ResolveSignature(server, check.signature);
  if (!target) {
    return std::unexpected(target.error());
  }
  auto hook = safetyhook::create_mid(*target, &ClearSoloCheck, safetyhook::MidHook::StartDisabled);
  if (!hook) {
    return std::unexpected(std::string("could not create the hook for ") + check.signature);
  }
  if (auto enabled = hook.enable(); !enabled) {
    return std::unexpected(std::string("could not enable the hook for ") + check.signature);
  }
  return hook;
}
#endif

}  // namespace

struct BotHeroGuard::Impl {
#if defined(_WIN32)
  std::vector<safetyhook::MidHook> hooks;
  ConsoleVariables variables;

  ~Impl() {
    if (g_variables != &variables) {
      return;
    }
    hooks.clear();
    g_variables = nullptr;
  }
#endif
};

BotHeroGuard::BotHeroGuard(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

BotHeroGuard::BotHeroGuard(BotHeroGuard&&) noexcept = default;
BotHeroGuard& BotHeroGuard::operator=(BotHeroGuard&&) noexcept = default;
BotHeroGuard::~BotHeroGuard() = default;

std::expected<BotHeroGuard, std::string> BotHeroGuard::Install(const ModuleImage& server) {
#if defined(_WIN32)
  // Install once.
  if (g_variables) {
    return std::unexpected("bot hero guard is already installed");
  }
  auto variables = ConsoleVariables::Resolve();
  if (!variables) {
    return std::unexpected(variables.error());
  }

  // Publish the variables before the first hook can run.
  auto impl = std::make_unique<Impl>();
  impl->variables = *variables;
  g_variables = &impl->variables;

  // Hook each check by itself, so the loss of one leaves the other guarded.
  for (const Check& check : kChecks) {
    auto hook = HookCheck(server, check);
    if (!hook) {
      std::cerr << "[modlock] bot hero guard: " << hook.error()
                << "; a bot may lose its hero to a player " << check.when << '\n';
      continue;
    }
    impl->hooks.push_back(std::move(*hook));
  }
  if (impl->hooks.empty()) {
    return std::unexpected("bot hero guard found neither check");
  }
  return BotHeroGuard(std::move(impl));

#else
  // Other platforms have no native server.
  (void)server;
  return std::unexpected("the bot hero guard requires the Windows host");
#endif
}

}  // namespace modlock::gameinterop
