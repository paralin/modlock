// Contract tests for the WebAssembly mod sandbox: a trap, a runaway loop, an
// oversized memory or a bad boundary call stops only that mod. Mods share
// compiled modules through the runtime.
#include "wasm/runtime/instance.h"

#include <chrono>
#include <cstdint>
#include <format>
#include <stop_token>
#include <string>
#include <string_view>
#include <thread>

#if defined(_WIN32)
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#else
#include <time.h>
#endif

#include "gtest/gtest.h"
#include "tests/wasm/runtime/instance_fixture.h"

namespace instance_test {

namespace {

using modlock::wasm::ServiceCall;

// ThreadTime returns the processor time the calling thread has used, the clock
// the instance's budget counts. A test that must spend budget spins on it, since
// a preempted thread spends none while the wall clock runs.
std::chrono::nanoseconds ThreadTime() {
#if defined(_WIN32)
  FILETIME creation, exit, kernel, user;
  GetThreadTimes(GetCurrentThread(), &creation, &exit, &kernel, &user);
  auto hundreds = [](FILETIME time) {
    return (uint64_t{time.dwHighDateTime} << 32) | time.dwLowDateTime;
  };
  return std::chrono::nanoseconds{(hundreds(kernel) + hundreds(user)) * 100};
#else
  timespec now{};
  clock_gettime(CLOCK_THREAD_CPUTIME_ID, &now);
  return std::chrono::seconds{now.tv_sec} + std::chrono::nanoseconds{now.tv_nsec};
#endif
}

TEST(WasmInstance, TrapStopsTheMod) {
  // Load a mod whose handler traps.
  Runtime runtime;
  Recorder recorder;
  auto instance = Instance::Load(runtime, Wat(R"((module
    (memory (export "memory") 1)
    (func (export "modlock_event") (param i32) (result i64) unreachable)))"),
                                 Limits{}, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // The trap fails the event and every later one.
  const auto frame = Event("Frame", FrameEvent{});
  EXPECT_FALSE((*instance)->Deliver(frame));
  ASSERT_TRUE((*instance)->Failure());
  EXPECT_FALSE((*instance)->Deliver(frame));
}

TEST(WasmInstance, BudgetStopsARunawayLoop) {
  // Load a mod whose handler never returns.
  Runtime runtime;
  Recorder recorder;
  Limits limits;
  limits.event_budget = std::chrono::milliseconds{50};
  auto instance = Instance::Load(runtime, Wat(R"((module
    (memory (export "memory") 1)
    (func (export "modlock_event") (param i32) (result i64) (loop br 0) i64.const 0)))"),
                                 limits, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // The budget stops the loop well inside two seconds.
  const auto frame = Event("Frame", FrameEvent{});
  const auto began = std::chrono::steady_clock::now();
  EXPECT_FALSE((*instance)->Deliver(frame));
  EXPECT_LT(std::chrono::steady_clock::now() - began, std::chrono::seconds{2});
  EXPECT_TRUE((*instance)->Failure());
}

// One mod may serve many service methods, so a stopped Serve event names the
// method it was serving.
TEST(WasmInstance, BudgetNamesTheServedMethod) {
  // Load a mod whose handler never returns.
  Runtime runtime;
  Recorder recorder;
  Limits limits;
  limits.event_budget = std::chrono::milliseconds{50};
  auto instance = Instance::Load(runtime, Wat(R"((module
    (memory (export "memory") 1)
    (func (export "modlock_event") (param i32) (result i64) (loop br 0) i64.const 0)))"),
                                 limits, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // The stop names the service and its method.
  ServiceCall served;
  served.set_service("arena.match");
  served.set_method("control");
  auto delivered = (*instance)->Deliver(Event("Serve", served));
  ASSERT_FALSE(delivered);
  EXPECT_TRUE(delivered.error().starts_with("Serve arena.match/control ran past"))
      << delivered.error();
}

// A script mod evaluates its whole script in Start, which takes longer than
// one event may.
TEST(WasmInstance, StartGetsTheStartBudget) {
  // Load a mod that counts far past the event budget.
  Runtime runtime;
  Recorder recorder;
  Limits limits;
  limits.event_budget = std::chrono::milliseconds{1};
  auto instance = Instance::Load(runtime, Wat(R"((module
    (memory (export "memory") 1)
    (func (export "modlock_event") (param i32) (result i64) (local $i i32)
      (loop
        (local.set $i (i32.add (local.get $i) (i32.const 1)))
        (br_if 0 (i32.lt_u (local.get $i) (i32.const 100000000))))
      i64.const 0)))"),
                                 limits, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // Start finishes under its own budget; a frame does not.
  auto started = (*instance)->Deliver(Event("Start", StartEvent{}));
  EXPECT_TRUE(started) << started.error();
  EXPECT_FALSE((*instance)->Deliver(Event("Frame", FrameEvent{})));
}

// A host call that works long holds the engine thread as surely as a loop
// does, so it makes the event slow, and the report names where the time went.
// The slow event still finishes.
TEST(WasmInstance, SlowEventCountsHostCalls) {
  // Load a mod that calls a slow host function, then loops.
  Runtime runtime;
  Limits limits;
  limits.slow_event = std::chrono::milliseconds{50};
  auto slow = [](const Call&) {
    const auto until = ThreadTime() + std::chrono::milliseconds{200};
    while (ThreadTime() < until) {
    }
    return Reply{};
  };
  auto instance = Instance::Load(runtime, Wat(R"((module
    (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
    (memory (export "memory") 1)
    (data (i32.const 0) "\0a\05Sleep")
    (func (export "modlock_event") (param i32) (result i64) (local $i i32)
      (drop (call $call (i32.const 0) (i32.const 7)))
      (loop
        (local.set $i (i32.add (local.get $i) (i32.const 1)))
        (br_if 0 (i32.lt_u (local.get $i) (i32.const 1000))))
      i64.const 0)))"),
                                 limits, slow);
  ASSERT_TRUE(instance) << instance.error();

  // The slow event runs, and its report names the slowest call.
  auto delivered = (*instance)->Deliver(Event("Frame", FrameEvent{}));
  EXPECT_TRUE(delivered) << delivered.error();
  EXPECT_FALSE((*instance)->Failure());
  ASSERT_TRUE((*instance)->Slow());
  const auto report = (*instance)->Report();
  EXPECT_TRUE(report.starts_with("Frame took")) << report;
  EXPECT_TRUE(report.contains("the slowest Sleep at")) << report;
}

// A service call can do any work, so the report names the service and method
// too. The mod chose those names, so one that could break the log line is left
// out.
TEST(WasmInstance, ReportNamesTheServiceCalled) {
  // Report on a mod that makes one encoded call.
  Runtime runtime;
  auto report = [&](std::string_view call) -> std::string {
    auto slow = [](const Call&) {
      std::this_thread::sleep_for(std::chrono::milliseconds{2});
      return Reply{};
    };
    auto instance = Instance::Load(runtime,
                                   Wat(std::format(R"((module
      (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
      (memory (export "memory") 1)
      (data (i32.const 0) "{}")
      (func (export "modlock_event") (param i32) (result i64)
        (drop (call $call (i32.const 0) (i32.const 36)))
        i64.const 0)))",
                                                   call)),
                                   Limits{}, slow);
    if (!instance) {
      return instance.error();
    }
    auto delivered = (*instance)->Deliver(Event("Frame", FrameEvent{}));
    return delivered ? (*instance)->Report() : delivered.error();
  };

