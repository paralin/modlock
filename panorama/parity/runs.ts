// Runs drive one version of the renderer through a random game and describe
// each step, so the same seed on another version shows where the two differ.

import { HudPart } from '../../src/wasm/ui/ui.pb.js'
import type { StockGuard } from '../src/guard.js'
import type { Interfaces } from '../src/interfaces.js'
import { type FakePanel, Game, within } from './game.js'
import { Random } from './random.js'
import { Screens } from './screens.js'

/** Renderer is the version of the renderer a run drives. */
export interface Renderer {
  readonly Interfaces: typeof Interfaces
  readonly StockGuard: typeof StockGuard
}

/** Run is what one seed did. */
export interface Run {
  /** steps describes what each step sent and left on screen. */
  readonly steps: string[]
  /** writes counts the calls that changed a panel. */
  readonly writes: number
}

/** events are what a player or the game can do to a panel. */
const events = [
  'onmouseover',
  'onmouseout',
  'onactivate',
  'onactivate',
  'onfocus',
  'onblur',
  'oncancel',
  'oninputsubmit',
  'ontextentrychange',
  'onvaluechanged',
  'onmoveup',
  'onmovedown',
  'onmoveleft',
  'onmoveright',
  'ScrollUp',
  'ScrollDown',
  'DragStart',
  'DragEnd',
]

/** runScreens drives an Interfaces through steps random steps. */
export function runScreens(
  { Interfaces }: Renderer,
  seed: number,
  steps: number,
): Run {
  // Give the game's HUD its chat box and a player who can speak.
  const random = new Random(seed)
  const game = new Game()
  const chat = game.make('CitadelChat', game.root, 'Chat')
  const bar = game.make('Panel', game.root, 'TopBar')
  const player = game.make('Panel', bar, '')
  const voice = game.make('Panel', player, '')
  const name = game.make('Label', player, '')

  // The game finds a speaker by their row's classes and their name.
  voice.AddClass('VoiceBar')
  name.AddClass('PlayerName')
  name.text = 'Ada'

  // Put the renderer's layer in the HUD.
  const layer = game.make('Panel', game.root, 'ModlockUi')
  const screens = new Screens(random)
  let stock: 'escape' | 'other' | null = null
  let overlay = 0

  return within(game, () => {
    // Host the interfaces as the game does.
    const interfaces = new Interfaces({
      panorama: game.panorama as never,
      layer,
      command: (line) => game.log.push(line),
      overlay: () => overlay,
      layouts: {
        url: (mod, path) =>
          mod === 'plain' ? null : `file://{resources}/layout/${mod}/${path}`,
        addon: (mod) => (mod === 'plain' ? null : `${mod}-1a2b`),
        unloaded: () => game.log.push('layouts unloaded'),
      },
      menuHost: {
        allowed: () => overlay !== 3,
        stock: () => stock,
        capture: (open) => game.log.push(`capture ${String(open)}`),
        resume: () => game.log.push('resume'),
      },
      pressed: () => game.log.push('pressed'),
    })

    // Each step does one thing and lets a little time pass.
    const described: string[] = []
    for (let step = 0; step < steps; step++) {
      const what = random.below(20)
      if (what < 9) {
        if (what < 7) screens.change()
        interfaces.draw(random.chance(0.03) ? null : screens.screen())
      } else if (what < 17) {
        act(game, random)
      } else if (what === 17) {
        // The game opens an overlay, its chat or a player's voice.
        stock = random.pick([null, null, 'escape', 'other'])
        overlay = random.below(5)
        for (const [panel, mark] of [
          [chat, 'ChatExpanded'],
          [player, 'VoiceActive'],
        ] as const) {
          if (random.chance(0.4)) panel.AddClass(mark)
          else panel.RemoveClass(mark)
        }
      } else if (what === 18) {
        interfaces.scoreboard(random.chance(0.5))
      } else if (random.chance(0.4)) {
        interfaces.release()
      }
      game.advance(random.pick([0, 0, 0.05, 0.1, 0.25, 1]))
      described.push(game.take())
    }
    return { steps: described, writes: game.writes }
  })
}

