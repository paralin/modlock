// Random screens: trees whose nodes come, change, move and leave as a mod's do.

import {
  Align,
  type Binding,
  ClockFormat,
  Decoration,
  Easing,
  Face,
  Flow,
  Frame,
  GradientShape,
  Kind,
  type Length,
  MenuMode,
  type Node,
  Overflow,
  Scaling,
  type Screen,
  type Style,
  TextOverflow,
  TimelineClock,
  type Tree,
  Weight,
} from '../../src/wasm/ui/ui.pb.js'
import type { Random } from './random.js'

/** colors, seconds and words are what the fields draw from. */
const colors = [0xff0000ff, 0x00ff0080, 0x336699ff]
const seconds = [0, 0.05, 0.2, 0.5]
const words = ['', 'one', 'two', 'a longer text']

/** enumOf returns one value of a numeric enum. */
function enumOf<T>(random: Random, values: Record<string, string | T>): T {
  return random.pick(
    Object.values(values).filter(
      (value): value is T => typeof value !== 'string',
    ),
  )
}

/** length returns a random length. */
function length(random: Random): Length {
  const cases: NonNullable<Length['value']>[] = [
    { case: 'pixels', value: random.pick([0, 12, 40.5]) },
    { case: 'percent', value: random.pick([50, 100, 140]) },
    { case: 'fitChildren', value: true },
    { case: 'fill', value: random.pick([1, 2]) },
  ]
  return { value: random.pick(cases) }
}

/** edges returns random distances. */
function edges(random: Random): NonNullable<Style['margin']> {
  return { top: random.below(9), left: random.below(9), bottom: 3 }
}

/** shadow returns a random shadow. */
function shadow(random: Random): NonNullable<Style['boxShadow']> {
  return {
    x: random.below(4),
    y: 2,
    blur: 3,
    spread: random.below(3),
    color: random.pick(colors),
    inset: random.chance(0.3),
  }
}

/** fields makes a random value for each field of a style. */
const fields: { [K in keyof Style]-?: (random: Random) => Style[K] } = {
  width: length,
  height: length,
  flow: (random) => enumOf(random, Flow),
  horizontalAlign: (random) => enumOf(random, Align),
  verticalAlign: (random) => enumOf(random, Align),
  margin: edges,
  padding: edges,
  background: (random) => random.pick(colors),
  color: (random) => random.pick(colors),
  fontSize: (random) => random.pick([14, 22]),
  bold: () => true,
  textAlign: (random) => enumOf(random, Align),
  borderRadius: () => 4,
  opacity: (random) => random.pick([0, 0.4, 1]),
  face: (random) => enumOf(random, Face),
  uppercase: () => true,
  letterSpacing: () => 2,
  shadow: () => true,
  borderWidth: () => 2,
  borderColor: (random) => random.pick(colors),
  x: length,
  y: length,
  minWidth: length,
  maxWidth: length,
  minHeight: length,
  maxHeight: length,
  zIndex: (random) => random.below(4) - 1,
  overflowX: (random) => enumOf(random, Overflow),
  overflowY: (random) => enumOf(random, Overflow),
  gradient: (random) => ({
    shape: enumOf(random, GradientShape),
    stops: [0, 0.5, 1]
      .slice(0, random.below(4))
      .map((at) => ({ at, color: random.pick(colors) })),
  }),
  boxShadow: shadow,
  textShadow: shadow,
  tint: (random) => random.pick(colors),
  saturation: (random) => random.pick([0, 1, 2]),
  brightness: (random) => random.pick([0.5, 1, 20]),
  contrast: () => 1.5,
  blur: (random) => random.pick([0, 3]),
  italic: () => true,
  weight: (random) => enumOf(random, Weight),
  lineHeight: () => 20,
  noWrap: () => true,
  textOverflow: (random) => enumOf(random, TextOverflow),
  decoration: (random) => enumOf(random, Decoration),
  transform: (random) => ({
    translateX: random.below(20),
    scaleX: random.chance(0.5) ? 1.2 : undefined,
    rotate: random.pick([0, 45]),
    originX: random.chance(0.3) ? 10 : undefined,
  }),
  transition: (random) => ({
    seconds: random.pick(seconds),
    delay: random.pick([0, 0.1]),
    easing: enumOf(random, Easing),
    curve: random.chance(0.2) ? { x1: 0.1, y1: 1.4, x2: 2, y2: 1 } : undefined,
  }),
  clip: (random) => ({
    shape: random.chance(0.5)
      ? { case: 'rect', value: { right: 60, bottom: 100 } }
      : { case: 'radial', value: { sweep: random.below(400) } },
  }),
  turn: (random) => random.pick([0, 90]),
}

