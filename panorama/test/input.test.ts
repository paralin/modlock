// The player's edits: entries, sliders, ranges, forms and documents.

import { beforeEach, expect, test } from 'bun:test'

import { ActionPhase } from '../../src/wasm/ui/ui.pb.js'
import {
  Drawing,
  inputCommand,
  type InputValue,
  pressCommand,
} from '../src/draw.js'
import { FakePanel } from './fake/panel.js'
import {
  dispatched,
  handlers,
  installPanorama,
  mouse,
  runScheduled,
  screen,
} from './fake/panorama.js'
import { menuScreen } from './fake/screens.js'

beforeEach(installPanorama)

test('draws inputs, avatars and game text, and sends edits', () => {
  // Draw an entry, a slider, a toggle, a dropdown, an avatar and a token.
  const root = new FakePanel('Panel', 'ModlockUi')
  const changes: string[] = []
  const drawing = new Drawing(
    $,
    root,
    (mod, node) => changes.push(pressCommand(mod, node)),
    undefined,
    (mod, node, value) => changes.push(inputCommand(mod, node, value)),
  )
  const tree = (name: string, disabled = false) =>
    screen(
      {
        id: '',
        children: ['name', 'volume', 'ready', 'team', 'face', 'hero', 'save'],
      },
      {
        id: 'name',
        kind: 'KIND_INPUT',
        disabled,
        textEntry: { text: name, placeholder: 'Name', maxLength: 12 },
      },
      {
        id: 'volume',
        kind: 'KIND_INPUT',
        slider: { value: 5, min: 0, max: 10, step: 1 },
      },
      { id: 'ready', kind: 'KIND_INPUT', text: 'Ready', toggle: {} },
      {
        id: 'team',
        kind: 'KIND_INPUT',
        dropdown: { options: ['Amber', 'Sapphire'], selected: 1 },
      },
      { id: 'face', kind: 'KIND_AVATAR', steamId: '76561198000000001' },
      {
        id: 'hero',
        kind: 'KIND_LABEL',
        token: '#Citadel_HeroName_Haze',
        variables: { count: '3' },
      },
      { id: 'save', kind: 'KIND_BUTTON', text: 'Save' },
    )
  drawing.draw(tree('Ana'))
  const [name, volume, ready, team, face, hero, save] =
    root.children[0]!.children

  // Each control is made with its bounds and shows the mod's value.
  expect(name!.paneltype).toBe('TextEntry')
  expect(name!.properties).toEqual({ maxchars: '12', placeholder: 'Name' })
  expect(name!.text).toBe('Ana')
  expect(volume!.properties).toMatchObject({
    min: '0',
    max: '1',
    increment: '0.1',
  })
  expect(volume!.value).toBe(0.5)

  // The toggle carries its label and the dropdown its options.
  expect(ready!.paneltype).toBe('ToggleButton')
  expect(ready!.properties).toEqual({ text: 'Ready' })
  expect(team!.options.map((option) => option.properties?.text)).toEqual([
    'Amber',
    'Sapphire',
  ])
  expect(team!.selected).toBe('option1')

  // The avatar names the account, and the label shows the game's text.
  expect(face!.paneltype).toBe('CitadelAvatarImage')
  expect(face!.properties).toEqual({ accountid: '39734273' })
  expect(hero!.text).toBe('#Citadel_HeroName_Haze {"count":"3"}')

  // The entry wears the game's text box, and its placeholder hides under
  // text and shows again once the player clears it.
  expect(name!.style).toMatchObject({
    height: '44px',
    border: '2px solid rgba(198, 198, 198, 0.200)',
    color: 'rgba(255, 239, 215, 1.000)',
    fontSize: '18px',
  })
  const placeholder = name!.FindChildTraverse('PlaceholderText')!
  expect(placeholder.visible).toBe(false)
  expect(placeholder.style).toMatchObject({
    color: 'rgba(255, 239, 215, 1.000)',
    opacity: '0.5',
  })
  name!.text = ''
  name!.events.get('ontextentrychange')!()
  expect(placeholder.visible).toBe(true)

  // Focus brightens the border until the entry lets the keyboard go, and
  // letting it go sends the cleared text at once.
  name!.events.get('onfocus')!()
  expect(name!.style.border).toBe('2px solid rgba(255, 239, 215, 0.700)')
  name!.events.get('onblur')!()
  expect(name!.style.border).toBe('2px solid rgba(198, 198, 198, 0.200)')

  // A run of typing sends once, after a tenth of a second.
  name!.text = 'Anaïs'
  name!.events.get('ontextentrychange')!()
  name!.events.get('ontextentrychange')!()

  // A toggle and a choice send at once.
  ready!.checked = true
  ready!.events.get('onactivate')!()
  team!.selected = 'option0'
  team!.events.get('oninputsubmit')!()
  runScheduled()
  expect(changes).toEqual([
    // Letting the keyboard go committed the cleared entry.
    'modlockinput arena name ',
    'modlockinput arena ready 1',
    'modlockinput arena team 0',
    `modlockinput arena name ${Buffer.from('Anaïs').toString('base64url')}`,
  ])

  // A press right after typing carries the typed text first, and an entry
  // that lets the keyboard go sends what it shows at once.
  changes.length = 0
  name!.text = 'Anaïs?'
  name!.events.get('ontextentrychange')!()
  save!.events.get('onactivate')!()
  name!.text = 'Anaïs'
  name!.events.get('ontextentrychange')!()
  name!.events.get('onblur')!()
  runScheduled()
  expect(changes).toEqual([
    `modlockinput arena name ${Buffer.from('Anaïs?').toString('base64url')}`,
    'modlockpress arena save',
    `modlockinput arena name ${Buffer.from('Anaïs').toString('base64url')}`,
  ])

  // The mod drawing back what the player sent leaves the letters typed since
  // in place.
  name!.text = 'Anaïs!'
  drawing.draw(tree('Anaïs'))
  expect(name!.text).toBe('Anaïs!')

  // The mod's own value replaces them, and a disabled entry sends nothing.
  drawing.draw(tree('Bo', true))
  expect(name!.text).toBe('Bo')
  expect(placeholder.visible).toBe(false)
  expect(name!.style.color).toBe('rgba(255, 239, 215, 0.500)')
  name!.events.get('ontextentrychange')!()
  runScheduled()
  expect(changes).toHaveLength(3)

  // Text past the host's limit is cut at a character.
  const long = inputCommand('arena', 'name', {
    case: 'text',
    value: 'é'.repeat(200),
  } satisfies InputValue)
  expect(long).toBe(
    `modlockinput arena name ${Buffer.from('é'.repeat(120)).toString('base64url')}`,
  )

  // A node that is no id or a mod that is no slug, which could start a
  // command of its own, has an empty command.
  const on = { case: 'on', value: true } satisfies InputValue
  for (const node of ['', 'a b', 'a;quit', 'a\nquit', 'x'.repeat(65)]) {
    expect(pressCommand('arena', node)).toBe('')
    expect(inputCommand('arena', node, on)).toBe('')
  }
  for (const mod of ['', 'a;quit', 'a\nquit', 'Arena', '..', 'a--b']) {
    expect(pressCommand(mod, 'ability:0')).toBe('')
    expect(inputCommand(mod, 'ready', on)).toBe('')
  }
  expect(pressCommand('street-brawl', 'route:scores.v2')).toBe(
    'modlockpress street-brawl route:scores.v2',
  )
})

