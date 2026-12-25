// Drawing: a tree's panels, their look and what the game shows over them.

import type { JsonObject } from '@aptre/protobuf-es-lite'
import { beforeEach, expect, setSystemTime, test } from 'bun:test'

import { Screen } from '../../src/wasm/ui/ui.pb.js'
import { CHAT_OPEN, Drawing } from '../src/draw.js'
import { FakePanel } from './fake/panel.js'
import {
  dispatched,
  installPanorama,
  runScheduled,
  scheduled,
  screen,
} from './fake/panorama.js'

beforeEach(installPanorama)

test('draws a tree, keeps panels that stay and reports presses', () => {
  // Draw onto a fake root panel and record each press.
  const root = new FakePanel('Panel', 'ModlockUi')
  const presses: string[] = []
  const drawing = new Drawing($, root, (mod, node) =>
    presses.push(`${mod}:${node}`),
  )

  // Draw a label and a button that holds a label.
  drawing.draw(
    screen(
      { id: '', children: ['a', 'b'] },
      {
        id: 'a',
        kind: 'KIND_LABEL',
        text: 'Round 1',
        style: { fontSize: 32, color: 0xff0000ff },
      },
      {
        id: 'b',
        kind: 'KIND_BUTTON',
        children: ['c'],
        style: { width: { percent: 150 }, margin: { top: 80 } },
      },
      { id: 'c', kind: 'KIND_LABEL', text: 'Ready' },
    ),
  )
  const tree = root.children[0]!
  const [label, button] = tree.children

  // The tree fills the root, and the label carries its text and style.
  expect(tree.style.width).toBe('100%')
  expect(label!.text).toBe('Round 1')
  expect(label!.style.fontSize).toBe('32px')
  expect(label!.style.color).toBe('rgba(255, 0, 0, 1.000)')
  expect(label!.hittest).toBe(false)

  // The button takes presses and caps its width at the tree's.
  expect(button!.paneltype).toBe('Button')
  expect(button!.hittest).toBe(true)
  expect(button!.style.width).toBe('100%')
  expect(button!.style.margin).toBe('80px 0px 0px 0px')
  expect(button!.children[0]!.text).toBe('Ready')

  // Pressing the button reports its mod and node.
  button!.events.get('onactivate')!()
  expect(presses).toEqual(['arena:b'])

  // Reordering keeps both panels; a dropped node's panel goes.
  drawing.draw(
    screen(
      { id: '', children: ['b', 'a'] },
      {
        id: 'a',
        kind: 'KIND_LABEL',
        text: 'Round 2',
        style: { fontSize: 40, color: 0xff0000ff },
      },
      {
        id: 'b',
        kind: 'KIND_BUTTON',
        style: { width: { percent: 50 }, margin: { top: 80 } },
      },
    ),
  )
  expect(tree.children).toEqual([button!, label!])
  expect(label!.text).toBe('Round 2')
  expect(label!.style.fontSize).toBe('40px')
  expect(button!.style.width).toBe('50%')
  expect(button!.children).toEqual([])

  // Panorama cannot unset some properties, so a node that drops one gets a
  // new panel.
  drawing.draw(
    screen(
      { id: '', children: ['a'] },
      { id: 'a', kind: 'KIND_LABEL', text: 'Round 3' },
    ),
  )
  expect(label!.valid).toBe(false)
  expect(tree.children.length).toBe(1)
  expect(tree.children[0]!.style).toEqual({})

  // A second mod's tree drawn in a region fills that box beside the first.
  drawing.draw(
    Screen.fromJson({
      trees: [
        { mod: 'arena', nodes: [{ id: '' }] },
        {
          mod: 'duel',
          nodes: [{ id: '' }],
          region: { left: 0.25, top: 0.5, width: 0.5, height: 0.25 },
        },
      ],
    }),
  )
  const placed = root.children[1]!
  expect(tree.style.x).toBeUndefined()
  expect(placed.style).toMatchObject({
    x: '25%',
    y: '50%',
    width: '50%',
    height: '25%',
  })

  // A fill takes the parent's flow only along it; across it, or in a parent
  // with no flow, it takes the whole parent, and a new flow redraws it.
  const filling = (flow: string) =>
    screen(
      { id: '', style: { flow }, children: ['f'] },
      {
        id: 'f',
        kind: 'KIND_PANEL',
        style: { width: { fill: 1 }, height: { fill: 1 } },
      },
    )
  drawing.draw(filling('FLOW_RIGHT'))
  const filled = root.children[0]!.children[0]!
  expect(filled.style.width).toBe('fill-parent-flow(1)')
  expect(filled.style.height).toBe('100%')

  // A column flips them.
  drawing.draw(filling('FLOW_DOWN'))
  expect(root.children[0]!.children[0]!.style.width).toBe('100%')
  expect(root.children[0]!.children[0]!.style.height).toBe(
    'fill-parent-flow(1)',
  )
  drawing.draw(filling('FLOW_NONE'))
  expect(root.children[0]!.children[0]!.style.width).toBe('100%')
  expect(root.children[0]!.children[0]!.style.height).toBe('100%')

  // A cycle draws each node once, and an empty screen removes the tree.
  drawing.draw(
    screen({ id: '', children: ['a'] }, { id: 'a', children: ['a', ''] }),
  )
  expect(tree.children.length).toBe(1)
  expect(tree.children[0]!.children).toEqual([])
  drawing.draw(null)
  expect(root.children).toEqual([])
})

