#pragma once

#include <cstdint>
#include <expected>
#include <span>
#include <string>
#include <vector>

#include "modlock/gameinterop/native_post_filter.h"
#include "try.h"

namespace modlock::gameinterop {

// PostRegistrations holds one filter's registrations and drops them when
// destroyed. A filter declares it after the state its registrations borrow.
class PostRegistrations {
 public:
  explicit PostRegistrations(NativePostFilter& posts) : posts_(posts) {}

  PostRegistrations(const PostRegistrations&) = delete;
  PostRegistrations& operator=(const PostRegistrations&) = delete;

  ~PostRegistrations() {
    for (const auto id : ids_) {
      posts_.Unregister(id);
    }
  }

  // Register routes every id in ids to filter, or fails at the first id that
  // already has one.
  std::expected<void, std::string> Register(std::span<const int32_t> ids,
                                            const NativePostFilter::Filter& filter) {
    for (const auto id : ids) {
      MODLOCK_CHECK(posts_.Register(id, filter));
      ids_.push_back(id);
    }
    return {};
  }

 private:
  NativePostFilter& posts_;
  std::vector<int32_t> ids_;
};

}  // namespace modlock::gameinterop
