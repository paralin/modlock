// The stock HUD guard: what it hides, and how it always gives it back.

import { beforeEach, expect, test } from 'bun:test'

import { HudPart } from '../../src/wasm/ui/ui.pb.js'
import {
  ALL_MARK,
  CONNECTED_TO_HIDEOUT,
  HIDDEN_MARK,
  HudParts,
  LEASE_SECONDS,
  StockGuard,
  WALK_SECONDS,
} from '../src/guard.js'
import { clock, gameHud, parts } from './fake/hud.js'
import { FakePanel } from './fake/panel.js'
import { installPanorama, runScheduled, scheduled } from './fake/panorama.js'

beforeEach(installPanorama)

test("hides the game's HUD parts while a live screen claims them", () => {
  const hud = gameHud()
  const host = clock()
  const stock = new StockGuard(hud.game, host)

  // Hiding the player's health hides its panels, each marked to go back to
  // its sheets, and keeps the rest.
  stock.screen(parts('HUD_PART_OWN_HEALTH'))
  expect(hud.bars.visible).toBe(false)
  expect(hud.bars.attributes.get(HIDDEN_MARK)).toBe('sheets')
  expect(hud.shields.visible).toBe(false)
  expect(hud.held.visible).toBe(true)
  expect(hud.boon.visible).toBe(true)

  // A level-up notice the game shows later hides on the next tick.
  stock.screen(parts('HUD_PART_OWN_HEALTH', 'HUD_PART_LEVEL_UP'))
  expect(hud.boon.visible).toBe(false)
  expect(hud.scores.visible).toBe(true)
  const later = hud.add(
    hud.announcements,
    '',
    'LevelUpBlock',
    'PowerIncreaseBlock',
  )
  expect(scheduled.size).toBe(1)
  runScheduled()
  expect(later.visible).toBe(false)

  // The top bar hides all but its chat.
  stock.screen(
    parts('HUD_PART_OWN_HEALTH', 'HUD_PART_LEVEL_UP', 'HUD_PART_TOP_BAR'),
  )
  expect(hud.scores.visible).toBe(false)
  expect(hud.chat.visible).toBe(true)

  // Ammo hides only its own panels, not the crosshair, and the parts
  // dropped show again.
  stock.screen(parts('HUD_PART_LEVEL_UP', 'HUD_PART_AMMO'))
  expect(hud.clip.visible).toBe(false)
  expect(hud.lowAmmo.visible).toBe(false)
  expect(hud.crosshair.visible).toBe(true)
  expect(hud.scores.visible).toBe(true)
  expect(hud.scores.attributes.get(HIDDEN_MARK)).toBe('')
  expect(hud.bars.visible).toBe(true)

  // The souls, minimap, abilities, stats and notices hide whole.
  stock.screen(
    parts(
      'HUD_PART_SOULS',
      'HUD_PART_MINIMAP',
      'HUD_PART_ABILITIES',
      'HUD_PART_STATS',
      'HUD_PART_CAST_FAILED',
      'HUD_PART_EVENT_INDICATORS',
    ),
  )
  const whole = [
    hud.souls,
    hud.minimap,
    hud.abilities,
    hud.stats,
    hud.activeStats,
    hud.castFailed,
    hud.indicators,
  ]
  for (const panel of whole) expect(panel.visible).toBe(false)
  expect(hud.health.visible).toBe(true)

  // Status indicators hide only the crowd control ones, and one the game
  // floats later hides on the next tick.
  const stun = hud.add(hud.indicators, '', 'WindowRoot', 'Stunned')
  const damage = hud.add(hud.indicators, '', 'WindowRoot', 'cumulative')
  stock.screen(parts('HUD_PART_STATUS_INDICATORS'))
  expect(stun.visible).toBe(false)
  expect(damage.visible).toBe(true)
  expect(hud.indicators.visible).toBe(true)
  const silence = hud.add(hud.indicators, '', 'WindowRoot', 'Silenced')
  runScheduled()
  expect(silence.visible).toBe(false)

  // The shop's prompt hides and the Broker's stays; a flex slot's notice
  // the game shows later hides on the next tick, and its other toasts stay.
  const toast = $.CreatePanel('Panel', hud.toasts, '') as unknown as FakePanel
  stock.screen(
    parts(
      'HUD_PART_KILL_FEED',
      'HUD_PART_OBJECTIVES',
      'HUD_PART_SHOP_PROMPT',
      'HUD_PART_FLEX_SLOT_NOTICE',
      'HUD_PART_ABILITY_REMINDERS',
    ),
  )
  const parted = [hud.killFeed, hud.objective, hud.shopPrompt]
  for (const panel of parted) expect(panel.visible).toBe(false)
  expect(hud.brokerPrompt.visible).toBe(true)
  const flex = $.CreatePanel(
    'CitadelFlexUnlockMessage',
    hud.toasts,
    '',
  ) as unknown as FakePanel
  // The announcements' toasts wrap a notice in a toast panel of their own.
  const wrapper = $.CreatePanel(
    'Panel',
    hud.announced,
    '',
  ) as unknown as FakePanel
  $.CreatePanel('CitadelFlexUnlockMessage', wrapper, '')
  runScheduled()
  expect(flex.visible).toBe(false)
  expect(wrapper.visible).toBe(false)
  expect(toast.visible).toBe(true)
  expect(hud.toasts.visible).toBe(true)
  expect(hud.unlockReminder.visible).toBe(false)
  expect(hud.abilities.visible).toBe(true)

  // A relay that ended shows everything again, and the ticks stop.
  stock.screen(null)
  for (const panel of [
    ...whole,
    ...parted,
    hud.boon,
    later,
    hud.clip,
    stun,
    silence,
    flex,
    wrapper,
    hud.unlockReminder,
  ])
    expect(panel.visible).toBe(true)
  runScheduled()
  expect(scheduled.size).toBe(0)
})