test("draws the game's faces, styles, motion, hover and hero pictures", () => {
  // Draw a title in the heading face and a pill with an edge line.
  const root = new FakePanel('Panel', 'ModlockUi')
  const drawing = new Drawing($, root, () => {})
  drawing.draw(
    screen(
      { id: '', children: ['title', 'pill', 'bare'] },
      {
        id: 'title',
        kind: 'KIND_LABEL',
        text: 'Round 4',
        style: {
          face: 'FACE_BLOCK',
          uppercase: true,
          letterSpacing: 1,
          shadow: true,
        },
      },
      {
        id: 'pill',
        style: { borderWidth: 2, borderColor: 0xffefd71a },
      },
      { id: 'bare', style: { borderWidth: 2, face: 'FACE_DEFAULT' } },
    ),
  )
  const [title, pill, bare] = root.children[0]!.children

  // The title takes VALVEPulp in capitals over a drop shadow.
  expect(title!.style.fontFamily).toBe('VALVEPulp, "Noto Sans", sans-serif')
  expect(title!.style.textTransform).toBe('uppercase')
  expect(title!.style.letterSpacing).toBe('1px')
  expect(title!.style.textShadow).toBe('0px 1px 3px 1 #000000d0')

  // A border needs both its width and its color; the default face sets none.
  expect(pill!.style.border).toBe('2px solid rgba(255, 239, 215, 0.102)')
  expect(bare!.style).toEqual({})

  // Draw a button that answers the pointer, a hero's card, a wrapping
  // gradient row that scrolls, and a line of set text.
  const presses: string[] = []
  const live = new Drawing($, root, (mod, node) =>
    presses.push(`${mod}:${node}`),
  )
  const go = (extra: JsonObject = {}): JsonObject => ({
    id: 'go',
    kind: 'KIND_BUTTON',
    style: {
      background: 0x151611ff,
      transform: { scaleX: 1 },
      transition: { seconds: 0.15 },
    },
    hover: { background: 0x2b2a24ff, transform: { scaleX: 1.05 } },
    sound: 'UI.MainMenu.Activate',
    hoverSound: 'UI.MainMenu.Hover',
    tooltip: 'Start the round',
    ...extra,
  })
  const rest: JsonObject[] = [
    {
      id: 'hero',
      kind: 'KIND_HERO_IMAGE',
      hero: 15,
      heroLook: 'HERO_LOOK_CARD',
      scaling: 'SCALING_COVER',
    },
    {
      id: 'row',
      style: {
        flow: 'FLOW_RIGHT_WRAP',
        overflowY: 'OVERFLOW_SCROLL',
        x: { pixels: 12 },
        gradient: {
          shape: 'GRADIENT_SHAPE_RIGHT',
          stops: [
            { at: 0, color: 0x000000ff },
            { at: 1, color: 0xffffffff },
          ],
        },
        boxShadow: { y: 2, blur: 8, color: 0x00000080 },
        tint: 0xff0000ff,
        blur: 4,
      },
    },
    {
      id: 'line',
      kind: 'KIND_LABEL',
      text: 'Was 300',
      style: {
        weight: 'WEIGHT_SEMI_BOLD',
        italic: true,
        noWrap: true,
        textOverflow: 'TEXT_OVERFLOW_ELLIPSIS',
        decoration: 'DECORATION_STRIKE',
      },
    },
  ]
  const tree = (...nodes: JsonObject[]) =>
    screen({ id: '', children: ['go', 'hero', 'row', 'line'] }, ...nodes)
  live.draw(tree(go(), ...rest))
  const shown = () => root.children[root.children.length - 1]!.children
  const [button, hero, row, line] = shown()

  // The button animates the fill and transform both of its styles write. Its
  // own zero border keeps the HUD sheet's hover border, which would widen it,
  // off the panel.
  expect(button!.hittest).toBe(true)
  expect(button!.style).toMatchObject({
    border: '0px none',
    backgroundColor: 'rgba(21, 22, 17, 1.000)',
    transform:
      'translate3d( 0px, 0px, 0px ) scale3d( 1, 1, 1 ) rotateZ( 0deg )',
    transitionProperty: 'background-color, border, transform',
    transitionDuration: '0.15s',
    transitionTimingFunction: 'ease-out',
  })

  // The pointer lights the button, ticks and shows the tooltip.
  dispatched.length = 0
  button!.events.get('onmouseover')!()
  expect(button!.style.backgroundColor).toBe('rgba(43, 42, 36, 1.000)')
  expect(button!.style.transform).toContain('scale3d( 1.05, 1.05, 1 )')

  // Leaving returns its style and hides the tooltip; a press plays its sound.
  button!.events.get('onmouseout')!()
  expect(button!.style.backgroundColor).toBe('rgba(21, 22, 17, 1.000)')
  button!.events.get('onactivate')!()
  expect(dispatched).toEqual([
    ['sound', 'UI.MainMenu.Hover'],
    ['UIShowTextTooltip', button, 'Start the round'],
    ['UIHideTextTooltip', button],
    ['sound', 'UI.MainMenu.Activate'],
  ] as unknown as string[][])
  expect(presses).toEqual(['arena:go'])

  // An item shows the shop's own card for it in place of the tooltip.
  live.draw(tree(go({ item: 630839635 }), ...rest))
  dispatched.length = 0
  button!.events.get('onmouseover')!()
  button!.events.get('onmouseout')!()
  expect(dispatched).toEqual([
    ['sound', 'UI.MainMenu.Hover'],
    ['CitadelShowModHoverTooltip', button, 630839635, 0],
    ['CitadelHideModHoverTooltip', button],
  ] as unknown as string[][])

  // Disabling the button and dropping its fill keep its panel, so the change
  // animates: the fill rests at none and presses stop.
  live.draw(
    tree(
      go({ disabled: true, style: { transition: { seconds: 0.15 } } }),
      ...rest,
    ),
  )
  expect(shown()[0]).toBe(button)
  expect(button!.enabled).toBe(false)
  expect(button!.style.backgroundColor).toBe('none')
  button!.events.get('onactivate')!()
  expect(presses).toEqual(['arena:go'])

  // A new button that sets no fill rests at none, not the HUD sheet's grey
  // Button fill, both before the pointer first crosses it and after.
  live.draw(
    screen(
      { id: '', children: ['plain'] },
      { id: 'plain', kind: 'KIND_BUTTON', hover: { background: 0x2b2a24ff } },
    ),
  )
  const [plain] = shown()
  expect(plain!.style.backgroundColor).toBe('none')
  plain!.events.get('onmouseover')!()
  expect(plain!.style.backgroundColor).toBe('rgba(43, 42, 36, 1.000)')
  plain!.events.get('onmouseout')!()
  expect(plain!.style.backgroundColor).toBe('none')
  live.draw(tree(go(), ...rest))

  // The hero image is made with its hero, picture and scaling.
  expect(hero!.paneltype).toBe('CitadelHeroImage')
  expect(hero!.properties).toEqual({
    heroid: '15',
    heroimagestyle: 'hero_card',
    scaling: 'stretch-to-cover-preserve-aspect',
  })

  // The row wraps, scrolls down, sits at its offset and paints its gradient,
  // shadow, tint and blur.
  expect(row!.hittest).toBe(true)
  expect(row!.style).toMatchObject({
    flowChildren: 'right-wrap',
    overflow: 'squish scroll',
    x: '12px',
    backgroundColor:
      'gradient( linear, 0% 0%, 100% 0%, color-stop( 0, rgba(0, 0, 0, 1.000) ), color-stop( 1, rgba(255, 255, 255, 1.000) ) )',
    boxShadow: 'rgba(0, 0, 0, 0.502) 0px 2px 8px 0px',
    washColor: 'rgba(255, 0, 0, 1.000)',
    blur: 'gaussian(4px)',
  })

  // The line sets its weight, slant, wrap, overflow and strike.
  expect(line!.style).toMatchObject({
    fontWeight: 'semi-bold',
    fontStyle: 'italic',
    whiteSpace: 'nowrap',
    textOverflow: 'ellipsis',
    textDecoration: 'line-through',
  })

  // Replacing a lifetime dismisses a child tooltip before dropping its root.
  live.draw(tree(go(), ...rest))
  const hovered = shown()[0]!
  hovered.events.get('onmouseover')!()
  const restarted = tree(go(), ...rest)
  restarted.trees![0]!.generation = 2n
  dispatched.length = 0
  live.draw(restarted)
  expect(dispatched).toEqual([
    ['UIHideTextTooltip', hovered],
  ] as unknown as string[][])

  // Removing the whole mod dismisses the replacement's tooltip too.
  const replacement = shown()[0]!
  replacement.events.get('onmouseover')!()
  dispatched.length = 0
  live.draw(null)
  expect(dispatched).toEqual([
    ['UIHideTextTooltip', replacement],
  ] as unknown as string[][])
})