/** styleOf returns a style with a few random fields. */
export function randomStyle(random: Random, most = 5): Style {
  const names = random.some(Object.keys(fields) as (keyof Style)[], most)
  return Object.fromEntries(names.map((name) => [name, fields[name](random)]))
}

/** maybe returns make's value most of the time it is asked for. */
function maybe<T>(random: Random, odds: number, make: () => T): T | undefined {
  return random.chance(odds) ? make() : undefined
}

/** inputOf returns a random input. */
function inputOf(random: Random): Node['input'] {
  // Values and bounds change alone and together, some of them invalid.
  const min = random.pick([0, -10])
  const step = random.pick([0, 0.25])
  const cases: NonNullable<Node['input']>[] = [
    {
      case: 'textEntry',
      value: {
        text: random.pick(words),
        placeholder: random.pick(words),
        maxLength: random.pick([0, 20]),
      },
    },
    {
      case: 'slider',
      value: {
        value: random.next(),
        min,
        max: random.pick([1, 10]),
        step,
        wheel: random.chance(0.6),
      },
    },
    { case: 'toggle', value: { on: random.chance(0.5) } },
    {
      case: 'dropdown',
      value: {
        options: ['low', 'mid', 'high'].slice(0, 2 + random.below(2)),
        selected: random.below(3),
      },
    },
    {
      case: 'range',
      value: {
        handles: ['a', 'b', 'c']
          .slice(0, 1 + random.below(3))
          .map((name, at) => ({ name, value: at * 0.4 })),
        min,
        max: random.pick([1, 10]),
        step,
      },
    },
  ]
  return random.pick(cases)
}

/** bindingOf returns a random binding of one of a layout's named panels. */
function bindingOf(random: Random, panel: string): Binding {
  return {
    panel,
    text: maybe(random, 0.4, () => random.pick(words)),
    visible: maybe(random, 0.3, () => random.chance(0.5)),
    press: random.chance(0.5),
    token: maybe(random, 0.2, () => '#Token'),
    variables: random.chance(0.3) ? { score: random.pick(words) } : {},
    classes: random.some(['lit', 'big'], 1),
    style: maybe(random, 0.4, () => randomStyle(random, 3)),
    image: maybe(random, 0.2, () => 'file://{images}/x.png'),
  }
}

/** ofKind returns the fields that a node of kind has. */
function ofKind(random: Random, kind: Kind): Partial<Node> {
  switch (kind) {
    case Kind.LABEL:
      return random.pick([
        { text: random.pick(words) },
        { token: '#Token', variables: { gold: random.pick(words) } },
        {
          clock: {
            seconds: random.pick([3, 65]),
            up: random.chance(0.5),
            paused: random.chance(0.3),
            format: enumOf(random, ClockFormat),
            run: random.below(3),
          },
        },
      ])
    case Kind.IMAGE:
      return {
        image: random.pick([
          'file://{images}/x.png',
          'file://{resources}/images/{addon}/y.png',
          '',
        ]),
        scaling: enumOf(random, Scaling),
      }
    case Kind.HERO_IMAGE:
      return { hero: random.below(3), heroLook: random.below(6) }
    case Kind.AVATAR:
      return { steamId: BigInt(76561197960265728) + BigInt(random.below(3)) }
    case Kind.LAYOUT:
      return {
        layout: random.pick(['board.xml', 'card.xml', 'missing.xml', '../x']),
        data: random.pick(['', '{"gold":1}', '{"gold":2}']),
        bindings: random
          .some(['title', 'go', 'nowhere'], 2)
          .map((panel) => bindingOf(random, panel)),
      }
    case Kind.INPUT:
      return { input: inputOf(random) }
    case Kind.MENU:
      return {
        menu: {
          mode: enumOf(random, MenuMode),
          openLabel: random.pick(['', 'Open']),
          openRequest: random.below(3),
          priority: random.below(2),
        },
      }
    case Kind.DOCUMENT_INPUT:
      return {
        documentInput: {
          placeholder: 'Write',
          submitLabel: 'Send',
          control: BigInt(random.below(3)),
        },
      }
    case Kind.DOCUMENT_OUTPUT:
      return { documentText: random.pick(words) }
    case Kind.ROUTE:
      return {
        route: random.pick(['scores', 'gold', 'not a route']),
        data: random.pick(['', '1', '2']),
      }
    case Kind.LIST:
      return {
        list: {
          row: [
            { id: '', children: ['name'], style: { background: 0x11223344 } },
            { id: 'name', kind: Kind.LABEL, text: '{name}' },
          ],
          rowHeight: random.pick([20, 40]),
          total: random.pick([3, 60]),
          first: 0,
          rows: Array.from({ length: random.pick([3, 30]) }, (_, at) => ({
            key: `row${at}`,
            fields: { name: `Row ${at}` },
          })),
          selected: random.pick(['', 'row1']),
          focus: random.pick(['', 'row2']),
          focusStyle: { background: 0x445566ff },
          selectedStyle: { opacity: 0.5 },
        },
      }
    default:
      return {}
  }
}

