#pragma once

#include <expected>
#include <string>

namespace modlock {

// Result is an operation's value, or the text that says why it failed.
template <typename T = void>
using Result = std::expected<T, std::string>;

}  // namespace modlock

// MODLOCK_TRY declares name as the std::expected the expression returns. When
// it holds an error, the enclosing function returns that error.
#define MODLOCK_TRY(name, ...)            \
  auto name = __VA_ARGS__;                \
  if (!name) {                            \
    return std::unexpected(name.error()); \
  }

// MODLOCK_CHECK evaluates a std::expected whose value the caller does not
// need, and returns its error from the enclosing function when it holds one.
#define MODLOCK_CHECK(...)                             \
  if (const auto& checked = (__VA_ARGS__); !checked) { \
    return std::unexpected(checked.error());           \
  }
