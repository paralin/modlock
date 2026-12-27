#pragma once

#include <cstdint>
#include <expected>
#include <functional>
#include <optional>
#include <set>
#include <string>

#include "modlock/engine_host.h"
#include "modlock/gameinterop/native_user_messages.h"
#include "src/gameinterop/engine/hud.pb.h"
#include "src/wasm/combat/combat.pb.h"
#include "src/wasm/effects/effects.pb.h"
#include "src/wasm/players/players.pb.h"
#include "src/wasm/wasm.pb.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/roster.h"

namespace modlock::wasm {

class GameServices;

// Effects carries the calls that act on the game at once and keep nothing:
// server commands, messages, screen effects, sounds, heals, damage, kills and
// traces. It keeps only the reason its last trace was unavailable, so it runs
// no hooks and is not one of the game's modules.
class Effects final : public EffectsCalls {
 public:
  // services, engine and players outlive the effects, and mod names the mod
  // whose calls they answer.
  Effects(GameServices& services, EngineHost* engine, Roster& players,
          std::function<std::string()> mod);

  Effects(const Effects&) = delete;
  Effects& operator=(const Effects&) = delete;

  // ServerCommand runs one server console line.
  std::expected<void, std::string> ServerCommand(const ServerCommandRequest& request) override;

  // The messages show text to one player, or to every player.
  std::expected<void, std::string> Chat(const effects::ChatRequest& request) override;
  std::expected<void, std::string> CenterText(const effects::CenterTextRequest& request) override;
  std::expected<void, std::string> Announce(const effects::AnnounceRequest& request) override;

  // The screen effects show or clear an effect on a player's screen.
  std::expected<void, std::string> ScreenEffect(
      const effects::ScreenEffectRequest& request) override;
  std::expected<void, std::string> ClearScreenEffect(
      const effects::ClearScreenEffectRequest& request) override;

  // The sounds start a sound on a player's hero or an entity, change it or
  // stop it.
  std::expected<effects::SoundResponse, std::string> Sound(
      const effects::SoundRequest& request) override;
  std::expected<effects::SoundResponse, std::string> EmitSound(
      const effects::EmitSoundRequest& request) override;
  std::expected<void, std::string> AdjustSound(const effects::AdjustSoundRequest& request) override;
  std::expected<void, std::string> StopSound(const effects::StopSoundRequest& request) override;
  std::expected<void, std::string> StopSoundByName(
      const effects::StopSoundByNameRequest& request) override;

  // Heal raises a live hero's health, at most to its maximum.
  std::expected<void, std::string> Heal(const players::HealRequest& request) override;

  // Damage and KillEntity hurt or kill a hero or unit through the game's
  // damage path.
  std::expected<void, std::string> Damage(const combat::HitOptions& request) override;
  std::expected<void, std::string> KillEntity(const combat::KillOptions& request) override;

  // Trace casts a line through the world's collision. A host that cannot
  // trace answers unavailable rather than failing the call, and logs the
  // reason once each time it changes; only invalid options fail the call.
  std::expected<combat::TraceResult, std::string> Trace(
      const combat::TraceOptions& request) override;

 private:
  // Screen is what a screen effect call needs: the message sender, the entity
  // index the effect belongs to and the game's state for it.
  struct Screen {
    const gameinterop::NativeUserMessages* messages;
    int32_t owner;
    gameinterop::engine::ScreenEffectState state;
  };

  // ResolveScreen resolves effect on the screen of slot's player.
  std::expected<Screen, std::string> ResolveScreen(int32_t slot, effects::ScreenEffect effect);

  // ScreenOwner returns the entity index a screen effect for slot belongs to.
  std::expected<int32_t, std::string> ScreenOwner(int32_t slot);

  // HumanSlots returns the slot bits of the connected human players, whose
  // clients can hear a sound.
  static uint64_t HumanSlots();

  // CheckSound logs the name of a sound event the game does not have, once for
  // each name. Only a player whose content adds the event hears it, and no
  // client reports a name it does not know.
  void CheckSound(const std::string& sound);

  // PlaySound starts a sound on the source entity index, shaped and
  // addressed by options.
  std::expected<effects::SoundResponse, std::string> PlaySound(
      const std::string& sound, int32_t source, const effects::SoundOptions& options);

  // Combatant resolves a hero or unit that can safely receive damage events.
  std::expected<void*, std::string> Combatant(uint32_t handle);

  // Sources are the live entities behind a hit or a kill.
  struct Sources {
    void* attacker;
    void* inflictor;
    // ability is null when none dealt it.
    void* ability;
  };

  // ResolveSources resolves who dealt a hit and with what. An inflictor of 0
  // is the attacker. The handles carry their generation, so a source that is
  // gone fails the call and gets no credit.
  static std::expected<Sources, std::string> ResolveSources(uint32_t attacker, uint32_t inflictor,
                                                            std::optional<uint32_t> ability);

  // Unavailable returns a trace result that reports reason, logging it when
  // it differs from the last unavailable trace's reason.
  combat::TraceResult Unavailable(std::string reason);

  GameServices& services_;
  // engine_ outlives the effects; the host owns it.
  EngineHost* engine_;
  Roster& players_;
  std::function<std::string()> mod_;
  // unavailable_ is the reason the last trace was unavailable, empty once a
  // trace runs again, so each new reason logs once.
  std::string unavailable_;
  // unknown_sounds_ holds the names CheckSound logged.
  std::set<std::string> unknown_sounds_;
};

}  // namespace modlock::wasm