test('ranges follow a dragged handle and report it by name', () => {
  // Set up a renderer that reports the values it sends, under a stock
  // overlay the test opens.
  const root = new FakePanel('Panel', 'ModlockUi')
  const changes: InputValue[] = []
  let stock: 'escape' | 'other' | null = null
  const drawing = new Drawing(
    $,
    root,
    () => {},
    undefined,
    (_mod, _node, value) => changes.push(value),
    {
      allowed: () => true,
      stock: () => stock,
      capture: () => {},
      resume: () => {},
    },
  )
  const delay = (values: number[], disabled = false) =>
    screen(
      { id: '', children: ['delay'] },
      {
        id: 'delay',
        kind: 'KIND_INPUT',
        disabled,
        range: {
          handles: ['min', 'favored', 'max'].map((name, index) => ({
            name,
            value: values[index]!,
          })),
          max: 1,
          step: 0.25,
        },
      },
    )
  // The track starts at x 100 and spans 400 window pixels.
  // The track starts at window pixel 100 and is 200 window pixels wide.
  const point = (fraction: number) => {
    mouse.x = 100 + fraction * 200
  }
  // Raising a knob reorders the panel's children, so read the knobs in
  // handle order as the control built them.
  let built: FakePanel[] = []
  const knobs = (panel: FakePanel) => {
    built = panel.children.filter((child) => child.id === 'RangeKnob')
    return built
  }
  const shown = () => built.map((knob) => knob.style.x)
  const grab = (knob: FakePanel) =>
    handlers.get(knob)!.get('DragStart')!('knob', {
      displayPanel: null,
      offsetX: 0,
      offsetY: 0,
    })
  const drop = (knob: FakePanel) => handlers.get(knob)!.get('DragEnd')!()

  // Each knob sits at its value's share of the track.
  drawing.draw(delay([0, 0.5, 1]))
  let panel = root.children[0]!.children[0]!
  const [low, favored, high] = knobs(panel)
  expect(shown()).toEqual(['0.000%', '50.000%', '100.000%'])
  expect(favored!.properties).toEqual({ draggable: 'true' })

  // A grab reports the handle and moves it to the pointer at once, snapped,
  // reporting the move.
  point(0.3)
  expect(grab(favored!)).toBe(true)
  expect(changes).toEqual([
    {
      case: 'range',
      value: { phase: ActionPhase.PRESSED, handle: 'favored', values: [] },
    },
    {
      case: 'range',
      value: {
        phase: ActionPhase.MOVED,
        handle: 'favored',
        values: [0, 0.25, 1],
      },
    },
  ])
  expect(shown()[1]).toBe('25.000%')

  // Past the track's end, the handle stops at its neighbor and reports the
  // move, and a redraw leaves the held handle where the player has it. A
  // handle that holds still reports nothing more.
  point(1.4)
  runScheduled()
  expect(shown()[1]).toBe('100.000%')
  expect(changes[changes.length - 1]).toEqual({
    case: 'range',
    value: { phase: ActionPhase.MOVED, handle: 'favored', values: [0, 1, 1] },
  })
  expect(inputCommand('arena', 'delay', changes[changes.length - 1]!)).toBe(
    'modlockinput arena delay range:4:favored:0,1,1',
  )
  const moved = changes.length
  drawing.draw(delay([0, 0.75, 1]))
  expect(root.children[0]!.children[0]).toBe(panel)
  runScheduled()
  expect(shown()[1]).toBe('100.000%')
  expect(changes.length).toBe(moved)

  // Letting go reports every value, and ends the drag's panel.
  expect(drop(favored!)).toBe(true)
  expect(changes[changes.length - 1]).toEqual({
    case: 'range',
    value: {
      phase: ActionPhase.RELEASED,
      handle: 'favored',
      values: [0, 1, 1],
    },
  })
  expect(inputCommand('arena', 'delay', changes[changes.length - 1]!)).toBe(
    'modlockinput arena delay range:2:favored:0,1,1',
  )
  expect(panel.children.some((child) => child.id === 'RangeGhost')).toBe(false)
  expect(drop(favored!)).toBe(false)

  // A stack of knobs gives up the one that can move the way the pointer went.
  drawing.draw(delay([0, 0, 1]))
  expect(shown()).toEqual(['0.000%', '0.000%', '100.000%'])
  point(0.5)
  expect(grab(low!)).toBe(true)
  expect(changes[changes.length - 2]).toEqual({
    case: 'range',
    value: { phase: ActionPhase.PRESSED, handle: 'favored', values: [] },
  })
  expect(shown()).toEqual(['0.000%', '50.000%', '100.000%'])

  // A stock overlay cancels the hold and puts the mod's values back.
  stock = 'other'
  runScheduled()
  expect(changes[changes.length - 1]).toEqual({
    case: 'range',
    value: { phase: ActionPhase.CANCELLED, handle: 'favored', values: [] },
  })
  expect(shown()).toEqual(['0.000%', '0.000%', '100.000%'])
  const sent = changes.length
  expect(drop(low!)).toBe(false)

  // Under the overlay a knob cannot be grabbed.
  expect(grab(high!)).toBe(false)
  stock = null

  // A control that goes mid-drag reports nothing after its grab and first
  // move, and drawn again shows the mod's values on a new panel.
  expect(grab(high!)).toBe(true)
  drawing.draw(screen({ id: '' }))
  runScheduled()
  expect(drop(high!)).toBe(false)
  expect(changes.length).toBe(sent + 2)
  drawing.draw(delay([0.25, 0.5, 0.75]))
  panel = root.children[0]!.children[0]!
  expect(knobs(panel)[2]).not.toBe(high)
  expect(shown()).toEqual(['25.000%', '50.000%', '75.000%'])

  // Disabling the control cancels a hold, and a disabled knob holds still.
  expect(grab(knobs(panel)[0]!)).toBe(true)
  drawing.draw(delay([0.25, 0.5, 0.75], true))
  expect(changes[changes.length - 1]).toEqual({
    case: 'range',
    value: { phase: ActionPhase.CANCELLED, handle: 'min', values: [] },
  })
  expect(grab(built[0]!)).toBe(false)

  // Left and right step the active handle by the track's step and report
  // every value at once, stopping at its neighbor.
  drawing.draw(delay([0.25, 0.5, 0.75]))
  const press = (event: string) => panel.events.get(event)!()
  press('onfocus')
  expect(built[0]!.style.border).toBe('2px solid #ffffff')
  press('onmoveright')
  expect(changes[changes.length - 1]).toEqual({
    case: 'range',
    value: {
      phase: ActionPhase.RELEASED,
      handle: 'min',
      values: [0.5, 0.5, 0.75],
    },
  })
  const stepped = changes.length
  press('onmoveright')
  expect(changes.length).toBe(stepped)
  expect(shown()).toEqual(['50.000%', '50.000%', '75.000%'])

  // Confirm makes the next handle active, which stops at the track's end.
  press('onactivate')
  press('onactivate')
  expect(built[0]!.style.border).toBe(null)
  expect(built[2]!.style.border).toBe('2px solid #ffffff')
  press('onmoveright')
  press('onmoveright')
  expect(changes.length).toBe(stepped + 1)
  expect(changes[changes.length - 1]).toEqual({
    case: 'range',
    value: {
      phase: ActionPhase.RELEASED,
      handle: 'max',
      values: [0.5, 0.5, 1],
    },
  })

  // A redraw of the mod's old values leaves the step shown, and a stock
  // overlay or a disabled control takes no step.
  drawing.draw(delay([0.25, 0.5, 0.75]))
  expect(shown()).toEqual(['50.000%', '50.000%', '100.000%'])
  stock = 'other'
  press('onmoveleft')
  stock = null
  drawing.draw(delay([0.5, 0.5, 1], true))
  press('onmoveleft')
  expect(changes.length).toBe(stepped + 1)
  press('onblur')
  expect(built[2]!.style.border).toBe(null)
})

