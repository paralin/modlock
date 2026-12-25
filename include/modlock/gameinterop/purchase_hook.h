#pragma once

#include <expected>
#include <functional>
#include <memory>
#include <string>

#include "modlock/export.h"
#include "modlock/gameinterop/pawn_functions.h"

namespace modlock::gameinterop {

// PurchaseHook wraps the shop's purchase, for players and bots alike. The
// Broker's trades and Street Brawl's draft do not go through it. The handler
// runs synchronously on the engine thread with the buying pawn and the game's
// own purchase, which it calls once, and returns what that returned: the item,
// or null when the shop refused. Destruction removes the detour.
class MODLOCK_API PurchaseHook {
 public:
  using Purchase = std::function<void*()>;
  using Handler = std::function<void*(void* pawn, const Purchase& buy)>;

  // Install hooks the purchase shop resolved. The caller resolves it first,
  // since its signature no longer matches once the hook is in place.
  static std::expected<PurchaseHook, std::string> Install(const BuyFunctions& shop,
                                                          Handler handler);
  PurchaseHook(PurchaseHook&&) noexcept;
  PurchaseHook& operator=(PurchaseHook&&) noexcept;
  ~PurchaseHook();
  PurchaseHook(const PurchaseHook&) = delete;
  PurchaseHook& operator=(const PurchaseHook&) = delete;

 private:
  struct Impl;
  explicit PurchaseHook(std::unique_ptr<Impl> impl);
  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock::gameinterop