test('finds the item slots and the quickbuy by their place in hud.xml', () => {
  // An earlier release hid the shop's items as the inventory.
  const hud = gameHud()
  hud.shopMods.visible = false
  hud.shopMods.attributes.set(HIDDEN_MARK, 'sheets')
  const stock = new StockGuard(hud.game, clock())
  expect(hud.shopMods.visible).toBe(true)

  // The inventory hides the slots beside the stats, not the shop's items.
  stock.screen(parts('HUD_PART_INVENTORY'))
  expect(hud.items.visible).toBe(false)
  expect(hud.shopMods.visible).toBe(true)
  expect(hud.quickbuy.visible).toBe(true)

  // The quickbuy is a part of its own.
  stock.screen(parts('HUD_PART_QUICKBUY'))
  expect(hud.quickbuy.visible).toBe(false)
  expect(hud.items.visible).toBe(true)
})

test('hands a restored panel back to the game', () => {
  // A panel the game shows by class follows the class after a restore: the
  // restore leaves no inline value behind, so a class removed later hides
  // it. A visible = true restore would pin it shown.
  const hud = gameHud()
  const stock = new StockGuard(hud.game, clock())
  stock.screen(parts('HUD_PART_MINIMAP', 'HUD_PART_SOULS'))
  expect(hud.minimap.visible).toBe(false)
  stock.screen([])
  expect(hud.minimap.visible).toBe(true)
  expect(hud.minimap.style.visibility).toBeNull()
  expect(hud.minimap.attributes.get(HIDDEN_MARK)).toBe('')
  hud.minimap.sheet = false
  expect(hud.minimap.visible).toBe(false)
  hud.minimap.sheet = true
  expect(hud.minimap.visible).toBe(true)

  // A panel the game hides by class, as gameplay_hud is until a team is
  // joined, stays hidden after the restore and shows when its class does.
  hud.souls.sheet = false
  stock.screen(parts('HUD_PART_SOULS'))
  stock.screen([])
  expect(hud.souls.visible).toBe(false)
  hud.souls.sheet = true
  expect(hud.souls.visible).toBe(true)
})

test('keeps a panel the game hid inline hidden after a restore', () => {
  // The game hides some panels by an inline collapse, which the whole
  // HUD's restore records and writes back.
  const hud = gameHud()
  const inline = hud.add(hud.game, 'MatchEnd')
  inline.style.visibility = 'collapse'
  const stock = new StockGuard(hud.game, clock())
  stock.screen(parts('HUD_PART_ALL'))
  expect(inline.attributes.get(HIDDEN_MARK)).toBe('collapse')
  stock.screen([])
  expect(inline.style.visibility).toBe('collapse')
  expect(inline.attributes.get(HIDDEN_MARK)).toBe('')
})

