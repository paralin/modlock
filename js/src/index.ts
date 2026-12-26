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
  type Connection,
  log as logLine,
  type Pawn,
  Player,
  serveMod,
} from './host.gen.js'
import { onFrame } from './events.gen.js'
import {
  askedFor,
  keepAsked,
  type LibraryHandlers,
  modHandlers,
  warnLate,
  tellChat,
  tellFrame,
  tellModifierEvent,
  tellPlayerAway,
  tellPlayerJoin,
  tellPlayerLeave,
  tellPlayerReturn,
  tellRestored,
  tellStart,
  wanted,
} from './handlers.gen.js'
import { serveEvents } from './host.js'
import { Cast, type Want } from './cast.js'
import { connection, keepPlayers } from './players.js'
import { settleRestore } from './restore.js'
import { endConvarQuery } from './convar-later.js'
import { endServiceCall } from './service-later.js'
import { advance, after } from './timer.js'
import { beginFrame, endFrame } from './budget.js'
import { chatShown } from './chat.js'
import {
  acted,
  overlaid,
  placed,
  windowed,
  away,
  change,
  heard,
  joined,
  left,
  press,
  returned,
  submitted,
  tick,
} from './ui.js'
export * as vector from './vector.js'

export {
  type AtmosphereOptions,
  packColor,
  setAtmosphere,
  setMaterialGroup,
  setRenderAlpha,
  setRenderColor,
} from './atmosphere.js'
export { Buttons, Layers } from './bits.js'
export {
  onAbilityCast,
  onChat,
  onDamage,
  onDamaged,
  onFrame,
  onHeal,
  onImpact,
  onInput,
  onKill,
  onLanded,
  onLaunch,
  onLevelChange,
  onMelee,
  onModifierEvent,
  onNpcsRestored,
  onParry,
  onPing,
  onPlayerAway,
  onPlayerJoin,
  onPlayerLanguageChanged,
  onPlayerLeave,
  onPlayerReturn,
  onRestored,
  onSettingChanged,
  onStart,
  onWorld,
} from './events.gen.js'
export { callServiceLater, type ServiceDone } from './service-later.js'
export { after, every, sequence, type Timer } from './timer.js'
export { late } from './budget.js'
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
export { Cast, type CastOptions, type Want } from './cast.js'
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
import { pawnCacheRebuilds, resetPawnBatchReads } from './pawns.js'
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

/** serve answers the host's calls to service with handler, replacing its earlier handler. */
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

/** respawnedEvent is the game's modifier event for a hero entering play. */
const respawnedEvent = 'PLAYER_RESPAWNED'

/** frameCount counts frames, so spawnedAt can tell one frame's events apart. */
let frameCount = 0

/** FramePhases holds the timing breakdown (microseconds) of the last Frame event. */
export interface FramePhases {
  readonly timersMicros: number
  readonly uiAdvanceMicros: number
  readonly modFramesMicros: number
  readonly pawnCacheRebuilds: number
}

let lastPhases: FramePhases = {
  timersMicros: 0,
  uiAdvanceMicros: 0,
  modFramesMicros: 0,
  pawnCacheRebuilds: 0,
}

/** lastFramePhases returns the phase timing breakdown of the last Frame event. */
export function lastFramePhases(): FramePhases {
  return lastPhases
}

/**
 * spawnedAt maps each slot to the frame the spawn handlers last heard of its
 * hero; the game repeats the event as a player's hero is built.
 */
const spawnedAt = new Map<number, number>()

/** Seating is the hero and team seat gives one player. */
export interface Seating {
  /**
   * hero is the hero's name as players know it or as the game does, such as
   * 'haze' or 'hero_haze', its id, or 'any' for the hero the player has or
   * else a random one. 'any' is the default.
   */
  readonly hero?: string | number
  /**
   * team is the team, 2 or 3. Without one the player keeps their hero's team
   * or joins the side with fewer heroes.
   */
  readonly team?: number
}

