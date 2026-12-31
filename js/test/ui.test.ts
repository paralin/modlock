import { expect, test } from 'bun:test'

import {
  ActionPhase,
  Easing,
  Face,
  Flow,
  GradientShape,
  HeroLook,
  HudPart,
  Kind,
  Scaling,
  TimelineClock,
  UiInputEvent,
  UiRequest,
  Weight,
} from '../../src/wasm/ui/ui.pb.js'
import {
  PawnResponse,
  PlayerRequest,
} from '../../src/wasm/players/players.pb.js'
import { Call, FrameEvent, Reply } from '../../src/wasm/wasm.pb.js'
import { bind, deliver } from '../src/host.js'
import {
  abilityBarPresses,
  abilityDisplay,
  Action,
  followOverlay,
  followPlacement,
  freeCursor,
  hide,
  hideHud,
  hideHudForAll,
  itemDisplay,
  itemId,
  jsx,
  minimapMarkers,
  sheet,
  show,
  showChatLines,
  topBarDisplay,
  uiSound,
  unsecuredSouls,
  playTimeline,
  cancelTimeline,
  useDenseUiRecords,
  type Style,
} from '../src/index.js'
import { Connection, Player } from '../src/host.gen.js'
import { keepPlayers } from '../src/players.js'
import {
  change,
  heard,
  joined,
  left,
  overlaid,
  press,
  tick,
} from '../src/ui.js'

// The library sends each interface change through the transport, which
// records it. The stand-in game's pawns are slot 2's Atlas and slot 3's Bebop.
const sent: UiRequest[] = []
const heroOf = new Map([
  [2, 6],
  [3, 15],
])
bind((encoded) => {
  const call = Call.fromBinary(encoded)
  if (call.method === 'Ui') sent.push(UiRequest.fromBinary(call.request))
  if (call.method === 'Pawn') {
    const slot = PlayerRequest.fromBinary(call.request).player ?? 0
    const hero = heroOf.get(slot)
    return Reply.toBinary({
      response: PawnResponse.toBinary({
        pawn: hero === undefined ? undefined : { entity: 100 + slot, hero },
      }),
    })
  }
  return Reply.toBinary({})
})

/** keys is a panel of one label per key, the latest of them lit. */
function keys(lit: string) {
  return jsx('panel', {
    children: ['W', 'A', 'S', 'D'].map((key) =>
      jsx(
        'label',
        {
          style: { color: key === lit ? '#ffffff' : '#808080' },
          children: key,
        },
        key,
      ),
    ),
  })
}

