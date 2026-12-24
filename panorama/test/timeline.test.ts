// Sound cues and timelines, on the wall clock and the game's.

import { beforeEach, expect, setSystemTime, test } from 'bun:test'

import { Screen } from '../../src/wasm/ui/ui.pb.js'
import { Drawing } from '../src/draw.js'
import { Timelines } from '../src/draw/timeline.js'
import { FakePanel } from './fake/panel.js'
import { installPanorama, runScheduled, scheduled } from './fake/panorama.js'

beforeEach(installPanorama)

test('plays each cue once, cuts it on time and stops it as the player leaves', () => {
  // Play through a fake game that numbers each sound it starts.
  const sounds: string[] = []
  let started = 0
  const drawing = new Drawing(
    {
      ...$,
      PlaySound(sound: string) {
        sounds.push(`play ${sound} ${++started}`)
        return started
      },
      StopSound(playing: number) {
        sounds.push(`stop ${playing}`)
      },
    },
    new FakePanel('Panel', 'ModlockUi'),
    () => {},
  )
  const cues = (generation: number, ...list: [number, string, number?][]) =>
    Screen.fromJson({
      trees: [
        {
          mod: 'arena',
          generation: String(generation),
          nodes: [
            {
              id: '',
              cues: list.map(([number, sound, seconds]) => ({
                number,
                sound,
                seconds: seconds ?? 0,
              })),
            },
          ],
        },
      ],
    })

  // The first screen's cues may be long over and play nothing; each later
  // cue plays once, in order, however many screens repeat it.
  drawing.draw(cues(1, [1, 'Old']))
  drawing.draw(cues(1, [1, 'Old'], [3, 'Third'], [2, 'Second', 0.5]))
  drawing.draw(cues(1, [1, 'Old'], [3, 'Third'], [2, 'Second', 0.5]))
  expect(sounds).toEqual(['play Second 1', 'play Third 2'])

  // A cut stops its sound once, on time, and not again on leaving.
  expect(scheduled.size).toBe(1)
  runScheduled()
  expect(sounds.slice(2)).toEqual(['stop 1'])

  // A sound stopped by leaving is not cut again.
  sounds.length = 0
  drawing.draw(cues(1, [3, 'Third'], [4, 'Short', 0.5]))
  drawing.release()
  runScheduled()
  expect(sounds).toEqual(['play Short 3', 'stop 2', 'stop 3'])

  // A new lifetime plays all its cues and stops the old one's sounds.
  sounds.length = 0
  drawing.draw(cues(1, [4, 'Short', 0.5], [5, 'Long']))
  drawing.draw(cues(2, [1, 'Fresh']))
  expect(sounds).toEqual(['play Long 4', 'stop 4', 'play Fresh 5'])

  // Leaving stops what plays; the screens that follow play nothing old.
  sounds.length = 0
  drawing.release()
  drawing.draw(cues(2, [1, 'Fresh']))
  expect(sounds).toEqual(['stop 5'])

  // A mod gone from the screen stops its sounds and, back, plays only the
  // cues after its first screen, not those it sent while gone.
  sounds.length = 0
  drawing.draw(cues(2, [1, 'Fresh'], [2, 'Next']))
  drawing.draw(null)
  drawing.draw(cues(2, [1, 'Fresh'], [2, 'Next'], [3, 'Missed']))
  drawing.draw(cues(2, [1, 'Fresh'], [2, 'Next'], [3, 'Missed'], [4, 'Last']))
  expect(sounds).toEqual(['play Next 6', 'stop 6', 'play Last 7'])
})

