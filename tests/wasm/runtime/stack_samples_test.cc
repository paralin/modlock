// Contract tests for the stack samples of a slow call: they name the functions
// the call spent its time in, and a fast call takes none.
#include <chrono>
#include <string>
#include <vector>

#include "gtest/gtest.h"
#include "tests/mod_source.h"
#include "tests/wasm/runtime/instance_fixture.h"
#include "wasm/runtime/instance.h"

namespace instance_test {

namespace {

// A call that runs past sample_after is sampled on the epoch ticks, and the
// report names the functions it spent the time in.
TEST(WasmInstance, SamplesACallThatRunsSlow) {
  // Load a mod whose handler spins in a function called from another, once
  // the start event has passed.
  Runtime runtime;
  Recorder recorder;
  Limits limits;
  limits.sample_after = std::chrono::milliseconds{8};
  auto instance = Instance::Load(runtime, Wat(R"((module
    (memory (export "memory") 1)
    (func $spin (local $i i32)
      (loop
        (local.set $i (i32.add (local.get $i) (i32.const 1)))
        (br_if 0 (i32.lt_u (local.get $i) (i32.const 300000000)))))
    (func $update (call $spin))
    (func (export "modlock_event") (param i32) (result i64) (call $update) i64.const 0)))"),
                                 limits, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // The spin names its function and its caller, and every sample found it.
  ASSERT_TRUE((*instance)->Deliver(Event("Frame", FrameEvent{})));
  const auto samples = (*instance)->Describe().samples();
  ASSERT_GE(samples.total(), 3U);
  ASSERT_GE(samples.stacks_size(), 1);
  const auto& hot = samples.stacks(0);
  ASSERT_GE(hot.frames_size(), 2);
  EXPECT_EQ(hot.frames(0).function(), "spin");
  EXPECT_EQ(hot.frames(1).function(), "update");
  EXPECT_EQ(hot.samples(), samples.total());
}

// A call that ends within sample_after takes no sample.
TEST(WasmInstance, DoesNotSampleAFastCall) {
  Runtime runtime;
  Recorder recorder;
  Limits limits;
  limits.sample_after = std::chrono::milliseconds{8};
  auto instance = Instance::Load(runtime, Wat(R"((module
    (memory (export "memory") 1)
    (func (export "modlock_event") (param i32) (result i64) i64.const 0)))"),
                                 limits, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();
  for (int i = 0; i < 1000; ++i) {
    ASSERT_TRUE((*instance)->Deliver(Event("Frame", FrameEvent{})));
    ASSERT_EQ((*instance)->Describe().samples().total(), 0U);
  }
}

// The host asks an interpreter for its samples after the event returns. That
// call runs the mod too, so an event raised from it is refused as a nested one
// is, and one that would trap leaves the mod running.
TEST(WasmInstance, RefusesAnEventWhileTheModReturnsItsSamples) {
  // Load a mod whose first event spins past sample_after, whose sampling
  // export calls the host, and whose second event traps.
  Runtime runtime;
  Limits limits;
  limits.sample_after = std::chrono::milliseconds{8};
  Instance* running = nullptr;
  std::vector<std::string> refusals;
  auto raise = [&](const Call&) {
    auto nested = running->Deliver(Event("Damage", FrameEvent{}));
    refusals.push_back(nested ? "delivered" : nested.error());
    return Reply{};
  };
  auto instance = Instance::Load(runtime, Wat(R"((module
    (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
    (memory (export "memory") 1)
    (global $events (mut i32) (i32.const 0))
    (data (i32.const 0) "\0a\05Sleep")
    (func (export "modlock_sample_flag") (result i32) i32.const 64)
    (func (export "modlock_samples") (result i64)
      (drop (call $call (i32.const 0) (i32.const 7)))
      i64.const 0)
    (func (export "modlock_event") (param i32) (result i64) (local $i i32)
      (global.set $events (i32.add (global.get $events) (i32.const 1)))
      (if (i32.gt_u (global.get $events) (i32.const 1)) (then unreachable))
      (loop
        (local.set $i (i32.add (local.get $i) (i32.const 1)))
        (br_if 0 (i32.lt_u (local.get $i) (i32.const 300000000))))
      i64.const 0)))"),
                                 limits, raise);
  ASSERT_TRUE(instance) << instance.error();
  running = instance->get();

  // The event from the sampling export is refused, and the mod still runs.
  auto delivered = running->Deliver(Event("Frame", FrameEvent{}));
  EXPECT_TRUE(delivered) << delivered.error();
  EXPECT_EQ(refusals, std::vector<std::string>{"the mod is already handling an event"});
  EXPECT_FALSE(running->Failure());

  // The next event is no longer nested, so it reaches the mod.
  EXPECT_FALSE(running->Deliver(Event("Frame", FrameEvent{})));
  EXPECT_TRUE(running->Failure());
}

// A script mod samples its own stack: QuickJS names each function with the
// bundle's file, line and column.
TEST(WasmInstance, SamplesAScriptModsFunctions) {
  // Load the QuickJS runtime with a bundle that spins in every other event,
  // beginning with the first one after Start.
  Runtime runtime;
  Recorder recorder;
  Limits limits;
  limits.sample_after = std::chrono::milliseconds{8};
  auto instance = Instance::Load(runtime, ReadFile(QUICKJS_WASM), limits, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();
  StartEvent start;
  start.set_source(R"(
let calls = 0;
function hotLoop() {
  const end = Date.now() + 80;
  while (Date.now() < end) {}
}
function update() { hotLoop(); }
__modlock.event = () => {
  if (calls++ % 2 > 0) update();
  return new Uint8Array(0);
};
)");
  ASSERT_TRUE((*instance)->Deliver(Event("Start", start)));
  EXPECT_EQ((*instance)->Describe().samples().total(), 0U);

  // Run frames until one takes three samples. A busy machine may take fewer,
  // because the loop spins for a fixed time whether or not it has the CPU.
  ASSERT_TRUE((*instance)->Deliver(Event("Frame", FrameEvent{})));
  for (int retry = 0; retry < 50 && (*instance)->Describe().samples().total() < 3U; retry++) {
    ASSERT_TRUE((*instance)->Deliver(Event("Frame", FrameEvent{})));
    ASSERT_TRUE((*instance)->Deliver(Event("Frame", FrameEvent{})));
  }
  const auto samples = (*instance)->Describe().samples();
  ASSERT_GE(samples.total(), 3U);

  // They name the loop, its caller and the line in the bundle.
  ASSERT_GE(samples.stacks_size(), 1);
  const auto& hot = samples.stacks(0);
  ASSERT_GE(hot.frames_size(), 3);
  EXPECT_EQ(hot.frames(0).function(), "hotLoop");
  EXPECT_EQ(hot.frames(0).file(), "mod.js");
  EXPECT_EQ(hot.frames(0).line(), 5U);
  EXPECT_EQ(hot.frames(1).function(), "update");
  EXPECT_EQ(hot.frames(1).line(), 7U);

  // The next frame does not spin, and starts with an empty count.
  ASSERT_TRUE((*instance)->Deliver(Event("Frame", FrameEvent{})));
  EXPECT_LT((*instance)->Describe().samples().total(), samples.total());
}

}  // namespace

}  // namespace instance_test