test("opens the game's ability window over a node and closes it", () => {
  // A plain panel with an ability takes the pointer, and its window wins over
  // its tooltip and its item's card, with the numbers of the slot's hero.
  const root = new FakePanel('Panel', 'ModlockUi')
  const drawing = new Drawing($, root, () => {})
  const cell = (extra: JsonObject = {}): JsonObject => ({
    id: 'cell',
    tooltip: 'Hook',
    item: 630839635,
    ability: 1234,
    abilityPlayer: 0,
    ...extra,
  })
  const tree = (...nodes: JsonObject[]) =>
    screen(
      { id: '', children: nodes.map((node) => node.id as string) },
      ...nodes,
    )
  drawing.draw(tree({ id: 'cell', ability: 1234 }))
  const panel = root.children[0]!.children[0]!
  expect(panel.hittest).toBe(true)
  drawing.draw(tree(cell()))
  panel.events.get('onmouseover')!()
  panel.events.get('onmouseout')!()
  expect(dispatched).toEqual([
    ['CitadelShowAbilityDetailsTooltip', panel, 1234, 0],
    ['CitadelHideAbilityDetailsTooltip', panel],
  ] as unknown as string[][])

  // Another hero's numbers, or another ability, open the window anew under
  // the pointer.
  dispatched.length = 0
  panel.events.get('onmouseover')!()
  drawing.draw(tree(cell({ abilityPlayer: 3 })))
  expect(root.children[0]!.children[0]).toBe(panel)
  drawing.draw(tree(cell({ abilityPlayer: 3, ability: 5678 })))
  drawing.draw(tree(cell({ abilityPlayer: 3, ability: 5678 })))
  expect(dispatched).toEqual([
    ['CitadelShowAbilityDetailsTooltip', panel, 1234, 0],
    ['CitadelHideAbilityDetailsTooltip', panel],
    ['CitadelShowAbilityDetailsTooltip', panel, 1234, 3],
    ['CitadelHideAbilityDetailsTooltip', panel],
    ['CitadelShowAbilityDetailsTooltip', panel, 5678, 3],
  ] as unknown as string[][])

  // Removing the node closes its window.
  dispatched.length = 0
  drawing.draw(tree({ id: 'other' }))
  expect(dispatched).toEqual([
    ['CitadelHideAbilityDetailsTooltip', panel],
  ] as unknown as string[][])

  // Leaving the game closes every window still open.
  const before = [...root.children[0]!.children]
  drawing.draw(tree(cell()))
  const again = root.children[0]!.children.find(
    (each) => !before.includes(each),
  )!
  again.events.get('onmouseover')!()
  dispatched.length = 0
  drawing.release()
  drawing.release()
  expect(dispatched).toEqual([
    ['CitadelHideAbilityDetailsTooltip', again],
  ] as unknown as string[][])
})

