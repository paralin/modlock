#include "host_app/fixtures.h"

#include <map>
#include <memory>
#include <string>
#include <utility>

#include "src/host_app/control/control.pb.h"

namespace modlock::host_app {

namespace {

// Service is what the fixtures say about one service.
struct Service {
  // replies holds the fixtures' replies by mod and method, and sources the
  // file each mod's replies came from.
  std::map<std::pair<std::string, std::string>, std::string, std::less<>> replies;
  std::map<std::string, std::string, std::less<>> sources;
  // forwards names where each forwarded mod's calls go.
  std::map<std::string, std::string, std::less<>> forwards;

  // Answer returns mod's reply for method, or an error that says what the
  // fixtures lack.
  std::expected<std::string, std::string> Answer(std::string_view mod,
                                                 std::string_view method) const {
    const auto source = sources.find(mod);
    if (source == sources.end()) {
      return std::unexpected("this host has no fixture of this service for " + std::string(mod));
    }
    const auto found = replies.find(std::pair(std::string(mod), std::string(method)));
    if (found == replies.end()) {
      return std::unexpected("the fixture " + source->second + " has no method " +
                             std::string(method));
    }
    return found->second;
  }
};

// Services holds the services by name, in the order they are provided.
using Services = std::map<std::string, Service>;

// Group sorts the fixtures' replies and forwards by their service.
Services Group(const control::Fixtures& fixtures) {
  Services services;
  for (const auto& fixture : fixtures.fixtures()) {
    auto& service = services[fixture.service()];
    service.replies.insert_or_assign({fixture.mod(), fixture.method()}, fixture.payload());
    service.sources.insert_or_assign(fixture.mod(), fixture.source());
  }
  for (const auto& forwarded : fixtures.forwards()) {
    services[forwarded.service()].forwards.insert_or_assign(forwarded.mod(), forwarded.target());
  }
  return services;
}

// Describe returns a log line for each mod the service named name answers.
std::string Describe(const std::string& name, const Service& service) {
  std::string lines;
  for (const auto& [mod, source] : service.sources) {
    if (!service.forwards.contains(mod)) {
      lines += mod + ": service " + name + ": fixture " + source + "\n";
    }
  }
  for (const auto& [mod, target] : service.forwards) {
    lines += mod + ": service " + name + ": forwarded to " + target + "\n";
  }
  return lines;
}

// ProvideForwarded provides a service that forwards some mods' calls: a
// forwarded mod's started call goes on past the gate, and its direct call to
// the gate's answer. Any other mod is answered from its fixture.
void ProvideForwarded(WasmHost& host, const std::string& name,
                      std::shared_ptr<const Service> service, const Forward& forward,
                      const Gate& gate) {
  host.ProvideLater(name, [service, forward, name, check = gate.check](
                              std::string_view mod, std::string_view method,
                              std::string_view payload, WasmReply reply) {
    if (!service->forwards.contains(mod)) {
      reply(service->Answer(mod, method));
      return;
    }
    if (check) {
      if (auto passed = check(method, payload); !passed) {
        reply(std::unexpected(std::move(passed.error())));
        return;
      }
    }
    forward(mod, name, method, payload, std::move(reply));
  });

  // Without an answer, direct calls are the host's to refuse.
  if (gate.answer) {
    host.Provide(name,
                 [service, answer = gate.answer](std::string_view mod, std::string_view method,
                                                 std::string_view payload) {
                   return service->forwards.contains(mod) ? answer(method, payload)
                                                          : service->Answer(mod, method);
                 });
  }
}

}  // namespace

std::expected<std::string, std::string> ProvideFixtures(
    WasmHost& host, std::string_view data, Forward forward,
    std::map<std::string, Gate, std::less<>> gates) {
  control::Fixtures fixtures;
  if (!fixtures.ParseFromArray(data.data(), static_cast<int>(data.size()))) {
    return std::unexpected("the fixtures file is malformed");
  }
  if (fixtures.forwards_size() > 0 && !forward) {
    return std::unexpected("the fixtures forward a service, which needs --control");
  }

  std::string lines;
  for (auto& [name, grouped] : Group(fixtures)) {
    lines += Describe(name, grouped);
    auto service = std::make_shared<const Service>(std::move(grouped));
    if (service->forwards.empty()) {
      host.Provide(name, [service](std::string_view mod, std::string_view method,
                                   std::string_view) { return service->Answer(mod, method); });
    } else {
      ProvideForwarded(host, name, std::move(service), forward, gates[name]);
    }
  }
  return lines;
}

}  // namespace modlock::host_app
