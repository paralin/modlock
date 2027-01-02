// Stock-HUD tweaks: minimap markers, top-bar >6-player layout, portraits and
// badges, unsecured-souls readout, and custom item slots and tooltips.

import type { JsonObject } from '@aptre/protobuf-es-lite'
import { beforeEach, expect, test } from 'bun:test'

import {
  CONNECTED_TO_HIDEOUT,
  ITEM_IMAGE_ID,
  ITEM_NAME_ID,
  MINIMAP_MARKER_MARK,
  PORTRAIT_BADGE_ID,
  PORTRAIT_IMAGE_ID,
  SOULS_LABEL_ID,
  SOULS_MARK,
  StockGuard,
  TOOLTIP_DESC_ID,
  TOOLTIP_IMAGE_ID,
  TOOLTIP_NAME_ID,
  TOPBAR_LAYOUT_MARK,
} from '../src/guard.js'
import { readScreenHud } from '../src/hud.js'
import { clock, gameHud, parts } from './fake/hud.js'
import { FakePanel } from './fake/panel.js'
import {
  installPanorama,
  runScheduled,
  scheduled,
  screen,
} from './fake/panorama.js'

beforeEach(installPanorama)

/** tweaksFrom builds a screen with root fields and reads its HudTweaksState. */
function tweaksFrom(
  root: JsonObject,
  addon = 'puppeteers-1',
): ReturnType<typeof readScreenHud>['tweaks'] {
  const s = screen({ id: '', ...root })
  if (s.trees?.[0]) s.trees[0].addon = addon
  return readScreenHud(s).tweaks
}

test('places, moves, recolors, flips and restores custom minimap markers', () => {
  // Mount #hud_minimap under #minimap_persp, as hud.xml does.
  const hud = gameHud()
  const minimap = new FakePanel('HudMinimap', 'hud_minimap')
  minimap.parent = hud.minimap
  hud.minimap.children.push(minimap)
  const host = clock()
  const stock = new StockGuard(hud.game, host)

  // Draw one icon marker with {addon} and one solid colored dot.
  stock.screen(
    parts(),
    [],
    [],
    tweaksFrom({
      minimapMarkers: [
        {
          id: 'target',
          x: 0,
          y: 0,
          image: 'file://{images}/{addon}/ping.png',
          color: 0xff4400ff,
          size: 32,
          zIndex: 40,
        },
        {
          id: 'dot',
          x: 10752,
          y: -10752,
          color: 0x00ff88ff,
        },
      ],
    }),
  )
  const markers = minimap.children.filter(
    (c) => c.GetAttributeString(MINIMAP_MARKER_MARK, '') !== '',
  )
  expect(markers.length).toBe(2)
  const target = markers[0]!
  expect(target.style.x).toBe('50.000%')
  expect(target.style.y).toBe('50.000%')
  expect(target.style.width).toBe('32px')
  expect(target.style.marginLeft).toBe('-16.0px')
  expect(target.style.zIndex).toBe('40')
  const img = target.FindChild('ModlockMarkerImage')
  expect(img?.image).toBe('file://{images}/puppeteers-1/ping.png')
  expect(img?.style.washColor).toBe('rgba(255, 68, 0, 1.000)')

  const dot = markers[1]!
  expect(dot.style.x).toBe('100.000%')
  expect(dot.style.y).toBe('100.000%')
  expect(dot.style.borderRadius).toBe('50%')
  expect(dot.style.backgroundColor).toBe('rgba(0, 255, 136, 1.000)')

  // Flipping the minimap for Sapphire keeps custom icons upright in place.
  minimap.classes.push('invert_map')
  stock.screen(
    parts(),
    [],
    [],
    tweaksFrom({
      minimapMarkers: [
        {
          id: 'target',
          x: -5376,
          y: 5376,
          image: 'file://{images}/{addon}/ping.png',
          color: 0x2288ffff,
          size: 28,
        },
      ],
    }),
  )
  expect(minimap.children.length).toBe(1)
  expect(minimap.children[0]).toBe(target)
  expect(target.style.x).toBe('25.000%')
  expect(target.style.y).toBe('25.000%')
  expect(target.style.transform).toBe('scaleX(-1) scaleY(-1)')
  expect(img?.style.washColor).toBe('rgba(34, 136, 255, 1.000)')

  // Leaving removes all markers and stops ticking.
  stock.leave()
  expect(minimap.children.length).toBe(0)
  runScheduled()
  expect(scheduled.size).toBe(0)
})

