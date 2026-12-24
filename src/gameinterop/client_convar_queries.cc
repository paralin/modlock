#include "modlock/gameinterop/client_convar_queries.h"

#include <google/protobuf/io/coded_stream.h>

#include <array>
#include <cmath>
#include <cstdio>
#include <cstring>
#include <format>
#include <string_view>
#include <utility>

#include "live_memory.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/engine_server.h"
#include "modlock/gameinterop/game_symbols.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/native_memory.h"
#include "modlock/gameinterop/native_user_messages.h"
#include "modlock/gameinterop/thunk_owner.h"
#include "modlock/gameinterop/virtual_slots.h"
#include "native_network_messages.h"
#include "src/gameinterop/engine/convar.pb.h"
#include "utf8_validity.h"

namespace modlock::gameinterop {

std::expected<void, std::string> ConvarMailbox::Ask(
    int32_t cookie, int32_t slot, uint32_t generation,
    std::chrono::steady_clock::time_point deadline) {
  // At the bound, drop the expired queries nobody took before refusing.
  std::lock_guard guard(lock_);
  if (queries_.contains(cookie)) {
    return std::unexpected("the query is already open");
  }
  if (queries_.size() >= kMaxQueries) {
    const auto now = std::chrono::steady_clock::now();
    std::erase_if(queries_, [&](const auto& entry) { return entry.second.deadline <= now; });
  }
  if (queries_.size() >= kMaxQueries) {
    return std::unexpected("too many console variable queries are waiting");
  }
  queries_.emplace(cookie, Query{.slot = slot, .generation = generation, .deadline = deadline});
  return {};
}

bool ConvarMailbox::Deliver(int32_t slot, ConvarReply reply) {
  // Only the asked client's first reply to an open query counts.
  std::lock_guard guard(lock_);
  const auto found = queries_.find(reply.cookie);
  if (found == queries_.end() || found->second.slot != slot || found->second.reply) {
    return false;
  }
  found->second.reply = std::move(reply);
  return true;
}

std::optional<ConvarOutcome> ConvarMailbox::Take(int32_t cookie,
                                                 std::chrono::steady_clock::time_point now,
                                                 const ClientOf& client_of) {
  // A query the mailbox no longer holds has timed out.
  std::unique_lock guard(lock_);
  auto found = queries_.find(cookie);
  if (found == queries_.end()) {
    return std::unexpected(ConvarFailure::kTimeout);
  }
  const int32_t slot = found->second.slot;
  guard.unlock();

  // Read the slot's client unlocked, then find the query again.
  const auto client = client_of ? client_of(slot) : std::nullopt;
  guard.lock();
  found = queries_.find(cookie);
  if (found == queries_.end()) {
    return std::unexpected(ConvarFailure::kTimeout);
  }
  Query& query = found->second;

  // A silent client's stall since the previous take does not count.
  if (client && client->silent && query.taken) {
    query.deadline += now - *query.taken;
  }
  query.taken = now;

  // The player who was asked must still hold the slot.
  std::optional<ConvarOutcome> outcome;
  if (!client || client->generation != query.generation) {
    outcome = std::unexpected(ConvarFailure::kLeft);
  } else if (query.reply) {
    outcome = std::move(*query.reply);
  } else if (now >= query.deadline) {
    outcome = std::unexpected(ConvarFailure::kTimeout);
  } else {
    return std::nullopt;
  }
  queries_.erase(found);
  return outcome;
}

void ConvarMailbox::Forget(int32_t cookie) {
  std::lock_guard guard(lock_);
  queries_.erase(cookie);
}

size_t ConvarMailbox::Size() const {
  std::lock_guard guard(lock_);
  return queries_.size();
}

namespace {

// kRespondClass is the decorated RTTI name, without its .?AV prefix and @@
// suffix, of CNetMessagePB<clc_RespondCvarValue, CCLCMsg_RespondCvarValue>,
// the engine's message object that the respond-cvar-value method receives.
constexpr std::string_view kRespondClass =
    "?$CNetMessagePB@$0BJ@VCCLCMsg_RespondCvarValue@@$0A@$00$0A@";

// The server's client list is a CUtlVector of CServerSideClient pointers
// indexed by slot: its count at kClientCountOffset and its elements at
// kClientsOffset. The server.clients signature matches code that reads both
// as constants, so a game update that moves them fails the signature.
constexpr size_t kClientCountOffset = 0x268;
constexpr size_t kClientsOffset = 0x270;

// GenerationOfHuman returns the connection generation of the fully connected
// human in slot, or nothing.
std::optional<uint32_t> GenerationOfHuman(int32_t slot) {
  const auto state = ConnectionTracker::StateForSlot(slot);
  if (!state.occupied || state.is_bot || !state.fully_connected) {
    return std::nullopt;
  }
  return state.generation;
}

// NetChannels reaches each client's net channel: engine is the engine's
// IVEngineServer2, whose net_info_slot returns a slot's INetChannelInfo, and
// since_received_slot is that interface's GetTimeSinceLastReceived.
struct NetChannels {
  void* engine = nullptr;
  size_t net_info_slot = 0;
  size_t since_received_slot = 0;
};

// IsSilent reports whether the client in slot has sent the server nothing for
// kSilence, by its net channel. A slot without a net channel is not silent.
bool IsSilent([[maybe_unused]] const NetChannels& channels, [[maybe_unused]] int32_t slot) {
#if defined(_WIN32)
  using NetInfo = void* (*)(const void*, int32_t);
  using SinceReceived = float (*)(void*);
  if (!channels.engine) {
    return false;
  }
  const auto engine_table = ReadAt<void* const*>(channels.engine);
  void* channel =
      reinterpret_cast<NetInfo>(engine_table[channels.net_info_slot])(channels.engine, slot);
  if (!channel) {
    return false;
  }
  const auto channel_table = ReadAt<void* const*>(channel);
  const float since =
      reinterpret_cast<SinceReceived>(channel_table[channels.since_received_slot])(channel);
  return std::isfinite(since) &&
         since >= std::chrono::duration<float>(ClientConvarQueries::kSilence).count();
#else
  return false;
#endif
}

#if defined(_WIN32)
// The thunk state the reply reader borrows while the hook is installed.
ConvarMailbox* g_mailbox = nullptr;
void* g_messages = nullptr;
size_t g_serialize_slot = 0;
void* const* g_server = nullptr;

void ClearThunkState() {
  g_mailbox = nullptr;
  g_messages = nullptr;
  g_server = nullptr;
}

// SlotOfClient returns the slot whose entry in the server's client list is
// client, or -1.
int32_t SlotOfClient(const void* client) {
  const auto* server = g_server ? static_cast<const std::byte*>(*g_server) : nullptr;
  if (!server || !client) {
    return -1;
  }
  const void* const* clients = nullptr;
  const auto count = ReadAt<int32_t>(server, kClientCountOffset);
  std::memcpy(&clients, server + kClientsOffset, sizeof(clients));
  if (!clients) {
    return -1;
  }
  for (int32_t slot = 0; slot < count && slot < kMaxPlayerSlots; ++slot) {
    if (clients[slot] == client) {
      return slot;
    }
  }
  return -1;
}

// IsRespondMessage checks that message is a whole clc_RespondCvarValue
// object: its table names the expected class and places it at offset zero.
bool IsRespondMessage(const void* message) {
  if (ObjectClassName(message) != kRespondClass) {
    return false;
  }
  const std::byte* table = nullptr;
  const std::byte* locator = nullptr;
  int32_t offset = -1;
  return ReadNative(message, &table, sizeof(table)) && table &&
         ReadNative(table - sizeof(void*), &locator, sizeof(locator)) && locator &&
         ReadNative(locator + 4, &offset, sizeof(offset)) && offset == 0;
}

// ReadReply copies one reply into the mailbox. A reply it cannot read is
// dropped, and its query times out.
void ReadReply(const void* client, const void* message) noexcept {
  if (!g_mailbox || !g_messages || !IsRespondMessage(message)) {
    return;
  }
  const int32_t slot = SlotOfClient(client);
  if (!IsPlayerSlot(slot)) {
    return;
  }
  std::array<uint8_t, kMaxUserMessageSize> bytes{};
  const auto size = SerializeNetworkMessage(g_messages, g_serialize_slot, message, bytes);
  if (!size) {
    return;
  }
  if (auto reply = ClientConvarQueries::Decode(std::span(bytes.data(), *size))) {
    g_mailbox->Deliver(slot, std::move(*reply));
  }
}

// RespondThunk replaces the stub, which accepts every reply and does nothing
// with it.
bool RespondThunk(void* client, const void* message) {
  ReadReply(client, message);
  return true;
}

// Serializer is the engine's network message interface and the index of its
// method that writes a message.
struct Serializer {
  void* messages;
  size_t slot;
};

std::expected<Serializer, std::string> ResolveSerializer() {
  const auto messages = ResolveEngineInterface(L"networksystem.dll", "NetworkMessagesVersion001");
  if (!messages) {
    return std::unexpected(messages.error());
  }
  const auto slot = ResolveVirtualSlot("network-messages.serialize");
  if (!slot) {
    return std::unexpected(slot.error());
  }
  return Serializer{*messages, *slot};
}

// ResolveNetChannels finds the reads that tell a stalled client from one that
// ignores us.
std::expected<NetChannels, std::string> ResolveNetChannels() {
  const auto engine = ResolveEngineInterface(L"engine2.dll", kEngineToServerVersion);
  if (!engine) {
    return std::unexpected(engine.error());
  }
  const auto net_info = ResolveVirtualSlot("engine-server.player-net-info");
  if (!net_info) {
    return std::unexpected(net_info.error());
  }
  const auto since_received = ResolveVirtualSlot("net-channel.time-since-last-received");
  if (!since_received) {
    return std::unexpected(since_received.error());
  }
  return NetChannels{*engine, *net_info, *since_received};
}

// HookReplies replaces the engine's stub for console variable replies.
std::expected<VtableSlotHook, std::string> HookReplies(const MappedModuleImage& engine) {
  // The reply slot resolves only when its entry is the stub that returns
  // true, so nothing else is ever displaced. The stub is shared by every
  // method that only returns true, so a stub found at another index belongs
  // to some other method, and the hook is refused.
  const auto table = FindVtable(engine, "CServerSideClient");
  if (!table) {
    return std::unexpected(table.error());
  }
  constexpr std::string_view kReplySlot = "server-side-client.respond-cvar-value";
  const auto slot = ResolveVirtualSlot(kReplySlot);
  if (!slot) {
    return std::unexpected(slot.error());
  }
  if (const auto recorded = FindVirtualSlot(kReplySlot)->index; *slot != recorded) {
    return std::unexpected(
        std::format("the reply slot's stub moved from {} to {}", recorded, *slot));
  }

  // Hook the class's table through a stand-in object that points at it.
  void* object = reinterpret_cast<void*>(engine.base() + *table);
  return VtableSlotHook::Install(&object, *slot, reinterpret_cast<void*>(&RespondThunk));
}
#endif

}  // namespace

std::optional<ConvarReply> ClientConvarQueries::Decode(std::span<const uint8_t> serialized) {
  // Read the length prefix; it must cover exactly the rest.
  if (serialized.empty() || serialized.size() > kMaxUserMessageSize) {
    return std::nullopt;
  }
  google::protobuf::io::CodedInputStream input(serialized.data(),
                                               static_cast<int>(serialized.size()));
  uint32_t size = 0;
  if (!input.ReadVarint32(&size) || size != serialized.size() - input.CurrentPosition()) {
    return std::nullopt;
  }

  // A reply names its query and one of the four statuses, and its text is
  // UTF-8, since every mod library reads the value as a string.
  engine::RespondCvarValue message;
  if (!message.ParseFromArray(serialized.data() + input.CurrentPosition(),
                              static_cast<int>(size)) ||
      !message.has_cookie() || message.status_code() < 0 || message.status_code() > 3 ||
      !utf8_range::IsStructurallyValid(message.name()) ||
      !utf8_range::IsStructurallyValid(message.value())) {
    return std::nullopt;
  }
  return ConvarReply{message.cookie(), static_cast<ConvarStatus>(message.status_code()),
                     message.name(), message.value()};
}

struct ClientConvarQueries::Impl {
  ConvarMailbox mailbox;
  std::optional<NativeUserMessages> sender;
  int32_t next_cookie = 1;
  NetChannels channels;
  // Restore the stub before releasing the mailbox the reader borrows.
  std::optional<ThunkOwner> owner;
};

ClientConvarQueries::ClientConvarQueries(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

ClientConvarQueries::ClientConvarQueries(ClientConvarQueries&&) noexcept = default;
ClientConvarQueries& ClientConvarQueries::operator=(ClientConvarQueries&&) noexcept = default;
ClientConvarQueries::~ClientConvarQueries() = default;

std::expected<ClientConvarQueries, std::string> ClientConvarQueries::Install() {
#if defined(_WIN32)
  // Install once.
  if (g_mailbox) {
    return std::unexpected("console variable queries are already installed");
  }

  // Resolve the sender, the serializer, the server's client list and the net
  // channels.
  auto sender = NativeUserMessages::TryCreate();
  if (!sender) {
    return std::unexpected(sender.error());
  }
  const auto serializer = ResolveSerializer();
  if (!serializer) {
    return std::unexpected(serializer.error());
  }
  const auto engine = MappedModuleImage::ForModule(L"engine2.dll");
  if (!engine) {
    return std::unexpected(engine.error());
  }
  const auto server = ResolveSignature(*engine, "server.clients");
  if (!server) {
    return std::unexpected(server.error());
  }
  const auto channels = ResolveNetChannels();
  if (!channels) {
    return std::unexpected(channels.error());
  }

  // Hook the replies, and lend the thunk what it reads them with.
  auto hook = HookReplies(*engine);
  if (!hook) {
    return std::unexpected(hook.error());
  }
  auto impl = std::make_unique<Impl>();
  impl->sender.emplace(std::move(*sender));
  impl->channels = *channels;
  g_messages = serializer->messages;
  g_serialize_slot = serializer->slot;
  g_server = static_cast<void* const*>(*server);
  g_mailbox = &impl->mailbox;
  impl->owner.emplace(std::move(*hook), &ClearThunkState);
  return ClientConvarQueries(std::move(impl));
#else
  return std::unexpected("console variable queries require the Windows host");
#endif
}

std::expected<int32_t, std::string> ClientConvarQueries::Query(int32_t slot, std::string_view name,
                                                               std::chrono::milliseconds timeout) {
  // Only a connected human's client answers.
  if (!impl_ || !impl_->sender) {
    return std::unexpected("console variable queries are not installed");
  }
  if (name.empty()) {
    return std::unexpected("the console variable name is empty");
  }
  if (!IsPlayerSlot(slot)) {
    return std::unexpected("no player is in that slot");
  }
  const auto generation = GenerationOfHuman(slot);
  if (!generation) {
    return std::unexpected("no connected player is in that slot");
  }

  // Open the query before sending, so a prompt reply finds it.
  if (timeout <= std::chrono::milliseconds::zero() || timeout > kMaxTimeout) {
    timeout = kMaxTimeout;
  }
  const int32_t cookie = impl_->next_cookie;
  impl_->next_cookie = cookie == INT32_MAX ? 1 : cookie + 1;
  if (auto asked =
          impl_->mailbox.Ask(cookie, slot, *generation, std::chrono::steady_clock::now() + timeout);
      !asked) {
    return std::unexpected(asked.error());
  }
  if (auto sent = impl_->sender->GetCvarValue(slot, cookie, name); !sent) {
    impl_->mailbox.Forget(cookie);
    return std::unexpected(sent.error());
  }
  return cookie;
}

std::optional<ConvarOutcome> ClientConvarQueries::Take(int32_t cookie) {
  if (!impl_) {
    return std::unexpected(ConvarFailure::kTimeout);
  }
  const auto client_of = [&impl = *impl_](int32_t slot) -> std::optional<ConvarClient> {
    const auto generation = GenerationOfHuman(slot);
    if (!generation) {
      return std::nullopt;
    }
    return ConvarClient{*generation, IsSilent(impl.channels, slot)};
  };
  return impl_->mailbox.Take(cookie, std::chrono::steady_clock::now(), client_of);
}

void ClientConvarQueries::Forget(int32_t cookie) {
  if (impl_) {
    impl_->mailbox.Forget(cookie);
  }
}

}  // namespace modlock::gameinterop
