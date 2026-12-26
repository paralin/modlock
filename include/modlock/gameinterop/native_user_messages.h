#pragma once

#include <array>
#include <cstdint>
#include <expected>
#include <optional>
#include <span>
#include <string>
#include <string_view>
#include <variant>

#include "modlock/export.h"

namespace google::protobuf {
class MessageLite;
}

namespace modlock::gameinterop::engine {
class CameraController;
enum ScreenEffectState : int;
}  // namespace modlock::gameinterop::engine

namespace modlock::gameinterop {

// NativeUserMessages sends generated messages through engine-owned serializers.
// Calls run on the game frame thread while the engine modules remain loaded.
class MODLOCK_API NativeUserMessages {
 public:
  // TryCreate borrows the loaded network-message and game-event interfaces.
  static std::expected<NativeUserMessages, std::string> TryCreate();

  // Chat sends server-authored global chat to the addressed player slot.
  std::expected<void, std::string> Chat(int32_t slot, std::string_view text) const;

  // CenterText replaces the native center text. Refresh while visible and send
  // empty text to clear it; it does not enqueue an announcement toast.
  std::expected<void, std::string> CenterText(int32_t slot, std::string_view text) const;

  // Announce sends a stock game announcement to the addressed player slot.
  std::expected<void, std::string> Announce(int32_t slot, std::string_view title,
                                            std::string_view description) const;

  // ScreenEffectTiming is in seconds; Scale weights the effect.
  struct ScreenEffectTiming {
    float delay = 0;
    float fade_in = 0;
    float hold = 0;
    float fade_out = 0;
    float scale = 1;
  };

  // ScreenEffect plays a stock full-screen post-processing state on the
  // addressed player's view. Owner must be a live entity index, normally the
  // player's pawn; the client drops the effect otherwise.
  std::expected<void, std::string> ScreenEffect(int32_t slot, int32_t owner,
                                                engine::ScreenEffectState state,
                                                const ScreenEffectTiming& timing) const;

  // ClearScreenEffect ends every running instance of state on the player's view.
  std::expected<void, std::string> ClearScreenEffect(int32_t slot, int32_t owner,
                                                     engine::ScreenEffectState state) const;

  // SoundField is one public field of a sound event: its name without
  // "public." and its value. A string is a name the game knows by its hash,
  // such as an attachment, and an array is a position.
  struct SoundField {
    std::string name;
    std::variant<bool, float, std::string, std::array<float, 3>> value;
  };

  // PackSoundFields packs the fields as the sound system reads them: per
  // field, its name hash, its type, its payload size, a zero byte and the
  // payload, all little-endian. The client finds a field by its name hash,
  // checks its type and size, and skips one that does not match.
  static std::string PackSoundFields(std::span<const SoundField> fields);

  // StartSound plays the named sound event to the listeners, a mask of player
  // slot bits, on the source entity index, or at each listener with -1. It
  // returns the sound's id, which names it to SetSoundFields and StopSound;
  // ids are unique within the process and never 0.
  std::expected<uint32_t, std::string> StartSound(uint64_t listeners, std::string_view name,
                                                  int32_t source,
                                                  std::span<const SoundField> fields) const;

  // SetSoundFields changes the given fields of a playing sound.
  std::expected<void, std::string> SetSoundFields(uint64_t listeners, uint32_t id,
                                                  std::span<const SoundField> fields) const;

  // StopSound stops a playing sound; the client ignores an id it is not
  // playing.
  std::expected<void, std::string> StopSound(uint64_t listeners, uint32_t id) const;

  // StopSoundHash stops every playing instance of the named sound event on the
  // given source entity index, or on any source when source is -1.
  std::expected<void, std::string> StopSoundHash(uint64_t listeners, std::string_view name,
                                                 int32_t source) const;

  // CameraController adds an operation to the addressed player's camera, or
  // clears operations, as the message's action says.
  std::expected<void, std::string> CameraController(int32_t slot,
                                                    const engine::CameraController& message) const;

  // CustomGameEvent sends the addressed player a named event with opaque
  // data, reliably and in order with the player's other user messages.
  std::expected<void, std::string> CustomGameEvent(int32_t slot, std::string_view name,
                                                   std::string_view data) const;

  // GetCvarValue asks the client in slot for the value of its console
  // variable name. The client answers with clc_RespondCvarValue carrying
  // cookie, which ClientConvarQueries reads.
  std::expected<void, std::string> GetCvarValue(int32_t slot, int32_t cookie,
                                                std::string_view name) const;

  // ConVarValue is one console variable and the text of its value.
  struct ConVarValue {
    std::string name;
    std::string value;
  };

  // SetConVars sets replicated console variables on the client in slot, as
  // the server does when one of them changes. It splits the list across as
  // many messages as the size limit needs, in order. The client ignores a
  // variable it does not have or that is not flagged replicated.
  std::expected<void, std::string> SetConVars(int32_t slot,
                                              std::span<const ConVarValue> values) const;

 private:
  NativeUserMessages(void* messages, void* events) : messages_(messages), events_(events) {}

  // Send posts a message to one player slot.
  std::expected<void, std::string> Send(int32_t slot, int32_t id,
                                        const google::protobuf::MessageLite& message) const;

  // Post posts a message to each player slot whose bit is set in recipients.
  std::expected<void, std::string> Post(uint64_t recipients, int32_t id,
                                        const google::protobuf::MessageLite& message) const;

  // Engine interfaces outlive the host's frame callbacks.
  void* messages_;
  void* events_;
};

}  // namespace modlock::gameinterop
