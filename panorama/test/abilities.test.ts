// The ability bar's clicks and the ability display on Tab and the bar.

import type { JsonObject } from '@aptre/protobuf-es-lite'
import { beforeEach, expect, test } from 'bun:test'

import { DISPLAY_COVER, DISPLAY_IMAGE, DRAWN_MARK } from '../src/abilities.js'
import {
  BAR_GATE,
  CONNECTED_TO_HIDEOUT,
  LEASE_SECONDS,
  SAME_CLICK_SECONDS,
  StockGuard,
  WALK_SECONDS,
} from '../src/guard.js'
import { readScreenHud } from '../src/hud.js'
import { abilityBar, clock, gameHud, parts } from './fake/hud.js'
import { FakePanel } from './fake/panel.js'
import {
  installPanorama,
  runScheduled,
  scheduled,
  screen,
} from './fake/panorama.js'

beforeEach(installPanorama)

test('sends a click on the ability bar as a press only while allowed', () => {
  // A screen whose root asks for none puts no handler on the bar.
  const hud = gameHud()
  const bar = abilityBar(hud)
  const host = clock()
  const stock = new StockGuard(hud.game, host)
  stock.screen(parts())
  expect(host.listeners.size).toBe(0)

  // One that asks puts one on each icon and its pips, and a click, which
  // reaches both, is one press of the slot's node.
  stock.screen(
    parts(),
    readScreenHud(screen({ id: '', abilityBarPresses: true })).abilityBarMods,
  )
  expect(host.listeners.size).toBe(8)
  host.click(bar.icons[1]!)
  host.click(bar.pips[1]!)
  expect(host.pressed).toEqual(['arena ability:1'])
  host.time += SAME_CLICK_SECONDS
  host.click(bar.pips[3]!)
  host.click(bar.pips[1]!)
  expect(host.pressed).toEqual([
    'arena ability:1',
    'arena ability:3',
    'arena ability:1',
  ])

  // The ticks keep the handlers, adding none twice, and put one on an icon
  // the game rebuilt.
  host.time += WALK_SECONDS
  runScheduled()
  expect(host.listeners.get(bar.icons[0]!)?.length).toBe(1)
  bar.icons[0]!.DeleteAsync(0)
  const rebuilt = hud.add(bar.signature, 'slot_signature_1')
  runScheduled()
  host.time += 1
  host.click(rebuilt)
  expect(host.pressed[host.pressed.length - 1]).toBe('arena ability:0')

  // A leave, the hideout, an ended relay and a lapsed lease each stop the
  // presses.
  const sent = () => host.pressed.length
  let before = sent()
  stock.leave()
  host.time += 1
  host.click(bar.icons[2]!)
  expect(sent()).toBe(before)
  stock.screen(parts(), ['arena'])
  hud.game.classes.push(CONNECTED_TO_HIDEOUT)
  host.click(bar.icons[2]!)
  expect(sent()).toBe(before)
  hud.game.classes.length = 0
  host.click(bar.icons[2]!)
  expect(sent()).toBe(++before)
  host.time += LEASE_SECONDS
  host.click(bar.icons[3]!)
  expect(sent()).toBe(before)
  stock.screen(null)
  host.time += 1
  host.click(bar.icons[3]!)
  expect(sent()).toBe(before)

  // With no claim and no bar asked, the ticks stop.
  runScheduled()
  runScheduled()
  expect(scheduled.size).toBe(0)
})

