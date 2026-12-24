//go:build deps_only

#include "wasm/players/player_scope.h"

#include <memory>

#include "google/protobuf/descriptor.h"
#include "google/protobuf/message.h"
#include "wasm/host_service.gen.h"

namespace modlock::wasm {

namespace {

// RequestType returns the request message type of method in the named
// service, or null when the service has no such method.
const google::protobuf::Descriptor* RequestType(std::string_view service, std::string_view method) {
  const auto* found =
      google::protobuf::DescriptorPool::generated_pool()->FindServiceByName(std::string(service));
  if (!found) {
    return nullptr;
  }
  const auto* called = found->FindMethodByName(std::string(method));
  return called ? called->input_type() : nullptr;
}

}  // namespace

uint64_t PlayerScope::Apart() const {
  uint64_t slots = 0;
  if (scope_.players && scope_.apart) {
    for (const auto slot : *scope_.players) {
      if (slot >= 0 && slot < 64) {
        slots |= uint64_t{1} << slot;
      }
    }
  }
  return slots;
}

PlayerScope::Contact PlayerScope::Hit(std::optional<int32_t> attacker,
                                      std::optional<int32_t> victim) const {
  if (!Limited()) {
    return Contact::kHear;
  }
  const bool by = attacker && scope_.players->contains(*attacker);
  const bool on = victim && scope_.players->contains(*victim);
  if (attacker && victim && by != on) {
    return Contact::kBlock;
  }
  return by || on ? Contact::kHear : Contact::kPass;
}

std::string PlayerScope::Refuse(const Call& call) const {
  // The host itself refuses a method without a policy, which it lacks.
  const auto* policy = Limited() ? PolicyOf(call.method()) : nullptr;
  if (!policy) {
    return {};
  }
  if (policy->reach == Reach::kServer && !scope_.world) {
    return "this mod serves only some players and may not call " + call.method();
  }
  if (!policy->players.empty() &&
      !Addresses("modlock.wasm.Host", call.method(), policy->players, call.request())) {
    return "this mod does not serve the player " + call.method() + " names";
  }
  return {};
}

bool PlayerScope::Hears(const Call& event) const {
  constexpr std::string_view kService = "modlock.wasm.Mod";
  return !Limited() || (Addresses(kService, event.method(), "player", event.request()) &&
                        Addresses(kService, event.method(), "players", event.request()));
}

void PlayerScope::Keep(google::protobuf::RepeatedPtrField<players::Connection>& players) const {
  if (!Limited()) {
    return;
  }
  for (int i = players.size() - 1; i >= 0; --i) {
    if (!Serves(players.Get(i).player())) {
      players.DeleteSubrange(i, 1);
    }
  }
}

bool PlayerScope::Addresses(std::string_view service, std::string_view method,
                            std::string_view field, const std::string& message) const {
  // Only a field of slots names players.
  const auto* type = RequestType(service, method);
  const auto* slots = type ? type->FindFieldByName(std::string(field)) : nullptr;
  if (!slots || slots->cpp_type() != google::protobuf::FieldDescriptor::CPPTYPE_INT32) {
    return true;
  }

  // Decode the message and check each slot it names. One that does not
  // decode reaches the host, which refuses it as malformed.
  std::unique_ptr<google::protobuf::Message> decoded(
      google::protobuf::MessageFactory::generated_factory()->GetPrototype(type)->New());
  if (!decoded->ParseFromString(message)) {
    return true;
  }
  const auto* reflection = decoded->GetReflection();
  if (!slots->is_repeated()) {
    return Serves(reflection->GetInt32(*decoded, slots));
  }
  for (int i = 0; i < reflection->FieldSize(*decoded, slots); ++i) {
    if (!Serves(reflection->GetRepeatedInt32(*decoded, slots, i))) {
      return false;
    }
  }
  return true;
}

}  // namespace modlock::wasm