test("runs a label's clock in the game and restarts it when the mod changes it", () => {
  // Draw a countdown from 65 seconds and a count up in tenths.
  setSystemTime(new Date(1_000_000))
  const root = new FakePanel('Panel', 'ModlockUi')
  const drawing = new Drawing($, root, () => {})
  const clocks = (run: number) =>
    screen(
      { id: '', children: ['down', 'up', 'token'] },
      {
        id: 'down',
        kind: 'KIND_LABEL',
        clock: { seconds: 65, run },
      },
      {
        id: 'up',
        kind: 'KIND_LABEL',
        clock: { seconds: 59.95, up: true, format: 'CLOCK_FORMAT_TENTHS' },
      },
      {
        id: 'token',
        kind: 'KIND_LABEL',
        token: '#Round',
        clock: { seconds: 3, format: 'CLOCK_FORMAT_SECONDS', paused: true },
      },
    )
  drawing.draw(clocks(1))
  const [down, up, token] = root.children[0]!.children
  expect(down!.text).toBe('1:05')
  expect(up!.text).toBe('59.9')
  expect(token!.dialog).toEqual({ clock: '3' })

  // The game ticks it on its own; a countdown shows zero only at its end.
  setSystemTime(new Date(1_000_000 + 64_500))
  runScheduled()
  expect(down!.text).toBe('0:01')
  expect(up!.text).toBe('2:04.4')
  setSystemTime(new Date(1_000_000 + 70_000))
  runScheduled()
  expect(down!.text).toBe('0:00')

  // The same clock drawn again keeps counting; a new run starts over.
  drawing.draw(clocks(1))
  expect(down!.text).toBe('0:00')
  drawing.draw(clocks(2))
  expect(down!.text).toBe('1:05')
  setSystemTime()
})