test('sliders map native fractions to ranges and send scoped wheel anchors', () => {
  // Set up a renderer that reports the values it sends.
  const root = new FakePanel('Panel', 'ModlockUi')
  const changes: InputValue[] = []
  const drawing = new Drawing(
    $,
    root,
    () => {},
    undefined,
    (_mod, _node, value) => changes.push(value),
  )
  const timeline = (
    value: number,
    min = 0,
    max = 323.3,
    step = 0,
    wheel = true,
    disabled = false,
  ) =>
    screen(
      { id: '', children: ['time'] },
      {
        id: 'time',
        kind: 'KIND_INPUT',
        disabled,
        slider: { value, min, max, step, wheel },
      },
    )

  // The native position is normalized even when the mod works in seconds.
  drawing.draw(timeline(3.5))
  let panel = root.children[0]!.children[0]!
  expect(panel.value).toBeCloseTo(3.5 / 323.3)
  panel.value = 0.5
  panel.events.get('onvaluechanged')!()
  runScheduled()
  expect(changes[changes.length - 1]).toEqual({
    case: 'number',
    value: Math.fround(161.65),
  })

  // A wheel event carries the pointer's share of the slider, without a seek:
  // the pointer at window pixel 200 is halfway along a slider 200 pixels wide
  // from pixel 100.
  const before = panel.value
  expect(handlers.get(panel)!.get('ScrollUp')!()).toBe(true)
  expect(changes[changes.length - 1]).toEqual({
    case: 'wheel',
    value: { delta: 1, fraction: 0.5 },
  })
  expect(panel.value).toBe(before)
  expect(inputCommand('arena', 'time', changes[changes.length - 1]!)).toBe(
    'modlockinput arena time wheel:1:0.5',
  )

  // Leave a seek awaiting the mod's echo.
  panel.value = 100 / 323.3
  panel.events.get('onvaluechanged')!()
  runScheduled()
  expect(changes[changes.length - 1]).toEqual({ case: 'number', value: 100 })

  // Zoom around the echoed value without replacing the native panel.
  const beforeZoom = panel
  drawing.draw(timeline(100, 90, 110))
  panel = root.children[0]!.children[0]!
  expect(panel).toBe(beforeZoom)
  expect(panel.value).toBe(0.5)

  // The next edit must use the new range.
  panel.value = 0.75
  panel.events.get('onvaluechanged')!()
  runScheduled()
  expect(changes[changes.length - 1]).toEqual({ case: 'number', value: 105 })

  // Changed bounds use the current range and snap relative to its minimum.
  drawing.draw(timeline(-5, -10, 10, 2.5))
  panel = root.children[0]!.children[0]!
  expect(panel.value).toBe(0.25)
  panel.value = 0.31
  panel.events.get('onvaluechanged')!()
  runScheduled()
  expect(changes[changes.length - 1]).toEqual({ case: 'number', value: -5 })

  // Disabled, opted-out and removed sliders cannot produce wheel input.
  drawing.draw(timeline(0, -10, 10, 2.5, false))
  panel = root.children[0]!.children[0]!
  expect(handlers.get(panel)!.get('ScrollUp')!()).toBe(false)
  drawing.draw(timeline(0, -10, 10, 2.5, true, true))
  expect(handlers.get(panel)!.get('ScrollDown')!()).toBe(false)
  drawing.draw(screen({ id: '' }))
  expect(handlers.get(panel)!.get('ScrollUp')!()).toBe(false)
})