test('a handler an earlier script left on the bar sends nothing', () => {
  // The first guard's handlers stay on the bar after its script ends.
  const hud = gameHud()
  const bar = abilityBar(hud)
  const host = clock()
  const dead = new StockGuard(hud.game, host)
  dead.screen(parts(), ['arena'])
  const token = hud.game.GetAttributeString(BAR_GATE, '')
  expect(token).not.toBe('')

  // A guard that starts again takes the gate, and while it asks for nothing
  // the dead handler, whose guard still counts itself allowed, sends nothing.
  scheduled.clear()
  host.time += 0.01
  const live = new StockGuard(hud.game, host)
  expect(hud.game.GetAttributeString(BAR_GATE, '')).not.toBe(token)
  host.click(bar.icons[0]!)
  expect(host.pressed).toEqual([])

  // Once it asks, a click is one press, from its own handler.
  live.screen(parts(), ['arena'])
  expect(host.listeners.get(bar.icons[0]!)?.length).toBe(2)
  host.click(bar.icons[0]!)
  expect(host.pressed).toEqual(['arena ability:0'])
})

/**
 * abilityIcon lays one game ability icon under parent, as hud_ability_icon
 * does: the frame and ring, the picture, the cooldown shade and the
 * read-only pips.
 */
function abilityIcon(parent: FakePanel, id: string) {
  const add = (under: FakePanel, name: string, ...classes: string[]) => {
    const panel = new FakePanel('Panel', name)
    panel.parent = under
    under.children.push(panel)
    panel.classes = classes
    return panel
  }
  const icon = add(parent, id, 'ability_container')
  const button = add(icon, 'button_container')
  const frame = add(button, '', 'ability_bg')
  const ring = add(button, '', 'ability_ring')
  const images = add(button, '', 'image_container')
  const own = add(images, 'ability_image', 'ability_image')
  const shade = add(images, 'cooldown_mask')
  const readOnly = add(icon, 'ReadOnlyPipsContainer')
  const pips = [3, 2, 1].map((n) => add(readOnly, `Pip${n}`)).reverse()
  return { icon, frame, ring, own, shade, readOnly, pips }
}

/**
 * tabRows lays Tab's rows under the top bar: Ada's, a bot's showing its
 * hero, and Cy's, each with four ability icons.
 */
function tabRows(hud: ReturnType<typeof gameHud>) {
  const team = new FakePanel('CitadelHudTopBarTeam', '')
  team.parent = hud.scores
  hud.scores.children.push(team)
  const row = (name: string, hero: string) => {
    const panel = new FakePanel('CitadelHudTopBarPlayer', '')
    panel.parent = team
    team.children.push(panel)
    panel.dialog.hero_name = hero
    if (name !== '') panel.dialog.player_name = name
    const box = hud.add(panel, 'PlayerAbilitiesContainer')
    return [1, 2, 3, 4].map((n) => abilityIcon(box, `AbilityButton${n}`))
  }
  return {
    ada: row('Ada', 'Abrams'),
    bot: row('', 'Bebop'),
    cy: row('Cy', 'Abrams'),
  }
}

/** displayed is a screen whose root shows rows. */
function displayed(...rows: JsonObject[]) {
  return readScreenHud(screen({ id: '', abilityDisplay: rows })).abilityRows
}

