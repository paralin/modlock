#pragma once

#include <array>
#include <chrono>
#include <cstdint>
#include <expected>
#include <functional>
#include <map>
#include <memory>
#include <optional>
#include <set>
#include <span>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "gameinterop/own_shot_guard.h"
#include "modlock/engine_host.h"
#include "modlock/gameinterop/ability_input_hook.h"
#include "modlock/gameinterop/ability_modifier.h"
#include "modlock/gameinterop/ability_slots.h"
#include "modlock/gameinterop/bot_creation.h"
#include "modlock/gameinterop/bot_hero_guard.h"
#include "modlock/gameinterop/client_convar_queries.h"
#include "modlock/gameinterop/command_hook.h"
#include "modlock/gameinterop/engine_server.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/entity_dynamics.h"
#include "modlock/gameinterop/free_for_all_relations.h"
#include "modlock/gameinterop/full_updates.h"
#include "modlock/gameinterop/game_rules.h"
#include "modlock/gameinterop/hero_definitions.h"
#include "modlock/gameinterop/item_quality.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/match_clock.h"
#include "modlock/gameinterop/movement_hook.h"
#include "modlock/gameinterop/native_damage.h"
#include "modlock/gameinterop/native_user_messages.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "modlock/gameinterop/projectile_impact_hook.h"
#include "modlock/gameinterop/purchase_hook.h"
#include "modlock/gameinterop/sound_events.h"
#include "modlock/gameinterop/team_views.h"
#include "modlock/gameinterop/transmit_hook.h"
#include "modlock/gameinterop/view_origin_hook.h"
#include "modlock/gameinterop/voice_hook.h"
#include "modlock/gameinterop/world_entities.h"
#include "modlock/render/world_effect_game_factory.h"
#include "modlock/render/world_text_game_factory.h"
#include "wasm/camera/camera.h"
#include "wasm/combat/projectiles.h"
#include "wasm/controllers/controller_table.h"
#include "wasm/core/console_queue.h"
#include "wasm/core/hook_sources.h"
#include "wasm/core/mod_log.h"
#include "wasm/core/module.h"
#include "wasm/effects/cues.h"
#include "wasm/effects/effects.h"
#include "wasm/effects/voice.h"
#include "wasm/fields/fields.h"
#include "wasm/game/match.h"
#include "wasm/heroes/heroes.h"
#include "wasm/host_service.gen.h"
#include "wasm/input/input.h"
#include "wasm/input/input_changes.h"
#include "wasm/modifiers/modifier_holds.h"
#include "wasm/movement/hero_movement.h"
#include "wasm/movement/step_model.h"
#include "wasm/movement/step_table.h"
#include "wasm/players/apart_players.h"
#include "wasm/players/roster.h"
#include "wasm/restores/restores.h"
#include "wasm/seating/seating.h"
#include "wasm/world/world.h"

namespace modlock::wasm {

class Game;

// GameServices holds the engine services a host's mods share. Each resolves on
// first use and stays for the host's lifetime; a failed resolution is retried
// on the next use, so a service that needs a loaded world becomes available
// once one loads. Everything runs on the engine thread.
class GameServices {
 public:
  GameServices() = default;
  virtual ~GameServices() = default;

  GameServices(const GameServices&) = delete;
  GameServices& operator=(const GameServices&) = delete;

  // Server returns the engine server, for console commands and the clock.
  std::expected<const gameinterop::EngineServer*, std::string> Server();

  // ServerCommand runs one console command line for the mod named mod. A line
  // that sets a variable may set a development-only or cheat-protected one. A
  // cheat command runs with sv_cheats off, and players can then no longer run
  // it themselves. Until the engine starts its first world the console is not
  // ready, so commands wait and run in order when WorldStarting reports it.
  std::expected<void, std::string> ServerCommand(std::string mod, std::string command);

  // OnCommanded has report hear each line of a mod just before it runs.
  void OnCommanded(ConsoleQueue::Report report) { console_.Listen(std::move(report)); }

  // Report logs why the host could not do part of what a mod asked, such as a
  // hook the game lacks, under source. The mods share one budget for these
  // lines, since a mod may ask on every frame.
  void Report(std::string_view source, std::string_view error);