test('document form sends only a whole explicit submit, declares an oversized draft, and abandons closed or replaced drafts', () => {
  const root = new FakePanel('Panel', 'ModlockUi')
  const drawing = new Drawing($, root, () => {})
  drawing.draw(menuScreen('MENU_MODE_TOGGLE', 1))
  const content = root.FindChildTraverse('ModlockMenuContent')!
  const form = root.FindChildTraverse('ModlockDocumentDraft')!
  const submit = root.FindChildTraverse('ModlockDocumentSubmit')!
  const output = content.children[3]!
  expect(output.text).toBe('雪🙂\n<b>Teaching text</b>')
  expect(output.properties).toMatchObject({
    allowtextselection: 'true',
    html: 'false',
  })
  form.text = '雪🙂\n'.repeat(6500)
  form.events.get('ontextentrychange')?.()
  form.events.get('oninputsubmit')?.()
  runScheduled()
  expect(dispatched).toEqual([])
  submit.events.get('onactivate')!()
  submit.events.get('onactivate')!()
  for (let i = 0; i < 100; i++) runScheduled()
  const lines = dispatched.map((dispatch) => dispatch[1]!)
  expect(lines[0]).toEndWith(':b:52000')
  expect(lines[lines.length - 1]).toEndWith(':e')
  const bytes = Buffer.concat(
    lines
      .slice(1, -1)
      .map((line) =>
        Buffer.from(line.slice(line.lastIndexOf(':') + 1), 'base64url'),
      ),
  )
  expect(bytes.toString()).toBe(form.text)

  dispatched.length = 0
  form.text = '雪'.repeat(88000)
  submit.events.get('onactivate')!()
  runScheduled()
  expect(dispatched).toHaveLength(1)
  const declared = Number(dispatched[0]![1]!.split(':b:')[1])
  expect(declared).toBeGreaterThan(262144)
  dispatched.length = 0
  form.text = 'Retry with a whole document.'
  submit.events.get('onactivate')!()
  drawing.scoreboard(true)
  runScheduled()
  expect(
    dispatched
      .filter(([event]) => event === 'CitadelConCommand')
      .map((dispatch) => dispatch[1]!.slice(dispatch[1]!.lastIndexOf(':') + 1)),
  ).toEqual(['28', 'x'])
  drawing.scoreboard(false)
  drawing.scoreboard(true)
  dispatched.length = 0
  submit.events.get('onactivate')!()
  drawing.draw(menuScreen('MENU_MODE_TOGGLE', 1, '42'))
  runScheduled()
  expect(
    dispatched
      .filter(([event]) => event === 'CitadelConCommand')
      .map((dispatch) => dispatch[1]!.slice(dispatch[1]!.lastIndexOf(':') + 1)),
  ).toEqual(['28', 'x'])
  expect(form.text).toBe('')
})