test('hides again a panel another writer showed again', () => {
  // A write that shows a hidden panel again is undone on the next tick. On
  // a named part's panel it is a script's and goes at the restore; on any
  // other the game's write is recorded, and a newer one stands.
  const hud = gameHud()
  const inline = hud.add(hud.game, 'MatchEnd')
  const stock = new StockGuard(hud.game, clock())
  stock.screen(parts('HUD_PART_ALL'))
  for (const panel of [hud.souls, inline]) panel.style.visibility = 'visible'
  runScheduled()
  expect(hud.souls.visible).toBe(false)
  expect(hud.souls.attributes.get(HIDDEN_MARK)).toBe('sheets')
  expect(inline.visible).toBe(false)
  expect(inline.attributes.get(HIDDEN_MARK)).toBe('visible')
  hud.minimap.style.visibility = 'visible'
  stock.screen([])
  expect(hud.souls.style.visibility).toBeNull()
  expect(hud.minimap.style.visibility).toBeNull()
  expect(inline.style.visibility).toBe('visible')
})

test('gives a named part back to its sheets whatever a script left on it', () => {
  // A script hid the top bar's scores with visible false and pinned its
  // kill counter, which the game shows on Tab by class, with visible true;
  // after the guard hides and restores the bar, both draw by their classes.
  for (const part of ['HUD_PART_TOP_BAR', 'HUD_PART_ALL']) {
    const hud = gameHud()
    const bar = hud.scores.GetParent()!
    const kills = hud.add(bar, '', 'KillsAndAbilityPointsContainer')
    kills.sheet = false
    hud.scores.visible = false
    kills.visible = true
    const stock = new StockGuard(hud.game, clock())
    stock.screen(parts(part))
    expect(hud.scores.visible).toBe(false)
    expect(kills.visible).toBe(false)
    stock.screen([])
    expect(hud.scores.style.visibility).toBeNull()
    expect(hud.scores.visible).toBe(true)
    expect(kills.style.visibility).toBeNull()
    expect(kills.visible).toBe(false)
    kills.sheet = true
    expect(kills.visible).toBe(true)
  }

  // A panel whose sheets name no visibility, as the top bar's portraits,
  // keeps what it last drew, so it draws again after the restore, also when
  // a script cleared the guard's collapse with null first; one the sheets
  // hide, as the street brawl box outside that mode, stays hidden.
  for (const cleared of [false, true]) {
    const hud = gameHud()
    const bar = hud.scores.GetParent()!
    const teams = hud.add(bar, 'TeamsContainer')
    const brawl = hud.add(bar, 'StretBrawlContainer')
    teams.sheet = null
    brawl.sheet = false
    const stock = new StockGuard(hud.game, clock())
    stock.screen(parts('HUD_PART_TOP_BAR'))
    expect(teams.visible).toBe(false)
    if (cleared) teams.style.visibility = null
    expect(teams.visible).toBe(false)
    stock.screen([])
    expect(teams.style.visibility).toBeNull()
    expect(teams.visible).toBe(true)
    expect(brawl.visible).toBe(false)
  }

  // A collapse an earlier release recorded on the bar goes too.
  const hud = gameHud()
  hud.scores.style.visibility = 'collapse'
  hud.scores.attributes.set(HIDDEN_MARK, 'collapse')
  new StockGuard(hud.game, clock())
  expect(hud.scores.visible).toBe(true)
  expect(hud.scores.attributes.get(HIDDEN_MARK)).toBe('')
})

test('gives the HUD back at once when the player leaves', () => {
  // A disconnect or shutdown restores the HUD without waiting for the lease.
  const hud = gameHud()
  const stock = new StockGuard(hud.game, clock())
  stock.screen(parts('HUD_PART_SOULS'))
  stock.leave()
  expect(hud.souls.visible).toBe(true)

  // A late screen read after the leave hides again only on the mod's
  // server; in the hideout it changes nothing.
  hud.game.classes.push(CONNECTED_TO_HIDEOUT)
  stock.screen(parts('HUD_PART_SOULS'))
  expect(hud.souls.visible).toBe(true)
  runScheduled()
  expect(hud.souls.visible).toBe(true)
})

test('gives the HUD back in the hideout without an event', () => {
  // The hideout class alone restores on the next tick.
  const hud = gameHud()
  const stock = new StockGuard(hud.game, clock())
  stock.screen(parts('HUD_PART_SOULS'))
  hud.game.classes.push(CONNECTED_TO_HIDEOUT)
  runScheduled()
  expect(hud.souls.visible).toBe(true)

  // The ticks stop with nothing hidden; back on the mod's server, the next
  // title brings the claim back.
  runScheduled()
  expect(scheduled.size).toBe(0)
  hud.game.classes.length = 0
  stock.alive()
  expect(hud.souls.visible).toBe(false)
})

