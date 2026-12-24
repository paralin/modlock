#include "modlock/gameinterop/ability_charge_limit.h"

#include <utility>

#include "ability_answers.h"

namespace modlock::gameinterop {

struct AbilityChargeLimit::Impl : AbilityAnswers<int32_t> {
  using AbilityAnswers::AbilityAnswers;
};

std::expected<std::unique_ptr<AbilityChargeLimit>, std::string> AbilityChargeLimit::Create(
    size_t slot, HandleOf handle_of) {
  // Install one limit at a time.
  if (Impl::Installed()) {
    return std::unexpected("an ability charge limit is already installed");
  }
  return std::unique_ptr<AbilityChargeLimit>(
      new AbilityChargeLimit(std::make_unique<Impl>(slot, handle_of)));
}

AbilityChargeLimit::AbilityChargeLimit(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

AbilityChargeLimit::~AbilityChargeLimit() = default;

std::expected<void, std::string> AbilityChargeLimit::Set(void* ability, uint32_t handle,
                                                         int32_t maximum) {
  // The ability must be live and the maximum in range. Zero removes the limit.
  if (ability == nullptr) {
    return std::unexpected("the ability is not live");
  }
  if (maximum < 0 || maximum > kMostCharges) {
    return std::unexpected("the most charges must be from 0 to " + std::to_string(kMostCharges));
  }
  return impl_->Set(ability, handle, maximum == 0 ? std::nullopt : std::optional(maximum));
}

std::optional<int32_t> AbilityChargeLimit::Limit(uint32_t handle) const {
  return impl_->Find(handle);
}

}  // namespace modlock::gameinterop