  // WorldStarting runs the waiting console commands before a world's map
  // spawns.
  void WorldStarting();

  // WorldStarted reports whether the engine has started a world. Before that,
  // the game's other modules, such as its schema system, may not be loaded.
  bool WorldStarted() const { return console_.Started(); }

  // Messages returns the user-message sender.
  std::expected<const gameinterop::NativeUserMessages*, std::string> Messages();

  // FullUpdates returns the full update sender for connected clients.
  std::expected<const gameinterop::FullUpdates*, std::string> FullUpdates();

  // ConvarQueries returns the client console variable queries. It installs
  // them on first use; an install that fails logs one line and stays failed
  // for the host's life, so the hook is tried once.
  std::expected<gameinterop::ClientConvarQueries*, std::string> ConvarQueries();

  // WorldReady installs the input hook when a mod asked for input before the
  // first world loaded, and runs the waiting console commands when the mods
  // loaded after the world started.
  void WorldReady();

  // StepWith runs owner's step, from the mod named mod, for the server
  // movement of each hero whose player serves names and no Steer replays, as
  // a mod's own movement model does; an empty step stops it. Mods serving
  // different players step at once, and a player two mods serve takes the
  // narrower one's step (StepTable).
  std::expected<void, std::string> StepWith(const void* owner, std::string mod,
                                            StepTable::Serves serves,
                                            gameinterop::MovementHook::Handler step);

  // ScopeMovement registers game, the mod named mod, as a game limited to
  // the players serves names, or removes it when serves is empty, so its
  // players never take the step of a game around it (StepTable::Scope).
  void ScopeMovement(const void* game, std::string mod, StepTable::Serves serves) {
    step_table_.Scope(game, std::move(mod), std::move(serves));
  }

  // Rescope gives each player the step of the mod that now serves them, after
  // a mod's players changed.
  void Rescope() { step_table_.Rescope(); }

  // Settle ends a step that replaced the game's motion in the air or on the
  // ground: on the ground the hero stood on, or else the one the heroes last
  // stood on, and replicates a change, which the hook does not.
  void Settle(gameinterop::MovementCall& call, bool grounded);

  // Pause, Clock and Rift return the game's pause, match clock and rift
  // rules.
  std::expected<const gameinterop::GamePause*, std::string> Pause();
  std::expected<gameinterop::MatchClock*, std::string> Clock();
  std::expected<gameinterop::KothRules*, std::string> Rift();

  // Controllers holds the controllers players' clients stream for the mods
  // that watch them.
  ControllerTable& Controllers() { return controllers_; }

  // The source sets the host-wide hooks read. A mod's game adds itself to
  // each while it runs, and removes itself before it goes.
  Sources<InputChanges>& InputSources() { return inputs_; }

  Sources<MoverSource>& MoverSources() { return movers_; }

  Sources<CameraSource>& CameraSources() { return cameras_; }

  Sources<TransmitSource>& TransmitSources() { return transmitters_; }

  Sources<ProjectileSource>& ProjectileSources() { return projectile_sources_; }

  Sources<VoiceSource>& VoiceSources() { return voices_; }

  Sources<CueSource>& CueSources() { return cue_sources_; }

  Sources<PurchaseSource>& PurchaseSources() { return purchase_sources_; }

  // The services below resolve on first use, as the class comment describes;
  // each module asks for the ones its calls need.

  // ModifierLayout locates an entity's modifier list and state masks.
  struct ModifierLayout {
    size_t property = 0;
    size_t list = 0;
    size_t mask = 0;
    size_t predicted_mask = 0;
    size_t mask_size = 0;
  };

