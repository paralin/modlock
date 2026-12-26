import { expect, test } from 'bun:test'

import { holdSeconds, type VoicePanel, Voices } from './voice.js'

/** Fake is a panel of the game's HUD, as far as the reader looks. */
class Fake implements VoicePanel {
  readonly children: Fake[] = []
  readonly classes = new Set<string>()
  parent: Fake | null = null
  valid = true
  text?: string

  constructor(
    readonly id = '',
    ...classes: string[]
  ) {
    for (const name of classes) this.classes.add(name)
  }

  add(...children: Fake[]): this {
    for (const child of children) {
      child.parent = this
      this.children.push(child)
    }
    return this
  }

  IsValid() {
    return this.valid
  }
  BHasClass(name: string) {
    return this.classes.has(name)
  }
  GetParent() {
    return this.parent
  }
  FindChildTraverse(id: string): Fake | null {
    return this.all().find((each) => each.id === id) ?? null
  }
  FindChildrenWithClassTraverse(name: string): Fake[] {
    return this.all().filter((each) => each.classes.has(name))
  }
  private all(): Fake[] {
    return this.children.flatMap((child) => [child, ...child.all()])
  }
}

/** player is a top bar player as the game lays one out. */
function player(name?: string): Fake {
  const label = new Fake('', 'PlayerName')
  label.text = name
  return new Fake().add(new Fake('', 'VoiceBar'), label)
}

/** hud puts a top bar holding players in a HUD, beside a mod's panel. */
function hud(...players: Fake[]) {
  const mod = new Fake('mod')
  const bar = new Fake('TopBar').add(...players)
  const root = new Fake('Hud').add(new Fake().add(mod), bar)
  return { root, bar, voices: new Voices(mod) }
}

test('a player is heard while either voice mark is on', () => {
  const [ana, bo, quiet] = [player(' Ana '), player('Bo'), player('Quiet')]
  const { voices } = hud(ana, bo, quiet)
  ana.classes.add('VoiceActive')
  bo.classes.add('PartyVoiceActive')
  expect([...voices.read(0)]).toEqual(['Ana', 'Bo'])
  expect(voices.count).toBe(3)
})

test('a name stays heard through a pause, and no longer', () => {
  const ana = player('Ana')
  const { voices } = hud(ana)
  ana.classes.add('VoiceActive')
  voices.read(0)
  ana.classes.clear()

  // The hold counts from the last read that saw the mark, to its own end.
  expect([...voices.read(holdSeconds / 2)]).toEqual(['Ana'])
  expect([...voices.read(holdSeconds)]).toEqual(['Ana'])
  expect([...voices.read(holdSeconds + 0.01)]).toEqual([])

  // A mark that comes back starts the hold again.
  ana.classes.add('PartyVoiceActive')
  voices.read(5)
  ana.classes.clear()
  expect([...voices.read(5 + holdSeconds / 2)]).toEqual(['Ana'])
})

test('a player with no name is not heard', () => {
  const [blank, missing] = [player('  '), player()]
  const { voices } = hud(blank, missing)
  blank.classes.add('VoiceActive')
  missing.classes.add('VoiceActive')
  expect([...voices.read(0)]).toEqual([])
})

test('players who join are found on the next walk', () => {
  const ana = player('Ana')
  const { bar, voices } = hud(ana)
  voices.read(0)
  const bo = player('Bo')
  bo.classes.add('VoiceActive')
  bar.add(bo)

  // The reader walks the top bar every tenth read.
  for (let read = 1; read < 10; read++) {
    expect(voices.read(read).size).toBe(0)
  }
  expect([...voices.read(10)]).toEqual(['Bo'])
  expect(voices.count).toBe(2)

  // A player who left is noticed at once.
  ana.valid = false
  bar.children.splice(0, 1)
  voices.read(11)
  expect(voices.count).toBe(1)
})

test('a top bar the game rebuilds is found again', () => {
  const ana = player('Ana')
  const { root, bar, voices } = hud(ana)
  voices.read(0)

  // With the bar gone, no one is heard and no one is counted.
  bar.valid = false
  root.children.pop()
  expect(voices.read(1).size).toBe(0)
  expect(voices.count).toBe(0)

  // The new bar's players are heard by the next walk.
  const bo = player('Bo')
  bo.classes.add('VoiceActive')
  root.add(new Fake('TopBar').add(bo))
  for (let read = 2; read < 10; read++) voices.read(read)
  expect([...voices.read(10)]).toEqual(['Bo'])
  expect(voices.count).toBe(1)
})
