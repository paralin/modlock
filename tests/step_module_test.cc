#include "modlock/step/step_module.h"

#include <array>
#include <bit>
#include <chrono>
#include <cstdint>
#include <cstring>
#include <format>
#include <iostream>
#include <string>
#include <vector>
#include <wasmtime.hh>

#include "gtest/gtest.h"
#include "modlock/step/step_channel.h"
#include "wasm/movement/step_command.h"

namespace {

using modlock::step::Command;
using modlock::step::Motion;
using modlock::step::State;
using modlock::step::StepEngine;
using modlock::step::StepModule;
using modlock::step::Traps;
namespace io = modlock::step::io;

// Server is the engine a server steps with: Wasmtime's signal handlers
// catch traps, as they do for the process's other engines. It is created
// first, as in a server, where the mod runtime's engine exists before any
// step module loads.
const StepEngine& Server() {
  static const StepEngine engine(Traps::kSignals);
  return engine;
}

// kBase is where the test modules place their exchange region.
constexpr uint32_t kBase = 1024;

// At returns the region field's address in a test module's memory.
uint32_t At(size_t field) {
  return kBase + static_cast<uint32_t>(field);
}

// Wasm assembles a step module whose step runs body.
std::vector<uint8_t> Wasm(const std::string& body, const std::string& extra = "") {
  const auto text = std::format(R"((module
  {}
  (memory (export "memory") 1)
  (func (export "step_io") (result i32) (i32.const {}))
  (func (export "step") (local $dt f32)
    {}))
)",
                                extra, kBase, body);
  auto wasm = wasmtime::wat2wasm(text);
  EXPECT_TRUE(wasm) << text;
  return wasm ? wasm.ok() : std::vector<uint8_t>{};
}

// Glide accelerates along the forward axis, integrates the origin, counts
// its steps in the state block, and stores 0/0 and a square root there, so
// the block depends on float results and on NaN canonicalization.
std::vector<uint8_t> Glide() {
  return Wasm(std::format(
      R"((local.set $dt (f32.load (i32.const {0})))
    (f32.store (i32.const {3})
      (f32.add (f32.load (i32.const {3}))
        (f32.mul (f32.mul (f32.load (i32.const {1})) (f32.const 800)) (local.get $dt))))
    (f32.store (i32.const {2})
      (f32.add (f32.load (i32.const {2})) (f32.mul (f32.load (i32.const {3})) (local.get $dt))))
    (i32.store (i32.const {5}) (i32.const 0))
    (i32.store (i32.const {6}) (i32.const 12))
    (i32.store (i32.const {7}) (i32.add (i32.load (i32.const {7})) (i32.const 1)))
    (f32.store (i32.const {8}) (f32.div (f32.load (i32.const {4})) (f32.load (i32.const {4}))))
    (f32.store (i32.const {9}) (f32.sqrt (f32.load (i32.const {2}))))
)",
      At(io::kSeconds), At(io::kForward), At(io::kOrigin), At(io::kVelocity), At(io::kVelocity + 8),
      At(io::kGrounded), At(io::kStateSize), At(io::kState), At(io::kState + 4),
      At(io::kState + 8)));
}

// Forward is a full-tick command that pushes forward.
Command Forward(int32_t number) {
  return Command{.number = number,
                 .seconds = modlock::step::CommandSeconds({0, 1}, {0.0f, 1.0f}),
                 .forward = 1.0f};
}

// Bytes returns the motion and state as the bytes a step compares on.
std::vector<uint8_t> Bytes(const Motion& motion, const State& state) {
  std::vector<uint8_t> out(sizeof(float) * 6 + 1 + sizeof(uint32_t) + state.bytes.size());
  auto* at = out.data();
  std::memcpy(at, motion.origin.data(), sizeof(float) * 3);
  std::memcpy(at + 12, motion.velocity.data(), sizeof(float) * 3);
  at[24] = motion.grounded ? 1 : 0;
  std::memcpy(at + 25, &state.size, sizeof(uint32_t));
  std::memcpy(at + 29, state.bytes.data(), state.bytes.size());
  return out;
}

