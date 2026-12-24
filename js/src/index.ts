// The modlock module writes Modlock mods in TypeScript and JavaScript. A mod
// registers its handlers when its bundle loads; modlock-host runs the bundle
// on QuickJS in a sandbox inside the game server and calls the handlers on the
// server's frame thread, one at a time.
//
//   import { command } from 'modlock'
//
//   command('hello', (player) => {
//     player.chat('Hello from TypeScript!')
//   })
//
// Build it with modlock build.
//
// The calls into the game and their types are generated from the schema in
// host.gen.ts. A call that fails logs why in the server log and returns
// false or undefined, so a mod can retry on a later frame instead of
// stopping.

import {
  type AbilityCastEvent,
  type KillEvent,
  type DamageEvent,
  type ChatEvent,
  type Connection,
  type DamagedEvent,
  type DamageResult,
  type FrameEvent,
  type HealEvent,
  type ImpactEvent,
  type LandedEvent,
  type LaunchEvent,
  type LevelEvent,
  log as logLine,
  type MeleeEvent,
  type ModifierFiredEvent,
  type ParryEvent,
  type Pawn,
  type PingEvent,
  type PingResult,
  Player,
  type PlayerJoinedEvent,
  type PlayerLeftEvent,
  type PlayerAwayEvent,
  type PlayerReturnedEvent,
  serveMod,
} from './host.gen.js'
import type { Seating } from './cast.js'
import { handlers } from './events/dispatch.js'
import {
  abilityCasts,
  askedFor,
  aways,
  chats,
  commands,
  damageds,
  damages,
  frames,
  heals,
  impacts,
  inputs,
  joins,
  kills,
  landeds,
  languageChanges,
  launches,
  leaves,
  levels,
  melees,
  modifierEvents,
  npcsRestoreds,
  parries,
  pings,
  restoreds,
  respawnedEvent,
  returns,
  services,
  settingChanges,
  spawns,
  starts,
  warnLate,
  worlds,
} from './events/registry.js'
import { delayRespawns, seat } from './events/seating.js'
import { serveEvents } from './host.js'
import { connection } from './players.js'
export * as vector from './vector.js'