test('runs a timeline: restarts it, cancels it and joins it on reload', () => {
  // Draw a banner a timeline shows at once, dims at 1s and sounds at 2s;
  // each step's look replaces the last one's for its node.
  setSystemTime(new Date(1_000_000))
  const sounds: string[] = []
  const root = new FakePanel('Panel', 'ModlockUi')
  const game = {
    ...$,
    PlaySound(sound: string) {
      sounds.push(sound)
      return sounds.length
    },
    StopSound() {},
  }
  const drawing = new Drawing(game, root, () => {})
  const timed = (run: number | null, generation = 1) =>
    Screen.fromJson({
      trees: [
        {
          mod: 'arena',
          generation: String(generation),
          nodes: [
            {
              id: '',
              children: ['banner'],
              timelines:
                run === null
                  ? []
                  : [
                      {
                        id: 'intro',
                        run,
                        steps: [
                          { at: 0, measure: 'banner', classes: ['Shown'] },
                          {
                            at: 1,
                            measure: 'banner',
                            classes: ['Shown'],
                            style: { opacity: 0.5 },
                          },
                          { at: 2, sound: 'Gong' },
                        ],
                      },
                    ],
            },
            {
              id: 'banner',
              kind: 'KIND_LABEL',
              text: 'Fight',
              measure: 'banner',
            },
          ],
        },
      ],
    })
  const banner = () => root.children[0]!.children[0]!

  // The first screen joins the run at its end: its looks, and no sound.
  drawing.draw(timed(1))
  expect(banner().classes).toContain('Shown')
  expect(banner().style.opacity).toBe('0.5')
  expect(sounds).toEqual([])

  // A rise in run clears the last looks and plays the steps on time.
  drawing.draw(timed(2))
  expect(banner().classes).toContain('Shown')
  expect(banner().style.opacity).toBe('1')
  setSystemTime(new Date(1_001_000))
  runScheduled()
  expect(banner().style.opacity).toBe('0.5')
  expect(sounds).toEqual([])

  // A restart mid-run starts over, and a cancel, which drops the timeline, before the sound takes back
  // every look and plays nothing.
  drawing.draw(timed(3))
  expect(banner().style.opacity).toBe('1')
  drawing.draw(timed(null))
  setSystemTime(new Date(1_005_000))
  runScheduled()
  expect(banner().classes).not.toContain('Shown')
  expect(sounds).toEqual([])

  // A run that finishes plays its sound once and keeps its last looks.
  drawing.draw(timed(4))
  setSystemTime(new Date(1_008_000))
  runScheduled()
  runScheduled()
  expect(sounds).toEqual(['Gong'])
  expect(banner().classes).toContain('Shown')

  // A new lifetime plays its runs from the start.
  drawing.draw(timed(1, 2))
  expect(banner().style.opacity).toBe('1')
  setSystemTime(new Date(1_011_000))
  runScheduled()
  runScheduled()
  expect(sounds).toEqual(['Gong', 'Gong'])

  // A mod gone from the screen takes its looks with it.
  drawing.draw(null)
  drawing.draw(timed(1, 2))
  expect(sounds).toEqual(['Gong', 'Gong'])
})

test("holds a game-clock timeline while the host's screen is paused", () => {
  // A mod's lifetime starts while the game is paused, then runs a timeline on
  // the game's clock whose one step comes a second in.
  setSystemTime(new Date(1_000_000))
  const root = new FakePanel('Panel', 'ModlockUi')
  const drawing = new Drawing($, root, () => {})
  const held = (paused: boolean, timed: boolean) =>
    Screen.fromJson({
      paused,
      trees: [
        {
          mod: 'arena',
          generation: '1',
          nodes: [
            {
              id: '',
              children: ['banner'],
              timelines: timed
                ? [
                    {
                      id: 'intro',
                      run: 1,
                      clock: 'TIMELINE_CLOCK_GAME',
                      steps: [{ at: 1, measure: 'banner', classes: ['Shown'] }],
                    },
                  ]
                : [],
            },
            { id: 'banner', kind: 'KIND_LABEL', measure: 'banner' },
          ],
        },
      ],
    })
  const banner = () => root.children[0]!.children[0]!
  drawing.draw(held(true, false))
  drawing.draw(held(true, true))

  // Five seconds of pause show nothing; the resume runs the last second.
  setSystemTime(new Date(1_005_000))
  runScheduled()
  expect(banner().classes).not.toContain('Shown')
  drawing.draw(held(false, true))
  setSystemTime(new Date(1_006_500))
  runScheduled()
  expect(banner().classes).toContain('Shown')
})

test('holds a game-clock timeline through a pause and not a wall-clock one', () => {
  // Run two timelines with one step at 2s on a clock the test moves.
  let time = 0
  const waits: (() => void)[] = []
  const looked: string[] = []
  const timelines = new Timelines(
    {
      schedule: (_, callback) => waits.push(callback),
      now: () => time,
      look: (node) => looked.push(node),
      play: () => {},
    },
    false,
  )
  const step = (measure: string) => [{ at: 2, measure, classes: ['On'] }]
  timelines.draw([
    { id: 'game', run: 1, clock: 1, steps: step('a') },
    { id: 'wall', run: 1, clock: 0, steps: step('b') },
  ] as never)
  const wake = () => waits.splice(0).forEach((callback) => callback())

  // A second in, the game pauses for five; only the wall clock moves on.
  time = 1
  timelines.pause(true)
  expect(timelines.state('game')).toBe('held')
  time = 6
  wake()
  expect(looked).toEqual(['b'])
  expect(timelines.state('wall')).toBe('done')

  // Unpaused, the game clock needs its last second.
  timelines.pause(false)
  wake()
  expect(timelines.state('game')).toBe('running')
  time = 7
  wake()
  expect(looked).toEqual(['b', 'a'])
  expect(timelines.state('game')).toBe('done')
})