/** act does one thing a player can do to one panel. */
function act(game: Game, random: Random): void {
  // Reach for a panel that listens. One that is leaving still can; the game
  // sends nothing from one that is gone.
  const event = random.pick(events)
  const list = game.all.filter(
    ({ events, native, valid }) =>
      valid && (events.has(event) || native.has(event)),
  )
  if (list.length === 0) return
  const panel = random.pick(list)
  game.pointer = 100 + random.below(400)

  // An edit changes the control before its event says so.
  if (event === 'ontextentrychange' || event === 'onvaluechanged') {
    panel.text = random.pick(['', 'typed', 'é→ typed'])
    panel.value = random.next()
  } else if (event === 'oninputsubmit') {
    panel.selected = random.pick(['0', '1'])
  } else if (event === 'onactivate' && panel.paneltype === 'ToggleButton') {
    panel.checked = !panel.checked
  }
  if (event === 'DragStart') {
    game.fire(panel, event, panel.id, { displayPanel: null })
  } else game.fire(panel, event)
}

/** hudIds are panels of the stock HUD that a part names, or that stay. */
const hudIds = [
  'health_and_abilities_container',
  'hud_health_bars',
  'TopBar',
  'ChatBox',
  'crosshair',
  'ammo_panel',
  'low_ammo_label',
  'gold_and_ap_container',
  'minimap_persp',
  'AbilitiesContainer',
  'hudPlayerStats',
  'join_team',
  'context_action_container',
  'HudEventIndicatorsPanel',
  'CitadelHudGameAnnouncements',
  'ToastManager',
  'EscapeMenu',
  'StatsAndModsContainer',
  'ModsContainer',
  'CitadelHudQuickbuy',
  'CitadelHudHeroShop',
  'DataFeed',
  'Chat',
  'PopupManager',
  'HyperlineMenu',
  '',
  'Other',
]

/** hudClasses are the classes a part finds panels by. */
const hudClasses = [
  'ChatContainer',
  'LevelUpBlock',
  'player',
  'Stunned',
  'action_upgrade',
  'in_corrupted_shop_zone',
  'upgradeReminderUI',
  'RadialsRoot',
]

/** hudPanel adds one random panel to the stock HUD. */
function hudPanel(game: Game, random: Random): void {
  // Most panels sit near the top, some inside others.
  const stock = [game.root, ...game.root.inside()]
  const type = random.chance(0.1) ? 'CitadelFlexUnlockMessage' : 'Panel'
  const parent = random.chance(0.5) ? game.root : random.pick(stock)
  const panel = game.make(type, parent, random.pick(hudIds))
  if (random.chance(0.4)) panel.AddClass(random.pick(hudClasses))

  // The game hides some by their sheets and some by an inline value.
  if (random.chance(0.2)) panel.sheets = random.pick([false, null])
  if (random.chance(0.1)) panel.style.visibility = 'collapse'
  panel.paint()
}

/** abilityBar adds the ability bar's four slots and one row of Tab. */
function abilityBar(game: Game): void {
  // Lay out the bar, whose first slot holds its pips.
  const bar = game.make('Panel', game.root, 'hud_signature')
  for (const slot of [1, 2, 3, 4]) {
    const icon = game.make('Panel', bar, `slot_signature_${slot}`)
    game.make('Panel', icon, 'cooldown_mask')
    game.make('Panel', icon, '').AddClass('ability_ring')
    const pips = game.make('Panel', icon, 'ReadOnlyPipsContainer')
    for (const tier of [1, 2, 3]) game.make('Panel', pips, `Pip${tier}`)
    const row = game.make('CitadelHudAbilityUpgradePips', bar, '')
    game.make('Panel', row, 'TrainButton')
    game.make('Panel', row, 'AbilityUpgradePips')
    for (const tier of [1, 2, 3]) {
      const unlock = game.make('Panel', row, `AbilityUnlock${tier}`)
      game.make('Panel', unlock, '').AddClass('abilityLevelPip')
      game.make('Panel', unlock, '').AddClass('upgradeReadyFlash')
    }
  }

  // Lay out Tab's row of one player.
  const top = game.make('Panel', game.root, 'TopBar')
  const team = game.make('CitadelHudTopBarTeam', top, '')
  const player = game.make('CitadelHudTopBarPlayer', team, '')
  player.SetDialogVariable('player_name', 'Ada')
  const box = game.make('Panel', player, 'PlayerAbilitiesContainer')
  for (const slot of [1, 2, 3, 4]) {
    const icon = game.make('Panel', box, `AbilityButton${slot}`)
    game.make('Panel', icon, 'ability_image')
    game.make('Panel', icon, '').AddClass('ability_ring')
    const pips = game.make('Panel', icon, 'ReadOnlyPipsContainer')
    for (const tier of [1, 2, 3]) game.make('Panel', pips, `Pip${tier}`)
  }
}