test("dresses Tab's rows as the display names them, and gives them back", () => {
  // Ada's row matches by name and the bot's by hero; Cy, whose hero is
  // Abrams too, is named in no row and keeps the game's icons.
  const hud = gameHud()
  const tab = tabRows(hud)
  const host = clock()
  const stock = new StockGuard(hud.game, host)
  const rows = displayed(
    {
      player: 2,
      name: 'Ada',
      hero: 'hero_atlas',
      abilities: [
        { ability: 11, image: 'file://{images}/a.png', upgrades: 0b101 },
      ],
    },
    {
      player: 3,
      name: 'BotPlayer',
      hero: 'hero_bebop',
      abilities: [{ ability: 22 }],
    },
  )
  stock.screen(parts(), [], rows)

  // Ada's first icon shows the named picture over the game's, the ring of
  // its upgrades and its first and third read-only pips lit.
  const ada = tab.ada[0]!
  const picture = ada.icon.FindChildTraverse(DISPLAY_IMAGE)!
  expect(picture.image).toBe('file://{images}/a.png')
  expect(picture.GetParent()).toBe(ada.own.GetParent())
  expect(ada.own.style.opacity).toBe('0')
  expect(ada.ring.style.visibility).toBe('visible')
  expect(ada.pips.map((pip) => pip.style.backgroundColor)).toEqual([
    'black',
    '#69e799',
    'black',
  ])

  // The bot's icon keeps the game's picture, since none is named, but its
  // hover opens the game's window for the named ability as slot 3 holds it.
  const bot = tab.bot[0]!
  expect(bot.own.style.opacity ?? null).toBeNull()
  expect(bot.ring.style.visibility).toBe('collapse')
  const cover = bot.icon.FindChildTraverse(DISPLAY_COVER)!
  expect(cover.GetParent()).toBe(bot.icon)
  cover.events.get('onmouseover')!()
  expect(host.events).toEqual([
    ['CitadelShowAbilityDetailsTooltip', bot.icon, 22, 3],
  ])
  cover.events.get('onmouseout')!()
  expect(host.events[host.events.length - 1]).toEqual([
    'CitadelHideAbilityDetailsTooltip',
    bot.icon,
  ])

  // Slots no ability is named for, and Cy's row, are left to the game.
  for (const icon of [tab.ada[1]!, tab.bot[3]!, ...tab.cy]) {
    expect(icon.icon.FindChildTraverse(DISPLAY_COVER)).toBeNull()
    expect(icon.icon.attributes.get(DRAWN_MARK) ?? '').toBe('')
  }

  // A row that drops an ability gives that icon back.
  stock.screen(
    parts(),
    [],
    displayed({ player: 2, name: 'Ada', abilities: [] }),
  )
  expect(ada.icon.FindChildTraverse(DISPLAY_IMAGE)).toBeNull()
  expect(ada.own.style.opacity).toBeNull()
  expect(ada.ring.style.visibility).toBeNull()
  expect(ada.pips.map((pip) => pip.style.backgroundColor)).toEqual([
    null,
    null,
    null,
  ])

  // A leave gives back every icon, and a hover left on a cover does nothing.
  stock.screen(parts(), [], rows)
  const left = tab.bot[0]!.icon.FindChildTraverse(DISPLAY_COVER)!
  stock.leave()
  for (const icon of [...tab.ada, ...tab.bot]) {
    expect(icon.icon.FindChildTraverse(DISPLAY_IMAGE)).toBeNull()
    expect(icon.icon.FindChildTraverse(DISPLAY_COVER)).toBeNull()
    expect(icon.own.style.opacity ?? null).toBeNull()
    expect(icon.ring.style.visibility ?? null).toBeNull()
  }
  host.events.length = 0
  left.events.get('onmouseover')!()
  expect(host.events).toEqual([])

  // With nothing drawn and nothing hidden, the ticks stop.
  runScheduled()
  runScheduled()
  expect(scheduled.size).toBe(0)
})

test("dresses a Tab icon whose picture the game builds late, and silences the icon's hover", () => {
  // Ada's first icon has no picture of its own yet when the display first
  // draws it.
  const hud = gameHud()
  const tab = tabRows(hud)
  const ada = tab.ada[0]!
  const images = ada.own.parent!
  images.children = images.children.filter((child) => child !== ada.own)
  const host = clock()
  const stock = new StockGuard(hud.game, host)
  const rows = displayed({
    player: 2,
    name: 'Ada',
    abilities: [{ ability: 11, image: 'file://{images}/a.png' }],
  })
  stock.screen(parts(), [], rows)
  expect(ada.icon.FindChildTraverse(DISPLAY_IMAGE)).toBeNull()

  // Once the game builds it, the next draw lays the named picture beside it,
  // well within the time a look is kept.
  images.children.push(ada.own)
  host.time += 0.01
  stock.screen(parts(), [], rows)
  const picture = ada.icon.FindChildTraverse(DISPLAY_IMAGE)!
  expect(picture.image).toBe('file://{images}/a.png')
  expect(picture.GetParent()).toBe(images)
  expect(ada.own.style.opacity).toBe('0')

  // While dressed, the icon's own hover opens nothing, leaving the cover's
  // window alone; a leave gives the icon's hover back to the game.
  ada.icon.events.get('onmouseover')!()
  expect(host.events).toEqual([])
  stock.leave()
  expect(ada.icon.events.has('onmouseover')).toBe(false)
})