  std::expected<const gameinterop::ModuleImage*, std::string> Image();
  std::expected<void*, std::string> Schema();
  std::expected<const gameinterop::HeroDefinitions*, std::string> Heroes();
  // EntitySystem returns the loaded world's entity list. What a World places
  // through is virtual, from here to Transmit, so a test can stand in for the
  // game.
  virtual std::expected<void*, std::string> EntitySystem();
  virtual std::expected<const gameinterop::WorldEntities::Calls*, std::string> EntityCalls();
  std::expected<const gameinterop::PlayerSelectionCalls*, std::string> Selection();
  // HasSound reports whether the game has a sound event of this name. A host
  // that cannot tell logs why once and answers true.
  bool HasSound(std::string_view name);
  std::expected<const gameinterop::AbilityDefinitions*, std::string> Abilities();
  std::expected<const gameinterop::AbilityModifier::Calls*, std::string> ModifierCalls();
  std::expected<const gameinterop::ItemFunctions*, std::string> Items();
  std::expected<const gameinterop::ImbueFunctions*, std::string> Imbues();
  std::expected<const gameinterop::TrainFunctions*, std::string> Training();
  std::expected<const gameinterop::BuyFunctions*, std::string> Shop();
  // Qualities reads the items' qualities. It resolves once; a game that lacks
  // a name it needs logs one line and stays without qualities.
  std::expected<const gameinterop::ItemQualities*, std::string> Qualities();
  std::expected<const gameinterop::AbilitySlots*, std::string> Slots();
  std::expected<gameinterop::CreateAbility, std::string> CreateAbility();
  std::expected<gameinterop::RespawnPawn, std::string> Respawn();
  std::expected<gameinterop::ChangeTeamKeepingHero, std::string> ChangeTeam();
  std::expected<gameinterop::ResetHeroPawn, std::string> ResetHero();
  std::expected<gameinterop::TeleportClientCamera, std::string> Teleport();
  std::expected<gameinterop::WarpOntoZipline, std::string> Zipline();
  std::expected<const gameinterop::PawnMotion*, std::string> Motion();
  std::expected<const gameinterop::EntityDynamics*, std::string> Dynamics();
  std::expected<const gameinterop::BotCreation*, std::string> Bots();
  // GuardOwnShots lets a hero's bullets reach its teammates in free-for-all,
  // and keeps a bullet that can reach them off its own shooter. It tries once
  // and reports a failure, which leaves bullets stock.
  void GuardOwnShots();
  std::expected<gameinterop::FreeForAllRelations*, std::string> Relations();
  // ShowRivals turns on or off what shows each player the rivals on their team
  // as enemies. It installs the views the first time they are turned on. When
  // that fails it says so once, and every player sees the real teams.
  void ShowRivals(bool enabled);
  // SetMinimapHidden hides slot's hero icon on the minimap from the viewers in
  // hidden_from_mask, installing TeamViews on first use. Zero restores normal
  // minimap visibility.
  void SetMinimapHidden(int32_t slot, uint64_t hidden_from_mask);
  // ClearMinimapHidden restores normal minimap visibility for every player.
  void ClearMinimapHidden();
  // MinimapBounds reads the active map's minimap X/Y bounds from
  // CCitadelGameRules, or returns nullopt when unavailable.
  std::optional<gameinterop::MinimapBounds> MinimapBounds();
  // RivalsFrame sends each client what a change of teams made due.
  void RivalsFrame();
  // DisableRelations restores the stock team relations, if Relations
  // installed them.
  void DisableRelations();
  virtual std::expected<render::WorldTextGameFactory*, std::string> Text();
  virtual std::expected<render::WorldEffectGameFactory*, std::string> Effects();

  // SweepEffects lets the effect factory release the effects that ended by
  // now, and InvalidateEffects forgets those the engine freed with the world.
  // Neither builds the factory.
  virtual void SweepEffects(std::chrono::steady_clock::time_point now) {
    if (effects_) {
      effects_->Sweep(now);
    }
  }

  virtual void InvalidateEffects() {
    if (effects_) {
      effects_->InvalidateAfterEngineReset();
    }
  }

  std::expected<const gameinterop::NativeDamage*, std::string> Damage();
  std::expected<gameinterop::ModifyCurrency, std::string> Currency();
  std::expected<gameinterop::RequiredSouls, std::string> RequiredSouls();
  // Rules returns the game rules object, which the rules proxy entity points
  // to.
  std::expected<void*, std::string> Rules();
  std::expected<gameinterop::SchemaField, std::string> Field(const std::string& class_name,
                                                             const std::string& field);
  // Derives reports whether the schema class class_info is class_name or
  // derives from it, caching each answer.
  bool Derives(const void* class_info, const std::string& class_name);
  std::expected<ModifierLayout, std::string> Modifiers();
  std::expected<int64_t, std::string> ModifierState(const std::string& name);

