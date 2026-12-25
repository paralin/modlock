#pragma once

// What the tests that run a mod in its own instance share.

#include <cstdint>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "gtest/gtest.h"
#include "wasm/runtime/instance.h"

namespace instance_test {

using modlock::wasm::Call;
using modlock::wasm::FrameEvent;
using modlock::wasm::Instance;
using modlock::wasm::Limits;
using modlock::wasm::Reply;
using modlock::wasm::Runtime;
using modlock::wasm::StartEvent;

// Wat compiles WebAssembly text to a module.
inline std::vector<uint8_t> Wat(std::string_view text) {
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
inline Call Event(std::string method, const google::protobuf::MessageLite& request) {
  Call call;
  call.set_method(std::move(method));
  call.set_request(request.SerializeAsString());
  return call;
}

// Parse decodes the request or response bytes of a call as Message.
template <typename Message>
Message Parse(const std::string& bytes) {
  Message message;
  EXPECT_TRUE(message.ParseFromString(bytes));
  return message;
}

}  // namespace instance_test
