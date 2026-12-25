// Contract tests for the WebAssembly mod sandbox: the Go, Luau and Python
// example mods answer events through the protobuf boundary, and a trap, a
// runaway loop, an oversized memory or a bad boundary call stops only that
// mod. Mods share compiled modules through the runtime.
#include <chrono>
#include <format>
#include <stop_token>
#include <string>
#include <string_view>
#include <thread>
#include <vector>

#if defined(_WIN32)
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#else
#include <time.h>
#endif

#include "gtest/gtest.h"
#include "mod_source.h"
#include "wasm/runtime/instance.h"

namespace {

using modlock::wasm::Call;
using modlock::wasm::CommandEvent;
using modlock::wasm::CommandResult;
using modlock::wasm::FrameEvent;
using modlock::wasm::Instance;
using modlock::wasm::Limits;
using modlock::wasm::LogRequest;
using modlock::wasm::Reply;
using modlock::wasm::Runtime;
using modlock::wasm::ServiceCall;
using modlock::wasm::ServiceCallStarted;
using modlock::wasm::ServiceRepliedEvent;
using modlock::wasm::StartEvent;
using modlock::wasm::StartResult;
using modlock::wasm::effects::ChatRequest;
using modlock::wasm::fields::FieldResponse;
using modlock::wasm::fields::ReadFieldRequest;
using modlock::wasm::fields::WriteFieldRequest;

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

// Wat compiles WebAssembly text to a module.
std::vector<uint8_t> Wat(std::string_view text) {
  auto module = wasmtime::wat2wasm(text);
  EXPECT_TRUE(module) << module.err().message();
  return module.ok();
}

// Recorder answers host calls and keeps every call.
struct Recorder {
  std::vector<Call> calls;

