#pragma once

// The inline hooks the server modules carry. Only the Windows host has a
// server to hook, so the other builds never include this file.

#include <expected>
#include <safetyhook.hpp>
#include <string>

#include "modlock/gameinterop/game_symbols.h"
#include "try.h"

namespace modlock::gameinterop {

// CreateDetour hooks target to run thunk, or returns failure. The hook starts
// disabled, so the caller publishes the state the thunk reads before
// EnableDetour lets the game reach it.
template <typename Thunk>
std::expected<safetyhook::InlineHook, std::string> CreateDetour(void* target, Thunk* thunk,
                                                                const char* failure) {
  auto hook = safetyhook::create_inline(target, reinterpret_cast<void*>(thunk),
                                        safetyhook::InlineHook::StartDisabled);
  if (!hook) {
    return std::unexpected(failure);
  }
  return hook;
}

// CreateDetour hooks the function the named signature finds in server.
template <typename Thunk>
std::expected<safetyhook::InlineHook, std::string> CreateDetour(const ModuleImage& server,
                                                                const char* signature, Thunk* thunk,
                                                                const char* failure) {
  MODLOCK_TRY(target, ResolveSignature(server, signature));
  return CreateDetour(*target, thunk, failure);
}

// EnableDetour lets the game reach the hook's thunk, or returns failure.
inline std::expected<void, std::string> EnableDetour(safetyhook::InlineHook& hook,
                                                     const char* failure) {
  if (!hook.enable()) {
    return std::unexpected(failure);
  }
  return {};
}

}  // namespace modlock::gameinterop