  // A plain name is printed, and one with a line break is not.
  const auto named = report(R"(\0a\0bCallService\12\15\0a\0barena.match\12\06finish)");
  EXPECT_TRUE(named.contains("the slowest CallService arena.match/finish at")) << named;
  const auto broken = report(R"(\0a\0bCallService\12\15\0a\0barena\0amatch\12\06finish)");
  EXPECT_TRUE(broken.contains("the slowest CallService at")) << broken;
}

// A stall in which the engine thread waits, as when the machine pages, is
// not the mod's work, so it spends none of the budget.
TEST(WasmInstance, BudgetSkipsAStall) {
  // Load a mod whose host call stalls past the budget.
  Runtime runtime;
  Limits limits;
  limits.event_budget = std::chrono::milliseconds{50};
  auto stalled = [](const Call&) {
    std::this_thread::sleep_for(std::chrono::milliseconds{200});
    return Reply{};
  };
  auto instance = Instance::Load(runtime, Wat(R"((module
    (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
    (memory (export "memory") 1)
    (data (i32.const 0) "\0a\05Sleep")
    (func (export "modlock_event") (param i32) (result i64)
      (drop (call $call (i32.const 0) (i32.const 7)))
      i64.const 0)))"),
                                 limits, stalled);
  ASSERT_TRUE(instance) << instance.error();

  // A stall inside a host call is waited out.
  auto delivered = (*instance)->Deliver(Event("Frame", FrameEvent{}));
  EXPECT_TRUE(delivered) << delivered.error();
}

// A host call that spends the budget returns to the mod, which the next epoch
// tick stops.
TEST(WasmInstance, BudgetStopsAModThatOverspendsInAHostCall) {
  // Load a mod that loops for good after one host call past the budget.
  Runtime runtime;
  Limits limits;
  limits.event_budget = std::chrono::milliseconds{50};
  std::chrono::nanoseconds returned{0};
  auto busy = [&returned](const Call&) {
    const auto until = ThreadTime() + std::chrono::milliseconds{200};
    while (ThreadTime() < until) {
    }
    returned = ThreadTime();
    return Reply{};
  };
  auto instance = Instance::Load(runtime, Wat(R"((module
    (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
    (memory (export "memory") 1)
    (data (i32.const 0) "\0a\05Sleep")
    (func (export "modlock_event") (param i32) (result i64)
      (drop (call $call (i32.const 0) (i32.const 7)))
      (loop (br 0))
      i64.const 0)))"),
                                 limits, busy);
  ASSERT_TRUE(instance) << instance.error();

  // The mod runs for a tick at most. The bound leaves room for a late ticker
  // and for Wine's 10 ms steps of thread time.
  auto delivered = (*instance)->Deliver(Event("Frame", FrameEvent{}));
  const auto after = ThreadTime() - returned;
  ASSERT_FALSE(delivered);
  EXPECT_TRUE(delivered.error().contains("50 ms budget")) << delivered.error();
  EXPECT_LT(after, std::chrono::milliseconds{100});
}

// Host calls do not extend the budget of a mod that makes them without end,
// however short each one is.
TEST(WasmInstance, BudgetStopsAModThatKeepsCalling) {
  // Load a mod that computes a little between endless short host calls.
  Runtime runtime;
  Limits limits;
  limits.event_budget = std::chrono::milliseconds{50};
  uint64_t calls = 0;
  auto quick = [&calls](const Call&) {
    ++calls;
    return Reply{};
  };
  auto instance = Instance::Load(runtime, Wat(R"((module
    (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
    (memory (export "memory") 1)
    (data (i32.const 0) "\0a\05Quick")
    (func (export "modlock_event") (param i32) (result i64) (local $i i32)
      (loop $calls
        (drop (call $call (i32.const 0) (i32.const 7)))
        (local.set $i (i32.const 0))
        (loop
          (local.set $i (i32.add (local.get $i) (i32.const 1)))
          (br_if 0 (i32.lt_u (local.get $i) (i32.const 1000))))
        (br $calls))
      i64.const 0)))"),
                                 limits, quick);
  ASSERT_TRUE(instance) << instance.error();

  // It has its whole budget, and little more.
  const auto began = ThreadTime();
  auto delivered = (*instance)->Deliver(Event("Frame", FrameEvent{}));
  const auto ran = ThreadTime() - began;
  ASSERT_FALSE(delivered);
  EXPECT_TRUE(delivered.error().contains("50 ms budget")) << delivered.error();
  EXPECT_GT(calls, 100U);
  EXPECT_GE(ran, std::chrono::milliseconds{40});
  EXPECT_LT(ran, std::chrono::milliseconds{150});
}

// A requested stop ends a mod that makes endless host calls, long before its
// budget does.
TEST(WasmInstance, StopEndsAModThatKeepsCalling) {
  // Load a mod that calls the host for good, which asks for a stop on the way.
  Runtime runtime;
  std::stop_source source;
  Limits limits;
  limits.stop = source.get_token();
  std::chrono::nanoseconds asked{0};
  uint64_t calls = 0;
  auto stopping = [&](const Call&) {
    if (++calls == 100) {
      source.request_stop();
      asked = ThreadTime();
    }
    return Reply{};
  };
  auto instance = Instance::Load(runtime, Wat(R"((module
    (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
    (memory (export "memory") 1)
    (data (i32.const 0) "\0a\05Quick")
    (func (export "modlock_event") (param i32) (result i64)
      (loop
        (drop (call $call (i32.const 0) (i32.const 7)))
        (br 0))
      i64.const 0)))"),
                                 limits, stopping);
  ASSERT_TRUE(instance) << instance.error();

  // The mod stops within about one epoch tick of the request.
  auto delivered = (*instance)->Deliver(Event("Frame", FrameEvent{}));
  const auto after = ThreadTime() - asked;
  ASSERT_FALSE(delivered);
  EXPECT_TRUE(delivered.error().contains("stopped")) << delivered.error();
  EXPECT_GE(calls, 100U);
  EXPECT_LT(after, std::chrono::milliseconds{100});
}

// A wait a mod asks for would hold the engine thread and spend no budget, so
// the host answers it at once with an event for each subscription.
TEST(WasmInstance, ClockWaitReturnsAtOnce) {
  // Load a mod that waits three seconds on a clock, then checks the answer: no
  // error, one event, and the subscription's user data and kind.
  Runtime runtime;
  Recorder recorder;
  auto instance = Instance::Load(runtime, Wat(R"((module
    (import "wasi_snapshot_preview1" "poll_oneoff"
      (func $poll (param i32 i32 i32 i32) (result i32)))
    (memory (export "memory") 1)
    (func (export "modlock_event") (param i32) (result i64)
      (i64.store (i32.const 0) (i64.const 77))
      (i32.store (i32.const 16) (i32.const 1))
      (i64.store (i32.const 24) (i64.const 3000000000))
      (i64.store (i32.const 72) (i64.const -1))
      (if (call $poll (i32.const 0) (i32.const 64) (i32.const 1) (i32.const 128))
        (then unreachable))
      (if (i32.ne (i32.load (i32.const 128)) (i32.const 1)) (then unreachable))
      (if (i64.ne (i64.load (i32.const 64)) (i64.const 77)) (then unreachable))
      (if (i64.ne (i64.load (i32.const 72)) (i64.const 0)) (then unreachable))
      (if (i32.ne (call $poll (i32.const 65530) (i32.const 64) (i32.const 1) (i32.const 128))
                  (i32.const 21))
        (then unreachable))
      i64.const 0)))"),
                                 Limits{}, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // The event ends long before the wait would have.
  const auto began = std::chrono::steady_clock::now();
  auto delivered = (*instance)->Deliver(Event("Frame", FrameEvent{}));
  EXPECT_TRUE(delivered) << delivered.error();
  EXPECT_LT(std::chrono::steady_clock::now() - began, std::chrono::seconds{1});
}

// An atomic wait needs a shared memory, which the host does not offer a mod, so
// a mod cannot wait that way either.
TEST(WasmInstance, RefusesASharedMemory) {
  Runtime runtime;
  Recorder recorder;
  EXPECT_FALSE(Instance::Load(runtime, Wat(R"((module
    (memory (export "memory") 1 1 shared)
    (func (export "modlock_event") (param i32) (result i64)
      (drop (memory.atomic.wait32 (i32.const 0) (i32.const 0) (i64.const 3000000000)))
      i64.const 0)))"),
                              Limits{}, recorder.Answer()));
}

