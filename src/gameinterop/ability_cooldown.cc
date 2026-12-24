#include "modlock/gameinterop/ability_cooldown.h"

#include <cmath>
#include <utility>

#include "ability_answers.h"
#include "memory_access.h"
#include "try.h"

namespace modlock::gameinterop {

struct AbilityCooldown::Impl : AbilityAnswers<float> {
  using AbilityAnswers::AbilityAnswers;
};

std::expected<size_t, std::string> ResolveAbilityCooldownSlot(const ModuleImage& server) {
  // Find the call the routine that starts a cooldown makes for its length.
  MODLOCK_TRY(address, ResolveSignature(server, "ability.cooldown-length"));

  // Read the virtual call's table displacement, two bytes into the match,
  // which must name a whole slot.
  constexpr size_t kCooldownCall = 2;
  const auto offset = reinterpret_cast<uintptr_t>(*address) - server.base();
  const auto displacement = ReadAt<uint32_t>(server.image_bytes().data(), offset + kCooldownCall);
  if (displacement % sizeof(void*)) {
    return std::unexpected("ability.cooldown-length has an unaligned virtual slot");
  }
  return displacement / sizeof(void*);
}

std::expected<std::unique_ptr<AbilityCooldown>, std::string> AbilityCooldown::Create(
    size_t slot, HandleOf handle_of) {
  // Install one at a time.
  if (Impl::Installed()) {
    return std::unexpected("an ability cooldown is already installed");
  }
  return std::unique_ptr<AbilityCooldown>(
      new AbilityCooldown(std::make_unique<Impl>(slot, handle_of)));
}

AbilityCooldown::AbilityCooldown(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

AbilityCooldown::~AbilityCooldown() = default;

std::expected<void, std::string> AbilityCooldown::Set(void* ability, uint32_t handle,
                                                      std::optional<float> seconds) {
  // The ability must be live and the length a time. No value returns the
  // ability to the game's own length.
  if (ability == nullptr) {
    return std::unexpected("the ability is not live");
  }
  if (seconds && (!std::isfinite(*seconds) || *seconds < 0)) {
    return std::unexpected("a cooldown length must be a number of seconds, 0 or more");
  }
  return impl_->Set(ability, handle, seconds);
}

std::optional<float> AbilityCooldown::Length(uint32_t handle) const {
  return impl_->Find(handle);
}

}  // namespace modlock::gameinterop