export {
  type AtmosphereOptions,
  packColor,
  setAtmosphere,
  setMaterialGroup,
  setRenderAlpha,
  setRenderColor,
} from './atmosphere.js'
export { animationTrack, playModelAnimation } from './animation.js'
export { Buttons, Layers } from './bits.js'
export { callServiceLater, type ServiceDone } from './service-later.js'
export { after, every, sequence, type Timer } from './timer.js'
export { type FramePhases, lastFramePhases, late } from './budget.js'
export { task, type Task } from './tasks.js'
export { worker, type Worker } from './workers.js'
export {
  type ConvarAnswer,
  type ConvarDone,
  queryConvarLater,
} from './convar-later.js'
export {
  type ConvarOptions,
  heroOf,
  hideoutHeroConvar,
  preferredHero,
  queryConvar,
} from './convar.js'
export {
  type CameraMove,
  type CameraPlayOptions,
  cameraPulse,
  type CameraPulseOptions,
  cameraShake,
  type CameraShakeOptions,
  type EntityCamera,
  entityCamera,
  type EntityCameraOptions,
  entityCameraSettleSeconds,
  playCamera,
  setOrbitCamera,
} from './camera.js'
export * as curve from './curve.js'
export * as format from './format.js'
export {
  findHero,
  findTitled,
  type Hero,
  heroes,
  heroNamed,
  type Titled,
} from './heroes.js'
export { item, type Item, itemId, items, type Slot } from './items.js'
export {
  Banner,
  type BannerProps,
  type BoxProps,
  Pill,
  Pips,
  type PipsProps,
  Plate,
  Roster,
  type RosterGroup,
  type RosterProps,
  type RosterRow,
  rosterBottom,
  rosterKey,
  Score,
  type ScoreProps,
  Tag,
  type TagProps,
  Text,
  type TextProps,
  TopStrip,
  type TopStripProps,
  Action,
  type ActionProps,
  Chips,
  type ChipsProps,
  Stepper,
  type StepperProps,
  Switch,
  type SwitchProps,
  Tabs,
  type TabsProps,
  Meter,
  type MeterProps,
} from './hud.js'
export * as theme from './theme.js'
export type { Face, PipShape, TextRole, Tone } from './theme.js'
export * from './host.gen.js'
export { Cast, type CastOptions, type Seating, type Want } from './cast.js'
export { frameClock } from './frameclock.js'
export { ground, type GroundOptions } from './ground.js'
export {
  nearestSurface,
  type NearestSurfaceOptions,
  planeAxes,
  type Surface,
  surfaceDistance,
  type SurfaceRay,
  type SurfaceRayHit,
  type SurfaceRayOptions,
  SurfaceTracker,
  type SurfaceTrackerOptions,
  worldRay,
} from './surface.js'
export { connection, players } from './players.js'
export { decodeSpot, encodeSpot, type Spot, type SpotObject } from './spot.js'
export { setPawnCache } from './pawns.js'
export {
  type ChatLinesOptions,
  type ChatSpeaker,
  showChatLines,
} from './chat.js'
export { showSpeakers, type SpeakersOptions } from './speakers.js'
export { type Check, ProbeRun } from './probe.js'
export { type HeroSnapshot, restoreHero } from './restore.js'
export {
  persist,
  type PersistChange,
  type PersistChanges,
  type PersistDone,
  type PersistOptions,
  type PersistRead,
  type PersistRecord,
  type PersistValue,
} from './persist.js'
export {
  bindScorePlayer,
  type BoardPage,
  type BoardRead,
  type BoardRow,
  type BoardWindow,
  type MatchPlace,
  readBoard,
  reportMatch,
  reportScore,
  type ScoreDone,
  type ScoreOptions,
  type ScorePlayer,
} from './scores.js'
export {
  type ButtonProps,
  type Child,
  type Clip,
  type Clock,
  type Component,
  type Edges,
  type ElementProps,
  Fragment,
  type Gradient,
  type HeroLookName,
  type HeroProps,
  hide,
  hideHud,
  hideHudForAll,
  cursorFree,
  freeCursor,
  abilityBarPresses,
  type AbilityBarHandler,
  followAction,
  type ActionHandler,
  followOverlay,
  type OverlayHandler,
  followPlacement,
  type Placement,
  type PlacementHandler,
  inHudFrame,
  overShop,
  abilityDisplay,
  type AbilityRow,
  type ShownAbility,
  type HudPart,
  type ImageProps,
  type JSX,
  jsx,
  jsxs,
  type LabelProps,
  type LayoutProps,
  type Length,
  type Overflow,
  type PanelProps,
  type MenuProps,
  type DocumentInputProps,
  type DocumentOutputProps,
  route,
  type Scaling,
  type Shadow,
  sheet,
  show,
  type Style,
  toast,
  type Transition,
  type UiElement,
  uiSound,
  useDenseUiRecords,
  playTimeline,
  cancelTimeline,
  type Timeline,
  type TimelineStep,
} from './ui.js'

/** LogPart is a value log writes as text. */
export type LogPart = string | number | bigint | boolean | null | undefined

/**
 * log writes one line to the server log under the mod's name: its parts as
 * text, separated by spaces.
 */
export function log(...parts: LogPart[]): void {
  logLine(parts.map((part) => String(part)).join(' '))
}

/**
 * Service answers the host's calls to one service the mod serves: the
 * method's name and payload in, the answer out. A thrown error becomes the
 * call's error.
 */
export type Service = (method: string, payload: Uint8Array) => Uint8Array

/**
 * serve answers the host's calls to service with handler, replacing its earlier
 * handler.
 */
export function serve(service: string, handler: Service): void {
  services.set(service, { handler })
}