test('widens the top bar for 7 players per team and draws portraits and badges', () => {
  // Build a 7v7 top bar under #TopBar -> #TeamsContainer.
  const hud = gameHud()
  const topBar = hud.game.FindChildTraverse('TopBar')!
  const container = hud.add(topBar, 'TeamsContainer')
  const makeTeam = (id: string, names: string[]) => {
    const team = new FakePanel('CitadelHudTopBarTeam', id)
    team.parent = container
    container.children.push(team)
    const players = hud.add(team, 'PlayersContainer')
    return names.map((name) => {
      const row = new FakePanel('CitadelHudTopBarPlayer', '')
      row.parent = players
      players.children.push(row)
      row.dialog.player_name = name
      row.dialog.hero_name = 'Abrams'
      const area = hud.add(row, 'HeroImageArea')
      const iconBox = hud.add(area, '', 'HeroIconContainer')
      const badge = hud.add(iconBox, 'HeroBadge')
      return { row, area, iconBox, badge }
    })
  }
  const team1 = makeTeam('TeamFriendly', [
    'P1',
    'P2',
    'P3',
    'P4',
    'P5',
    'P6',
    'Admin',
  ])
  makeTeam('TeamEnemy', ['E1', 'E2', 'E3', 'E4', 'E5', 'E6', 'E7'])

  // Starting a screen widens the top bar automatically and applies portrait + badge.
  const host = clock()
  const stock = new StockGuard(hud.game, host)
  stock.screen(
    parts(),
    [],
    [],
    tweaksFrom({
      topBarDisplay: [
        {
          player: 6,
          name: 'Admin',
          portrait: 'file://{images}/{addon}/admin.png',
        },
        {
          player: 0,
          name: 'P1',
          badge: {
            image: 'file://{images}/{addon}/hunted.png',
            color: 0xff3322ff,
            text: '1.2k',
            size: 18,
          },
          badges: [
            {
              color: 0xffd24aff,
              text: 'HUNTED',
              size: 18,
            },
          ],
        },
      ],
    }),
  )
  expect(container.style.width).toBe('1436px')
  expect(container.GetAttributeString(TOPBAR_LAYOUT_MARK, '')).toBe('1436px')
  const firstTeam = container.children[0]!
  expect(firstTeam.style.width).toBe('616px')

  const admin = team1[6]!
  expect(admin.badge.style.opacity).toBe('0')
  expect(admin.row.FindChildTraverse(PORTRAIT_IMAGE_ID)?.image).toBe(
    'file://{images}/puppeteers-1/admin.png',
  )

  const hunted = team1[0]!
  const badgePanel = hunted.row.FindChildTraverse(PORTRAIT_BADGE_ID)
  expect(badgePanel).not.toBeNull()
  const firstBadge = badgePanel?.FindChild(`${PORTRAIT_BADGE_ID}_0`)
  const secondBadge = badgePanel?.FindChild(`${PORTRAIT_BADGE_ID}_1`)
  expect(firstBadge?.FindChild('ModlockBadgeImage')?.image).toBe(
    'file://{images}/puppeteers-1/hunted.png',
  )
  expect(firstBadge?.FindChild('ModlockBadgeText')?.text).toBe('1.2k')
  expect(secondBadge?.FindChild('ModlockBadgeText')?.text).toBe('HUNTED')

  // Entering the hideout restores stock widths, portraits, and removes badges.
  hud.game.classes.push(CONNECTED_TO_HIDEOUT)
  runScheduled()
  expect(container.style.width).toBeNull()
  expect(firstTeam.style.width).toBeNull()
  expect(admin.badge.style.opacity).toBeNull()
  expect(admin.row.FindChildTraverse(PORTRAIT_IMAGE_ID)).toBeNull()
  expect(hunted.row.FindChildTraverse(PORTRAIT_BADGE_ID)).toBeNull()
})

