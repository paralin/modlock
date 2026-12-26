#include "modlock/gameinterop/purchase_hook.h"

#include <cstdint>
#include <utility>

#if defined(_WIN32)
#include <safetyhook.hpp>
#endif

namespace modlock::gameinterop {
namespace {

#if defined(_WIN32)
PurchaseHook::Handler* g_handler = nullptr;
safetyhook::InlineHook* g_hook = nullptr;

// BuyThunk stands in for the purchase.
void* BuyThunk(void* pawn, const char* name, uint32_t flags, uint8_t source) {
  return (*g_handler)(pawn, [&] { return g_hook->call<void*>(pawn, name, flags, source); });
}
#endif

}  // namespace

struct PurchaseHook::Impl {
  Handler handler;
#if defined(_WIN32)
  safetyhook::InlineHook hook;

  ~Impl() {
    // Only the installed hook clears the shared state.
    if (g_hook != &hook) {
      return;
    }
    hook.reset();
    g_hook = nullptr;
    g_handler = nullptr;
  }
#endif
};

PurchaseHook::PurchaseHook(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

PurchaseHook::PurchaseHook(PurchaseHook&&) noexcept = default;
PurchaseHook& PurchaseHook::operator=(PurchaseHook&&) noexcept = default;
PurchaseHook::~PurchaseHook() = default;

std::expected<PurchaseHook, std::string> PurchaseHook::Install(const BuyFunctions& shop,
                                                               Handler handler) {
#if defined(_WIN32)
  // Install once, with a purchase and a handler.
  if (g_hook || !shop.buy || !handler) {
    return std::unexpected("purchase hook already installed or empty");
  }

  // Create the hook disabled, publish the state the thunk reads, then enable.
  auto impl = std::make_unique<Impl>();
  impl->handler = std::move(handler);
  impl->hook = safetyhook::create_inline(reinterpret_cast<void*>(shop.buy),
                                         reinterpret_cast<void*>(&BuyThunk),
                                         safetyhook::InlineHook::StartDisabled);
  if (!impl->hook) {
    return std::unexpected("cannot create native purchase hook");
  }
  g_handler = &impl->handler;
  g_hook = &impl->hook;
  if (!impl->hook.enable()) {
    return std::unexpected("cannot enable native purchase hook");
  }
  return PurchaseHook(std::move(impl));

#else
  // Other platforms have no native server.
  (void)shop;
  (void)handler;
  return std::unexpected("native purchase hook requires Windows");
#endif
}

}  // namespace modlock::gameinterop
