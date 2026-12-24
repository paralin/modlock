#include "modlock/gameinterop/movement_hook.h"

#include <cstdio>
#include <cstring>
#include <optional>

#include "memory_access.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "try.h"

#if defined(_WIN32)
#include "detour.h"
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

template <typename T>
void Read(const unsigned char* base, size_t offset, T& value) {
  ReadInto(value, base, offset);
}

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
  MODLOCK_TRY(schema, ResolveSchemaSystem());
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
  MODLOCK_CHECK(ResolveSchemaOffsets(*schema, "server.dll", fields));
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

// PawnOf returns the component's owner only when that pawn points back to the
// same movement services, so a stale or foreign chain never receives writes.
void* PawnOf(const unsigned char* services, const Layout& layout) {
  // The pawn owns these services when its services point back to them.
  void* pawn = nullptr;
  Read(services, layout.chain, pawn);
  if (!pawn) {
    return nullptr;
  }
  const void* owned = nullptr;
  Read(static_cast<const unsigned char*>(pawn), layout.services, owned);
  return owned == services ? pawn : nullptr;
}

void Dispatch(Hook& hook, void* services, void* data) {
#if defined(_WIN32)
  // Resolve the layout once; without it movement stays native.
  if (!hook.layout && !hook.layout_failed) {
    auto layout = Resolve();
    if (layout) {
      hook.layout = *layout;
    }
    hook.layout_failed = !layout;
    if (!layout) {
      std::fprintf(stderr, "[modlock] movement layout unavailable (%s); native movement retained\n",
                   layout.error().c_str());
    }
  }
  if (!hook.layout) {
    return hook.detour->call<void>(services, data);
  }

  // Find the pawn and read the command's buttons.
  const auto* owner = static_cast<const unsigned char*>(services);
  auto* move = static_cast<unsigned char*>(data);
  MovementCall call{.services = services};
  call.pawn = PawnOf(owner, *hook.layout);
  Read(owner, hook.layout->command, call.command);
  Read(owner, hook.layout->buttons + kButtonStates, call.buttons);
  const auto buttons = call.buttons;

  // Read the angles and movement axes.
  Read(move, kMoveAngles, call.angles);
  const auto angles = call.angles;
  std::array<float, 3> input;
  Read(move, kMoveAxes, input);
  call.forward = input[0];
  call.left = input[1];
  call.up = input[2];
  for (size_t axis = 0; axis < call.command_axes.size(); ++axis) {
    Read(owner, hook.layout->command_axes[axis], call.command_axes[axis]);
  }

  // Read the move's timing, position and ground.
  Read(move, kMoveTicks, call.ticks);
  Read(move, kMoveFractions, call.fractions);
  Read(move, kMoveOrigin, call.origin);
  Read(move, kMoveVelocity, call.velocity);
  if (call.pawn) {
    Read(static_cast<const unsigned char*>(call.pawn), hook.layout->ground, call.ground_entity);
    Read(static_cast<const unsigned char*>(call.pawn), hook.layout->move_type, call.move_type);
    uint32_t controller = kInvalidEHandleIndex;
    Read(static_cast<const unsigned char*>(call.pawn), hook.layout->controller, controller);
    const auto slot = static_cast<int32_t>(EntityIndexOf(controller)) - 1;
    if (controller != kInvalidEHandleIndex && IsPlayerSlot(slot)) {
      call.slot = slot;
    }
  }

  // The handler may rewrite buttons even when it leaves movement native. The
  // native step always runs for its per-command bookkeeping; a replacement
  // result then overwrites its motion.
  const bool replaced = (*hook.handler)(call);
  if (call.buttons != buttons) {
    WriteAt(services, hook.layout->buttons + kButtonStates, call.buttons);
  }

  // Rewritten angles and movement axes steer the native step itself, so its
  // movement state and animation follow the replaced command.
  if (call.angles != angles) {
    WriteAt(move, kMoveAngles, call.angles);
    WriteAt(move, kMoveWishAngles, call.angles);
  }
  const std::array<float, 3> axes{call.forward, call.left, call.up};
  if (axes != input) {
    WriteAt(move, kMoveImpulses, axes);
    WriteAt(move, kMoveAxes, axes);
  }

  // Run the native step, then write a replacement's motion over it.
  hook.detour->call<void>(services, data);
  if (!replaced) {
    return;
  }
  WriteAt(move, kMoveOrigin, call.origin);
  WriteAt(move, kMoveVelocity, call.velocity);
  if (call.pawn) {
    WriteAt(call.pawn, hook.layout->ground, call.ground_entity);
  }
#else
  (void)hook;
  (void)services;
  (void)data;
#endif
}

void Thunk(void* services, void* data) {
  Dispatch(g_hook, services, data);
}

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
  MODLOCK_TRY(image, MappedModuleImage::ForModule(L"server.dll"));
  MODLOCK_TRY(target, ResolveSignature(*image, "movement.process"));

  // Detour it through the thunk, disabled until wired.
  auto impl = std::make_unique<Impl>();
  impl->handler = std::move(handler);
  MODLOCK_TRY(detour, CreateDetour(*target, &Thunk, "cannot create native movement hook"));
  impl->detour = std::move(*detour);

  // Wire the hook, then enable it.
  hook.handler = &impl->handler;
  hook.detour = &impl->detour;
  impl->hook = &hook;
  MODLOCK_CHECK(EnableDetour(impl->detour, "cannot enable native movement hook"));
  return MovementHook(std::move(impl));
#else
  (void)handler;
  return std::unexpected("native movement replacement requires Windows");
#endif
}

}  // namespace modlock::gameinterop