TEST(StepModule, StepsAreBitIdenticalFromSerializedState) {
  // Two loads of the same bytes stand for the server and a player's game,
  // which detects traps by explicit checks rather than signals.
  const auto bytes = Glide();
  const StepEngine game(Traps::kChecks);
  auto server = StepModule::Load(Server(), bytes);
  auto client = StepModule::Load(game, bytes);
  ASSERT_TRUE(server) << server.error();
  ASSERT_TRUE(client) << client.error();

  // The server steps a run of commands from a grounded start.
  Motion motion{.origin = {1, 2, 3}, .grounded = true};
  State state;
  for (int32_t number = 1; number <= 64; ++number) {
    ASSERT_TRUE(server->Step(Forward(number), motion, state));
  }

  // Serialize what the server holds after command 64, as a correction
  // carries it, and step command 65 from it on both sides.
  const auto serialized = Bytes(motion, state);
  Motion replayed_motion = motion;
  State replayed;
  replayed.size = state.size;
  std::memcpy(replayed.bytes.data(), state.bytes.data(), state.size);
  ASSERT_EQ(Bytes(replayed_motion, replayed), serialized);
  ASSERT_TRUE(server->Step(Forward(65), motion, state));
  ASSERT_TRUE(client->Step(Forward(65), replayed_motion, replayed));
  EXPECT_EQ(Bytes(replayed_motion, replayed), Bytes(motion, state));

  // The block counted every step, and 0/0 is the canonical NaN, not the
  // CPU's own default NaN, which on x86 has the sign bit set.
  uint32_t count = 0;
  uint32_t nan = 0;
  std::memcpy(&count, state.bytes.data(), 4);
  std::memcpy(&nan, state.bytes.data() + 4, 4);
  EXPECT_EQ(count, 65u);
  EXPECT_EQ(nan, 0x7fc00000u);
  EXPECT_EQ(state.size, 12u);
  EXPECT_FALSE(motion.grounded);
  EXPECT_GT(motion.origin[0], 1.0f);
}

TEST(StepModule, FailuresLeaveMotionAndState) {
  // Each failing step leaves the hero where it was.
  const Motion start{.origin = {5, 6, 7}, .velocity = {1, 0, 0}, .grounded = true};
  State block;
  block.size = 1;
  block.bytes[0] = 9;
  // Both ways of detecting a trap fail the same steps.
  const StepEngine game(Traps::kChecks);
  const auto expect_failure = [&](const std::vector<uint8_t>& wasm, std::string_view reason) {
    for (const auto* engine : {&Server(), &game}) {
      auto module = StepModule::Load(*engine, wasm);
      ASSERT_TRUE(module) << module.error();
      Motion motion = start;
      State state = block;
      auto stepped = module->Step(Forward(1), motion, state);
      ASSERT_FALSE(stepped);
      EXPECT_NE(stepped.error().find(reason), std::string::npos) << stepped.error();
      EXPECT_EQ(Bytes(motion, state), Bytes(start, block));
    }
  };
  expect_failure(Wasm("(unreachable)"), "trapped");
  // Bounds are checked in code, not by a signal from a guard page.
  expect_failure(Wasm("(drop (i32.load (i32.const -16)))"), "trapped");
  expect_failure(Wasm("(loop $forever (br $forever))"), "fuel");
  expect_failure(Wasm(std::format("(f32.store (i32.const {}) (f32.const inf))", At(io::kOrigin))),
                 "not finite");
  expect_failure(
      Wasm(std::format("(i32.store (i32.const {}) (i32.const 257))", At(io::kStateSize))),
      "over 256");
}

TEST(StepModule, LoadRefusesImportsAndMissingExports) {
  auto imports =
      StepModule::Load(Server(), Wasm("", R"((import "env" "clock" (func (result f64))))"));
  ASSERT_FALSE(imports);
  EXPECT_NE(imports.error().find("imports"), std::string::npos);

  auto bare = wasmtime::wat2wasm(R"((module (memory (export "memory") 1)))");
  ASSERT_TRUE(bare);
  auto missing = StepModule::Load(Server(), bare.ok_ref());
  ASSERT_FALSE(missing);
  EXPECT_NE(missing.error().find("step_io"), std::string::npos);

  const std::vector<uint8_t> garbage{0, 1, 2, 3};
  EXPECT_FALSE(StepModule::Load(Server(), garbage));
}