/** parts are the parts of the stock HUD a screen can hide. */
const parts = Object.values(HudPart).filter(
  (part) => typeof part === 'number' && part !== HudPart.UNKNOWN,
) as HudPart[]

/**
 * runGuard drives a stock guard through steps random steps on a random HUD. A
 * reloaded script starts a new guard on what the last one left; first and
 * later say which version each is, so a run can cross from one to the other.
 */
export function runGuard(
  first: Renderer,
  seed: number,
  steps: number,
  later: Renderer = first,
): Run {
  const game = new Game()
  return within(game, () => guardSteps(game, first, seed, steps, later))
}

/** guardSteps is runGuard's body, on game's clock. */
function guardSteps(
  game: Game,
  first: Renderer,
  seed: number,
  steps: number,
  later: Renderer,
): Run {
  // Build a HUD, then start a guard on it.
  const random = new Random(seed)
  abilityBar(game)
  for (let count = 40; count > 0; count--) hudPanel(game, random)
  const heard = new Map<FakePanel, (() => void)[]>()
  const start = ({ StockGuard }: Renderer) =>
    new StockGuard(game.root, {
      now: () => game.time,
      Schedule: (seconds, run) => game.schedule(seconds, run),
      listen: (panel, handler) => {
        const each = panel as unknown as FakePanel
        heard.set(each, [...(heard.get(each) ?? []), handler])
      },
      press: (mod, node) => game.log.push(`press ${mod} ${node}`),
      create: (type, parent, id, properties) =>
        game.make(type, parent as never, id, properties),
      localize: (token, panel) => {
        const { dialog } = panel as unknown as FakePanel
        const variable = /^\{s:(.*)\}$/.exec(token)?.[1]
        return variable ? (dialog[variable] ?? token) : token
      },
      dispatch: (event, ...values) =>
        game.panorama.DispatchEvent(event, ...values),
    })
  let guard = start(first)

  // Each step does one thing and lets a little time pass.
  const described: string[] = []
  const claim = () =>
    guard.screen(
      random.some(parts, random.pick([0, 3, 8])),
      random.some(['arena', 'duel'], 1),
      random.chance(0.5)
        ? [
            {
              name: 'Ada',
              own: true,
              player: 4,
              abilities: [1, 2, 0, 3].map((ability) => ({
                ability,
                upgrades: 2 * random.below(8),
                image: random.pick(['', 'file://{images}/z.png']),
              })),
            },
          ]
        : [],
    )
  for (let step = 0; step < steps; step++) {
    const stock = game.root.inside()
    switch (random.below(12)) {
      case 0:
      case 1:
      case 2:
      case 3:
        claim()
        break
      case 4:
        guard.alive()
        break
      case 5:
        guard.leave()
        break
      case 6:
        game.time += random.pick([1, 31])
        break
      case 7:
        hudPanel(game, random)
        break
      case 8:
        // The game rebuilds a panel or shows it again.
        if (random.chance(0.5)) random.pick(stock).DeleteAsync(0)
        else random.pick(stock).style.visibility = 'visible'
        break
      case 9: {
        const panel = random.pick(stock)
        for (const handler of heard.get(panel) ?? []) handler()
        panel.events.get('onmouseover')?.()
        break
      }
      case 10:
        if (random.chance(0.5)) game.root.AddClass('connectedToHideout')
        else game.root.RemoveClass('connectedToHideout')
        break
      default:
        if (random.chance(0.4)) guard = start(later)
        else guard.screen(null)
    }
    game.advance(random.pick([0, 0.1, 0.1, 1]))
    described.push(`${String(guard.allowed())}\n${game.take()}`)
  }
  return { steps: described, writes: game.writes }
}