test('a redraw sends only the nodes that changed, under their first ids', () => {
  // The first draw sends the whole screen.
  const player = new Player(7)
  show(player, keys('W'))
  const first = sent.at(-1)!.change!
  expect(first.reset).toBe(true)
  const ids = new Map(first.set!.map((node) => [node.text ?? '', node.id]))

  // Lighting another key changes its label and the one that went dark.
  show(player, keys('A'))
  const second = sent.at(-1)!.change!
  expect(second.reset ?? false).toBe(false)
  expect(second.set!.map((node) => node.text)).toEqual(['W', 'A'])
  expect(second.set!.map((node) => node.id)).toEqual([
    ids.get('W'),
    ids.get('A'),
  ])

  // The same screen again sends nothing.
  const count = sent.length
  show(player, keys('A'))
  expect(sent.length).toBe(count)

  // Hiding parts of the game's HUD changes only the root, which lists them,
  // and an empty list shows them again.
  hideHud(player, ['ownHealth', 'levelUp'])
  const hidden = sent.at(-1)!.change!
  expect(hidden.set!.map((node) => node.id ?? '')).toEqual([''])
  expect(hidden.set![0]!.hideHud).toEqual([
    HudPart.OWN_HEALTH,
    HudPart.LEVEL_UP,
  ])
  hideHud(player, ['souls', 'minimap', 'abilities'])
  expect(sent.at(-1)!.change!.set![0]!.hideHud).toEqual([
    HudPart.SOULS,
    HudPart.MINIMAP,
    HudPart.ABILITIES,
  ])
  hideHud(player, ['heroPicker', 'brokerCountdown', 'all'])
  expect(sent.at(-1)!.change!.set![0]!.hideHud).toEqual([
    HudPart.HERO_PICKER,
    HudPart.BROKER_COUNTDOWN,
    HudPart.ALL,
  ])
  hideHud(player, [])
  expect(sent.at(-1)!.change!.set![0]!.hideHud ?? []).toEqual([])

  // Each ask for the cursor reaches the root, even when nothing else changed,
  // so a player who put the cursor away gets it back; asking it away does not
  // count as an ask, and a redraw leaves the count alone.
  freeCursor(player, true)
  expect(sent.at(-1)!.change!.set![0]!.freeCursor).toBe(true)
  expect(sent.at(-1)!.change!.set![0]!.freeCursorAsks).toBe(1)
  freeCursor(player, true)
  expect(sent.at(-1)!.change!.set![0]!.freeCursorAsks).toBe(2)
  const asked = sent.length
  show(player, keys('A'))
  expect(sent.length).toBe(asked)
  freeCursor(player, false)
  expect(sent.at(-1)!.change!.set![0]!.freeCursorAsks).toBe(2)
  expect(sent.at(-1)!.change!.set![0]!.freeCursor ?? false).toBe(false)

  // A sheet reaches the root of every interface the mod shows, once, and a
  // path leaving the addon adds nothing.
  expect(sheet('../hud.css')).toBe(false)
  expect(sheet('hud.css')).toBe(true)
  expect(sent.at(-1)!.change!.set!.map((node) => node.sheets)).toEqual([
    ['hud.css'],
  ])
  const before = sent.length
  expect(sheet('hud.css')).toBe(true)
  expect(sent.length).toBe(before)

  // A class travels as its names and changes only its node.
  const score = (names: string) =>
    jsx('panel', { children: jsx('label', { class: names, children: 'S' }) })
  show(player, score('Score'))
  show(player, score('Score  Leading'))
  const classed = sent.at(-1)!.change!.set!
  expect(classed.map((node) => node.classes)).toEqual([['Score', 'Leading']])

  // A subtree passed again as the same object keeps its nodes and its press,
  // and only its changed sibling is sent.
  let presses = 0
  const kept = jsx('button', {
    onPress: () => presses++,
    children: jsx('label', { children: 'Kept' }),
  })
  const beside = (count: number) =>
    jsx('panel', {
      children: [kept, jsx('label', { children: String(count) })],
    })
  show(player, beside(1))
  const shown = sent.at(-1)!.change!.set!
  const button = shown.find((node) => node.kind === Kind.BUTTON)!.id!
  show(player, beside(2))
  expect(sent.at(-1)!.change!.set!.map((node) => node.text)).toEqual(['2'])
  show(player, beside(3))
  press(player, button)
  expect(presses).toBe(1)

  // A subtree built again with equal props is reused as well, but a new
  // handler in it is taken: the press runs the handler the last draw gave.
  const rebuilt = (count: number) =>
    jsx('panel', {
      children: [
        jsx('button', {
          onPress: () => (presses = count),
          style: { width: 40, margin: [1, 2] },
          children: jsx('label', { children: 'Again' }),
        }),
        jsx('panel', { style: { x: 3 }, children: [1, 'two'] }),
      ],
    })
  show(player, rebuilt(10))
  const again = sent.at(-1)!.change!.set!
  const pressed = again.find((node) => node.kind === Kind.BUTTON)!.id!
  const sends = sent.length
  show(player, rebuilt(20))
  expect(sent.length).toBe(sends)
  press(player, pressed)
  expect(presses).toBe(20)

  // Beside a kept subtree, a dropped label is removed and nothing else is
  // sent; a label added back comes under a new id; and the subtree moved to
  // another place is laid out anew there while its old nodes go.
  const row = (labels: string[]) =>
    jsx('panel', {
      children: [
        kept,
        ...labels.map((text) => jsx('label', { children: text })),
      ],
    })
  show(player, row(['x', 'y']))
  const both = new Map(
    sent.at(-1)!.change!.set!.map((node) => [node.text ?? '', node.id!]),
  )
  show(player, row(['x']))
  const dropped = sent.at(-1)!.change!
  expect(dropped.set!.map((node) => node.children)).toEqual([
    [button, both.get('x')!],
  ])
  expect(dropped.removed).toEqual([both.get('y')!])
  show(player, row(['x', 'y']))
  const back = sent.at(-1)!.change!
  const label = back.set!.find((node) => node.text === 'y')!
  expect(back.set!.length).toBe(2)
  expect(label.id).not.toBe(both.get('y'))
  expect(back.removed ?? []).toEqual([])
  show(
    player,
    jsx('panel', { children: [jsx('label', { children: 'z' }), kept] }),
  )
  const moved = sent.at(-1)!.change!
  const movedButton = moved.set!.find((node) => node.kind === Kind.BUTTON)!
  expect(movedButton.id).not.toBe(button)
  expect(moved.removed!.length).toBeGreaterThan(0)
  press(player, movedButton.id!)
  expect(presses).toBe(21)
})