/**
 * command calls handler when a player types /name in chat or their client
 * sends the console command name to the server. The handler runs with the
 * next server frame, before the frame handlers, and receives the text after
 * the name, trimmed of surrounding spaces. Names are lower case and match
 * whatever case the player types. Registering a name again replaces its
 * handler.
 */
export function command(
  name: string,
  handler: (player: Player, args: string) => void,
): void {
  commands.set(name.toLowerCase(), { handler })
}

/**
 * onStart calls handler once when the server starts the mod, with the
 * words after -- on the modlock dev or play command line. The mod starts
 * before any world loads, so find the map's entities in onWorld.
 */
export function onStart(handler: (args: readonly string[]) => void): void {
  starts.push(handler)
}

/**
 * onChat calls handler with each chat line a player writes, commands
 * included, on the next server frame.
 */
export function onChat(handler: (line: ChatEvent) => void): void {
  warnLate('onChat', askedFor()?.chat)
  chats.push(handler)
}

/**
 * onPlayerJoin calls handler once per served player when ready: when a human
 * finishes connecting, when a bot is added, and at mod start for players
 * already in-game.
 */
export function onPlayerJoin(
  handler: (joined: PlayerJoinedEvent) => void,
): void {
  joins.push(handler)
}

/**
 * onPlayerAway calls handler once each time a joined human's client
 * disconnects while the server holds their seat. They have not left: their
 * hero and controller stay in the game, and onPlayerReturn follows if they
 * come back, so keep their seat as it stands rather than clear it.
 */
export function onPlayerAway(handler: (away: PlayerAwayEvent) => void): void {
  aways.push(handler)
}

/**
 * onPlayerReturn calls handler once each time an away player reconnects to
 * their seat and finishes joining again, with the same Player, generation and
 * hero they left. The library has already sent them their whole interface.
 */
export function onPlayerReturn(
  handler: (returned: PlayerReturnedEvent) => void,
): void {
  returns.push(handler)
}

/**
 * onPlayerLeave calls handler once when a joined player leaves the mod, passing
 * the server disconnect reason if any. A player's seat ends when a bot is
 * removed, a human is kicked or released by the host controller, or a
 * disconnected human exceeds the reconnect timeout (brief disconnects fire
 * onPlayerAway instead). Slot and hero remain readable during the callback;
 * afterward Modlock kills the hero, prevents respawn, and removes the
 * controller from its team. Also fires (with disconnected=false) if the mod
 * stops serving the player.
 */
export function onPlayerLeave(handler: (left: PlayerLeftEvent) => void): void {
  leaves.push(handler)
}

/**
 * onSpawn calls handler each time a player's hero enters play: their first
 * hero after joining, and each respawn. The
 * player has a hero to move, equip and read from then on, which onPlayerJoin
 * does not promise. The library hears it from the game's PLAYER_RESPAWNED
 * event, before the frame handlers run.
 */
export function onSpawn(handler: (player: Player, pawn: Pawn) => void): void {
  warnLate('onSpawn', askedFor()?.modifierEvents?.includes(respawnedEvent))
  spawns.push(handler)
}

// The library adds the methods below to the generated Player.
declare module './host.gen.js' {
  interface Player {
    /**
     * connection returns the player's connection: their name, Steam ID,
     * whether they are a bot and whether they finished joining. It returns
     * undefined when nobody holds the slot.
     */
    connection(): Connection | undefined
    /**
     * seat gives the player a hero on a team, skipping the game's team and
     * hero screens. Call it as the player joins:
     *
     *     onPlayerJoin(({ connection }) =>
     *       connection.player.seat({ hero: 'haze', team: 2 }),
     *     )
     *
     * The hero spawns on a later frame and triggers onSpawn. The library
     * retries the assignment until the player is seated, and reapplies it if
     * the player changes hero, so a call made before the game is ready is not
     * lost. Calling seat again replaces the previous assignment, and the
     * assignment clears when the player leaves. Returns false if the player
     * slot is empty.
     */
    seat(seating?: Seating): boolean
  }
}

