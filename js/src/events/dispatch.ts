// The table that delivers each event of the host to the library and then to the
// handlers the mod registered.

import { beginFrame, endFrame, keepPhases } from '../budget.js'
import { chatShown } from '../chat.js'
import { endConvarQuery } from '../convar-later.js'
import type {
  DamageResult,
  ModHandlers,
  PingResult,
  Player,
} from '../host.gen.js'
import { pawnCacheRebuilds, resetPawnBatchReads } from '../pawns.js'
import { keepPlayers } from '../players.js'
import { settleRestore } from '../restore.js'
import { endServiceCall } from '../service-later.js'
import { advance, after } from '../timer.js'
import {
  acted,
  away,
  change,
  heard,
  joined,
  left,
  overlaid,
  placed,
  press,
  returned,
  submitted,
  tick,
  windowed,
} from '../ui.js'
import {
  abilityCasts,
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
  returns,
  services,
  settingChanges,
  spawns,
  starts,
  worlds,
} from './registry.js'

/** respawnedEvent is the game's modifier event for a hero entering play. */
const respawnedEvent = 'PLAYER_RESPAWNED'

/** frameCount counts frames, so spawnedAt can tell one frame's events apart. */
let frameCount = 0

/**
 * spawnedAt maps each slot to the frame the spawn handlers last heard of its
 * hero; the game repeats the event as a player's hero is built.
 */
const spawnedAt = new Map<number, number>()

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

