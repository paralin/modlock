#pragma once

#include <expected>
#include <functional>
#include <optional>
#include <ranges>
#include <string>
#include <utility>
#include <vector>

#include "try.h"

namespace modlock {

// InstallOnce fills slot with the hook install returns, unless it holds one.
template <typename Hook, typename Install>
std::expected<void, std::string> InstallOnce(std::optional<Hook>& slot, Install install) {
  if (!slot) {
    std::expected<Hook, std::string> hook = install();
    MODLOCK_CHECK(hook);
    slot.emplace(std::move(*hook));
  }
  return {};
}

// InstalledHooks removes hooks that share an engine function in the reverse of
// the order they were installed. Each such hook puts back the function it
// found, so any other order leaves a removed hook in the engine. A hook that
// calls another one, such as a filter registered with it, belongs here too.
// The slots must outlive the InstalledHooks.
class InstalledHooks {
 public:
  InstalledHooks() = default;
  InstalledHooks(const InstalledHooks&) = delete;
  InstalledHooks& operator=(const InstalledHooks&) = delete;

  ~InstalledHooks() { Remove(); }

  // Install is InstallOnce for a hook that Remove takes off. A call that finds
  // the hook installed, or fails, leaves the order as it was.
  template <typename Hook, typename Make>
  std::expected<void, std::string> Install(std::optional<Hook>& slot, Make install) {
    if (slot) {
      return {};
    }
    MODLOCK_CHECK(InstallOnce(slot, std::move(install)));
    removals_.push_back([&slot] { slot.reset(); });
    return {};
  }

  // Remove takes off every hook, the last installed first.
  void Remove() {
    for (const auto& remove : removals_ | std::views::reverse) {
      remove();
    }
    removals_.clear();
  }

 private:
  // removals_ empties each installed hook's slot, in the order of installation.
  std::vector<std::function<void()>> removals_;
};

}  // namespace modlock