/**
 * seated holds what each seated player wants by slot, with the generation of
 * the connection it was asked for, so a wish never passes to the next player
 * in the slot.
 */
const seated = new Map<number, { generation: number; want: Want }>()

/** respawnDelay is the seconds a fallen hero waits, or undefined for the game's own time. */
let respawnDelay: number | undefined

/** unseated is the want of a player the mod did not seat: only the respawn delay, with the hero left free. */
let unseated: Want = { hero: 'free' }

/** seating is the Cast that seats players, once the mod uses seating. */
let seating: Cast<Connection> | undefined

/**
 * startSeating makes the seating Cast and runs it with the mod's frames. Bots
 * are members, so the mod can seat one and the respawn delay brings theirs
 * back too. It starts with the first seat or respawn delay, so a mod that uses
 * neither pays nothing.
 */
function startSeating(): void {
  if (seating) {
    return
  }
  const cast = new Cast<Connection>({
    join: (connection) => connection,
    leave(member) {
      if (seated.get(member.player.slot)?.generation === member.generation) {
        seated.delete(member.player.slot)
      }
    },
    want(member) {
      const held = seated.get(member.player.slot)
      return held?.generation === member.generation ? held.want : unseated
    },
    bots: 'join',
  })
  seating = cast
  onFrame(({ timeSeconds }) => cast.frame(timeSeconds))
}

/** wantOf returns a seating with the respawn delay as the seating Cast's want. */
function wantOf(seating: Seating): Want {
  return {
    hero: seating.hero ?? 'any',
    ...(seating.team === undefined ? {} : { team: seating.team }),
    ...(respawnDelay === undefined ? {} : { respawn: respawnDelay }),
  }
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
     *     onPlayerJoin(({ connection }) => connection.player.seat({ hero: 'haze', team: 2 }))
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
  // Find the connection the seat is for.
  const held = connection(this)
  if (!held) {
    return false
  }

  // Keep the seat for the seating Cast to ask for.
  seated.set(this.slot, { generation: held.generation, want: wantOf(seating) })
  startSeating()
  return true
}

/**
 * setRespawnDelay brings every fallen hero back after seconds, in place of
 * the game's own respawn time. Without seconds it leaves fallen heroes to the
 * game again.
 */
export function setRespawnDelay(seconds?: number): void {
  respawnDelay = seconds
  unseated =
    seconds === undefined
      ? { hero: 'free' }
      : { hero: 'free', respawn: seconds }
  for (const held of seated.values()) {
    const { respawn: _, ...want } = held.want
    held.want = seconds === undefined ? want : { ...want, respawn: seconds }
  }
  startSeating()
}