/** node returns a random node of kind. */
function node(random: Random, id: string, kind: Kind): Node {
  return {
    id,
    kind,
    style: maybe(random, 0.8, () => randomStyle(random)),
    hover: maybe(random, 0.3, () => randomStyle(random, 3)),
    enter: maybe(random, 0.2, () => randomStyle(random, 2)),
    // An earlier renderer dropped a leaving menu's content before the menu.
    exit: maybe(random, kind === Kind.MENU ? 0 : 0.3, () =>
      randomStyle(random, 2),
    ),
    cycle: maybe(random, 0.1, () => ({
      style: randomStyle(random, 2),
      seconds: 0.2,
      count: random.below(3),
    })),
    classes: random.some(['red', 'big', 'not a class'], 1),
    tooltip: maybe(random, 0.15, () => random.pick(words)),
    item: maybe(random, 0.05, () => 7),
    ability: maybe(random, 0.05, () => 9),
    abilityPlayer: random.below(2),
    sound: maybe(random, 0.2, () => 'UI.Click'),
    hoverSound: maybe(random, 0.2, () => 'UI.Hover'),
    disabled: random.chance(0.15),
    hideInChat: random.chance(0.08),
    speaking: maybe(random, 0.08, () => 'Ada'),
    focusOrder: random.pick([0, 0, 1, 2]),
    initialFocus: random.chance(0.1),
    submits: random.chance(0.1),
    measure: maybe(random, 0.3, () => random.pick(['card', 'bar'])),
    ...ofKind(random, kind),
  }
}

/** ids are the nodes a tree can have beside its root. */
const ids = ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h']

/** Mod is one mod's tree while it changes. */
class Mod {
  private readonly nodes = new Map<string, Node>()
  private generation = 1n
  private cues = 0

  constructor(
    private readonly random: Random,
    readonly name: string,
  ) {
    this.nodes.set('', { id: '', children: [] })
    for (let count = random.below(6); count >= 0; count--) this.change()
  }

  /** tree returns the tree as the host would send it. */
  tree(): Tree {
    return {
      mod: this.name,
      generation: this.generation,
      addon: this.name === 'plain' ? '' : `${this.name}-1a2b`,
      region:
        this.name === 'region'
          ? { left: 10, top: 20, width: 50, height: 40 }
          : undefined,
      // A text entry holds the game's own label, and no nodes.
      nodes: structuredClone([...this.nodes.values()]).map((each) =>
        each.input?.case === 'textEntry' ? { ...each, children: [] } : each,
      ),
    }
  }