test('clicks on the ability bar reach the handler while the root asks', () => {
  // The root asks for the bar's clicks, and each slot's click reaches the
  // handler with its slot.
  const player = new Player(6)
  show(player, jsx('panel', {}))
  const slots: number[] = []
  abilityBarPresses(player, (by, slot) => {
    expect(by.slot).toBe(6)
    slots.push(slot)
  })
  expect(sent.at(-1)!.change!.set![0]!.abilityBarPresses).toBe(true)
  for (const node of ['ability:0', 'ability:3', 'ability:4', 'ability:', 'x']) {
    press(player, node)
  }
  expect(slots).toEqual([0, 3])

  // Without a handler the root stops asking and a click reaches nothing.
  abilityBarPresses(player)
  expect(sent.at(-1)!.change!.set![0]!.abilityBarPresses ?? false).toBe(false)
  press(player, 'ability:1')
  expect(slots).toEqual([0, 3])
})

test("a layout's press reaches its onAction with the player and payload", () => {
  // The layout's node goes out as a layout; its press comes back with the
  // player the host named, the action and the payload's JSON.
  const player = new Player(5)
  const heard: [number, string, unknown][] = []
  show(
    player,
    jsx('layout', {
      src: 'card.xml',
      onAction: (by: Player, action: string, payload: unknown) =>
        heard.push([by.slot, action, payload]),
    }),
  )
  const node = sent.at(-1)!.change!.set!.find((each) => each.layout)!
  press(player, node.id!, 'vote', '{"vote":1}')
  press(player, node.id!, 'close', '')
  press(player, node.id!, 'keep', 'not json')
  expect(heard).toEqual([
    [5, 'vote', { vote: 1 }],
    [5, 'close', undefined],
    [5, 'keep', undefined],
  ])

  // A plain press on the layout, or an action on another node, runs nothing.
  press(player, node.id!)
  press(player, 'elsewhere', 'vote', '{}')
  expect(heard.length).toBe(3)

  // A screen without the layout takes its presses no longer.
  show(player, jsx('panel', {}))
  press(player, node.id!, 'vote', '{}')
  expect(heard.length).toBe(3)
})

test("a layout's bindings go out by panel and a bound press runs its own handler", () => {
  // The bindings go out in their panels' order, each press as a flag.
  const player = new Player(5)
  const heard: string[] = []
  const shop = (bought: string) =>
    jsx('layout', {
      src: 'shop.xml',
      bindings: {
        price: { text: '300' },
        buy: { visible: true, onPress: () => heard.push(bought) },
        title: {
          token: '#shop.title',
          variables: { gold: 3 },
          class: 'big gold',
          src: 'file://{images}/hud/gold.png',
        },
      },
      onAction: (_: unknown, action: string) => heard.push(`script ${action}`),
    })
  show(player, shop('buy'))
  const node = sent.at(-1)!.change!.set!.find((each) => each.layout)!
  expect(node.bindings).toEqual([
    { panel: 'buy', visible: true, press: true },
    { panel: 'price', text: '300' },
    {
      panel: 'title',
      token: '#shop.title',
      variables: { gold: '3' },
      classes: ['big', 'gold'],
      image: 'file://{images}/hud/gold.png',
    },
  ])

  // A bound panel's press runs its handler. The host refuses any other action
  // from a layout with bindings, and one that reached the mod would go to
  // onAction.
  press(player, node.id!, 'buy', '')
  press(player, node.id!, 'price', '')
  expect(heard).toEqual(['buy', 'script price'])

  // The layout built again with equal props sends nothing, and its bound
  // press runs the handler the last draw gave.
  const sends = sent.length
  show(player, shop('buy again'))
  expect(sent.length).toBe(sends)
  press(player, node.id!, 'buy', '')
  expect(heard).toEqual(['buy', 'script price', 'buy again'])
})

test("the ability display names each row's player as Tab shows them", () => {
  // Each row carries its player's slot, name and hero, with its abilities'
  // ids, pictures and upgrades; the viewer's row is its own.
  // Another test file may have left a reported roster; report this one.
  const viewer = new Player(2)
  keepPlayers(
    [
      [2, 'Ada', false],
      [3, 'Bebop', true],
    ].map(([slot, name, bot]) =>
      Connection.of({
        player: Player.of(slot as number),
        name: name as string,
        bot: bot as boolean,
      }),
    ),
  )
  show(viewer, jsx('panel', {}))
  abilityDisplay(viewer, [
    {
      player: viewer,
      abilities: [
        {
          name: 'ability_bebop_hook',
          image: 'file://{images}/hud/abilities/hook.psd',
          upgrades: 0b11,
        },
        undefined,
      ],
    },
    {
      player: new Player(3),
      abilities: [
        { name: 'citadel_ability_bull_heal', image: 'file://{images}/a.psd' },
      ],
    },
  ])
  const rows = sent.at(-1)!.change!.set![0]!.abilityDisplay!
  expect(
    rows.map((row) => [row.player, row.name, row.hero, row.own ?? false]),
  ).toEqual([
    [2, 'Ada', 'hero_atlas', true],
    [3, 'Bebop', 'hero_bebop', false],
  ])
  expect(rows[0]!.abilities).toEqual([
    {
      ability: itemId('ability_bebop_hook'),
      image: 'file://{images}/hud/abilities/hook.psd',
      upgrades: 3,
    },
    {},
  ])

  // Without rows the root shows none, and the game's own come back.
  abilityDisplay(viewer)
  expect(sent.at(-1)!.change!.set![0]!.abilityDisplay ?? []).toEqual([])
})