/** handlers delivers each event to the handlers the mod registered. */
export const handlers: ModHandlers = {
  start(event) {
    for (const handler of starts) {
      handler(event.args)
    }
    // Frames also fade the notices toast shows, so the library always takes
    // them. Joins and leaves also start and clear what the library shows
    // each player, so it takes them too.
    return {
      frames: true,
      damage: damages.length !== 0,
      damaged: damageds.length !== 0,
      chat: chats.length !== 0 || chatShown(),
      joins: true,
      casts: abilityCasts.length !== 0,
      kills: kills.length !== 0,
      heals: heals.length !== 0,
      levels: levels.length !== 0,
      melees: melees.length !== 0,
      parries: parries.length !== 0,
      pings: pings.length !== 0,
      modifierEvents: [
        ...new Set([
          ...modifierEvents.keys(),
          ...(spawns.length !== 0 ? [respawnedEvent] : []),
        ]),
      ],
    }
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
    for (const handler of frames) {
      handler(event)
    }
    const t3 = performance.now()
    endFrame()
    keepPhases({
      timersMicros: Math.max(0, Math.round((t1 - t0) * 1000)),
      uiAdvanceMicros: Math.max(0, Math.round((t2 - t1) * 1000)),
      modFramesMicros: Math.max(0, Math.round((t3 - t2) * 1000)),
      pawnCacheRebuilds: pawnCacheRebuilds(),
    })
  },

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

    // Claim the command and run its handler with the next frame. The server
    // reads a client's commands under a CPU budget and drops the client when
    // one handler spends it; slow work in a frame only delays that frame.
    const args = space < 0 ? '' : line.slice(space + 1).trim()
    after(0, () => registered.handler(event.player, args))
    return { claimed: true }
  },

  chat(event) {
    // A line arrives under the same CPU budget as a command, so its handlers
    // run with the next frame.
    after(0, () => {
      heard(event)
      for (const handler of chats) {
        handler(event)
      }
    })
  },

  ping(event): PingResult {
    // The first handler that blocks the ping ends its dispatch; the others
    // add the players they mute its voice line for.
    const muteVoice = new Set<number>()
    for (const handler of pings) {
      const result = handler(event)
      if (result?.block) {
        return { block: true }
      }
      for (const slot of result?.muteVoice ?? []) {
        muteVoice.add(slot)
      }
    }
    return { block: false, muteVoice: [...muteVoice] }
  },

  world(event) {
    for (const handler of worlds) {
      handler(event.map)
    }
  },

  uiPress(event) {
    // A press arrives under the same CPU budget as a command, so its handler
    // also runs with the next frame.
    after(0, () => press(event.player, event.node, event.action, event.payload))
  },

  uiInput(event) {
    // A change runs with the next frame, as a press does.
    after(0, () => change(event.player, event.node, event.value))
  },

  uiDocument(event) {
    // A submission's end runs with the next frame, as a change does.
    after(0, () => submitted(event))
  },

  uiAction(event) {
    // A game action runs with the next frame, as a press does.
    after(0, () => acted(event))
  },

  uiOverlay(event) {
    // An overlay change runs with the next frame, as a press does.
    after(0, () => overlaid(event))
  },

  uiPlacement(event) {
    // A placement runs with the next frame, as a press does.
    after(0, () => placed(event))
  },

  uiWindow(event) {
    // A list's window draws with the next frame, as a press does.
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

  // scriptc types an unannotated method that returns literals of different
  // shapes by those literals rather than by ModHandlers, and the call throws.
  damage(event): DamageResult {
    let amount = event.amount
    for (const handler of damages) {
      const change = handler({ ...event, amount })
      if (change?.block) {
        return { block: true }
      }
      amount = change?.amount ?? amount
    }
    return amount === event.amount ? {} : { amount }
  },

  damaged(event) {
    for (const handler of damageds) {
      handler(event)
    }
  },

  killed(event) {
    for (const handler of kills) {
      handler(event)
    }
  },

  abilityCast(event) {
    for (const handler of abilityCasts) {
      handler(event)
    }
  },

  healed(event) {
    for (const handler of heals) {
      handler(event)
    }
  },

  levelChanged(event) {
    for (const handler of levels) {
      handler(event)
    }
  },

  melee(event) {
    for (const handler of melees) {
      handler(event)
    }
  },

  parried(event) {
    for (const handler of parries) {
      handler(event)
    }
  },

  modifierFired(event) {
    if (event.name === respawnedEvent && spawns.length !== 0) {
      respawned(event.player)
    }
    for (const handler of modifierEvents.get(event.name) ?? []) {
      handler(event)
    }
  },

  input(event) {
    for (const handler of inputs) {
      handler(event.player, event.pressed, event.released)
    }
  },

  restored(event) {
    settleRestore(event.player, event.error || undefined)
    for (const handler of restoreds) {
      handler(event.player, event.error || undefined)
    }
  },

  npcsRestored(event) {
    for (const handler of npcsRestoreds) {
      handler(event.error || undefined)
    }
  },

  launch(event) {
    for (const handler of launches) {
      handler(event)
    }
  },

  impact(event) {
    for (const handler of impacts) {
      handler(event)
    }
  },

  landed(event) {
    for (const handler of landeds) {
      handler(event)
    }
  },

  settingChanged(event) {
    for (const handler of settingChanges) {
      handler(event.player, event.key, event.value)
    }
  },

  playerLanguageChanged(event) {
    for (const handler of languageChanges) {
      handler(event.player, event.language)
    }
  },

  playersChanged(event) {
    keepPlayers(event.players)
  },

  // A join and a leave run at once, so the leaving player's hero still reads.
  playerJoined(event) {
    joined(event.connection.player)
    for (const handler of joins) {
      handler(event)
    }
  },

  // An away player's client lost its screen; a returning one gets it whole
  // before the mod hears them back.
  playerAway(event) {
    away(event.connection.player)
    for (const handler of aways) {
      handler(event)
    }
  },

  playerReturned(event) {
    returned(event.connection.player)
    for (const handler of returns) {
      handler(event)
    }
  },

  // The library forgets what it showed a player who left once the mod has
  // heard the leave.
  playerLeft(event) {
    for (const handler of leaves) {
      handler(event)
    }
    if (event.disconnected) left(event.connection.player)
  },
}
