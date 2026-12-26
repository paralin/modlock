#pragma once

#include <cstdint>
#include <string>

#include "modlock/engine_host.h"
#include "src/wasm/combat/combat.pb.h"
#include "src/wasm/effects/effects.pb.h"
#include "src/wasm/players/players.pb.h"
#include "src/wasm/wasm.pb.h"
#include "try.h"
#include "wasm/core/console.h"
#include "wasm/core/services.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/roster.h"

namespace modlock::wasm {

// Effects carries the calls that act on the game at once and keep nothing:
// server commands, messages, screen effects, sounds, heals, damage, kills and
// traces. It keeps only the reason its last trace was unavailable, so it runs
// no hooks and is not one of the game's modules.
class Effects final : public EffectsCalls {
 public:
  // services, console, engine and players outlive the effects; mod names the
  // mod that sends commands.
  Effects(GameServices& services, Console& console, EngineHost* engine, Roster& players,
          std::string mod)
      : services_(services),
        console_(console),
        engine_(engine),
        players_(players),
        mod_(std::move(mod)) {}

  // ServerCommand runs one server console line.
  Result<> ServerCommand(const ServerCommandRequest& request) override;

  // The messages show text to one player, or to every player.
  Result<> Chat(const effects::ChatRequest& request) override;
  Result<> CenterText(const effects::CenterTextRequest& request) override;
  Result<> Announce(const effects::AnnounceRequest& request) override;

  // The screen effects show or clear an effect on a player's screen.
  Result<> ScreenEffect(const effects::ScreenEffectRequest& request) override;
  Result<> ClearScreenEffect(const effects::ClearScreenEffectRequest& request) override;

  // The sounds start a sound on a player's hero or an entity, change it or
  // stop it.
  Result<effects::SoundResponse> Sound(const effects::SoundRequest& request) override;
  Result<effects::SoundResponse> EmitSound(const effects::EmitSoundRequest& request) override;
  Result<> AdjustSound(const effects::AdjustSoundRequest& request) override;
  Result<> StopSound(const effects::StopSoundRequest& request) override;
  Result<> StopSoundByName(const effects::StopSoundByNameRequest& request) override;

  // Heal raises a live hero's health, at most to its maximum.
  Result<> Heal(const players::HealRequest& request) override;

  // Damage and KillEntity hurt or kill a hero or unit through the game's
  // damage path.
  Result<> Damage(const combat::HitOptions& request) override;
  Result<> KillEntity(const combat::KillOptions& request) override;

  // Trace casts a line through the world's collision. A host that cannot
  // trace answers unavailable rather than failing the call, and logs the
  // reason once each time it changes; only invalid options fail the call.
  Result<combat::TraceResult> Trace(const combat::TraceOptions& request) override;

 private:
  // ScreenOwner returns the entity index a screen effect for slot belongs to.
  Result<int32_t> ScreenOwner(int32_t slot);

  // HumanSlots returns the slot bits of the connected human players, whose
  // clients can hear a sound.
  static uint64_t HumanSlots();

  // PlaySound starts a sound on the source entity index, shaped and
  // addressed by options.
  Result<effects::SoundResponse> PlaySound(const std::string& sound, int32_t source,
                                           const effects::SoundOptions& options);

  // Combatant resolves a hero or unit that can safely receive damage events.
  Result<void*> Combatant(uint32_t handle);

  // Unavailable returns a trace result that reports reason, logging it when
  // it differs from the last unavailable trace's reason.
  combat::TraceResult Unavailable(std::string reason);

  GameServices& services_;
  Console& console_;
  // engine_ outlives the effects; the host owns it.
  EngineHost* engine_;
  Roster& players_;
  std::string mod_;
  // unavailable_ is the reason the last trace was unavailable, empty once a
  // trace runs again, so each new reason logs once.
  std::string unavailable_;
};

}  // namespace modlock::wasm