test('gives the HUD back when the titles stop for the lease', () => {
  // A server that just goes away sends no event and no null; the lease runs
  // out instead, unless the relay's keepalive renews it.
  const hud = gameHud()
  const host = clock()
  const stock = new StockGuard(hud.game, host)
  stock.screen(parts('HUD_PART_SOULS'))
  host.time += LEASE_SECONDS - 1
  stock.alive()
  host.time += LEASE_SECONDS - 1
  runScheduled()
  expect(hud.souls.visible).toBe(false)
  host.time += 1
  runScheduled()
  expect(hud.souls.visible).toBe(true)

  // With nothing hidden the ticks stop, and a title brings the claim back.
  runScheduled()
  expect(scheduled.size).toBe(0)
  stock.alive()
  expect(hud.souls.visible).toBe(false)
})

test('shows what an earlier guard hid, without its memory', () => {
  // A reloaded script's guard restores every mark its predecessor left,
  // an earlier release's shown mark included, and leaves an unmarked
  // collapse, which is not the guard's.
  const hud = gameHud()
  new StockGuard(hud.game, clock()).screen(
    parts('HUD_PART_SOULS', 'HUD_PART_TOP_BAR'),
  )
  scheduled.clear()
  hud.minimap.style.visibility = 'collapse'
  hud.minimap.attributes.set(HIDDEN_MARK, 'shown')
  hud.clip.style.visibility = 'collapse'
  new StockGuard(hud.game, clock())
  expect(hud.souls.visible).toBe(true)
  expect(hud.scores.visible).toBe(true)
  expect(hud.souls.attributes.get(HIDDEN_MARK)).toBe('')
  expect(hud.minimap.style.visibility).toBeNull()
  expect(hud.clip.style.visibility).toBe('collapse')
  expect(scheduled.size).toBe(0)
})

test("hides the hero picker and the Broker's countdown", () => {
  // The picker sits in the game's HUD; the Broker's popup under the
  // interface's root, read only while the player stands at his booth.
  const hud = gameHud()
  const top = new FakePanel('Panel', 'Root')
  hud.game.parent = top
  top.children.push(hud.game)
  const picker = hud.add(hud.game, 'join_team')
  const actions = hud.actions
  const popup = hud.add(top, 'ModsCorruptContainer')
  const countdown = hud.add(popup, 'Countdown')
  const stock = new StockGuard(hud.game, clock())

  // The picker hides at once, the countdown once the player is at the booth.
  stock.screen(parts('HUD_PART_HERO_PICKER', 'HUD_PART_BROKER_COUNTDOWN'))
  expect(picker.visible).toBe(false)
  expect(countdown.visible).toBe(true)
  actions.classes.push('in_corrupted_shop_zone')
  runScheduled()
  expect(countdown.visible).toBe(false)

  // Away from the booth the countdown still comes back when it is dropped.
  actions.classes.length = 0
  runScheduled()
  stock.screen([])
  expect(countdown.visible).toBe(true)
  expect(picker.visible).toBe(true)
})

