#include "modlock/gameinterop/movement_hook.h"

#include <cstdio>
#include <optional>

#include "gameinterop/live_memory.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"

#if defined(_WIN32)
#include <safetyhook.hpp>
#endif

namespace modlock::gameinterop {
namespace {

// CMoveData has no schema. These offsets were observed in server.dll of the
// September 18 2026 build by recording scripted input and solver output
// against schema-resolved pawn state. The step copies the command's axes to
// the last impulses at +0x20, but the walk reads the move axes at +0x2c (build
// 6819 CCitadelPlayer_MovementServices::ProcessMovement). Likewise the view
// sits at +0x08, but the walk and air steps turn the axes by the wish angles
// at +0xe8 (build 6819 FUN_180b14340).
constexpr size_t kMoveAngles = 0x08;
constexpr size_t kMoveWishAngles = 0xe8;
constexpr size_t kMoveImpulses = 0x20;
constexpr size_t kMoveAxes = 0x2c;
constexpr size_t kMoveVelocity = 0x38;
constexpr size_t kMoveOrigin = 0xc8;
constexpr size_t kMoveTicks = 0xd4;
constexpr size_t kMoveFractions = 0xdc;

// InButtonState begins with its vtable, followed by held, changed and scroll masks.
constexpr size_t kButtonStates = 0x08;

// Layout holds the schema offsets of the server's movement services and pawn.
// The component's network chainer begins with its owning entity pointer.
struct Layout {
  size_t buttons = 0;
  size_t command = 0;
  // command_axes holds the movement services' m_flCmdForwardMove,
  // m_flCmdLeftMove and m_flCmdUpMove, the command's axes before the native
  // step adjusts them (0x1a0, 0x1a4 and 0x1a8 in build 6895).
  std::array<size_t, 3> command_axes{};
  size_t chain = 0;
  size_t services = 0;
  size_t controller = 0;
  size_t ground = 0;
  size_t move_type = 0;
};

// Resolve reads the layout after server.dll has registered its schema.
std::expected<Layout, std::string> Resolve() {
  // Resolve each movement field's offset through the schema.
  auto schema = ResolveSchemaSystem();
  if (!schema) {
    return std::unexpected(schema.error());
  }
  Layout layout;

  // Fill every offset, or fail at the first missing one.
  const SchemaOffset fields[] = {
      {"CPlayer_MovementServices", "m_nButtons", 0, &layout.buttons},
      {"CPlayer_MovementServices", "m_nLastCommandNumberProcessed", 0, &layout.command},
      {"CPlayer_MovementServices", "m_flCmdForwardMove", 0, &layout.command_axes[0]},
      {"CPlayer_MovementServices", "m_flCmdLeftMove", 0, &layout.command_axes[1]},
      {"CPlayer_MovementServices", "m_flCmdUpMove", 0, &layout.command_axes[2]},
      {"CPlayerPawnComponent", "__m_pChainEntity", 0, &layout.chain},
      {"CBasePlayerPawn", "m_pMovementServices", 0, &layout.services},
      {"CBasePlayerPawn", "m_hController", 0, &layout.controller},
      {"CBaseEntity", "m_hGroundEntity", 0, &layout.ground},
      {"CBaseEntity", "m_MoveType", 0, &layout.move_type},
  };
  if (auto resolved = ResolveSchemaOffsets(*schema, "server.dll", fields); !resolved) {
    return std::unexpected(resolved.error());
  }
  return layout;
}

// Hook is the process-wide state of the detour.
struct Hook {
  MovementHook::Handler* handler = nullptr;
#if defined(_WIN32)
  safetyhook::InlineHook* detour = nullptr;
#endif
  std::optional<Layout> layout;
  bool layout_failed = false;
};

Hook g_hook;

#if defined(_WIN32)
// LayoutOf returns the server's layout, resolved at the first step, or null
// when its schema lacks a field.
const Layout* LayoutOf(Hook& hook) {
  if (!hook.layout && !hook.layout_failed) {
    auto layout = Resolve();
    if (layout) {
      hook.layout = *layout;
    } else {
      hook.layout_failed = true;
      std::fprintf(stderr, "[modlock] movement layout unavailable (%s); native movement retained\n",
                   layout.error().c_str());
    }
  }
  return hook.layout ? &*hook.layout : nullptr;
}

// PawnOf returns the component's owner only when that pawn points back to the
// same movement services, so a stale or foreign chain never receives writes.
void* PawnOf(const void* services, const Layout& layout) {
  void* pawn = ReadAt<void*>(services, layout.chain);
  return pawn && ReadAt<const void*>(pawn, layout.services) == services ? pawn : nullptr;
}

// ReadCall reads one step: the command from the pawn's movement services, and
// the motion from the game's CMoveData.
MovementCall ReadCall(const Layout& layout, void* services, const void* move) {
  // Read the command: its number, buttons, view and axes.
  MovementCall call{.services = services, .pawn = PawnOf(services, layout)};
  call.command = ReadAt<int32_t>(services, layout.command);
  call.buttons = ReadAt<decltype(call.buttons)>(services, layout.buttons + kButtonStates);
  call.angles = ReadAt<decltype(call.angles)>(move, kMoveAngles);
  const auto axes = ReadAt<std::array<float, 3>>(move, kMoveAxes);
  call.forward = axes[0];
  call.left = axes[1];
  call.up = axes[2];
  for (size_t axis = 0; axis < call.command_axes.size(); ++axis) {
    call.command_axes[axis] = ReadAt<float>(services, layout.command_axes[axis]);
  }

  // Read the step's share of the command and where it starts.
  call.ticks = ReadAt<decltype(call.ticks)>(move, kMoveTicks);
  call.fractions = ReadAt<decltype(call.fractions)>(move, kMoveFractions);
  call.origin = ReadAt<decltype(call.origin)>(move, kMoveOrigin);
  call.velocity = ReadAt<decltype(call.velocity)>(move, kMoveVelocity);
  if (!call.pawn) {
    return call;
  }

  // Read the ground, the movement type and the player from the pawn.
  call.ground_entity = ReadAt<uint32_t>(call.pawn, layout.ground);
  call.move_type = ReadAt<uint8_t>(call.pawn, layout.move_type);
  const auto controller = ReadAt<uint32_t>(call.pawn, layout.controller);
  const auto slot = static_cast<int32_t>(EntityIndexOf(controller)) - 1;
  if (controller != kInvalidEHandleIndex && IsPlayerSlot(slot)) {
    call.slot = slot;
  }
  return call;
}

// Axes returns the axes the native step moves by.
std::array<float, 3> Axes(const MovementCall& call) {
  return {call.forward, call.left, call.up};
}

// WriteCommand writes what a handler changed in the command it was given. The
// angles and axes steer the native step itself, so its movement state and
// animation follow the replaced command.
void WriteCommand(const Layout& layout, void* services, void* move, const MovementCall& given,
                  const MovementCall& changed) {
  if (changed.buttons != given.buttons) {
    WriteAt(services, layout.buttons + kButtonStates, changed.buttons);
  }
  if (changed.angles != given.angles) {
    WriteAt(move, kMoveAngles, changed.angles);
    WriteAt(move, kMoveWishAngles, changed.angles);
  }
  if (Axes(changed) != Axes(given)) {
    WriteAt(move, kMoveImpulses, Axes(changed));
    WriteAt(move, kMoveAxes, Axes(changed));
  }
}

// WriteMotion writes the motion a handler replaced over the native step's.
void WriteMotion(const Layout& layout, void* move, const MovementCall& call) {
  WriteAt(move, kMoveOrigin, call.origin);
  WriteAt(move, kMoveVelocity, call.velocity);
  if (call.pawn) {
    WriteAt(call.pawn, layout.ground, call.ground_entity);
  }
}

// Thunk replaces the server's ProcessMovement.
void Thunk(void* services, void* move) {
  // Without the layout, movement stays native.
  const auto* layout = LayoutOf(g_hook);
  if (!layout) {
    return g_hook.detour->call<void>(services, move);
  }

  // The handler may rewrite the command even when it leaves movement native.
  const auto given = ReadCall(*layout, services, move);
  auto call = given;
  const bool replaced = (*g_hook.handler)(call);
  WriteCommand(*layout, services, move, given, call);

  // The native step always runs for its per-command bookkeeping; a
  // replacement's motion then overwrites its own.
  g_hook.detour->call<void>(services, move);
  if (replaced) {
    WriteMotion(*layout, move, call);
  }
}
#endif

}  // namespace

struct MovementHook::Impl {
  Hook* hook = nullptr;
  Handler handler;
#if defined(_WIN32)
  safetyhook::InlineHook detour;
#endif
  ~Impl() {
    if (!hook) {
      return;
    }
#if defined(_WIN32)
    detour.reset();
#endif
    *hook = Hook{};
  }
};

MovementHook::MovementHook(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

MovementHook::MovementHook(MovementHook&&) noexcept = default;
MovementHook& MovementHook::operator=(MovementHook&&) noexcept = default;
MovementHook::~MovementHook() = default;

std::expected<MovementHook, std::string> MovementHook::Install(Handler handler) {
#if defined(_WIN32)
  // Install once.
  auto& hook = g_hook;
  if (hook.handler || !handler) {
    return std::unexpected("movement hook already installed or empty");
  }

  // Resolve the native movement step.
  const auto image = MappedModuleImage::ForModule(L"server.dll");
  if (!image) {
    return std::unexpected(image.error());
  }
  auto target = ResolveSignature(*image, "movement.process");
  if (!target) {
    return std::unexpected(target.error());
  }

  // Detour it through the thunk, disabled until wired.
  auto impl = std::make_unique<Impl>();
  impl->handler = std::move(handler);
  impl->detour = safetyhook::create_inline(*target, reinterpret_cast<void*>(&Thunk),
                                           safetyhook::InlineHook::StartDisabled);
  if (!impl->detour) {
    return std::unexpected("cannot create native movement hook");
  }

  // Wire the hook, then enable it.
  hook.handler = &impl->handler;
  hook.detour = &impl->detour;
  impl->hook = &hook;
  if (!impl->detour.enable()) {
    return std::unexpected("cannot enable native movement hook");
  }
  return MovementHook(std::move(impl));
#else
  (void)handler;
  return std::unexpected("native movement replacement requires Windows");
#endif
}

}  // namespace modlock::gameinterop