  // Input installs the shared input hook once a world has loaded, or marks
  // it wanted until then.
  void Input();

  // Silenced resolves the named voice concepts, caching each value. It
  // returns those it knows and, in error, the names it does not.
  std::pair<std::set<int32_t>, std::string> Silenced(
      const google::protobuf::RepeatedPtrField<std::string>& names);

  // Voice installs the shared voice hook on first use.
  std::expected<void, std::string> Voice();

  // Purchases installs the shared shop purchase hook on first use.
  std::expected<void, std::string> Purchases();

  // Cues installs the shared effect filter on engine's user message filter
  // on first use.
  std::expected<void, std::string> Cues(EngineHost* engine);

  // Projectiles installs the shared projectile impact hook once a world has
  // loaded, or marks it wanted until then.
  void Projectiles();

  // Transmit installs the shared transmit hook on first use.
  virtual std::expected<void, std::string> Transmit();

  // ViewOrigins installs the shared view-origin hook on first use, through
  // controller, any live player controller, so each mod's camera can move
  // where its players see from.
  std::expected<void, std::string> ViewOrigins(void* controller);

  // Commands installs the shared user command hook on first use.
  std::expected<void, std::string> Commands();

  // CameraPosition is the camera position of the player in slot, as the
  // command hook last read it; the first call installs the hook.
  std::optional<std::array<float, 3>> CameraPosition(int32_t slot);

  // Steps installs or removes the server movement hook to match what the
  // mods need of it.
  std::expected<void, std::string> Steps();

  // Command takes the commands pawn ran since the previous call, folded.
  std::optional<movement::MovementCommand> Command(const void* pawn);

 private:
  // OpenConsole returns how to run a mod's line on the server console.
  std::expected<ConsoleQueue::Run, std::string> OpenConsole();

  friend class Game;

  // reports_ bounds what Report logs.
  ModLog reports_;

  // FieldKey names one schema field as class and field.
  using FieldKey = std::pair<std::string, std::string>;

  // Cache fills cache from resolve the first time a caller asks and keeps it.
  // resolve takes the server image, and the schema system when it asks for
  // one. A failure leaves the cache empty, so the next caller retries.
  template <typename Value, typename Resolve>
  std::expected<void, std::string> Cache(Value& cache, Resolve resolve);

  // Filter applies every mod's presses, remaps and blocks to one player's input.
  uint64_t Filter(gameinterop::AbilityInputHook::Input& input);

  // Speaks reports whether no mod silences concept_value for speaker.
  bool Speaks(void* speaker, int32_t concept_value);

  // Impact runs the game's impact of a projectile and reports it to each mod
  // that watches it. When one keeps momentum, every live hero gets back the
  // motion it had before the game's explosion.
  void Impact(void* entity, const gameinterop::TraceResult& contact,
              const gameinterop::ProjectileImpactHook::NativeImpact& native);

  // Driven returns the command the first mod that drives slot gives it, and
  // spends that command's presses.
  std::optional<gameinterop::CommandHook::Command> Driven(int32_t slot);

  // Observed records a player's button changes from their commands, which
  // arrive whatever their hero does: dead, spectating, or parked while the
  // player watches through another camera. It returns the spectator buttons
  // the games block for the player, which the commands then withhold.
  uint64_t Observed(int32_t slot, uint64_t pressed, uint64_t released);

  // Record queues a player's button changes for every game.
  void Record(int32_t slot, uint64_t pressed, uint64_t released);

  // Withhold keeps from one player every object a mod hid from them and
  // every entity a mod shows only to others.
  void Withhold(gameinterop::TransmitSet& set);

  // Step records the hero's command, replays a mod's steer over it, and runs
  // the step of the mod serving the player otherwise; it reports whether it
  // replaced the step's motion.
  bool Step(gameinterop::MovementCall& call);