test('hides the whole HUD but the interfaces and menus that stay', () => {
  // The HUD holds Modlock's root, the layout that reads the screens beside
  // one of the game's panels, another tool's kept panel, the game's tooltips,
  // its chat, and the top bar with the chat bubbles beside its clock.
  const hud = gameHud()
  const host = clock()
  const layouts = hud.add(hud.game, 'HudLayouts')
  const layout = hud.add(layouts, '')
  const inner = hud.add(layout, '')
  const beside = hud.add(layouts, 'GameLayout')
  const bar = hud.add(hud.game, 'TopBar')
  const clockPanel = hud.add(bar, 'GameClock')
  const bubbles = hud.add(bar, '')
  const stays = [
    hud.add(hud.game, 'ModlockUi'),
    hud.add(hud.game, 'HyperlineResident'),
    hud.add(hud.game, 'TooltipManager'),
    hud.add(hud.game, 'Chat'),
    hud.add(bubbles, 'Team1Chat'),
    hud.add(bubbles, 'Team2Chat'),
    layout,
    // The menus the player opens, and the layers that draw them, stay, or
    // Esc and Enter would open them unseen.
    hud.escapeMenu,
    hud.shop,
    hud.add(hud.game, 'CitadelPartyContainer'),
    hud.add(hud.game, 'PopupManager'),
    hud.add(hud.game, 'ContextMenuManager'),
    hud.add(hud.game, '', 'RadialsRoot'),
    hud.add(hud.game, 'LoadInFadeCover'),
  ]
  const stock = new StockGuard(hud.game, host, [layout])

  // Everything else hides, and the way down to the layout shows.
  stock.screen(parts('HUD_PART_ALL'))
  for (const panel of [
    hud.health,
    hud.announcements,
    hud.souls,
    hud.toasts,
    beside,
    clockPanel,
  ])
    expect(panel.visible).toBe(false)
  for (const panel of [...stays, layouts, inner, bar, bubbles])
    expect(panel.visible).toBe(true)

  // A panel the game adds hides once the kept walk is old, not each tick.
  const added = hud.add(hud.game, 'Added')
  runScheduled()
  expect(added.visible).toBe(true)
  host.time += WALK_SECONDS
  runScheduled()
  expect(added.visible).toBe(false)

  // A kept panel the game removes walks again at once.
  const later = hud.add(hud.game, 'Later')
  hud.souls.DeleteAsync(0)
  runScheduled()
  expect(later.visible).toBe(false)

  // A panel that comes to hold one that stays shows again on the next walk.
  hud.add(hud.minimap, 'HyperlineLate')
  host.time += WALK_SECONDS
  runScheduled()
  expect(hud.minimap.visible).toBe(true)
  expect(hud.minimap.attributes.get(HIDDEN_MARK)).toBe('')

  // Dropped, it all comes back.
  stock.screen([])
  for (const panel of [hud.health, hud.announcements, beside, added, later])
    expect(panel.visible).toBe(true)
})

test('live whole HUD hide does not descend into deep hidden subtrees', () => {
  // Build a deep subtree under a stock panel and count GetChildCount calls on
  // its deep container during a live hide.
  const hud = gameHud()
  const branch = hud.add(hud.souls, 'DeepBranch')
  const leaf = hud.add(branch, 'DeepLeaf')
  let deepReads = 0
  const count = branch.GetChildCount.bind(branch)
  branch.GetChildCount = () => (deepReads++, count())

  // Hiding the whole HUD collapses the top-level panel without walking deep
  // descendants in JavaScript.
  const parts = new HudParts(hud.game, () => 0)
  parts.hide(HudPart.ALL)
  expect(hud.souls.visible).toBe(false)
  expect(leaf.IsValid()).toBe(true)
  expect(deepReads).toBe(0)
})

test('a reloaded guard finds every mark the whole HUD walk passes', () => {
  // A guard that hid the whole HUD marks it; a marked panel no finder names
  // any more, deep in the HUD, comes back, and the HUD's mark goes.
  const hud = gameHud()
  hud.game.attributes.set(ALL_MARK, '1')
  hud.held.visible = false
  hud.held.attributes.set(HIDDEN_MARK, 'shown')
  new StockGuard(hud.game, clock())
  expect(hud.held.visible).toBe(true)
  expect(hud.held.attributes.get(HIDDEN_MARK)).toBe('')
  expect(hud.game.attributes.get(ALL_MARK)).toBe('')
})

test('a restore walks the whole HUD only while a guard hides it', () => {
  // Count the reads of the HUD's children, which only a walk makes.
  const hud = gameHud()
  let walks = 0
  const count = hud.game.GetChildCount.bind(hud.game)
  hud.game.GetChildCount = () => (walks++, count())

  // With no mark on the HUD, a guard starting and a restore walk nothing.
  const parts = new HudParts(hud.game, () => 0)
  new StockGuard(hud.game, clock())
  parts.restoreAll()
  expect(walks).toBe(0)

  // Hiding the whole HUD marks it; giving it back walks and unmarks it, and
  // the next restore walks nothing.
  parts.hide(HudPart.ALL)
  expect(hud.game.attributes.get(ALL_MARK)).toBe('1')
  expect(hud.souls.visible).toBe(false)
  parts.restore(HudPart.ALL)
  expect(hud.souls.visible).toBe(true)
  expect(hud.game.attributes.get(ALL_MARK)).toBe('')
  walks = 0
  parts.restoreAll()
  expect(walks).toBe(0)

  // Hidden again at once, it walks again and hides a panel added since.
  const added = hud.add(hud.game, 'Added')
  parts.hide(HudPart.ALL)
  expect(added.visible).toBe(false)
})
