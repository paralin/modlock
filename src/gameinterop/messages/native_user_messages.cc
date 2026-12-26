#include "modlock/gameinterop/native_user_messages.h"

#include <array>
#include <atomic>
#include <bit>
#include <cstddef>
#include <optional>
#include <span>
#include <string>
#include <variant>

#include "gameinterop/native_network_messages.h"
#include "gameinterop/string_hash.h"
#include "google/protobuf/io/coded_stream.h"
#include "google/protobuf/io/zero_copy_stream_impl_lite.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/virtual_slots.h"
#include "src/gameinterop/engine/camera.pb.h"
#include "src/gameinterop/engine/chat.pb.h"
#include "src/gameinterop/engine/convar.pb.h"
#include "src/gameinterop/engine/custom_game_event.pb.h"
#include "src/gameinterop/engine/hud.pb.h"
#include "src/gameinterop/engine/sound.pb.h"

namespace modlock::gameinterop {
namespace {

// kHudPrintCenter is HUD_PRINTCENTER, the text message destination that
// centers the text on screen.
constexpr int32_t kHudPrintCenter = 4;

// next_sound_id allocates sound ids. The game numbers its own sounds upward
// from 1 and wraps below 2^31, so starting at 2^30 keeps ours apart from
// every sound a session plays; the game's count would need a billion sounds
// to reach ours.
std::atomic<uint32_t> next_sound_id{uint32_t{1} << 30};

// SoundFieldType is the packed type of a sound field.
enum class SoundFieldType : uint8_t {
  kBool = 1,
  kToken = 6,
  kFloat = 8,
  kFloat3 = 10,
};

#if defined(_WIN32)
// Framed returns message as the engine parses one: its length, then its bytes.
std::optional<std::string> Framed(const google::protobuf::MessageLite& message) {
  std::string framed;
  google::protobuf::io::StringOutputStream output(&framed);
  google::protobuf::io::CodedOutputStream coded(&output);
  coded.WriteVarint32(static_cast<uint32_t>(message.ByteSizeLong()));
  if (!message.SerializeToCodedStream(&coded) || coded.HadError()) {
    return std::nullopt;
  }
  coded.Trim();
  return framed;
}
#endif

}  // namespace

std::expected<NativeUserMessages, std::string> NativeUserMessages::TryCreate() {
  const auto system = ResolveEventSystem();
  if (!system) {
    return std::unexpected(system.error());
  }
  return NativeUserMessages(system->messages, system->events);
}

std::expected<void, std::string> NativeUserMessages::Chat(int32_t slot,
                                                          std::string_view text) const {
  // Send all chat from no player.
  engine::ChatMessage message;
  message.set_player_slot(-1);
  message.set_text(text);
  message.set_all_chat(true);
  return Send(slot, kChatMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::CenterText(int32_t slot,
                                                                std::string_view text) const {
  engine::HudTextMessage message;
  message.set_dest(kHudPrintCenter);
  message.add_param(text);
  return Send(slot, kHudTextMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::Announce(int32_t slot, std::string_view title,
                                                              std::string_view description) const {
  engine::HudAnnouncement message;
  message.set_title_locstring(title);
  message.set_description_locstring(description);
  return Send(slot, kHudAnnouncementMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::ScreenEffect(
    int32_t slot, int32_t owner, engine::ScreenEffectState state,
    const ScreenEffectTiming& timing) const {
  // Name the effect's owner and state.
  engine::ScreenEffect message;
  message.set_entindex_owner(owner);
  message.set_state(state);

  // Time and scale it, then send it.
  message.set_delay(timing.delay);
  message.set_fade_in_time(timing.fade_in);
  message.set_hold_time(timing.hold);
  message.set_fade_out_time(timing.fade_out);
  message.set_scale(timing.scale);
  return Send(slot, kScreenEffectMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::ClearScreenEffect(
    int32_t slot, int32_t owner, engine::ScreenEffectState state) const {
  // Clear the owner's effect in this state.
  engine::ScreenEffect message;
  message.set_entindex_owner(owner);
  message.set_clear_all_states(true);
  message.set_state(state);
  return Send(slot, kScreenEffectMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::CameraController(
    int32_t slot, const engine::CameraController& message) const {
  return Send(slot, kCameraControllerMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::CustomGameEvent(int32_t slot,
                                                                     std::string_view name,
                                                                     std::string_view data) const {
  engine::CustomGameEvent message;
  message.set_event_name(name);
  message.set_data(data);
  return Send(slot, kCustomGameEventMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::GetCvarValue(int32_t slot, int32_t cookie,
                                                                  std::string_view name) const {
  engine::GetCvarValue message;
  message.set_cookie(cookie);
  message.set_cvar_name(std::string(name));
  return Send(slot, kGetCvarValueMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::SetConVars(
    int32_t slot, std::span<const ConVarValue> values) const {
  // Fill each message up to the size limit, leaving room for one entry's
  // tag and length, and send it before starting the next.
  engine::SetConVar message;
  const auto flush = [&]() -> std::expected<void, std::string> {
    if (message.convars().cvars_size() == 0) {
      return {};
    }
    auto sent = Send(slot, kSetConVarMessageId, message);
    message.Clear();
    return sent;
  };
  for (const auto& value : values) {
    // A variable that cannot fit in a message of its own is skipped.
    const size_t entry = value.name.size() + value.value.size() + 16;
    if (entry > kMaxUserMessageSize) {
      continue;
    }
    if (message.ByteSizeLong() + entry > kMaxUserMessageSize) {
      if (auto sent = flush(); !sent) {
        return sent;
      }
    }
    auto* cvar = message.mutable_convars()->add_cvars();
    cvar->set_name(value.name);
    cvar->set_value(value.value);
  }
  return flush();
}

std::string NativeUserMessages::PackSoundFields(std::span<const SoundField> fields) {
  std::string packed;
  const auto word = [&](uint32_t bits) {
    for (int shift = 0; shift < 32; shift += 8) {
      packed.push_back(static_cast<char>(bits >> shift));
    }
  };
  for (const auto& field : fields) {
    // Hash the name, then write the value as its type's 32-bit words.
    word(MurmurHash2("public." + field.name, kSoundFieldSeed));
    const auto add = [&](SoundFieldType type, std::span<const uint32_t> words) {
      packed.push_back(static_cast<char>(type));
      packed.push_back(static_cast<char>(words.size_bytes()));
      packed.push_back(0);
      for (const uint32_t bits : words) {
        word(bits);
      }
    };
    if (const auto* flag = std::get_if<bool>(&field.value)) {
      // The game sends a bool as the float 0 or 1.
      add(SoundFieldType::kBool, std::array{std::bit_cast<uint32_t>(*flag ? 1.0f : 0.0f)});
    } else if (const auto* number = std::get_if<float>(&field.value)) {
      add(SoundFieldType::kFloat, std::array{std::bit_cast<uint32_t>(*number)});
    } else if (const auto* name = std::get_if<std::string>(&field.value)) {
      add(SoundFieldType::kToken, std::array{MurmurHash2(*name, kSoundFieldSeed)});
    } else {
      add(SoundFieldType::kFloat3,
          std::bit_cast<std::array<uint32_t, 3>>(std::get<std::array<float, 3>>(field.value)));
    }
  }
  return packed;
}

std::expected<uint32_t, std::string> NativeUserMessages::StartSound(
    uint64_t listeners, std::string_view name, int32_t source,
    std::span<const SoundField> fields) const {
  // The id also seeds the sound's random choices, as the game's own do.
  const uint32_t id = next_sound_id.fetch_add(1, std::memory_order_relaxed);
  engine::SoundStart message;
  message.set_soundevent_guid(static_cast<int32_t>(id));
  message.set_soundevent_hash(MurmurHash2(name, kSoundNameSeed));
  message.set_source_entity_index(source);
  message.set_seed(static_cast<int32_t>(id));
  if (auto packed = PackSoundFields(fields); !packed.empty()) {
    message.set_packed_params(std::move(packed));
  }
  if (auto posted = Post(listeners, kSoundStartMessageId, message); !posted) {
    return std::unexpected(posted.error());
  }
  return id;
}

std::expected<void, std::string> NativeUserMessages::SetSoundFields(
    uint64_t listeners, uint32_t id, std::span<const SoundField> fields) const {
  engine::SoundParams message;
  message.set_soundevent_guid(static_cast<int32_t>(id));
  message.set_packed_params(PackSoundFields(fields));
  return Post(listeners, kSoundParamsMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::StopSound(uint64_t listeners,
                                                               uint32_t id) const {
  engine::SoundStop message;
  message.set_soundevent_guid(static_cast<int32_t>(id));
  return Post(listeners, kSoundStopMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::StopSoundHash(uint64_t listeners,
                                                                   std::string_view name,
                                                                   int32_t source) const {
  engine::SoundStopHash message;
  message.set_soundevent_hash(MurmurHash2(name, kSoundNameSeed));
  message.set_source_entity_index(source);
  return Post(listeners, kSoundStopHashMessageId, message);
}

std::expected<void, std::string> NativeUserMessages::Send(
    int32_t slot, int32_t id, const google::protobuf::MessageLite& message) const {
  if (!IsPlayerSlot(slot)) {
    return std::unexpected("native user recipient slot is invalid");
  }
  return Post(uint64_t{1} << slot, id, message);
}

std::expected<void, std::string> NativeUserMessages::Post(
    uint64_t recipients, int32_t id, const google::protobuf::MessageLite& message) const {
  // A message to nobody is already delivered; refuse a bad size.
  if (recipients == 0) {
    return {};
  }
  const auto size = message.ByteSizeLong();
  if (size == 0 || size > kMaxUserMessageSize) {
    return std::unexpected("native user message size is invalid");
  }

#if defined(_WIN32)
  // Find the three engine methods.
  size_t find_slot = 0;
  size_t unserialize_slot = 0;
  size_t post_slot = 0;
  const VirtualSlotIndex slots[] = {
      {"network-messages.find-by-id", &find_slot},
      {"network-messages.unserialize", &unserialize_slot},
      {"game-event-system.post-event", &post_slot},
  };
  if (auto resolved = ResolveVirtualSlots(slots); !resolved) {
    return resolved;
  }

  // The installed engine compares all 32 bits of the message ID. A 16-bit
  // declaration leaves the upper argument bits unspecified on Windows x64.
  using Find = void* (*)(void*, int32_t);
  auto* serializer = NetworkMessagesMethod<Find>(messages_, find_slot)(messages_, id);
  if (!serializer) {
    return std::unexpected("native user message serializer unavailable");
  }

  // Encode the message, then parse it into the engine's own.
  const auto framed = Framed(message);
  if (!framed) {
    return std::unexpected("native user message serialization failed");
  }
  const auto native_message = ParseNetworkMessage(
      messages_, unserialize_slot, serializer,
      std::span(reinterpret_cast<const uint8_t*>(framed->data()), framed->size()));
  if (!native_message) {
    return std::unexpected("native user message decoding failed");
  }

  // Post it to the recipients.
  using PostEvent = void (*)(void*, int32_t, bool, int32_t, const uint64_t*, void*, const void*,
                             unsigned long, int32_t);

  // BUF_RELIABLE=1. PostEventAbstract copies the message before returning.
  // The client count is the mask's bit extent, including unselected lower slots.
  const auto clients = static_cast<int32_t>(std::bit_width(recipients));
  reinterpret_cast<PostEvent>((*static_cast<void***>(events_))[post_slot])(
      events_, -1, false, clients, &recipients, serializer, native_message.get(), 0, 1);
  return {};
#else
  (void)id;
  return std::unexpected("native user messages require the Windows host");
#endif
}

}  // namespace modlock::gameinterop