TEST(WasmInstance, MemoryLimitRefusesALargeMod) {
  // A mod that asks for 64 pages is refused under a one megabyte limit.
  Runtime runtime;
  Recorder recorder;
  Limits limits;
  limits.memory_bytes = 1 << 20;
  auto instance = Instance::Load(runtime, Wat(R"((module
    (memory (export "memory") 64)
    (func (export "modlock_event") (param i32) (result i64) i64.const 0)))"),
                                 limits, recorder.Answer());
  EXPECT_FALSE(instance);
}

TEST(WasmInstance, RequestOutsideMemoryStopsTheMod) {
  // Load a mod whose request runs off the end of memory.
  Runtime runtime;
  Recorder recorder;
  auto instance = Instance::Load(runtime, Wat(R"((module
    (import "modlock" "host_call" (func $call (param i32 i32) (result i32)))
    (memory (export "memory") 1)
    (func (export "modlock_event") (param i32) (result i64)
      (drop (call $call (i32.const 65530) (i32.const 100)))
      i64.const 0)))"),
                                 Limits{}, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // The request fails without a host call.
  const auto frame = Event("Frame", FrameEvent{});
  auto delivered = (*instance)->Deliver(frame);
  ASSERT_FALSE(delivered);
  EXPECT_NE(delivered.error().find("outside memory"), std::string::npos) << delivered.error();
  EXPECT_TRUE(recorder.calls.empty());
}

TEST(WasmRuntime, SharesACompiledModuleWhileItIsHeld) {
  // Compile one empty module.
  Runtime runtime;
  const auto bytes = Wat("(module)");

  // A second compile of the same bytes returns the held module.
  auto first = runtime.Compile(bytes);
  ASSERT_TRUE(first) << first.error();
  auto second = runtime.Compile(bytes);
  ASSERT_TRUE(second) << second.error();
  EXPECT_EQ(first->get(), second->get());
}

}  // namespace

}  // namespace instance_test