  // Drive replays the axes, movement keys and view a mod drives the bot in
  // call's slot with, and reports whether one does.
  bool Drive(gameinterop::MovementCall& call);

  // Fold adds call's command to the pawn's command for the tick, which the mod
  // reads through Command.
  void Fold(const gameinterop::MovementCall& call);

  // Steer replays the command a mod recorded over call. It returns whether the
  // recording also set where the step ends, or nothing when no mod steers the
  // player.
  std::optional<bool> Steer(gameinterop::MovementCall& call);

  // Face points a bot's step and hero along angles in place of the view its
  // own command set: the step's view, the hero's aim, and the body's yaw.
  void Face(MoverSource& mover, gameinterop::MovementCall& call,
            const std::array<float, 3>& angles);

  std::optional<gameinterop::MappedModuleImage> image_;
  std::optional<gameinterop::EngineServer> server_;
  std::optional<gameinterop::NativeUserMessages> messages_;
  std::optional<gameinterop::FullUpdates> full_updates_;
  std::optional<std::expected<gameinterop::SoundEvents, std::string>> sound_events_;
  std::optional<std::expected<gameinterop::ClientConvarQueries, std::string>> convar_queries_;
  std::optional<gameinterop::HeroDefinitions> heroes_;
  // world_calls_ are the entity calls every mod's world builds on; scanning
  // for them takes hundreds of milliseconds, so they resolve once per host.
  std::optional<gameinterop::WorldEntities::Calls> world_calls_;
  std::optional<gameinterop::PlayerSelectionCalls> selection_;
  std::optional<gameinterop::AbilityDefinitions> abilities_;
  // modifier_calls_ are the calls and layout every modifier shares; resolving
  // them scans server.dll, so they resolve once per host, not per modifier.
  std::optional<gameinterop::AbilityModifier::Calls> modifier_calls_;
  std::optional<gameinterop::ItemFunctions> items_;
  std::optional<gameinterop::ImbueFunctions> imbues_;
  std::optional<gameinterop::TrainFunctions> training_;
  std::optional<gameinterop::BuyFunctions> shop_;
  // purchases_ reports the shop's purchases, installed the first time a mod
  // keeps items' quality through them. It hooks the function shop_ found.
  std::optional<gameinterop::PurchaseHook> purchases_;
  std::optional<std::expected<gameinterop::ItemQualities, std::string>> qualities_;
  std::optional<gameinterop::AbilitySlots> slots_;
  gameinterop::CreateAbility create_ability_ = nullptr;
  gameinterop::RespawnPawn respawn_ = nullptr;
  gameinterop::ChangeTeamKeepingHero change_team_;
  gameinterop::ResetHeroPawn reset_hero_ = nullptr;
  gameinterop::TeleportClientCamera teleport_ = nullptr;
  gameinterop::WarpOntoZipline zipline_ = nullptr;
  std::optional<gameinterop::PawnMotion> motion_;
  std::optional<gameinterop::EntityDynamics> dynamics_;
  std::optional<gameinterop::BotCreation> bots_;
  // bot_heroes_ lets bots keep a human's hero once a mod adds one.
  std::optional<gameinterop::BotHeroGuard> bot_heroes_;
  // own_shots_ decides which layers a hero's bullets skip, and
  // own_shots_tried_ is true once a mod held friendly fire or started a
  // free-for-all.
  std::optional<gameinterop::OwnShotGuard> own_shots_;
  bool own_shots_tried_ = false;
  // relations_ makes teammates enemies while a mod runs a free-for-all.
  std::optional<gameinterop::FreeForAllRelations> relations_;
  // views_ sends rivals on one team as enemies while a mod runs a free-for-all.
  std::optional<gameinterop::TeamViews> views_;
  bool views_tried_ = false;
  std::unique_ptr<render::WorldTextGameFactory> text_;
  std::unique_ptr<render::WorldEffectGameFactory> effects_;
  std::optional<gameinterop::NativeDamage> damage_;
  gameinterop::ModifyCurrency currency_ = nullptr;
  gameinterop::RequiredSouls required_souls_ = nullptr;
  std::optional<gameinterop::GamePause> pause_;
  std::optional<gameinterop::MatchClock> clock_;
  std::optional<gameinterop::KothRules> rift_;
  void* const* rules_ = nullptr;
  std::map<FieldKey, gameinterop::SchemaField> fields_;
  std::map<std::pair<const void*, std::string>, bool> derives_;
  std::optional<ModifierLayout> modifiers_;
  std::map<std::string, int64_t, std::less<>> modifier_states_;
  // The running mods' sources, one set per hook that reads them.
  Sources<InputChanges> inputs_;
  Sources<MoverSource> movers_;
  Sources<CameraSource> cameras_;
  Sources<TransmitSource> transmitters_;
  Sources<ProjectileSource> projectile_sources_;
  Sources<VoiceSource> voices_;
  Sources<CueSource> cue_sources_;
  Sources<PurchaseSource> purchase_sources_;
  std::optional<gameinterop::AbilityInputHook> input_;
  bool input_wanted_ = false;
  // held_ is each player's held buttons before blocking, from which the input
  // hook takes the changes when the players' commands cannot be read.
  std::array<uint64_t, gameinterop::kMaxPlayerSlots> held_{};
  std::optional<gameinterop::ProjectileImpactHook> impacts_;
  // voice_ drops the voice lines mods silence, installed the first time one
  // does; voice_concepts_ caches each concept name's value.
  std::optional<gameinterop::VoiceHook> voice_;
  std::map<std::string, int32_t, std::less<>> voice_concepts_;
  // cues_ keeps the particles and sounds mods name from players, installed
  // the first time a mod names one. It reads cue_sources_, declared before
  // it so the filter goes first.
  std::optional<gameinterop::NativeEffectFilter> cues_;
  bool impacts_wanted_ = false;
  // transmit_ filters what each player's client receives once a mod hides
  // an object from someone.
  std::optional<gameinterop::TransmitHook> transmit_;
  // view_origins_ moves a player's visibility test to their mod camera once
  // a mod opens an entity camera.
  std::optional<gameinterop::ViewOriginHook> view_origins_;
  // usercmds_ reads the players' cameras and rewrites driven bots' commands
  // once a mod reads a pawn or drives a bot.
  std::optional<gameinterop::CommandHook> usercmds_;
  std::optional<std::string> usercmds_error_;
  // steps_ is the server movement hook, held while a mod steps, watches or
  // steers a hero. commands_ folds each pawn's commands since its
  // last sample, and ground_ is the last entity any hero stood on.
  std::optional<gameinterop::MovementHook> steps_;
  StepTable step_table_;

