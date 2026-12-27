// Contract tests for mods in each language: the Go, Luau and Python example
// mods answer events through the protobuf boundary, and the Luau and Python
// libraries end each later service call once.
#include <cstdint>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "gtest/gtest.h"
#include "tests/mod_source.h"
#include "tests/wasm/runtime/instance_fixture.h"
#include "wasm/runtime/instance.h"

namespace instance_test {

namespace {

using modlock::wasm::CommandEvent;
using modlock::wasm::CommandResult;
using modlock::wasm::LogRequest;
using modlock::wasm::ServiceCallStarted;
using modlock::wasm::ServiceRepliedEvent;
using modlock::wasm::StartResult;
using modlock::wasm::effects::ChatRequest;
using modlock::wasm::fields::FieldResponse;
using modlock::wasm::fields::ReadFieldRequest;
using modlock::wasm::fields::ReadFieldsRequest;
using modlock::wasm::fields::ReadFieldsResponse;
using modlock::wasm::fields::WriteFieldRequest;

// Command returns a call delivering a chat command from player.
Call Command(int32_t player, std::string line) {
  CommandEvent event;
  event.set_player(player);
  event.set_line(std::move(line));
  return Event("Command", event);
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

TEST(WasmInstance, LuauReadsManyFieldsInOneCall) {
  // The host has one live entity, whose scale it reads and whose name it can't,
  // and one that is gone.
  Runtime runtime;
  std::vector<Call> calls;
  const auto answer = [&calls](const Call& call) {
    calls.push_back(call);
    Reply reply;
    if (call.method() == "ReadFields") {
      ReadFieldsResponse response;
      auto& read = *response.mutable_read();
      read.add_entities(9);
      read.add_gone(7);
      read.add_columns()->add_numbers(0.5);
      auto& names = *read.add_columns();
      names.add_texts("");
      names.add_refused(9);
      names.set_error("not a prop");
      reply.set_response(response.SerializeAsString());
    }
    return reply;
  };
  auto instance = Instance::Load(runtime, ReadFile(LUAU_WASM), Limits{}, answer);
  ASSERT_TRUE(instance) << instance.error();

  // The mod reads both fields as it starts, and logs all of the answer.
  const std::string library = LUAU_LIBRARY;
  StartEvent start;
  start.set_source(Zip({
      {"main.luau", R"(
local modlock = require("@modlock")

local read = modlock.readFields({ 7, 9 }, {
	{ className = "CGameSceneNode", field = "m_flScale", type = "float32" },
	{ className = "CProp", field = "m_name", type = "string" },
})
if read then
	local scales, names = read.columns[1], read.columns[2]
	modlock.log(`{read.entities[1]} {read.gone[1]} {scales.numbers[1]} {#scales.refused} "{names.texts[1]}" {names.refused[1]} {names.error}`)
end
)"},
      {"@modlock/init.luau", Text(library + "/init.luau")},
      {"@modlock/wire.luau", Text(library + "/wire.luau")},
  }));
  auto started = (*instance)->Deliver(Event("Start", start));
  ASSERT_TRUE(started) << started.error();
  ASSERT_EQ(started->error(), "");
  ASSERT_EQ(calls.size(), 2);
  EXPECT_EQ(calls[1].method(), "Log");
  EXPECT_EQ(Parse<LogRequest>(calls[1].request()).message(), "9 7 0.5 0 \"\" 9 not a prop");

  // The request carries both handles and both fields.
  const auto request = Parse<ReadFieldsRequest>(calls[0].request());
  ASSERT_EQ(request.entities_size(), 2);
  EXPECT_EQ(request.entities(1), 9);
  ASSERT_EQ(request.fields_size(), 2);
  EXPECT_EQ(request.fields(0).class_name(), "CGameSceneNode");
  EXPECT_EQ(request.fields(1).field(), "m_name");
  EXPECT_EQ(request.fields(1).type(), modlock::wasm::fields::FIELD_TYPE_STRING);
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

}  // namespace

}  // namespace instance_test