test("an ability names the game's window by its id and its hero's slot", () => {
  // The window reads its numbers off the given player's hero.
  const player = new Player(9)
  const helper = new Player(0)
  show(
    player,
    jsx('panel', {
      ability: { name: 'ability_bebop_hook', player: helper },
      children: jsx('panel', { tooltip: 'none' }),
    }),
  )
  const nodes = sent.at(-1)!.change!.set!
  const cell = nodes.find((node) => node.ability)!
  expect(cell.ability).toBe(itemId('ability_bebop_hook'))
  expect(cell.abilityPlayer ?? 0).toBe(0)
  const plain = nodes.find((node) => node.tooltip === 'none')!
  expect(plain.ability ?? 0).toBe(0)

  // Another helper's slot rides the wire.
  show(
    player,
    jsx('panel', {
      ability: { name: 'ability_bebop_hook', player: new Player(5) },
    }),
  )
  expect(
    sent.at(-1)!.change!.set!.find((node) => node.ability)!.abilityPlayer,
  ).toBe(5)
})

test('a sound rides the root as a numbered cue, the last few kept', () => {
  // Each sound takes the next number, with its cut, and the screen stays.
  const player = new Player(10)
  show(player, jsx('panel', { tooltip: 'board' }))
  uiSound(player, 'UI.ItemDraft.Start')
  uiSound(player, 'UI.ItemDraft.Pick', { seconds: 0.5 })
  const root = () =>
    sent.at(-1)!.change!.set!.find((node) => (node.id ?? '') === '')!
  const [first, second] = root().cues!
  expect(first!.sound).toBe('UI.ItemDraft.Start')
  expect(first!.seconds ?? 0).toBe(0)
  expect(second!.sound).toBe('UI.ItemDraft.Pick')
  expect(second!.seconds).toBe(0.5)
  expect(second!.number).toBe(first!.number! + 1)
  expect(sent.at(-1)!.change!.reset ?? false).toBe(false)
  expect(sent.at(-1)!.change!.removed ?? []).toEqual([])

  // Only the last eight ride, the newest last; another player hears none.
  for (let n = 0; n < 9; n++) uiSound(player, `Cue.${n}`)
  expect(root().cues!.map((cue) => cue.sound)).toEqual(
    [1, 2, 3, 4, 5, 6, 7, 8].map((n) => `Cue.${n}`),
  )
  show(new Player(11), jsx('panel', {}))
  expect(root().cues ?? []).toEqual([])
})

test('a timeline rides the root, a new run each play, and leaves on cancel', () => {
  // A play sends the timeline's steps with its clock and a run number.
  const player = new Player(12)
  show(player, jsx('label', { text: 'Fight', measure: 'banner' }))
  const intro = {
    clock: 'game',
    steps: [
      { at: 0, measure: 'banner', class: 'Shown Big', style: { opacity: 0.5 } },
      { at: 1.5, sound: 'UI.ItemDraft.Start', seconds: 0.5 },
    ],
  } as const
  playTimeline(player, 'intro', intro)
  const root = () =>
    sent.at(-1)!.change!.set!.find((node) => (node.id ?? '') === '')!
  const [first] = root().timelines!
  expect(first!.id).toBe('intro')
  expect(first!.clock).toBe(TimelineClock.GAME)
  expect(first!.steps![0]!.classes).toEqual(['Shown', 'Big'])
  expect(first!.steps![0]!.style!.opacity).toBe(0.5)
  expect(first!.steps![1]!.sound).toBe('UI.ItemDraft.Start')

  // Playing it again is a new run; cancelling it drops it from the root.
  playTimeline(player, 'intro', intro)
  expect(root().timelines![0]!.run).toBeGreaterThan(first!.run!)
  cancelTimeline(player, 'intro')
  expect(root().timelines ?? []).toEqual([])
})