Player.prototype.connection = function (this: Player): Connection | undefined {
  return connection(this)
}

Player.prototype.seat = function (
  this: Player,
  seating: Seating = {},
): boolean {
  return seat(this, seating)
}

/**
 * setRespawnDelay brings every fallen hero back after seconds, in place of
 * the game's own respawn time. Without seconds it leaves fallen heroes to the
 * game again.
 */
export function setRespawnDelay(seconds?: number): void {
  delayRespawns(seconds)
}

/** onFrame calls handler once per server frame. */
export function onFrame(handler: (frame: FrameEvent) => void): void {
  frames.push(handler)
}

/**
 * onWorld calls handler with the map's name each time a world loads, and at
 * start when one already has. Objects and bots from an earlier world are
 * gone by then.
 */
export function onWorld(handler: (map: string) => void): void {
  worlds.push(handler)
}

/**
 * onInput calls handler with the watched buttons a player pressed and
 * released, as Buttons bits, before the next frame. A button is held from its
 * press until its release.
 */
export function onInput(
  handler: (player: Player, pressed: bigint, released: bigint) => void,
): void {
  inputs.push(handler)
}

/**
 * onRestored calls handler when a player's Player.restoreHero ends: error is
 * undefined once the target held for a second, or says why it did not.
 */
export function onRestored(
  handler: (player: Player, error: string | undefined) => void,
): void {
  restoreds.push(handler)
}

/**
 * onNpcsRestored calls handler when restoreNpcs ends: error is undefined once
 * the map holds every target, or says why it does not.
 */
export function onNpcsRestored(
  handler: (error: string | undefined) => void,
): void {
  npcsRestoreds.push(handler)
}

/**
 * onDamage calls handler before each hit lands, so it can block the hit or
 * change its damage. Later handlers see the earlier ones' amount.
 */
export function onDamage(
  handler: (hit: DamageEvent) => DamageResult | void,
): void {
  warnLate('onDamage', askedFor()?.damage)
  damages.push(handler)
}

/**
 * onPing calls handler with each ping a player sends, from the comms wheel, a
 * quick ping key, the map or an ability, before anyone sees it, so it can
 * block the ping or mute its voice line. A blocked ping reaches nobody, the
 * sender included: no marker, sound, voice line or chat line. The players a
 * handler lists in muteVoice, by slot, get the ping without its voice line.
 * The handler runs inside the server's ping, so it decides at once and defers
 * other work to a frame.
 */
export function onPing(handler: (ping: PingEvent) => PingResult | void): void {
  warnLate('onPing', askedFor()?.pings)
  pings.push(handler)
}

/** onDamaged calls handler on the frame after each hit lands. */
export function onDamaged(handler: (hit: DamagedEvent) => void): void {
  warnLate('onDamaged', askedFor()?.damaged)
  damageds.push(handler)
}

/**
 * onKill calls handler after each hit that kills a hero or a unit, before the
 * next frame. The kill names both entities and the player of each: a slot of
 * -1 is a unit's, or a hazard's for the attacker.
 */
export function onKill(handler: (kill: KillEvent) => void): void {
  warnLate('onKill', askedFor()?.kills)
  kills.push(handler)
}

/**
 * onAbilityCast calls handler after each ability the game executes, before
 * the next frame: a hero's abilities and the items a player activates, at
 * the moment the cast takes effect.
 */
export function onAbilityCast(handler: (cast: AbilityCastEvent) => void): void {
  warnLate('onAbilityCast', askedFor()?.casts)
  abilityCasts.push(handler)
}

/**
 * onHeal calls handler after each heal, before the next frame: health a hero
 * or unit regained at once from an ability, an item or lifesteal. Regeneration
 * calls nothing, including what abilities such as Siphon Life restore as
 * regeneration, and neither do the mod's own heal and a heal at full health.
 * The heal names the entity healed, the healer and ability when the game
 * names them, and the player of each: a slot of -1 is a unit's, or no one's.
 */