/** respawned tells the spawn handlers that the player's hero entered play. */
function respawned(player: Player): void {
  // Skip a placeholder pawn, which has hero 0, and a hero already told of this frame.
  const pawn = player.slot < 0 ? undefined : player.pawn()
  if (pawn === undefined || pawn.hero === 0 || pawn.health <= 0) {
    return
  }
  if (spawnedAt.get(player.slot) === frameCount) {
    return
  }
  spawnedAt.set(player.slot, frameCount)
  for (const handler of spawns) {
    handler(player, pawn)
  }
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

// Maps hold each handler in a record, since scriptc has no Map slot for a
// function.

/** commands maps each registered command name to its handler. */
const commands = new Map<
  string,
  { readonly handler: (player: Player, args: string) => void }
>()

/** services maps each service the mod serves to its handler. */
const services = new Map<string, { readonly handler: Service }>()

/** spawns are the onSpawn handlers in registration order. */
const spawns: ((player: Player, pawn: Pawn) => void)[] = []

/** library works around the events the library has a part in. */
const library: LibraryHandlers = {
  start(event) {
    // Joins and leaves also start and clear what the library shows each player,
    // so it takes them too.
    tellStart(event)
    const asked = wanted()
    return keepAsked({
      ...asked,
      chat: asked.chat || chatShown(),
      joins: true,
      modifierEvents: [
        ...new Set([
          ...(asked.modifierEvents ?? []),
          ...(spawns.length !== 0 ? [respawnedEvent] : []),
        ]),
      ],
    })
  },

  frame(event) {
    // Start the frame's budget, then advance the library's own clocks before
    // the mod's handlers run, recording each phase's duration.
    resetPawnBatchReads()
    beginFrame(event.budgetMicroseconds)
    const t0 = performance.now()
    tick(event.timeSeconds)
    const t1 = performance.now()
    advance(event.timeSeconds)
    const t2 = performance.now()

    // Count the frame and tell the mod, then resume its tasks with what is
    // left of the budget.
    frameCount++
    tellFrame(event)
    const t3 = performance.now()
    endFrame()
    lastPhases = {
      timersMicros: Math.max(0, Math.round((t1 - t0) * 1000)),
      uiAdvanceMicros: Math.max(0, Math.round((t2 - t1) * 1000)),
      modFramesMicros: Math.max(0, Math.round((t3 - t2) * 1000)),
      pawnCacheRebuilds: pawnCacheRebuilds(),
    }
  },

  // The server reads a client's commands, chat lines and interface reports under
  // a CPU budget and drops the client when one handler spends it, so each runs
  // with the next frame, which slow work only delays.
  command(event) {
    // Split the command line into its name and arguments.
    const line = event.line.trim()
    const space = line.indexOf(' ')
    const registered = commands.get(
      (space < 0 ? line : line.slice(0, space)).toLowerCase(),
    )
    if (!registered) {
      return { claimed: false }
    }

    // Claim the command.
    const args = space < 0 ? '' : line.slice(space + 1).trim()
    after(0, () => registered.handler(event.player, args))
    return { claimed: true }
  },

  chat(event) {
    after(0, () => {
      heard(event)
      tellChat(event)
    })
  },

  uiPress(event) {
    after(0, () => press(event.player, event.node, event.action, event.payload))
  },

  uiInput(event) {
    after(0, () => change(event.player, event.node, event.value))
  },

  uiDocument(event) {
    after(0, () => submitted(event))
  },

  uiAction(event) {
    after(0, () => acted(event))
  },

  uiOverlay(event) {
    after(0, () => overlaid(event))
  },

  uiPlacement(event) {
    after(0, () => placed(event))
  },

  uiWindow(event) {
    after(0, () => windowed(event))
  },

  serve(event) {
    const registered = services.get(event.service)
    if (!registered) {
      throw new Error(`the mod serves no service ${event.service}`)
    }
    return { payload: registered.handler(event.method, event.payload) }
  },

  serviceReplied(event) {
    endServiceCall(event)
  },

  convarAnswered(event) {
    endConvarQuery(event)
  },

  modifierFired(event) {
    if (event.name === respawnedEvent && spawns.length !== 0) {
      respawned(event.player)
    }
    tellModifierEvent(event)
  },

  restored(event) {
    settleRestore(event.player, event.error || undefined)
    tellRestored(event)
  },

  playersChanged(event) {
    keepPlayers(event.players)
  },

  // A join and a leave run at once, so the leaving player's hero still reads.
  playerJoined(event) {
    joined(event.connection.player)
    tellPlayerJoin(event)
  },

  // An away player's client lost its screen; a returning one gets it whole
  // before the mod hears them back.
  playerAway(event) {
    away(event.connection.player)
    tellPlayerAway(event)
  },

  playerReturned(event) {
    returned(event.connection.player)
    tellPlayerReturn(event)
  },

  // The library forgets what it showed a player who left once the mod has
  // heard the leave.
  playerLeft(event) {
    tellPlayerLeave(event)
    if (event.disconnected) left(event.connection.player)
  },
}

/** handlers delivers each event to the library and the mod. */
const handlers = modHandlers(library)

serveEvents((call) => serveMod(handlers, call))
export { animationTrack, playModelAnimation } from './animation.js'