test("a style names the game's faces, edges, paint and motion on the wire", () => {
  // Show a title in the heading face over a bordered plate.
  const player = new Player(8)
  show(
    player,
    jsx('panel', {
      style: { borderWidth: 2, borderColor: '#ffefd71a' },
      children: jsx('label', {
        style: {
          face: 'block',
          uppercase: true,
          letterSpacing: 1,
          shadow: true,
        },
        children: 'Round 4',
      }),
    }),
  )
  const nodes = sent.at(-1)!.change!.set!
  const plate = nodes.find((node) => node.style?.borderWidth)!
  const title = nodes.find((node) => node.text === 'Round 4')!

  // Each field arrives typed: the face as its enum, the color as RGBA.
  expect(plate.style!.borderColor).toBe(0xffefd71a)
  expect(title.style!.face).toBe(Face.BLOCK)
  expect(title.style!.uppercase).toBe(true)
  expect(title.style!.letterSpacing).toBe(1)
  expect(title.style!.shadow).toBe(true)

  // A row of a hero card and a disabled action wraps over a gradient.
  show(
    player,
    jsx('panel', {
      style: {
        flow: 'rightWrap',
        gradient: { shape: 'right', colors: ['#000000', '#ffffff'] },
        weight: 'semiBold',
      },
      children: [
        jsx('hero', { hero: 15, look: 'card', scaling: 'cover' }),
        Action({ kind: 'primary', children: 'Ready' }),
        Action({ disabled: true, children: 'Leave' }),
      ],
    }),
  )

  // The row's flow, weight and gradient arrive as their enums and stops.
  const drawn = sent.at(-1)!.change!.set!
  const row = drawn.find((node) => node.style?.gradient)!
  expect(row.style!.flow).toBe(Flow.RIGHT_WRAP)
  expect(row.style!.weight).toBe(Weight.SEMI_BOLD)
  expect(row.style!.gradient).toEqual({
    shape: GradientShape.RIGHT,
    stops: [{ color: 0x000000ff }, { at: 1, color: 0xffffffff }],
  })

  // The hero card names its hero, look and scaling.
  const hero = drawn.find((node) => node.kind === Kind.HERO_IMAGE)!
  expect(hero.hero).toBe(15)
  expect(hero.heroLook).toBe(HeroLook.CARD)
  expect(hero.scaling).toBe(Scaling.COVER)

  // An action carries its hover style, sounds and easing; a disabled one
  // answers neither the pointer nor a press.
  const [action, leave] = drawn.filter((node) => node.kind === Kind.BUTTON)
  expect(action!.hover).toBeDefined()
  expect(action!.sound).toBe('UI.MainMenu.Activate')
  expect(action!.hoverSound).toBe('UI.MainMenu.Hover')
  expect(action!.style!.transition!.easing ?? Easing.EASE_OUT).toBe(
    Easing.EASE_OUT,
  )
  expect(leave!.disabled).toBe(true)
  expect(leave!.hover).toBeUndefined()
})

test('a prop goes when the next element sets another to undefined', () => {
  // Both elements have two props, and the second lacks the first's tooltip.
  const player = Player.of(2)
  const hinted = (props: { tooltip?: string; image?: string }) =>
    jsx('panel', { style: { x: 1 }, ...props })
  show(player, hinted({ tooltip: 'Ready up' }))
  const sends = sent.length
  show(player, hinted({ image: undefined }))
  expect(sent.length).toBe(sends + 1)
  expect(sent.at(-1)!.change!.set!.map((node) => node.tooltip)).toEqual([
    undefined,
  ])
})