export function onHeal(handler: (heal: HealEvent) => void): void {
  warnLate('onHeal', askedFor()?.heals)
  heals.push(handler)
}

/**
 * onLevelChange calls handler as each hero reaches a new level, before the
 * next frame.
 */
export function onLevelChange(handler: (change: LevelEvent) => void): void {
  warnLate('onLevelChange', askedFor()?.levels)
  levels.push(handler)
}

/**
 * onMelee calls handler after each melee swing, before the next frame, with
 * whether it was heavy and the entities it struck, none for a miss.
 */
export function onMelee(handler: (swing: MeleeEvent) => void): void {
  warnLate('onMelee', askedFor()?.melees)
  melees.push(handler)
}

/**
 * onParry calls handler after each parry that catches a melee swing, before
 * the next frame, naming the hero that parried and the attacker it caught.
 */
export function onParry(handler: (parry: ParryEvent) => void): void {
  warnLate('onParry', askedFor()?.parries)
  parries.push(handler)
}

/**
 * onModifierEvent calls handler each time the game fires the modifier event
 * with this EModifierEvent name, such as ABILITY_CAST_STARTED, PARRY_SUCCESS
 * or PLAYER_RESPAWNED, before the next frame. Register before the mod starts.
 * A name the running game lacks is logged once and never fires.
 */
export function onModifierEvent(
  name: string,
  handler: (event: ModifierFiredEvent) => void,
): void {
  warnLate('onModifierEvent', askedFor()?.modifierEvents?.includes(name))
  const handlers = modifierEvents.get(name) ?? []
  handlers.push(handler)
  modifierEvents.set(name, handlers)
}

/**
 * onLaunch calls handler with each watched projectile's first frame, before
 * the next frame. watchProjectiles names the projectiles.
 */
export function onLaunch(handler: (projectile: LaunchEvent) => void): void {
  launches.push(handler)
}

/**
 * onImpact calls handler when a watched projectile strikes something, inside
 * the game's impact: its calls apply before the game continues.
 */
export function onImpact(handler: (impact: ImpactEvent) => void): void {
  impacts.push(handler)
}

/**
 * onLanded calls handler when a hero lands under the manifest's QuakeWorld
 * movement, before the next frame.
 */
export function onLanded(handler: (landing: LandedEvent) => void): void {
  landeds.push(handler)
}

/**
 * onSettingChanged calls handler when a player's setting changes outside the
 * mod, such as on the player's profile. The mod's own player.setSetting calls
 * do not reach it.
 */
export function onSettingChanged(
  handler: (player: Player, key: string, value: string) => void,
): void {
  settingChanges.push(handler)
}

/**
 * onPlayerLanguageChanged calls handler when a player's effective language tag
 * changes mid-session (such as from modlocklang or a client override).
 */
export function onPlayerLanguageChanged(
  handler: (player: Player, language: string) => void,
): void {
  languageChanges.push(handler)
}

/**
 * t resolves a translation key from this mod's optional locales/*.json catalog
 * for player's effective language (exact -> base -> en -> fallback).
 */
export function t(
  player: Player,
  key: string,
  variables?: Record<string, string>,
  fallback?: string,
): string {
  const entries = variables
    ? Object.entries(variables).map(([k, v]) => ({ key: k, value: v }))
    : undefined
  return player.localize(key, entries, fallback) ?? fallback ?? key
}

/**
 * settingOn returns the player's value of a switch setting the manifest
 * declares, or undefined when the host refuses the read.
 */
export function settingOn(player: Player, key: string): boolean | undefined {
  const value = player.setting(key)
  return value === undefined ? undefined : value === 'true'
}

/**
 * settingNumber returns the player's value of a number setting the manifest
 * declares, or undefined when the host refuses the read.
 */
export function settingNumber(player: Player, key: string): number | undefined {
  const value = player.setting(key)
  return value === undefined ? undefined : Number(value)
}

serveEvents((call) => serveMod(handlers, call))