  struct Folded {
    movement::MovementCommand command;
    bool stepped = false;
  };

  std::map<const void*, Folded> commands_;
  uint32_t ground_ = gameinterop::MovementHook::kNoGround;
  bool world_ready_ = false;
  // console_ keeps the mods' lines until the engine starts its first world.
  ConsoleQueue console_{[this] { return OpenConsole(); }};
  ControllerTable controllers_;
};

// Game answers one mod's calls into the game and owns what the mod placed in
// it: world objects, units, bots, frozen heroes and input changes. Clear and
// WorldEnding remove them, so a stopped or reloaded mod leaves nothing behind.
// Its modules answer the mod's Host calls through Calls; the calls that reach
// beyond the game, such as Log, Ui and CallService, belong to a subclass.
class Game {
 public:
  Game(GameServices& services, EngineHost* engine);
  virtual ~Game();

  Game(const Game&) = delete;
  Game& operator=(const Game&) = delete;

  // Calls returns the modules that answer each part of the mod's Host calls.
  // The plugin part, the calls that reach beyond the game, is left to a
  // subclass.
  HostCalls Calls();

  // Frame finishes placing the units the mod spawned last frame and advances
  // its hero restores.
  void Frame();

  using ButtonChange = InputChanges::ButtonChange;

  // TakeButtonChanges returns the watched button changes since the last call,
  // in the order players made them.
  std::vector<ButtonChange> TakeButtonChanges() { return input_.TakeButtonChanges(); }

  // TakeRestored returns the hero restores that ended since the last call.
  std::vector<Restores::Restored> TakeRestored() { return restores_.TakeRestored(); }

