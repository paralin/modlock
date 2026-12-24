// The game's HUD as the stock guard's tests need it, and the guard's clock.

import type { GuardPanel } from '../../src/guard.js'
import { readScreenHud } from '../../src/hud.js'
import { FakePanel } from './panel.js'
import { screen } from './panorama.js'

/** gameHud builds the panels of the game's HUD that the guard's parts name. */
export function gameHud() {
  // Add a panel with classes under a parent.
  const game = new FakePanel('CitadelHud', 'Hud')
  const add = (parent: FakePanel, id: string, ...classes: string[]) => {
    const panel = $.CreatePanel('Panel', parent, id) as unknown as FakePanel
    panel.classes = classes
    return panel
  }

  // Lay out the panels the parts name, and one that stays.
  const health = add(game, 'health_and_abilities_container')
  const bars = add(health, 'hud_health_bars')
  const shields = add(health, 'HudShieldsContainer')
  const held = add(health, 'hud_held')
  const announcements = add(game, 'CitadelHudGameAnnouncements')
  const boon = add(announcements, '', 'LevelUpBlock', 'AbilityUnlockBlock')

  // Lay out the top bar, whose chat stays.
  const topBar = add(game, 'TopBar')
  const scores = add(topBar, 'TeamScores')
  const chat = add(topBar, 'Chat', 'ChatContainer')

  // Lay out the ammo at the crosshair.
  const crosshair = add(game, 'crosshair')
  const clip = add(crosshair, 'ammo_panel')
  const lowAmmo = add(game, 'low_ammo_label')

  // Lay out the souls, the minimap, the abilities, the stats and the notices.
  const souls = add(game, 'gold_and_ap_container')
  const minimap = add(game, 'minimap_persp')
  const abilities = add(game, 'AbilitiesContainer')
  const stats = add(game, 'hudPlayerStats')
  const activeStats = add(game, 'hudActivePlayerStats')
  const castFailed = add(game, 'cast_failed_box')
  const indicators = add(game, 'HudEventIndicatorsPanel')

  // Lay out the feed, an objective bar, the shop's prompt beside the
  // Broker's, and the notices' toasts.
  const killFeed = add(game, 'DataFeed')
  const objective = add(game, 'objectives_health_friendly')
  const actions = add(game, 'context_action_container')
  const shopPrompt = add(actions, '', 'action_upgrade', 'context_action')
  const brokerPrompt = add(
    actions,
    '',
    'action_corrupted_shop',
    'context_action',
  )
  const toasts = add(game, 'ToastManager')
  const escapeMenu = add(game, 'EscapeMenu')

  // Lay out the hero shop's item lists before the item slots beside the
  // stats, as hud.xml does, so the shop's ModsContainer is found first.
  const shop = add(game, 'CitadelHudHeroShop')
  const shopMods = add(shop, 'ModsContainer')
  const lowerLeft = add(add(game, 'StatsAndModsContainer'), 'LowerLeft')
  const items = add(lowerLeft, 'ModsContainer')
  const quickbuy = add(lowerLeft, 'CitadelHudQuickbuy')
  const announced = add(announcements, 'ToastManager')
  const unlockReminder = add(
    abilities,
    '',
    'unlockMessage',
    'upgradeReminderUI',
  )
  return {
    game,
    add,
    health,
    bars,
    shields,
    held,
    announcements,
    boon,
    scores,
    chat,
    announced,
    unlockReminder,
    actions,
    crosshair,
    clip,
    lowAmmo,
    souls,
    minimap,
    abilities,
    stats,
    activeStats,
    castFailed,
    indicators,
    killFeed,
    objective,
    shopPrompt,
    brokerPrompt,
    toasts,
    escapeMenu,
    shop,
    shopMods,
    items,
    quickbuy,
  }
}

/** clock is a guard's host on a fake clock, ticking through the fake $.Schedule. */
export function clock() {
  const host = {
    time: 1000,
    Schedule: (_: number, callback: () => void) => {
      $.Schedule(0, callback)
    },
    now: () => host.time,
    // Each panel keeps every handler put on it, as a dead script's stay.
    listeners: new Map<GuardPanel, (() => void)[]>(),
    listen: (panel: GuardPanel, handler: () => void) => {
      host.listeners.set(panel, [...(host.listeners.get(panel) ?? []), handler])
    },
    pressed: [] as string[],
    press: (mod: string, node: string) => {
      host.pressed.push(`${mod} ${node}`)
    },
    /** click runs every handler on panel, as one Activated event does. */
    click: (panel: GuardPanel) => {
      for (const handler of host.listeners.get(panel) ?? []) handler()
    },
    create: (
      type: string,
      parent: GuardPanel,
      id: string,
      properties?: Record<string, string>,
    ) =>
      (properties
        ? $.CreatePanel(type, parent as unknown as Panel, id, properties)
        : $.CreatePanel(
            type,
            parent as unknown as Panel,
            id,
          )) as unknown as GuardPanel,
    localize: (...args: [string, GuardPanel?]) => {
      // The game's $.Localize throws on a second argument that is not a panel.
      const [token, panel] = args
      if (args.length > 1 && !panel)
        throw new Error(
          "Localize() optional panel argument present but isn't a panel",
        )

      // A dialog variable reads the panel's; a hero's name reads heroNames.
      const variable = /^\{s:(.*)\}$/.exec(token)
      if (variable)
        return (panel as FakePanel | undefined)?.dialog[variable[1]!] ?? token
      return heroNames[token.slice(1)] ?? token
    },
    events: [] as unknown[][],
    dispatch: (event: string, ...values: unknown[]) => {
      host.events.push([event, ...values])
    },
  }
  return host
}

/** heroNames holds the heroes' names as the game's language shows them. */
export const heroNames: Record<string, string> = {
  hero_atlas: 'Abrams',
  hero_bebop: 'Bebop',
}

/** parts reads the parts a screen whose one root hides names claims. */
export function parts(...names: string[]) {
  return readScreenHud(screen({ id: '', hideHud: names })).hiddenParts
}

/** abilityBar lays the ability bar under hud: four icons, each with its pips. */
export function abilityBar(hud: ReturnType<typeof gameHud>) {
  const signature = hud.add(hud.abilities, 'hud_signature')
  const icons = [1, 2, 3, 4].map((n) =>
    hud.add(signature, `slot_signature_${n}`),
  )
  const pips = icons.map((icon) => {
    const row = new FakePanel('CitadelHudAbilityUpgradePips', '')
    row.parent = icon
    icon.children.push(row)
    return row
  })
  return { signature, icons, pips }
}