test('sparse and dense records send the same bytes', () => {
  // Every style field set, on a node with every common field, plus a bad color.
  const style: Style = {
    width: 120,
    height: 'fit',
    minWidth: '10%',
    maxWidth: 'fill',
    minHeight: 4,
    maxHeight: 400,
    x: 3,
    y: -2,
    flow: 'down',
    horizontalAlign: 'center',
    verticalAlign: 'bottom',
    textAlign: 'right',
    margin: [1, 2],
    padding: 4,
    background: '#102030',
    color: '#ffffff80',
    borderColor: 'nope',
    fontSize: 18,
    bold: true,
    borderRadius: 6,
    opacity: 0.5,
    face: 'block',
    uppercase: true,
    letterSpacing: 1,
    shadow: true,
    borderWidth: 2,
    zIndex: 3,
    overflow: 'scroll',
    overflowY: 'clip',
    gradient: { shape: 'right', colors: ['#000000', '#ffffff'] },
    boxShadow: { x: 1, y: 2, blur: 3, color: '#000000' },
    textShadow: { blur: 2, color: '#112233' },
    tint: '#ff0000',
    saturation: 1.2,
    brightness: 0.9,
    contrast: 1.1,
    blur: 1,
    italic: true,
    weight: 'semiBold',
    lineHeight: 1.4,
    noWrap: true,
    textOverflow: 'ellipsis',
    decoration: 'underline',
    translate: [1, 2],
    scale: 2,
    rotate: 15,
    origin: [0.5, 0.5],
    turn: 90,
    transition: { seconds: 0.2, easing: 'inOut', curve: [0, 0, 1, 1] },
  }
  const tree = () =>
    jsx('button', {
      style,
      hover: { background: '#304050' },
      enter: { opacity: 0 },
      exit: { opacity: 0 },
      tooltip: 'tip',
      hoverSound: 'UI.MainMenu.Hover',
      class: 'a b',
      hideInChat: true,
      children: [jsx('label', { style: {}, children: 'x' }), 'y'],
    })

  // Each form draws a fresh player's screen; only the slot may differ.
  const drawn = (slot: number, dense: boolean) => {
    useDenseUiRecords(dense)
    show(new Player(slot), tree())
    useDenseUiRecords(false)
    return UiRequest.toBinary({ ...sent.at(-1)!, player: 0 })
  }
  expect(drawn(20, false)).toEqual(drawn(21, true))
})

test('inputs carry their values and hand changes to the mod', () => {
  // Show a name entry, a slider, a disabled toggle, an avatar and a token.
  const player = new Player(9)
  const names: string[] = []
  const wheels: number[] = []
  show(
    player,
    jsx('panel', {
      children: [
        jsx('entry', {
          value: 'Ana',
          placeholder: 'Name',
          maxLength: 12,
          onChange: (_: unknown, value: string) => names.push(value),
        }),
        jsx('slider', {
          value: 5,
          min: 0,
          max: 10,
          step: 1,
          onWheel: (_player, event) =>
            wheels.push(event.delta * event.fraction),
        }),
        jsx('toggle', {
          on: true,
          disabled: true,
          onChange: () => names.push('toggled'),
        }),
        jsx('avatar', { steamId: 76561198000000001n }),
        jsx('label', {
          token: '#Citadel_HeroName_Haze',
          variables: { count: 3 },
        }),
      ],
    }),
  )
  const nodes = sent.at(-1)!.change!.set!
  const [entry, slider, toggle] = nodes.filter(
    (node) => node.kind === Kind.INPUT,
  )

  // Each control arrives with its value and bounds.
  expect(entry!.input).toEqual({
    case: 'textEntry',
    value: { text: 'Ana', placeholder: 'Name', maxLength: 12 },
  })
  expect(slider!.input).toMatchObject({
    case: 'slider',
    value: { value: 5, max: 10, step: 1, wheel: true },
  })
  expect(toggle!.disabled).toBe(true)
  expect(nodes.find((node) => node.kind === Kind.AVATAR)!.steamId).toBe(
    76561198000000001n,
  )
  const label = nodes.find((node) => node.token)!
  expect(label.variables).toEqual({ count: '3' })

  // A change reaches the entry's handler, and none the disabled toggle's.
  change(player, entry!.id!, 'Bo')
  change(player, toggle!.id!, false)
  expect(names).toEqual(['Bo'])
  change(player, slider!.id!, { delta: -1, fraction: 0.25 })
  expect(wheels).toEqual([-0.25])
  change(player, entry!.id!, { delta: 1, fraction: 0.5 })
  expect(names).toEqual(['Bo'])

  // A real host event decodes message defaults before invoking the callback.
  const wheelReply = Reply.fromBinary(
    deliver(
      Call.toBinary({
        method: 'UiInput',
        request: UiInputEvent.toBinary({
          player: player.slot,
          node: slider!.id!,
          value: { case: 'wheel', value: { delta: 1 } },
        }),
      }),
    ),
  )
  expect(wheelReply.error).toBeUndefined()
  deliver(
    Call.toBinary({
      method: 'Frame',
      request: FrameEvent.toBinary({ timeSeconds: 1 }),
    }),
  )
  expect(wheels).toEqual([-0.25, 0])

  // Redrawing a disabled slider removes its wheel handler too.
  show(
    player,
    jsx('slider', { disabled: true, onWheel: () => wheels.push(99) }),
  )
  const disabled = sent
    .at(-1)!
    .change!.set!.find((node) => node.kind === Kind.INPUT)!
  change(player, disabled.id!, { delta: 1, fraction: 0.5 })
  expect(wheels).toEqual([-0.25, 0])

  // A range carries its named handles, and a hold reaches the mod by name,
  // its moves reach onMove alone, and every value reaches onChange on the
  // release.
  const holds: string[] = []
  const ranges: number[][] = []
  const moves: number[][] = []
  show(
    player,
    jsx('range', {
      handles: [
        { name: 'min', value: 0.1 },
        { name: 'max', value: 0.9 },
      ],
      step: 0.1,
      onHold: (_: unknown, handle: string, phase: string) =>
        holds.push(`${handle}:${phase}`),
      onChange: (_: unknown, values: number[]) => ranges.push(values),
      onMove: (_: unknown, values: number[]) => moves.push(values),
    }),
  )
  const range = sent
    .at(-1)!
    .change!.set!.find((node) => node.kind === Kind.INPUT)!
  expect(range.input).toMatchObject({
    case: 'range',
    value: {
      handles: [
        { name: 'min', value: Math.fround(0.1) },
        { name: 'max', value: Math.fround(0.9) },
      ],
      step: Math.fround(0.1),
    },
  })
  for (const value of [
    { phase: ActionPhase.PRESSED, handle: 'max', values: [] },
    { phase: ActionPhase.MOVED, handle: 'max', values: [0.1, 0.7] },
    { phase: ActionPhase.RELEASED, handle: 'max', values: [0.1, 0.5] },
  ]) {
    deliver(
      Call.toBinary({
        method: 'UiInput',
        request: UiInputEvent.toBinary({
          player: player.slot,
          node: range.id!,
          value: { case: 'range', value },
        }),
      }),
    )
  }
  deliver(
    Call.toBinary({
      method: 'Frame',
      request: FrameEvent.toBinary({ timeSeconds: 2 }),
    }),
  )
  expect(holds).toEqual(['max:pressed', 'max:released'])
  expect(moves).toEqual([[Math.fround(0.1), Math.fround(0.7)]])
  expect(ranges).toEqual([[Math.fround(0.1), 0.5]])
})