TEST(StepModule, ViewPlacesTheCameraFromTheStepsResult) {
  // The view sits 64 units above the stepped origin, looks along the
  // command's pitch and yaw, and rolls by the state block's first float, so
  // the pose depends on all three inputs.
  const auto view = std::format(
      R"((func (export "view")
    (f32.store (i32.const {0}) (f32.load (i32.const {3})))
    (f32.store (i32.const {1}) (f32.load (i32.const {4})))
    (f32.store (i32.const {2}) (f32.add (f32.load (i32.const {5})) (f32.const 64)))
    (f32.store (i32.const {6}) (f32.load (i32.const {9})))
    (f32.store (i32.const {7}) (f32.load (i32.const {10})))
    (f32.store (i32.const {8}) (f32.load (i32.const {11})))))",
      At(io::kViewOrigin), At(io::kViewOrigin + 4), At(io::kViewOrigin + 8), At(io::kOrigin),
      At(io::kOrigin + 4), At(io::kOrigin + 8), At(io::kViewAngles), At(io::kViewAngles + 4),
      At(io::kViewAngles + 8), At(io::kAngles), At(io::kAngles + 4), At(io::kState));
  auto module = StepModule::Load(Server(), Wasm("", view));
  ASSERT_TRUE(module) << module.error();
  ASSERT_TRUE(module->has_view());
  Command command = Forward(7);
  command.angles = {-10, 90, 0};
  const Motion motion{.origin = {1, 2, 3}};
  State state;
  state.size = 4;
  const float roll = 30;
  std::memcpy(state.bytes.data(), &roll, sizeof(roll));
  auto pose = module->View(command, motion, state);
  ASSERT_TRUE(pose) << pose.error();
  EXPECT_EQ(pose->origin, (std::array<float, 3>{1, 2, 67}));
  EXPECT_EQ(pose->angles, (std::array<float, 3>{-10, 90, 30}));

  // A module without a view has none to run, and a view that is not finite
  // fails.
  auto plain = StepModule::Load(Server(), Glide());
  ASSERT_TRUE(plain) << plain.error();
  EXPECT_FALSE(plain->has_view());
  EXPECT_FALSE(plain->View(command, motion, state));
  auto infinite = StepModule::Load(
      Server(),
      Wasm("", std::format(R"((func (export "view") (f32.store (i32.const {}) (f32.const inf))))",
                           At(io::kViewAngles))));
  ASSERT_TRUE(infinite) << infinite.error();
  auto bad = infinite->View(command, motion, state);
  ASSERT_FALSE(bad);
  EXPECT_NE(bad.error().find("not finite"), std::string::npos) << bad.error();
}

TEST(StepModule, StepsTheCommandsOwnAxes) {
  // The game zeroes forward and left in its own step while no movement
  // button is held; a game driven by sticks sends axes without them, and the
  // module must still see them, as the player's game does when it predicts.
  const modlock::gameinterop::MovementCall call{
      .command = 41,
      .angles = {0, 90, 15},
      .forward = 0,
      .left = 0,
      .up = 0,
      .command_axes = {0.75f, -0.5f, 12.0f},
      .ticks = {0, 1},
      .fractions = {0.0f, 1.0f},
  };
  const auto command = modlock::wasm::StepCommand(call);
  EXPECT_EQ(command.number, 42);
  EXPECT_EQ(command.forward, 0.75f);
  EXPECT_EQ(command.left, -0.5f);
  EXPECT_EQ(command.up, 12.0f);
  EXPECT_EQ(command.angles, call.angles);
  EXPECT_EQ(command.seconds, modlock::step::CommandSeconds({0, 1}, {0.0f, 1.0f}));

  // The module moves the player on that forward axis.
  auto module = StepModule::Load(Server(), Glide());
  ASSERT_TRUE(module) << module.error();
  Motion motion;
  State state;
  ASSERT_TRUE(module->Step(command, motion, state));
  EXPECT_EQ(motion.velocity[0], 0.75f * 800 * command.seconds);
}