test('overrides unsecured souls readout and restores stock visibility', () => {
  // Build #gold_and_ap_container -> .hudDeathGoldContainer -> #hudDeathGoldLabel.
  const hud = gameHud()
  const deathRow = hud.add(hud.souls, '', 'hudDeathGoldContainer')
  deathRow.sheet = false
  const stockLabel = hud.add(
    deathRow,
    'hudDeathGoldLabel',
    'death_penalty_gold',
  )
  const host = clock()
  const stock = new StockGuard(hud.game, host)

  // Setting a positive count reveals the row with a sibling label and hides stock label.
  stock.screen(parts(), [], [], tweaksFrom({ unsecuredSouls: 850 }))
  expect(deathRow.visible).toBe(true)
  expect(stockLabel.style.visibility).toBe('collapse')
  const custom = deathRow.FindChild(SOULS_LABEL_ID)
  expect(custom?.text).toBe('850')
  expect(deathRow.GetAttributeString(SOULS_MARK, '')).toBe('850')

  // Opening the shop suppresses the override so it does not overlap the shop UI.
  hud.souls.classes.push('gShopOpen')
  runScheduled()
  expect(deathRow.style.visibility).toBe('collapse')
  hud.souls.classes.length = 0
  runScheduled()
  expect(deathRow.style.visibility).toBe('visible')

  // Setting 0 hides the row; clearing restores stock sheet control.
  stock.screen(parts(), [], [], tweaksFrom({ unsecuredSouls: 0 }))
  expect(deathRow.style.visibility).toBe('collapse')
  expect(deathRow.FindChild(SOULS_LABEL_ID)).toBeNull()
  stock.screen(parts())
  expect(deathRow.style.visibility).toBeNull()
  expect(stockLabel.style.visibility).toBeNull()
})