test('chat lines and the parts hidden for all reach each player, and a leave clears its slot', () => {
  // Slots 2 and 3 are in the game; slot 3 shows a screen of its own.
  keepPlayers(
    [
      [2, 'Ada'],
      [3, 'Bebop'],
    ].map(([slot, name]) =>
      Connection.of({
        player: Player.of(slot as number),
        name: name as string,
        ready: true,
      }),
    ),
  )
  const [ada, bebop] = [Player.of(2), Player.of(3)]
  // The style counts each time the library lays out Bebop's own tree.
  let laidOut = 0
  const counted = {
    get color() {
      laidOut++
      return '#ffffff'
    },
  }
  show(bebop, jsx('label', { style: counted, children: 'Bebop only' }))
  const latest = (slot: number) =>
    sent.filter((request) => request.player === slot).at(-1)!.change!
  const texts = (slot: number) =>
    latest(slot).set!.flatMap((node) => (node.text ? [node.text] : []))

  // A part hidden for all reaches every player, along with their own parts.
  hideHud(bebop, ['minimap'])
  hideHudForAll(['topBar'])
  expect(latest(2).set![0]!.hideHud).toEqual([HudPart.TOP_BAR])
  expect(latest(3).set![0]!.hideHud).toEqual([HudPart.TOP_BAR, HudPart.MINIMAP])

  // A line to all reads beside its speaker's name for everyone; a command
  // does not show.
  showChatLines({ seconds: 5 })
  tick(100)
  heard({ player: ada, text: '/help', all: true, lane: 0 })
  expect(texts(3).includes('/help')).toBe(false)
  heard({ player: ada, text: 'over here', all: true, lane: 0 })
  expect(texts(3).includes('over here')).toBe(true)
  expect(texts(2).includes('over here')).toBe(true)
  expect(latest(3).set!.some((node) => node.hideInChat)).toBe(true)
  const before = laidOut

  // A line is its own layer: it sends the root and the subtitle's nodes, and
  // none of the mod's own tree. A long line arrives whole, and the speaker's
  // next line replaces it in place.
  const long = 'x'.repeat(130)
  heard({ player: ada, text: long, all: true, lane: 0 })
  expect(texts(3)).toEqual([long])
  expect(latest(3).set!.length).toBeLessThanOrEqual(2)
  expect(latest(3).removed ?? []).toEqual([])
  expect(laidOut).toBe(before)

  // The speaker leaves: their line goes, and the next person in Bebop's slot
  // starts with nothing of Bebop's but what every player gets.
  left(ada)
  expect(latest(3).removed!.length).toBeGreaterThan(0)
  left(bebop)
  joined(bebop)
  expect(latest(3).reset).toBe(true)
  expect(latest(3).set![0]!.hideHud).toEqual([HudPart.TOP_BAR])
  expect(texts(3).includes('Bebop only')).toBe(false)

  // A line past its time goes on the next frame.
  heard({ player: bebop, text: 'hi', all: true, lane: 0 })
  expect(texts(2).includes('hi')).toBe(true)
  const count = sent.length
  tick(104)
  expect(sent.length).toBe(count)
  tick(105)
  expect(sent.length).toBeGreaterThan(count)
  expect(latest(2).removed!.length).toBeGreaterThan(0)
  hideHudForAll([])
})