test('a guard that starts again undresses what an earlier one drew', () => {
  // The first guard's dressing stays on Tab and the bar after its script ends.
  const hud = gameHud()
  const tab = tabRows(hud)
  const bar = barIcons(hud)
  const host = clock()
  new StockGuard(hud.game, host).screen(
    parts(),
    [],
    displayed({
      player: 2,
      name: 'Ada',
      own: true,
      abilities: [
        { ability: 11, image: 'file://{images}/a.png', upgrades: 0b11 },
      ],
    }),
  )
  const cover = tab.ada[0]!.icon.FindChildTraverse(DISPLAY_COVER)!
  expect(bar[0]!.frame.style.backgroundImage).not.toBeNull()
  scheduled.clear()

  // The next guard gives it all back before any screen, and the old cover's
  // hover, were it still reached, opens nothing.
  host.time += 0.01
  new StockGuard(hud.game, host)
  expect(tab.ada[0]!.icon.FindChildTraverse(DISPLAY_IMAGE)).toBeNull()
  expect(tab.ada[0]!.own.style.opacity).toBeNull()
  expect(bar[0]!.frame.style.backgroundImage).toBeNull()
  expect(bar[0]!.ring.style.visibility).toBeNull()
  cover.events.get('onmouseover')!()
  expect(host.events).toEqual([])
})

/**
 * barIcons lays the ability bar's four icons under hud, as the game's
 * hud_signature does, each with its upgrade pips: inside the icon, or apart,
 * the four rows together in one panel of their own.
 */
function barIcons(hud: ReturnType<typeof gameHud>, apart = false) {
  const signature = hud.add(hud.abilities, 'hud_signature')
  const icons = [1, 2, 3, 4].map((n) =>
    abilityIcon(signature, `slot_signature_${n}`),
  )
  const rows = apart ? hud.add(signature, 'pip_rows') : null
  return icons.map((icon) => {
    const pips = new FakePanel('CitadelHudAbilityUpgradePips', '')
    const holder = rows ?? icon.icon
    pips.parent = holder
    holder.children.push(pips)
    const part = (under: FakePanel, id: string, ...classes: string[]) => {
      const panel = hud.add(under, id, ...classes)
      return panel
    }
    const train = part(pips, 'TrainButton')
    const row = part(pips, 'AbilityUpgradePips')
    const unlocks = [1, 2, 3].map((tier) => {
      const unlock = part(row, `AbilityUnlock${tier}`)
      return {
        unlock,
        flash: part(unlock, '', 'upgradeReadyFlash'),
        pip: part(unlock, '', 'abilityLevelPip'),
        cost: part(unlock, '', 'abilityUpgradeCostLabel'),
      }
    })
    return { ...icon, pips, train, row, unlocks }
  })
}

