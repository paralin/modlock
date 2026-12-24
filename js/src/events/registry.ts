// The handlers a mod registered: index.ts adds to these lists, and dispatch.ts
// calls what they hold.

import { log as logLine } from '../host.gen.js'
import type {
  AbilityCastEvent,
  ChatEvent,
  DamageEvent,
  DamageResult,
  DamagedEvent,
  FrameEvent,
  HealEvent,
  ImpactEvent,
  KillEvent,
  LandedEvent,
  LaunchEvent,
  LevelEvent,
  MeleeEvent,
  ModifierFiredEvent,
  ParryEvent,
  Pawn,
  PingEvent,
  PingResult,
  Player,
  PlayerAwayEvent,
  PlayerJoinedEvent,
  PlayerLeftEvent,
  PlayerReturnedEvent,
  StartResult,
} from '../host.gen.js'

// Maps hold each handler in a record, since scriptc has no Map slot for a
// function.

/** commands maps each registered command name to its handler. */
export const commands = new Map<
  string,
  { readonly handler: (player: Player, args: string) => void }
>()

/** services maps each service the mod serves to its handler. */
export const services = new Map<
  string,
  { readonly handler: (method: string, payload: Uint8Array) => Uint8Array }
>()

// Each list runs in registration order.
export const starts: ((args: readonly string[]) => void)[] = []
export const frames: ((frame: FrameEvent) => void)[] = []
export const chats: ((line: ChatEvent) => void)[] = []
export const joins: ((joined: PlayerJoinedEvent) => void)[] = []
export const leaves: ((left: PlayerLeftEvent) => void)[] = []
export const aways: ((away: PlayerAwayEvent) => void)[] = []
export const returns: ((returned: PlayerReturnedEvent) => void)[] = []
export const spawns: ((player: Player, pawn: Pawn) => void)[] = []
export const worlds: ((map: string) => void)[] = []
export const inputs: ((
  player: Player,
  pressed: bigint,
  released: bigint,
) => void)[] = []
export const restoreds: ((
  player: Player,
  error: string | undefined,
) => void)[] = []
export const npcsRestoreds: ((error: string | undefined) => void)[] = []
export const damages: ((hit: DamageEvent) => DamageResult | void)[] = []
export const damageds: ((hit: DamagedEvent) => void)[] = []
export const pings: ((ping: PingEvent) => PingResult | void)[] = []
export const kills: ((kill: KillEvent) => void)[] = []
export const abilityCasts: ((cast: AbilityCastEvent) => void)[] = []
export const heals: ((heal: HealEvent) => void)[] = []
export const levels: ((change: LevelEvent) => void)[] = []
export const melees: ((swing: MeleeEvent) => void)[] = []
export const parries: ((parry: ParryEvent) => void)[] = []
export const modifierEvents = new Map<
  string,
  ((event: ModifierFiredEvent) => void)[]
>()
export const launches: ((projectile: LaunchEvent) => void)[] = []
export const impacts: ((impact: ImpactEvent) => void)[] = []
export const landeds: ((landing: LandedEvent) => void)[] = []
export const settingChanges: ((
  player: Player,
  key: string,
  value: string,
) => void)[] = []
export const languageChanges: ((player: Player, language: string) => void)[] =
  []

/** respawnedEvent is the game's modifier event for a hero entering play. */
export const respawnedEvent = 'PLAYER_RESPAWNED'

/** asked holds the events the mod asked the host for, once it has started. */
let asked: StartResult | undefined

/** askedFor returns the events the mod asked for, or undefined before it starts. */
export function askedFor(): StartResult | undefined {
  return asked
}

/** keepAsked keeps the events the mod asks for as it starts and returns them. */
export function keepAsked(result: StartResult): StartResult {
  asked = result
  return result
}

/**
 * warnLate logs that a call to the named function came too late to have effect.
 * The host sends some events only to a mod that asks for them, and it asks
 * once, as the mod starts. sent is whether the mod asked for the
 * function's event, or undefined before the start.
 */
export function warnLate(name: string, sent: boolean | undefined): void {
  if (sent === false) {
    logLine(
      `${name} was called after the mod started and has no effect: call it as the mod loads or in onStart`,
    )
  }
}