test('a follow outlives hide and ends only through its own call', () => {
  // The player follows overlays and placement under a screen.
  const player = new Player(9)
  const overlays: string[] = []
  followOverlay(player, (_player, overlay) => void overlays.push(overlay))
  followPlacement(player, () => {})
  show(player, keys('W'))

  // Hiding the screen resets it, and the root that follows comes back.
  hide(player)
  expect(sent.at(-2)!.change!.reset).toBe(true)
  const root = sent.at(-1)!.change!.set![0]!
  expect(root.followsOverlay).toBe(true)
  expect(root.followsPlacement).toBe(true)
  overlaid({ player, overlay: 'shop' } as never)
  expect(overlays).toEqual(['shop'])

  // Ending the follows takes the flags off the root.
  followOverlay(player)
  followPlacement(player)
  const ended = sent.at(-1)!.change!.set![0]!
  expect(ended.followsOverlay ?? false).toBe(false)
  expect(ended.followsPlacement ?? false).toBe(false)
})

test('minimap markers, top bar, unsecured souls and item overrides reach the root node', () => {
  // Two players are seated so topBarDisplay resolves their names and heroes.
  keepPlayers(
    [
      [2, 'Ada'],
      [3, 'Bebop'],
    ].map(([slot, name]) =>
      Connection.of({
        player: Player.of(slot as number),
        name: name as string,
        ready: true,
      }),
    ),
  )
  const viewer = Player.of(2)
  const other = Player.of(3)

  // Set custom minimap markers with explicit bounds, top bar overrides,
  // unsecured souls and an item override whose cssClass fills from items.gen.
  minimapMarkers(
    viewer,
    [
      {
        id: 'beacon',
        x: 512,
        y: -256,
        image: 'file://{images}/{addon}/beacon.png',
        color: '#ffaa00',
        size: 28,
        zIndex: 5,
      },
    ],
    { minX: -10752, minY: -10752, maxX: 10752, maxY: 10752 },
  )
  topBarDisplay(viewer, [
    {
      player: other,
      portrait: 'file://{images}/{addon}/admin.png',
      badge: { color: '#ffd24a', text: 'VIP', size: 18 },
    },
  ])
  unsecuredSouls(viewer, 1250)
  itemDisplay(viewer, [
    {
      item: 'upgrade_ability_power_shard',
      image: 'file://{images}/{addon}/relic.png',
      name: 'Relic',
      description: 'Triggers a custom effect.',
    },
  ])

  const root = sent.at(-1)!.change!.set!.find((node) => !node.id)!
  expect(root.minimapMarkers).toEqual([
    {
      id: 'beacon',
      x: 512,
      y: -256,
      image: 'file://{images}/{addon}/beacon.png',
      color: 0xffaa00ff,
      size: 28,
      zIndex: 5,
    },
  ])
  expect(root.minimapBounds).toEqual({
    minX: -10752,
    minY: -10752,
    maxX: 10752,
    maxY: 10752,
  })
  expect(root.topBarDisplay).toEqual([
    {
      player: 3,
      name: 'Bebop',
      hero: 'hero_bebop',
      portrait: 'file://{images}/{addon}/admin.png',
      badge: {
        color: 0xffd24aff,
        text: 'VIP',
        size: 18,
      },
    },
  ])
  expect(root.unsecuredSouls).toBe(1250)
  expect(root.itemDisplay).toEqual([
    {
      item: 'upgrade_ability_power_shard',
      cssClass: 'powerShard',
      image: 'file://{images}/{addon}/relic.png',
      name: 'Relic',
      description: 'Triggers a custom effect.',
    },
  ])

  // Clearing each override removes it from the root node.
  minimapMarkers(viewer, [])
  topBarDisplay(viewer, [])
  unsecuredSouls(viewer)
  itemDisplay(viewer, [])
  const cleared = sent.at(-1)!.change!.set!.find((node) => !node.id)!
  expect(cleared.minimapMarkers ?? []).toEqual([])
  expect(cleared.minimapBounds).toBeUndefined()
  expect(cleared.topBarDisplay ?? []).toEqual([])
  expect(cleared.unsecuredSouls).toBeUndefined()
  expect(cleared.itemDisplay ?? []).toEqual([])
})
