#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <expected>
#include <memory>
#include <span>
#include <string>

#include "modlock/export.h"

namespace modlock::step {

// A step module is a WebAssembly module that moves one player through one
// command. It is a pure function of the command, the player's motion and the
// player's state block, so a server and a player's game that run the same
// module bytes through StepModule compute bit-identical results: WebAssembly
// arithmetic is IEEE, the engine settings StepEngine pins canonicalize NaNs
// and leave out relaxed SIMD and threads, and each step runs in a fresh
// instance with a fixed fuel budget, stack and memory limit, so no state
// outlives a step except the block the step returns.
//
// The module imports nothing and exports:
//
//   memory            its linear memory;
//   step_io() -> i32  the address of its kIoSize-byte exchange region;
//   step()            the step, which reads the command and the motion from
//                     the region and writes the new motion and state back.
//
// and may export:
//
//   view()            the camera pose a player sees from, which reads the
//                     command, the motion and the state as a step left them
//                     and writes the view origin and angles. A player's game
//                     places its camera there between the server's updates,
//                     so a mode whose camera follows its own state, such as
//                     a drone's attitude, renders the predicted pose.
//
// The region is little-endian, laid out at the offsets in io.

// kStateLimit bounds a player's state block in bytes.
inline constexpr size_t kStateLimit = 256;

// kFuel is the fuel one step may burn, about one unit per WebAssembly
// instruction; a step that runs out overruns. kStackBytes bounds the
// WebAssembly stack, and kMemoryBytes the linear memory. Both sides of a
// prediction must use the same three, since each decides where a step
// fails.
inline constexpr uint64_t kFuel = 1'000'000;
inline constexpr size_t kStackBytes = 256 * 1024;
inline constexpr size_t kMemoryBytes = 16 * 1024 * 1024;

// io holds the exchange region's field offsets.
namespace io {
// Held, Changed and Scroll are the command's InButtonState masks (u64).
inline constexpr size_t kHeld = 0;
inline constexpr size_t kChanged = 8;
inline constexpr size_t kScroll = 16;
// Command is the command's number (i32).
inline constexpr size_t kCommand = 24;
// Seconds is the command's duration from CommandSeconds (f32).
inline constexpr size_t kSeconds = 28;
// Angles are the view's pitch, yaw and roll in degrees (3 x f32).
inline constexpr size_t kAngles = 32;
// Forward, Left and Up are the command's movement axes as the player's game
// sent them (f32): about -1 to 1 from keys or sticks, held or not, and
// unbounded, since the game checks neither range nor finiteness here.
inline constexpr size_t kForward = 44;
inline constexpr size_t kLeft = 48;
inline constexpr size_t kUp = 52;
// Origin is the feet position in world units, and Velocity the motion in
// units per second (3 x f32 each); the step overwrites both.
inline constexpr size_t kOrigin = 56;
inline constexpr size_t kVelocity = 68;
// Grounded is 1 while the player stands on something, else 0 (u32); the
// step overwrites it.
inline constexpr size_t kGrounded = 80;
// StateSize is the state block's length (u32), at most kStateLimit, and
// State its bytes; the step overwrites both. An empty block is a player's
// first.
inline constexpr size_t kStateSize = 84;
inline constexpr size_t kState = 88;
// ViewOrigin and ViewAngles are where view() writes the camera's position in
// world units and its pitch, yaw and roll in degrees (3 x f32 each).
inline constexpr size_t kViewOrigin = kState + kStateLimit;
inline constexpr size_t kViewAngles = kViewOrigin + 12;
}  // namespace io

// kIoSize is the exchange region's size.
inline constexpr size_t kIoSize = io::kViewAngles + 12;

// kTickSeconds is the game's simulation interval.
inline constexpr double kTickSeconds = 1.0 / 64;

// CommandSeconds is a command's duration from its share of ticks, as the
// game's movement data bounds it. Both sides compute it from the same two
// pairs, so it rounds identically.
inline float CommandSeconds(const std::array<int32_t, 2>& ticks,
                            const std::array<float, 2>& fractions) {
  const double count = ticks[1] - ticks[0];
  return static_cast<float>(count * (fractions[1] - fractions[0]) * kTickSeconds);
}

// Command is one command's input to a step.
struct Command {
  int32_t number = 0;
  float seconds = 0;
  std::array<float, 3> angles{};
  float forward = 0;
  float left = 0;
  float up = 0;
  std::array<uint64_t, 3> buttons{};
};

// Motion is the player's movement state that the game keeps.
struct Motion {
  std::array<float, 3> origin{};
  std::array<float, 3> velocity{};
  bool grounded = false;
};

// Pose is a camera's position and pitch, yaw and roll in degrees.
struct Pose {
  std::array<float, 3> origin{};
  std::array<float, 3> angles{};
};

// State is a player's state block, which the module alone reads.
struct State {
  std::array<uint8_t, kStateLimit> bytes{};
  uint32_t size = 0;