  /** change makes one change to the tree. */
  change(): void {
    // A node that is there can also change, move or leave.
    const { random, nodes } = this
    const root = nodes.get('')!
    const id = random.pick(ids)
    const old = nodes.get(id)
    const kind = enumOf<Kind>(random, Kind)
    switch (random.below(old ? 9 : 2)) {
      case 0:
      case 1: {
        // Put a new node, or one of a new kind, somewhere in the tree.
        const children = old?.children
        nodes.set(id, { ...node(random, id, kind), children })
        this.unlink(id)
        const up = nodes.get(random.pick(['', ...nodes.keys()]))!
        const into = up === nodes.get(id) || this.holds(id, up.id!) ? root : up
        const list = into.children ?? []
        list.splice(random.below(list.length + 1), 0, id)
        into.children = list
        return
      }
      case 2:
        // Take it away with all it holds, or leave its children unreachable.
        this.unlink(id)
        if (random.chance(0.7)) nodes.delete(id)
        return
      case 3:
        // Move it among its siblings.
        for (const { children } of nodes.values()) {
          if (!children?.includes(id)) continue
          children.splice(children.indexOf(id), 1)
          children.splice(random.below(children.length + 1), 0, id)
        }
        return
      case 4:
        old!.style = randomStyle(random)
        return
      case 5:
        Object.assign(old!, ofKind(random, old!.kind ?? Kind.PANEL))
        return
      case 6: {
        const { children } = old!
        nodes.set(id, { ...node(random, id, old!.kind!), children })
        return
      }
      case 7:
        Object.assign(old!, {
          disabled: random.chance(0.5),
          classes: random.some(['red', 'big'], 1),
          tooltip: random.pick(words),
        })
        return
      default:
        this.changeRoot(root)
    }
  }

  /** changeRoot changes what the tree's root asks for. */
  private changeRoot(root: Node): void {
    const { random } = this
    switch (random.below(8)) {
      case 0:
        this.generation++
        return
      case 1:
        root.frame = enumOf(random, Frame)
        return
      case 2:
        root.sheets = random.some(['main.css', 'extra.css', '../no'], 2)
        return
      case 3:
        root.style = randomStyle(random)
        return
      case 4:
        // Play a cue, some of them cut short.
        root.cues = [
          ...(root.cues ?? []).slice(-2),
          {
            number: ++this.cues,
            sound: random.pick(['UI.Bell', 'UI.Horn', 'no sound']),
            seconds: random.pick([0, 0.3]),
          },
        ]
        return
      case 5:
        root.timelines = [
          {
            id: 'intro',
            run: random.below(4),
            clock: enumOf(random, TimelineClock),
            steps: [0, 0.2, 0.4].map((at) => ({
              at,
              measure: random.pick(['card', 'bar']),
              classes: random.some(['lit'], 1),
              style: randomStyle(random, 2),
              sound: random.pick(['', 'UI.Step']),
              seconds: random.pick([0, 0.1]),
            })),
          },
        ]
        return
      case 6:
        root.followsPlacement = random.chance(0.5)
        return
      default:
        root.followsOverlay = random.chance(0.5)
    }
  }

  /** unlink takes id out of the node that holds it. */
  private unlink(id: string): void {
    for (const { children } of this.nodes.values()) {
      if (children?.includes(id)) children.splice(children.indexOf(id), 1)
    }
  }

  /** holds reports whether the node id holds inner, at any depth. */
  private holds(id: string, inner: string): boolean {
    return (this.nodes.get(id)?.children ?? []).some(
      (child) => child === inner || this.holds(child, inner),
    )
  }
}

/** Screens is one player's screen while the mods change it. */
export class Screens {
  private readonly mods: Mod[]
  private paused = false

  constructor(private readonly random: Random) {
    this.mods = random
      .some(['arena', 'plain', 'region'], 2)
      .map((name) => new Mod(random, name))
  }

  /** change changes one or more mods, or starts, stops or pauses one. */
  change(): void {
    // Pause, stop or start a mod now and then.
    const { random, mods } = this
    if (random.chance(0.05)) this.paused = !this.paused
    if (mods.length !== 0 && random.chance(0.04)) {
      mods.splice(random.below(mods.length), 1)
    }
    if (mods.length < 2 && random.chance(0.3)) {
      const name = random.pick(['arena', 'plain', 'region'])
      if (!mods.some((mod) => mod.name === name)) {
        mods.push(new Mod(random, name))
      }
    }
    for (const mod of mods) {
      for (let count = random.below(3); count > 0; count--) mod.change()
    }
  }

  /** screen returns the screen as the host would send it. */
  screen(): Screen {
    return { paused: this.paused, trees: this.mods.map((mod) => mod.tree()) }
  }
}