TEST(StepModule, DigestIsSha256) {
  // FIPS 180-4's examples, the empty input, and inputs whose padding takes
  // one block or spills into a second.
  const auto digest = [](std::string_view text) {
    return modlock::step::DigestText(modlock::step::DigestOf(
        std::span(reinterpret_cast<const uint8_t*>(text.data()), text.size())));
  };
  EXPECT_EQ(digest(""), "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855");
  EXPECT_EQ(digest("abc"), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad");
  EXPECT_EQ(digest("abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq"),
            "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1");
  EXPECT_EQ(digest(std::string(1000, 'a')),
            "41edece42d63e8d9bf515a9ba6932e1c20cbc9f5a5d134645adb5db1b9737ea3");

  // A module's digest names the bytes it loaded.
  const auto bytes = Glide();
  auto module = StepModule::Load(Server(), bytes);
  ASSERT_TRUE(module) << module.error();
  EXPECT_EQ(module->digest(), modlock::step::DigestOf(bytes));
  EXPECT_EQ(modlock::step::ParseDigest(modlock::step::DigestText(module->digest())),
            module->digest());
  EXPECT_FALSE(modlock::step::ParseDigest("abc"));
  EXPECT_FALSE(modlock::step::ParseDigest(std::string(64, 'g')));
}

TEST(StepModule, BlocksCrossTheChannelIntact) {
  using modlock::step::Block;
  using modlock::step::DecodeBlock;
  using modlock::step::EncodeBlock;
  const auto decode = [](const std::string& data) {
    return DecodeBlock(std::span(reinterpret_cast<const uint8_t*>(data.data()), data.size()));
  };

  // A running block keeps its command, including a negative one, and every
  // byte of its state, up to the limit.
  Block running{.command = -7, .kind = Block::Kind::kRunning};
  running.state.size = modlock::step::kStateLimit;
  for (uint32_t i = 0; i < running.state.size; ++i) {
    running.state.bytes[i] = static_cast<uint8_t>(i * 37);
  }
  const auto decoded = decode(EncodeBlock(running));
  ASSERT_TRUE(decoded);
  EXPECT_EQ(decoded->command, -7);
  EXPECT_EQ(decoded->kind, Block::Kind::kRunning);
  EXPECT_EQ(decoded->state.size, running.state.size);
  EXPECT_EQ(decoded->state.bytes, running.state.bytes);

  // A released block carries no state.
  const auto released = decode(EncodeBlock(Block{.command = 9, .kind = Block::Kind::kReleased}));
  ASSERT_TRUE(released);
  EXPECT_EQ(released->kind, Block::Kind::kReleased);
  EXPECT_EQ(released->command, 9);

  // Anything else is not a block.
  EXPECT_FALSE(decode("abcd"));
  EXPECT_FALSE(decode(std::string("\x01\0\0\0\x02", 5)));
  EXPECT_FALSE(decode(std::string("\x01\0\0\0\0x", 6)));
  EXPECT_FALSE(decode(std::string(5 + modlock::step::kStateLimit + 1, '\x01')));
}

TEST(StepModule, StepWallTime) {
  // One step is a fresh instance plus the module's own work; report its
  // wall time for the movement cost at the game's tick rate.
  auto module = StepModule::Load(Server(), Glide());
  ASSERT_TRUE(module) << module.error();
  Motion motion;
  State state;
  constexpr int kSteps = 20000;
  const auto start = std::chrono::steady_clock::now();
  for (int32_t number = 1; number <= kSteps; ++number) {
    ASSERT_TRUE(module->Step(Forward(number), motion, state));
  }
  const std::chrono::duration<double, std::micro> elapsed =
      std::chrono::steady_clock::now() - start;
  const double per_step = elapsed.count() / kSteps;
  std::cout << "step wall time: " << per_step << " us; at 64 Hz " << per_step * 64 / 1000
            << " ms of a core per player per second\n";
}

}  // namespace