test('a form focuses its marked control on open and Enter presses its submit button', () => {
  const root = new FakePanel('Panel', 'ModlockUi')
  const sent: string[] = []
  const drawing = new Drawing(
    $,
    root,
    (mod, node) => sent.push(pressCommand(mod, node)),
    undefined,
    (mod, node, value) => sent.push(inputCommand(mod, node, value)),
  )
  const form = (openRequest: number) =>
    screen(
      { id: '', children: ['outside', 'surface'] },
      { id: 'outside', kind: 'KIND_BUTTON', submits: true },
      {
        id: 'surface',
        kind: 'KIND_MENU',
        menu: { openRequest },
        children: ['name', 'cancel', 'save'],
      },
      {
        id: 'name',
        kind: 'KIND_INPUT',
        focusOrder: 1,
        initialFocus: true,
        textEntry: {},
      },
      { id: 'cancel', kind: 'KIND_BUTTON', focusOrder: 3 },
      { id: 'save', kind: 'KIND_BUTTON', focusOrder: 2, submits: true },
    )
  drawing.draw(form(1))
  const content = root.FindChildTraverse('ModlockMenuContent')!
  const [name, cancel, save] = content.children

  // The navigation order is made into each panel, and the entry has the
  // keyboard as the menu opens.
  expect(name!.properties).toMatchObject({
    tabindex: '1',
    acceptsfocus: 'true',
  })
  expect(save!.properties).toMatchObject({ tabindex: '2' })
  expect(cancel!.properties).toMatchObject({ tabindex: '3' })
  expect(name!.focused).toBe(true)
  expect(content.focused).toBe(false)

  // Enter sends the typed name, then presses the menu's own submit button,
  // never the one outside the menu.
  name!.text = 'Anaïs'
  name!.events.get('ontextentrychange')!()
  name!.events.get('oninputsubmit')!()
  expect(sent).toEqual([
    `modlockinput arena name ${Buffer.from('Anaïs').toString('base64url')}`,
    'modlockpress arena save',
  ])
})