  Instance::HostCall Answer() {
    return [this](const Call& call) {
      calls.push_back(call);
      return Reply{};
    };
  }
};

// Event returns a call delivering request to the mod's method.
Call Event(std::string method, const google::protobuf::MessageLite& request) {
  Call call;
  call.set_method(std::move(method));
  call.set_request(request.SerializeAsString());
  return call;
}

// Command returns a call delivering a chat command from player.
Call Command(int32_t player, std::string line) {
  CommandEvent event;
  event.set_player(player);
  event.set_line(std::move(line));
  return Event("Command", event);
}

// Parse decodes the request or response bytes of a call as Message.
template <typename Message>
Message Parse(const std::string& bytes) {
  Message message;
  EXPECT_TRUE(message.ParseFromString(bytes));
  return message;
}

// ExpectHello starts an example mod with start and checks that it registers a
// frame handler, claims only its hello command, and greets the player with
// greeting on the next frame. recorder answers the instance's host calls.
void ExpectHello(Instance& instance, const Recorder& recorder, const StartEvent& start,
                 std::string_view greeting) {
  // Start asks for frames because the mod registered a frame handler.
  auto started = instance.Deliver(Event("Start", start));
  ASSERT_TRUE(started) << started.error();
  ASSERT_EQ(started->error(), "");
  EXPECT_TRUE(Parse<StartResult>(started->response()).frames());

  // The hello command is claimed at once, and its handler waits for the next
  // frame.
  auto hello = instance.Deliver(Command(3, "hello  there"));
  ASSERT_TRUE(hello) << hello.error();
  EXPECT_TRUE(Parse<CommandResult>(hello->response()).claimed());
  EXPECT_TRUE(recorder.calls.empty());

  // Other commands pass through to the game.
  auto other = instance.Deliver(Command(3, "say hi"));
  ASSERT_TRUE(other) << other.error();
  EXPECT_FALSE(Parse<CommandResult>(other->response()).claimed());

  // The first frame greets the player, and is logged once.
  FrameEvent tick;
  tick.set_tick(7);
  const auto frame = Event("Frame", tick);
  ASSERT_TRUE(instance.Deliver(frame));

  // A second frame does not greet again.
  ASSERT_TRUE(instance.Deliver(frame));

  // The greeting is a chat, then a log line.
  ASSERT_EQ(recorder.calls.size(), 2);
  EXPECT_EQ(recorder.calls[0].method(), "Chat");
  const auto chat = Parse<ChatRequest>(recorder.calls[0].request());
  EXPECT_EQ(chat.player(), 3);
  EXPECT_EQ(chat.text(), greeting);
  EXPECT_EQ(recorder.calls[1].method(), "Log");
  EXPECT_EQ(Parse<LogRequest>(recorder.calls[1].request()).message(), "first frame at tick 7");
}

TEST(WasmInstance, GoModAnswersEvents) {
  // Load the Go example.
  Runtime runtime;
  Recorder recorder;
  auto instance = Instance::Load(runtime, ReadFile(HELLO_GO_WASM), Limits{}, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // It greets the player who asks for it.
  ExpectHello(**instance, recorder, StartEvent{}, "Hello from Go!");
}

TEST(WasmInstance, LuauModAnswersEvents) {
  // Load the Luau example.
  Runtime runtime;
  Recorder recorder;
  auto instance = Instance::Load(runtime, ReadFile(LUAU_WASM), Limits{}, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // Run the example with the library.
  const std::string library = LUAU_LIBRARY;
  StartEvent start;
  start.set_source(Zip({
      {"main.luau", Text(HELLO_LUAU_MAIN)},
      {"@modlock/init.luau", Text(library + "/init.luau")},
      {"@modlock/wire.luau", Text(library + "/wire.luau")},
  }));
  ExpectHello(**instance, recorder, start, "Hello from Luau!");
}

TEST(WasmInstance, LuauEntityClassesReadAndWriteThroughTheDeclaringClass) {
  // The host answers every read with 250 health.
  Runtime runtime;
  std::vector<Call> calls;
  const auto answer = [&calls](const Call& call) {
    calls.push_back(call);
    Reply reply;
    if (call.method() == "ReadField") {
      FieldResponse response;
      response.mutable_value()->set_integer(250);
      reply.set_response(response.SerializeAsString());
    }
    return reply;
  };
  auto instance = Instance::Load(runtime, ReadFile(LUAU_WASM), Limits{}, answer);
  ASSERT_TRUE(instance) << instance.error();

  // The mod heals the pawn it names by 50 through its typed class.
  const std::string library = LUAU_LIBRARY;
  StartEvent start;
  start.set_source(Zip({
      {"main.luau", R"(
local modlock = require("@modlock")
local entities = require("@modlock/entities")

modlock.command("heal", function(_player, args)
	local pawn: entities.CCitadelPlayerPawn = entities.new("CCitadelPlayerPawn", tonumber(args) :: number)
	pawn.m_iHealth = (pawn.m_iHealth :: number) + 50
end)
)"},
      {"@modlock/init.luau", Text(library + "/init.luau")},
      {"@modlock/wire.luau", Text(library + "/wire.luau")},
      {"@modlock/entities.luau", Text(library + "/entities.luau")},
  }));
  auto started = (*instance)->Deliver(Event("Start", start));
  ASSERT_TRUE(started) << started.error();
  ASSERT_EQ(started->error(), "");

  // The next frame heals, and both calls name CBaseEntity, which declares
  // m_iHealth.
  ASSERT_TRUE((*instance)->Deliver(Command(3, "heal 7")));
  auto frame = (*instance)->Deliver(Event("Frame", FrameEvent{}));
  ASSERT_TRUE(frame) << frame.error();
  ASSERT_EQ(frame->error(), "");
  ASSERT_EQ(calls.size(), 2);
  EXPECT_EQ(calls[0].method(), "ReadField");
  const auto read = Parse<ReadFieldRequest>(calls[0].request());
  EXPECT_EQ(read.entity(), 7);
  EXPECT_EQ(read.class_name(), "CBaseEntity");
  EXPECT_EQ(read.field(), "m_iHealth");
  EXPECT_EQ(calls[1].method(), "WriteField");
  const auto write = Parse<WriteFieldRequest>(calls[1].request());
  EXPECT_EQ(write.entity(), 7);
  EXPECT_EQ(write.class_name(), "CBaseEntity");
  EXPECT_EQ(write.field(), "m_iHealth");
  EXPECT_EQ(write.type(), modlock::wasm::fields::FIELD_TYPE_INT32);
  const auto& value = write.value();
  EXPECT_EQ(value.has_integer() ? static_cast<double>(value.integer()) : value.number(), 300);
}

TEST(WasmInstance, PythonModAnswersEvents) {
  // Load the Python example.
  Runtime runtime;
  Recorder recorder;
  auto instance = Instance::Load(runtime, ReadFile(PYTHON_WASM), Limits{}, recorder.Answer());
  ASSERT_TRUE(instance) << instance.error();

  // Run the example with the library.
  const std::string library = PYTHON_LIBRARY;
  StartEvent start;
  start.set_source(Zip({
      {"main.py", Text(HELLO_PYTHON_MAIN)},
      {"modlock/__init__.py", Text(library + "/__init__.py")},
      {"modlock/heroes.py", Text(library + "/heroes.py")},
      {"modlock/hero_table.py", Text(library + "/hero_table.py")},
      {"modlock/wire.py", Text(library + "/wire.py")},
  }));
  ExpectHello(**instance, recorder, start, "Hello from Python!");
}

// LaterCalls answers each StartServiceCall with the next number from 7, and
// keeps every call and the lines the mod logs.
struct LaterCalls {
  std::vector<Call> calls;
  std::vector<std::string> logged;
  uint64_t next = 7;

  Instance::HostCall Answer() {
    return [this](const Call& call) {
      calls.push_back(call);
      Reply reply;
      if (call.method() == "StartServiceCall") {
        ServiceCallStarted started;
        started.set_call(next++);
        reply.set_response(started.SerializeAsString());
      } else if (call.method() == "Log") {
        logged.push_back(Parse<LogRequest>(call.request()).message());
      }
      return reply;
    };
  }
};

// Replied returns the ServiceReplied event ending call with payload, or with
// failure and error.
Call Replied(uint64_t call, std::string payload,
             modlock::wasm::ServiceFailure failure = modlock::wasm::SERVICE_FAILURE_NONE,
             std::string error = {}) {
  ServiceRepliedEvent event;
  event.set_call(call);
  event.set_payload(std::move(payload));
  event.set_failure(failure);
  event.set_error(std::move(error));
  return Event("ServiceReplied", event);
}

// ExpectLaterCalls checks a mod that starts two calls to example.drills.v1
// and logs how each ends: the first answered, the second refused, and a
// reply for a call it never made ignored.
void ExpectLaterCalls(Instance& instance, LaterCalls& host) {
  // Both calls reached the host with their method, payload and timeout.
  ASSERT_EQ(host.calls.size(), 2);
  for (const auto& call : host.calls) {
    EXPECT_EQ(call.method(), "StartServiceCall");
  }
  const auto first = Parse<modlock::wasm::StartServiceCallRequest>(host.calls[0].request());
  EXPECT_EQ(first.service(), "example.drills.v1");
  EXPECT_EQ(first.method(), "List");
  EXPECT_EQ(first.payload(), "map");
  EXPECT_EQ(first.timeout_milliseconds(), 2500);
  host.calls.clear();

  // The answer reaches the first call's function, the refusal the second's.
  ASSERT_TRUE(instance.Deliver(Replied(8, "", modlock::wasm::SERVICE_FAILURE_REFUSED, "no")));
  ASSERT_TRUE(instance.Deliver(Replied(7, "two")));
  ASSERT_TRUE(instance.Deliver(Replied(7, "again")));
  ASSERT_TRUE(instance.Deliver(Replied(99, "stray")));
  EXPECT_EQ(host.logged, (std::vector<std::string>{"8 refused no", "7 reply two"}));
}

TEST(WasmInstance, LuauCallServiceLaterEndsEachCallOnce) {
  // Load the Luau runtime with a mod that starts two calls.
  Runtime runtime;
  LaterCalls host;
  auto instance = Instance::Load(runtime, ReadFile(LUAU_WASM), Limits{}, host.Answer());
  ASSERT_TRUE(instance) << instance.error();
  const std::string library = LUAU_LIBRARY;
  StartEvent start;
  start.set_source(Zip({
      {"main.luau", R"(
local modlock = require("@modlock")

modlock.callServiceLater("example.drills.v1", "List", "map", function(reply, error, failure)
	modlock.log("7 " .. (reply and ("reply " .. reply) or (failure .. " " .. (error or ""))))
end, 2.5)
modlock.callServiceLater("example.drills.v1", "Get", "", function(reply, error, failure)
	modlock.log("8 " .. (reply and ("reply " .. reply) or (failure .. " " .. (error or ""))))
end)
)"},
      {"@modlock/init.luau", Text(library + "/init.luau")},
      {"@modlock/wire.luau", Text(library + "/wire.luau")},
  }));
  auto started = (*instance)->Deliver(Event("Start", start));
  ASSERT_TRUE(started) << started.error();
  ASSERT_EQ(started->error(), "");
  ExpectLaterCalls(**instance, host);
}

TEST(WasmInstance, PythonCallServiceLaterEndsEachCallOnce) {
  // Load the Python runtime with a mod that starts two calls.
  Runtime runtime;
  LaterCalls host;
  auto instance = Instance::Load(runtime, ReadFile(PYTHON_WASM), Limits{}, host.Answer());
  ASSERT_TRUE(instance) << instance.error();
  const std::string library = PYTHON_LIBRARY;
  StartEvent start;
  start.set_source(Zip({
      {"main.py", R"(
import modlock


def ended(number):
    def done(reply, error, failure):
        if reply is not None:
            modlock.log(f"{number} reply {reply.decode()}")
        else:
            modlock.log(f"{number} {failure} {error}")
    return done


modlock.call_service_later("example.drills.v1", "List", b"map", ended(7), 2.5)
modlock.call_service_later("example.drills.v1", "Get", b"", ended(8))
)"},
      {"modlock/__init__.py", Text(library + "/__init__.py")},
      {"modlock/heroes.py", Text(library + "/heroes.py")},
      {"modlock/hero_table.py", Text(library + "/hero_table.py")},
      {"modlock/wire.py", Text(library + "/wire.py")},
  }));
  auto started = (*instance)->Deliver(Event("Start", start));
  ASSERT_TRUE(started) << started.error();
  ASSERT_EQ(started->error(), "");
  ExpectLaterCalls(**instance, host);
}

// Every instance starts from the same snapshot of the interpreter, so the
// runtime seeds the random module when a mod starts.
TEST(WasmInstance, PythonDrawsDifferInEachInstance) {
  Runtime runtime;
  std::vector<std::string> draws;
  for (int i = 0; i < 2; ++i) {
    // Start a mod that logs what it draws while it imports.
    Recorder recorder;
    auto instance = Instance::Load(runtime, ReadFile(PYTHON_WASM), Limits{}, recorder.Answer());
    ASSERT_TRUE(instance) << instance.error();
    StartEvent start;
    start.set_source(Zip({{"main.py", R"(
import random

import _modlock

_modlock.handle(lambda event: b"")
print(random.getrandbits(64))
)"}}));
    auto started = (*instance)->Deliver(Event("Start", start));
    ASSERT_TRUE(started) << started.error();
    ASSERT_EQ(recorder.calls.size(), 1u);
    draws.push_back(Parse<LogRequest>(recorder.calls[0].request()).message());
  }
  EXPECT_NE(draws[0], "");
  EXPECT_NE(draws[0], draws[1]);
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