  // TakeNpcsRestored returns the result of the unit restore that ended since
  // the last call: an empty string when the units hold their targets.
  std::optional<std::string> TakeNpcsRestored() { return restores_.TakeNpcsRestored(); }

  // WorldEnding removes the mod's objects, units and bots and ends its
  // restores and match clock hold before the world goes. The mod's input
  // blocks stay for the next world.
  void WorldEnding();

  // WorldStarting tells the modules that a world starts, before its map spawns.
  void WorldStarting();

  // WorldReady resolves at map load what a mod's calls would otherwise look
  // up in the server module on first use, every recorded signature included,
  // so no first call stalls a frame with players in it.
  void WorldReady();

  // Leave forgets what the mod set for the player in slot, who left, so the
  // next player there starts clear.
  void Leave(int32_t slot);

  // Clear removes everything the mod placed, ends its seating, releases its
  // frozen heroes, held modifiers, input changes and match clock hold, resumes a game it
  // paused and stops watching projectiles.
  void Clear();

  // Cast describes one executed ability for the mod: the caster's player,
  // and the ability's name and slot when a player's hero cast it.
  abilities::AbilityCastEvent Cast(uint32_t caster, uint32_t ability, uint32_t target) {
    return heroes_.Cast(caster, ability, target);
  }

  // Apart hides the heroes of the players in the slot bits from every other
  // player, and every other player's hero from them, until the next call; zero
  // shows every hero to everyone again. It survives Clear and world changes,
  // since it follows the mod's scope rather than what the mod placed.
  std::expected<void, std::string> Apart(uint64_t slots) { return apart_.Set(slots); }

  // UseStepModule gives the mod's step movement the step module its manifest
  // names, or why it could not be loaded; none means the manifest names none.
  void UseStepModule(std::optional<std::expected<step::StepModule, std::string>> module) {
    stepping_.Use(std::move(module));
  }

  // ReportStepModule notes a player's step channel report, and reports
  // whether it claimed the console line.
  bool ReportStepModule(int32_t slot, std::string_view line) {
    return stepping_.Report(slot, line);
  }

  // Departing reports whether a bot the mod removed still holds its slot.
  // The engine finishes the disconnect of a client it is processing after
  // the call returns, so the slot can stay held for a moment.
  bool Departing() { return world_.Departing(); }

  // SlotOfPawn returns the slot of the player whose hero the entity handle
  // names, or no value for any other entity.
  std::optional<int32_t> SlotOfPawn(uint32_t handle) const { return players_.SlotOfPawn(handle); }

  // Heroes returns every live hero this frame.
  std::vector<wasm::Roster::Hero> Heroes() { return players_.Heroes(); }

  // AssignTeams applies host seats on join and assignment change. The table
  // survives Clear, so a build reload keeps confirmed seats and pending joins.
  std::expected<void, std::string> AssignTeams(const wasm::TeamAssignments& request) {
    return seating_.AssignTeams(request);
  }

  // StartFreeForAll sets whether free-for-all is on as a mod starts, from its
  // manifest, and turns team seating off. SetFreeForAll and SetTeamSeating
  // change them while the mod runs.
  void StartFreeForAll(bool enabled) { seating_.StartFreeForAll(enabled); }

  // OnWarning has warn hear each line for the mod's log about a call the world
  // answered only in part.
  void OnWarning(std::function<void(std::string_view)> warn) { world_.OnWarning(std::move(warn)); }

  // StartContentAddon names the mod that starts, by slug, and its content
  // addon, which CreateEntity writes in place of {addon} in a text key value,
  // and CreateModel and CreateParticle in a resource path, so a world panel
  // names its layout as file://{resources}/layout/{addon}/panel.xml and a model
  // its resource as models/{addon}/pawn.vmdl.
  void StartContentAddon(std::string mod, std::string addon) {
    world_.StartContentAddon(std::move(mod), std::move(addon));
  }

  // WithAddon returns text with the mod's content addon in place of each
  // {addon}.
  std::string WithAddon(std::string text) const { return world_.WithAddon(std::move(text)); }