test('eases panels in, cycles them and eases them out', () => {
  // Draw a panel that fades in, pulses twice and fades out.
  const root = new FakePanel('Panel', 'ModlockUi')
  const drawing = new Drawing($, root, () => {})
  const pulse: JsonObject = {
    id: 'pulse',
    style: { opacity: 1, transition: { seconds: 0.2 } },
    enter: { opacity: 0 },
    exit: { opacity: 0 },
    cycle: { style: { opacity: 0.5 }, seconds: 0.4, count: 1 },
    children: ['word'],
  }
  const word = { id: 'word', kind: 'KIND_LABEL', text: 'Go' }
  drawing.draw(screen({ id: '', children: ['pulse'] }, pulse, word))
  const panel = root.children[0]!.children[0]!
  const label = panel.children[0]!

  // It starts at its enter style, then swings to its cycle's far end and back.
  expect(panel.style.opacity).toBe('0')
  runScheduled()
  expect(panel.style.opacity).toBe('0.5')
  runScheduled()
  expect(panel.style.opacity).toBe('1')
  runScheduled()
  expect(scheduled.size).toBe(0)

  // Leaving the tree eases it to its exit style before its panel goes, and
  // its label goes with it.
  drawing.draw(screen({ id: '' }))
  expect(panel.style.opacity).toBe('0')
  expect(panel.hittest).toBe(false)
  expect(panel.deleteSeconds).toBeCloseTo(0.2)
  expect(label.deleteSeconds).toBe(-1)
})

