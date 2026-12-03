#pragma once

#include <expected>
#include <functional>
#include <map>
#include <string>
#include <string_view>

#include "modlock/wasm_host.h"

namespace modlock::host_app {

// Forward hands one mod's started call of a service to whoever answers it in
// a later frame, such as the controller.
using Forward =
    std::function<void(std::string_view mod, std::string_view service, std::string_view method,
                       std::string_view payload, WasmReply reply)>;

// Gate stands between a forwarded service and its forward: answer takes a
// forwarded mod's direct calls, which the forward cannot answer within the
// frame, and check passes or refuses each started call before it goes on.
struct Gate {
  std::function<std::expected<std::string, std::string>(std::string_view method,
                                                        std::string_view payload)>
      answer;
  std::function<std::expected<void, std::string>(std::string_view method, std::string_view payload)>
      check;
};

// ProvideFixtures provides every service the Fixtures message in data names,
// answering each mod's call to a method with that mod's fixture reply. A
// method or a mod the fixtures lack is refused, naming the fixture file. A
// service the message forwards for a mod takes that mod's started calls and
// hands them to forward, through the service's gate in gates when it has
// one. It returns one line per service and mod for the host's log, or an
// error for a message that does not parse or that forwards with no forward.
[[nodiscard]] std::expected<std::string, std::string> ProvideFixtures(
    WasmHost& host, std::string_view data, Forward forward = {},
    std::map<std::string, Gate, std::less<>> gates = {});

}  // namespace modlock::host_app
