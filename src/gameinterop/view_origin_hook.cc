#include "modlock/gameinterop/view_origin_hook.h"

#include <optional>
#include <utility>
#include <vector>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/thunk_owner.h"
#include "modlock/gameinterop/virtual_slots.h"

namespace modlock::gameinterop {
namespace {

// The thunk state: the replacement reads the original target and the sources
// from these. The engine thread owns them.
void* g_view_origin_original = nullptr;
std::vector<std::pair<uint64_t, ViewOriginHook::Source>> g_sources;
uint64_t g_next_id = 1;
// g_owner holds the patched slot while any source is installed.
std::optional<ThunkOwner> g_owner;

// ClearThunkState drops the original target after the slot is restored.
void ClearThunkState() {
  g_view_origin_original = nullptr;
}

// ViewOriginFn is the virtual's MSVC shape: the controller, and the vector the
// origin is written to, which it returns.
using ViewOriginFn = float* (*)(void* controller, float* out);

// ViewOriginThunk answers the controller's player's origin from the first
// source that has one, and otherwise runs the game's own.
float* ViewOriginThunk(void* controller, float* out) {
  // The controller's entity index is its player's slot plus one.
  const auto handle = controller ? ReferenceHandleOf(controller) : std::nullopt;
  const int32_t slot = handle ? static_cast<int32_t>(EntityIndexOf(*handle)) - 1 : -1;
  if (IsPlayerSlot(slot)) {
    for (const auto& [id, source] : g_sources) {
      if (const auto origin = source(slot)) {
        out[0] = (*origin)[0];
        out[1] = (*origin)[1];
        out[2] = (*origin)[2];
        return out;
      }
    }
  }
  return reinterpret_cast<ViewOriginFn>(g_view_origin_original)(controller, out);
}

}  // namespace

ViewOriginHook::ViewOriginHook(uint64_t id) : id_(id) {}

ViewOriginHook::ViewOriginHook(ViewOriginHook&& other) noexcept
    : id_(std::exchange(other.id_, 0)) {}

ViewOriginHook& ViewOriginHook::operator=(ViewOriginHook&& other) noexcept {
  if (this != &other) {
    Reset();
    id_ = std::exchange(other.id_, 0);
  }
  return *this;
}

ViewOriginHook::~ViewOriginHook() {
  Reset();
}

void ViewOriginHook::Reset() {
  if (id_ == 0) {
    return;
  }
  std::erase_if(g_sources, [this](const auto& entry) { return entry.first == id_; });
  id_ = 0;
  if (g_sources.empty()) {
    g_owner.reset();
  }
}

std::expected<ViewOriginHook, std::string> ViewOriginHook::Install(void* controller,
                                                                   Source source) {
  // The first source hooks the controllers' shared table.
  if (!g_owner) {
    if (controller == nullptr) {
      return std::unexpected("no player controller to hook");
    }
    const auto slot = ResolveVirtualSlot("player-controller.view-origin");
    if (!slot) {
      return std::unexpected(slot.error());
    }
    auto hook =
        VtableSlotHook::Install(controller, *slot, reinterpret_cast<void*>(&ViewOriginThunk));
    if (!hook) {
      return std::unexpected(hook.error());
    }
    g_view_origin_original = hook->Original();
    g_owner.emplace(std::move(*hook), &ClearThunkState);
  }

  // Every source after it joins the list.
  const uint64_t id = g_next_id++;
  g_sources.emplace_back(id, std::move(source));
  return ViewOriginHook(id);
}

}  // namespace modlock::gameinterop