test("draws the viewer's own row on the ability bar, and gives it back", () => {
  // The viewer's row draws the bar by slot; another player's draws nothing.
  const hud = gameHud()
  const bar = barIcons(hud)
  const host = clock()
  const stock = new StockGuard(hud.game, host)
  stock.screen(
    parts(),
    [],
    displayed(
      { player: 3, name: 'Bo', abilities: [{ ability: 9, upgrades: 0b1111 }] },
      {
        player: 2,
        name: 'Ada',
        own: true,
        abilities: [
          { ability: 11, upgrades: 0b1011 },
          { ability: 12, upgrades: 0b1 },
        ],
      },
    ),
  )

  // Two upgrades draw the second tier's frame, ring and shade.
  const first = bar[0]!
  expect(first.frame.style.backgroundImage).toBe(
    'url("s2r://panorama/images/hud/core/ability_frame_passive_2_psd.vtex")',
  )
  expect(first.ring.style.visibility).toBe('visible')
  expect(first.shade.style.opacityMask).toBe(
    'url("s2r://panorama/images/hud/core/ability_frame_2.vsvg")',
  )

  // The pips show flat, lit by upgrade, without the cost or train button.
  expect(first.train.style.visibility).toBe('collapse')
  expect(first.row.style.visibility).toBe('visible')
  expect(first.unlocks.map(({ pip }) => pip.style.backgroundColor)).toEqual([
    '#69e799',
    'black',
    '#69e799',
  ])
  expect(first.unlocks[0]!.cost.style.visibility).toBe('collapse')
  expect(first.unlocks[0]!.flash.style.opacity).toBe('0')
  expect(first.unlocks[0]!.pip.style.height).toBe('6px')

  // An unlocked ability without upgrades has the plain frame and no ring;
  // a slot with no ability is the game's.
  expect(bar[1]!.frame.style.backgroundImage).toBe(
    'url("s2r://panorama/images/hud/core/ability_frame_passive_0_psd.vtex")',
  )
  expect(bar[1]!.ring.style.visibility).toBe('collapse')
  expect(bar[2]!.frame.style.backgroundImage ?? null).toBeNull()
  expect(bar[2]!.train.style.visibility ?? null).toBeNull()

  // Pips the game builds again are drawn at the next look.
  const rebuilt = new FakePanel('CitadelHudAbilityUpgradePips', '')
  first.icon.children.splice(first.icon.children.indexOf(first.pips), 1)
  first.pips.valid = false
  rebuilt.parent = first.icon
  first.icon.children.push(rebuilt)
  const train = hud.add(rebuilt, 'TrainButton')
  runScheduled()
  expect(train.style.visibility).toBe('collapse')

  // A relay that ended gives back every style, on the rebuilt pips too.
  stock.screen(null)
  expect(train.style.visibility).toBeNull()
  for (const slot of bar.slice(1)) {
    expect(slot.frame.style.backgroundImage ?? null).toBeNull()
    expect(slot.ring.style.visibility ?? null).toBeNull()
    expect(slot.shade.style.opacityMask ?? null).toBeNull()
    expect(slot.train.style.visibility ?? null).toBeNull()
    expect(slot.row.style.visibility ?? null).toBeNull()
    for (const { pip, cost, flash } of slot.unlocks) {
      expect(pip.style.backgroundColor ?? null).toBeNull()
      expect(pip.style.height ?? null).toBeNull()
      expect(cost.style.visibility ?? null).toBeNull()
      expect(flash.style.opacity ?? null).toBeNull()
    }
    expect(slot.icon.attributes.get(DRAWN_MARK) ?? '').toBe('')
  }
})

test('finds pips the game makes apart from the icons by where they sit', () => {
  // The four rows sit together, apart from the icons; each slot's row is
  // drawn and listened on as the one inside its icon would be.
  const hud = gameHud()
  const bar = barIcons(hud, true)
  const host = clock()
  const stock = new StockGuard(hud.game, host)
  stock.screen(
    parts(),
    readScreenHud(screen({ id: '', abilityBarPresses: true })).abilityBarMods,
    displayed({
      player: 2,
      name: 'Ada',
      own: true,
      abilities: [{}, { ability: 12, upgrades: 0b11 }],
    }),
  )
  expect(bar[1]!.train.style.visibility).toBe('collapse')
  expect(bar[1]!.unlocks.map(({ pip }) => pip.style.backgroundColor)).toEqual([
    '#69e799',
    'black',
    'black',
  ])
  expect(bar[0]!.train.style.visibility ?? null).toBeNull()
  host.click(bar[3]!.pips)
  expect(host.pressed).toEqual(['arena ability:3'])
})