  // FreeForAllCommand reports whether free-for-all consumes a player's console
  // line. Seating is the host's, so it drops the team commands.
  bool FreeForAllCommand(std::string_view line) const { return seating_.FreeForAllCommand(line); }

  // RouteTeam sends a team-screen player's changeteam to their host seat.
  bool RouteTeam(int32_t slot, int32_t& team) const { return seating_.RouteTeam(slot, team); }

  // MinimapBounds returns the active map's minimap X/Y bounds from
  // CCitadelGameRules, or nullopt when unavailable.
  std::optional<gameinterop::MinimapBounds> MinimapBounds() { return services_.MinimapBounds(); }

  // ClientCommand notes a console command a player sent the game that the
  // host follows: a selecthero pick from the game's Change Hero, which
  // SelectHero leaves to land.
  void ClientCommand(int32_t slot, std::string_view line) { heroes_.ClientCommand(slot, line); }

  // Moving reports whether the mod watches any player's movement.
  bool Moving() const { return movement_.Moving(); }

  // Movement returns a sample of each watched, live hero, with the facts
  // that name its pawn.
  std::vector<movement::MovementSample> Movement(
      std::span<const wasm::HeroMovement::MovementFact> facts) {
    return movement_.Samples(facts);
  }

  // Controllers appends each player whose controllers the mod watches, with
  // the presses and releases since its last call.
  void Controllers(google::protobuf::RepeatedPtrField<controllers::PlayerControllers>* out) {
    input_.Controllers(out);
  }

  // TakeLaunches returns the watched projectiles that appeared since the last
  // call.
  std::vector<combat::LaunchEvent> TakeLaunches() { return projectiles_.TakeLaunches(); }

 protected:
  // Serves reports whether this game currently controls the player's slot.
  virtual bool Serves(int32_t) const { return true; }

  // Mod names the game's mod in the host's log.
  virtual std::string Mod() const { return "a mod"; }

  // Describe adds what a host knows of each player to the list the Players
  // call returns.
  virtual void Describe(players::PlayersResponse&) {}

  // Impacted delivers a watched projectile's impact to the mod, inside the
  // game's impact.
  virtual void Impacted(const combat::ImpactEvent& event) = 0;

 private:
  // services_ outlives the game.
  GameServices& services_;
  // engine_ outlives the game; the host owns it.
  EngineHost* engine_;

  // The modules own their domains' state. modules_ lists them in the order
  // they are built, each after the modules it reads. WorldReady runs them in
  // that order; Frame, WorldEnding, Leave and Clear run them in reverse, so a
  // module's frame work and release come before those of the modules it reads.
  Roster players_{services_, [this](players::PlayersResponse& players) { Describe(players); }};
  wasm::World world_{services_, engine_};
  Match match_{services_, world_};
  ApartPlayers apart_{services_, players_};
  Fields fields_{services_, world_};
  ModifierHolds modifiers_{services_, players_};
  wasm::Heroes heroes_{services_, players_};
  Camera camera_{services_, players_, world_, modifiers_};
  wasm::HeroMovement movement_{services_, players_, world_, modifiers_};
  StepModel stepping_{services_, players_, [this](int32_t slot) { return Serves(slot); },
                      [this] { return Mod(); }};
  wasm::Input input_{services_};
  Projectiles projectiles_{services_, players_,
                           [this](const combat::ImpactEvent& event) { Impacted(event); }};
  Restores restores_{services_, players_, world_, modifiers_, heroes_};
  Seating seating_{services_, players_, modifiers_, [this](int32_t slot) { return Serves(slot); }};
  wasm::Voice voice_{services_, players_};
  wasm::Cues cues_{services_, engine_};
  // effects_ keeps no state, so it is not one of the modules.
  Effects effects_{services_, engine_, players_, [this] { return Mod(); }};
  std::array<Module*, 16> modules_{
      &players_,  &world_,    &match_, &apart_,       &fields_,   &modifiers_, &heroes_, &camera_,
      &movement_, &stepping_, &input_, &projectiles_, &restores_, &seating_,   &voice_,  &cues_};
};

}  // namespace modlock::wasm