test('swaps custom item icons, active slot names, and tooltips and restores them', () => {
  // Build an inventory CitadelModIcon, a Christmas Broker slot, an
  // ActiveAbilitiesMenu slot, and a TooltipManager tooltip.
  const hud = gameHud()
  const invIcon = new FakePanel('CitadelModIcon', 'ModIcon0')
  invIcon.classes.push('magicCarpet')
  invIcon.parent = hud.items
  hud.items.children.push(invIcon)
  const modBg = hud.add(invIcon, 'mod_icon_background')
  const modOwnImg = hud.add(modBg, 'ModIconImage')

  const brokerPanel = hud.add(hud.items, 'ModPurchasedPanelChristmasBroker')
  const brokerIcons = hud.add(brokerPanel, 'ModIconsContainer')
  const brokerIcon = new FakePanel('CitadelModIcon', 'BrokerMod0')
  brokerIcon.classes.push('magicCarpet')
  brokerIcon.parent = brokerIcons
  brokerIcons.children.push(brokerIcon)
  const brokerBg = hud.add(brokerIcon, 'mod_icon_background')
  const brokerOwnImg = hud.add(brokerBg, 'ModIconImage')

  const activeMenu = hud.add(hud.abilities, 'ActiveAbilitiesMenu')
  const activeSlot = new FakePanel('DraggableAbilityIcon', 'slot_item_1')
  activeSlot.parent = activeMenu
  activeMenu.children.push(activeSlot)
  activeSlot.dialog.ability_name = 'Magic Carpet'
  const activeIconWrap = hud.add(activeSlot, 'iconContainer')
  const activeOwnImg = hud.add(activeIconWrap, 'ability_image', 'ability_image')
  const activeOwnName = hud.add(activeSlot, '', 'ability_name')

  const tooltipMgr = hud.add(hud.game, 'TooltipManager')
  const tip = new FakePanel('CitadelTooltipModDetails', '')
  tip.parent = tooltipMgr
  tooltipMgr.children.push(tip)
  tip.dialog.mod_name = 'Magic Carpet'
  const tipHeader = hud.add(tip, 'HeaderContents')
  const tipImage = hud.add(tipHeader, 'ModImage', 'mod_icon')
  const tipName = hud.add(tipHeader, 'ModName', 'ModName')
  const tipCost = hud.add(tipHeader, '', 'ModCostContainer')
  const tipBrokerTier = hud.add(tipHeader, '', 'ModBrokerTierLabel')
  const tipTier = hud.add(tip, 'TierContainer')
  const tipTierBonus = hud.add(tip, 'TierBonusContainer')
  const tipBrokerIcon = hud.add(tip, 'Xmas2026BrokerIcon')
  const tipAttr = hud.add(tip, '', 'AttributesContainer')
  const tipSections = hud.add(tipAttr, 'SectionsContainer')

  // Teach the fake localizer the base item's name.
  const host = clock()
  const baseLocalize = host.localize
  host.localize = (token, panel) =>
    token === '#upgrade_magic_carpet'
      ? 'Magic Carpet'
      : baseLocalize(token, panel)

  const stock = new StockGuard(hud.game, host)
  stock.screen(
    parts(),
    [],
    [],
    tweaksFrom({
      itemDisplay: [
        {
          item: 'upgrade_magic_carpet',
          cssClass: 'magicCarpet',
          image: 'file://{images}/{addon}/puppet_orb.png',
          name: 'Puppet Orb',
          description: 'Spend team souls to haunt a lane.',
          hideTier: true,
          hidePrice: true,
        },
      ],
    }),
  )

  expect(modOwnImg.style.opacity).toBe('0')
  expect(modBg.FindChild(ITEM_IMAGE_ID)?.image).toBe(
    'file://{images}/puppeteers-1/puppet_orb.png',
  )
  expect(brokerOwnImg.style.opacity).toBe('0')
  expect(brokerBg.FindChild(ITEM_IMAGE_ID)?.image).toBe(
    'file://{images}/puppeteers-1/puppet_orb.png',
  )
  expect(activeOwnImg.style.opacity).toBe('0')
  expect(activeSlot.FindChildTraverse(ITEM_IMAGE_ID)?.image).toBe(
    'file://{images}/puppeteers-1/puppet_orb.png',
  )
  expect(activeOwnName.style.visibility).toBe('collapse')
  expect(activeSlot.FindChildTraverse(ITEM_NAME_ID)?.text).toBe('Puppet Orb')

  expect(tipImage.style.opacity).toBe('0')
  expect(tip.FindChildTraverse(TOOLTIP_IMAGE_ID)?.image).toBe(
    'file://{images}/puppeteers-1/puppet_orb.png',
  )
  expect(tipName.style.visibility).toBe('collapse')
  expect(tip.FindChildTraverse(TOOLTIP_NAME_ID)?.text).toBe('Puppet Orb')
  expect(tipCost.style.visibility).toBe('collapse')
  expect(tipBrokerTier.style.visibility).toBe('collapse')
  expect(tipTier.style.visibility).toBe('collapse')
  expect(tipTierBonus.style.visibility).toBe('collapse')
  expect(tipBrokerIcon.style.visibility).toBe('collapse')
  expect(tipSections.style.visibility).toBe('collapse')
  expect(tip.FindChildTraverse(TOOLTIP_DESC_ID)?.text).toBe(
    'Spend team souls to haunt a lane.',
  )

  // Hovering a different item restores the tooltip immediately.
  tip.dialog.mod_name = 'Basic Magazine'
  runScheduled()
  expect(tipImage.style.opacity).toBeNull()
  expect(tipName.style.visibility).toBeNull()
  expect(tipCost.style.visibility).toBeNull()
  expect(tipBrokerTier.style.visibility).toBeNull()
  expect(tipTier.style.visibility).toBeNull()
  expect(tipTierBonus.style.visibility).toBeNull()
  expect(tipBrokerIcon.style.visibility).toBeNull()
  expect(tipSections.style.visibility).toBeNull()
  expect(tip.FindChildTraverse(TOOLTIP_NAME_ID)).toBeNull()

  // Leaving restores the inventory, broker and active slots too.
  stock.leave()
  expect(modOwnImg.style.opacity).toBeNull()
  expect(modBg.FindChild(ITEM_IMAGE_ID)).toBeNull()
  expect(brokerOwnImg.style.opacity).toBeNull()
  expect(brokerBg.FindChild(ITEM_IMAGE_ID)).toBeNull()
  expect(activeOwnImg.style.opacity).toBeNull()
  expect(activeOwnName.style.visibility).toBeNull()
})