/** gameHud builds the game's HUD with a panel for each part a test hides. */
test("hides a node that hides in chat while the game's chat box is open", () => {
  // Draw a lane that hides in chat beside a label that does not, in a HUD
  // whose chat box is closed.
  const game = new FakePanel('CitadelHud', 'Hud')
  const box = $.CreatePanel('CitadelChat', game, 'Chat') as unknown as FakePanel
  const root = $.CreatePanel('Panel', game, 'ModlockUi')
  const drawing = new Drawing($, root, () => {})
  const lane = { id: 'lane', hideInChat: true, children: ['line'] }
  const line = { id: 'line', kind: 'KIND_LABEL', text: 'over here' }
  const score = { id: 'score', kind: 'KIND_LABEL', text: '3' }
  drawing.draw(
    screen({ id: '', children: ['lane', 'score'] }, lane, line, score),
  )
  const [lanePanel, scorePanel] = (root as unknown as FakePanel).children[0]!
    .children
  expect(lanePanel!.visible).toBe(true)

  // The player opens the chat box: the lane hides at the next read, the
  // label stays, and a line drawn meanwhile stays hidden in it.
  box.classes.push(CHAT_OPEN)
  runScheduled()
  expect(lanePanel!.visible).toBe(false)
  expect(scorePanel!.visible).toBe(true)
  drawing.draw(
    screen({ id: '', children: ['lane', 'score'] }, lane, line, score),
  )
  expect(lanePanel!.visible).toBe(false)

  // Closing it shows the lane again; once the lane leaves, nothing is read.
  box.classes.length = 0
  runScheduled()
  expect(lanePanel!.visible).toBe(true)
  drawing.draw(screen({ id: '', children: ['score'] }, score))
  runScheduled()
  expect(scheduled.size).toBe(0)
})

test('draws a root in the HUD frame and reads where each measured node sits', () => {
  // A root in the HUD frame hangs from one pass-through panel that takes the
  // game's own clamp class.
  const root = new FakePanel('Panel', 'ModlockUi')
  root.actuallayoutheight = 1080
  const drawing = new Drawing($, root, () => {})
  expect(drawing.placement().size).toBe(0)
  drawing.draw(
    screen(
      { id: '', children: ['a'], frame: 'FRAME_HUD', followsPlacement: true },
      { id: 'a', kind: 'KIND_PANEL', measure: 'preview' },
    ),
  )
  const hud = root.FindChild('ModlockHud')!
  expect(hud.classes).toContain('clamp_width')
  expect(hud.hittest).toBe(false)
  expect(hud.children).toHaveLength(1)

  // Boxes are in layout units from the screen's top left: each position and
  // size is window pixels, less the screen's origin, over the UI scale of 2.
  hud.actuallayoutheight = 1080
  const node = hud.children[0]!.children[0]!
  node.actuallayoutheight = 50
  node.GetPositionWithinWindow = () => ({ x: 140, y: 20 })
  const measured = drawing.placement().get('arena')!
  expect(measured.screen).toEqual([100, 1080])
  expect(measured.hud).toEqual([0, 0, 100, 1080])
  expect([...measured.boxes]).toEqual([['preview', [20, 20, 100, 50]]])

  // Moving the root back to the screen draws it anew under the screen.
  drawing.draw(screen({ id: '', children: [] }))
  expect(hud.children).toHaveLength(0)
  expect(root.children.filter((each) => each !== hud)).toHaveLength(1)
  expect(drawing.placement().size).toBe(0)
})

test('draws the interfaces that stay over the shop in the layer the host keeps up', () => {
  // The host gives a second layer, and the mod asks to stay up.
  const root = new FakePanel('Panel', 'ModlockUi')
  const over = new FakePanel('Panel', 'OverShop')
  const drawing = new Drawing(
    $,
    root,
    () => {},
    undefined,
    undefined,
    undefined,
    undefined,
    over,
  )
  const label = { id: 'a', kind: 'KIND_LABEL', text: 'hi' }
  const overShop = { id: '', children: ['a'], overShop: true }
  drawing.draw(screen(overShop, label))
  expect(root.children).toHaveLength(0)
  expect(over.children).toHaveLength(1)

  // In the HUD's frame it hangs from that layer's own frame.
  drawing.draw(screen({ ...overShop, frame: 'FRAME_HUD' }, label))
  expect(over.FindChild('ModlockHud')!.children).toHaveLength(1)
  expect(root.FindChild('ModlockHud')).toBeNull()

  // Taking the flag back draws it anew in the first layer.
  drawing.draw(screen({ id: '', children: ['a'] }, label))
  expect(over.FindChild('ModlockHud')!.children).toHaveLength(0)
  expect(root.children).toHaveLength(1)

  // A host with one layer draws every interface there.
  const single = new FakePanel('Panel', 'ModlockUi')
  new Drawing($, single, () => {}).draw(screen(overShop, label))
  expect(single.children).toHaveLength(1)
})