  std::span<const uint8_t> view() const { return {bytes.data(), size}; }
};

// Digest is a module's SHA-256, which names its bytes: a server and a
// player's game predict together only when their digests match.
using Digest = std::array<uint8_t, 32>;

// DigestOf returns the SHA-256 of bytes.
MODLOCK_API Digest DigestOf(std::span<const uint8_t> bytes);

// Traps is how a step engine's code detects a trap. Both give the same
// result for every step, so a server and a player's game may each choose
// the one their process needs.
enum class Traps {
  // kSignals lets Wasmtime catch traps with its signal handlers, as the
  // process's other Wasmtime engines do. On macOS, an engine without them
  // created first in a process leaves those engines' traps uncaught, which
  // ends the process on the first trap.
  kSignals,
  // kChecks traps through explicit checks and installs no handler, for a
  // process whose own crash handler, or Wine's exception dispatch, owns
  // signals and vectored exception handlers, such as a game client.
  kChecks,
};

// StepEngine compiles and runs step modules with the settings that make a
// step deterministic, and is the one place they are set. A process keeps
// one for its life; the modules it loads share it.
class MODLOCK_API StepEngine {
 public:
  explicit StepEngine(Traps traps);
  StepEngine(StepEngine&&) noexcept;
  StepEngine& operator=(StepEngine&&) noexcept;
  ~StepEngine();

 private:
  friend class StepModule;
  struct Impl;
  std::unique_ptr<Impl> impl_;
};

// StepModule runs one compiled step module. Steps on different threads may
// share it.
class MODLOCK_API StepModule {
 public:
  // Load compiles bytes with engine and checks the exports and that nothing
  // is imported. The module keeps the engine's settings alive.
  static std::expected<StepModule, std::string> Load(const StepEngine& engine,
                                                     std::span<const uint8_t> bytes);

  // Step runs the module on command from motion and state, and on success
  // replaces both with the result. On failure, a trap, an overrun, or a
  // result with a non-finite motion or an oversized block, it leaves both
  // as they were and says why.
  std::expected<void, std::string> Step(const Command& command, Motion& motion, State& state) const;

  // View runs the module's view export on command's angles and the motion
  // and state a step left, and returns the camera pose it wrote. It fails
  // without changing anything when the module has no view export, traps,
  // overruns or writes a pose that is not finite.
  std::expected<Pose, std::string> View(const Command& command, const Motion& motion,
                                        const State& state) const;

  // has_view reports whether the module exports view.
  bool has_view() const;

  // digest is the SHA-256 of the bytes Load compiled.
  const Digest& digest() const;

  StepModule(StepModule&&) noexcept;
  StepModule& operator=(StepModule&&) noexcept;
  ~StepModule();

 private:
  struct Impl;
  explicit StepModule(std::unique_ptr<Impl> impl);
  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock::step
