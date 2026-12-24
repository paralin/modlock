// Timelines run one mod's timed presentations. Each timeline is in one of the
// states of Timeline.tla: idle, running, held while a game-clock timeline
// waits out the game's pause, or done, which keeps its last looks. Every step
// whose time has come applies at once, in time order, so a late wake-up
// catches up rather than drifting.

import {
  type Style,
  type Timeline,
  TimelineClock,
  type TimelineStep,
} from '../../src/wasm/ui/ui.pb.js'
import { Agenda, type Schedule } from './agenda.js'

/** TimedLook is what timelines give the nodes of one measure. */
export interface TimedLook {
  readonly classes: readonly string[]
  readonly style: Style | undefined
}

/** TimelineHost is what the timelines reach the game through. */
export interface TimelineHost {
  /** schedule runs callback after seconds of the player's time. */
  schedule: Schedule
  /** now is the player's time in seconds. */
  now(): number
  /** look tells the drawing that the looks of the nodes measure names changed. */
  look(measure: string): void
  /** play plays a sound, cut after seconds unless seconds is zero. */
  play(sound: string, seconds: number): void
}

/** maxAt bounds a step's time, as the host does. */
const maxAt = 60

/** Run is one timeline's current run. */
interface Run {
  readonly number: number
  readonly clock: TimelineClock
  /** steps are the steps still to come, in time order. */
  steps: readonly TimelineStep[]
  /** elapsed is the clock's seconds before since. */
  elapsed: number
  /** since is when the clock last started, or null while it is held. */
  since: number | null
  /** looks holds the look each measure has from this run. */
  readonly looks: Map<string, TimedLook>
}

/** Timelines holds one mod's timelines. */
export class Timelines {
  private readonly runs = new Map<string, Run>()
  private readonly agenda: Agenda<Run>
  private paused = false

  /**
   * joining makes the first draw join every run at its end, for a renderer
   * that meets the mod's lifetime part way through.
   */
  constructor(
    private readonly host: TimelineHost,
    private joining: boolean,
  ) {
    this.agenda = new Agenda((seconds, run) => host.schedule(seconds, run))
  }

  /**
   * draw takes the root's timelines. A joining first call shows every run's
   * last looks; other calls start a timeline new to them or whose run rose,
   * and clear one dropped, which is how a mod cancels it.
   */
  draw(timelines: readonly Timeline[]): void {
    // Start each timeline that is new or runs again; a repeated id is skipped.
    const { joining } = this
    this.joining = false
    const ids = new Set<string>()
    for (const timeline of timelines) {
      const id = timeline.id ?? ''
      if (ids.has(id)) continue
      ids.add(id)
      const old = this.runs.get(id)
      if (old?.number === (timeline.run ?? 0)) continue
      if (old) this.clear(old)
      const run = this.start(timeline)
      this.runs.set(id, run)
      if (joining) this.apply(run, Infinity, false)
      else this.advance(run)
    }

    // Clear the timelines the root dropped.
    for (const [id, old] of this.runs) {
      if (ids.has(id)) continue
      this.clear(old)
      this.runs.delete(id)
    }
  }

  /** pause holds every game-clock run while paused, and runs them after. */
  pause(paused: boolean): void {
    if (paused === this.paused) return
    this.paused = paused
    for (const run of this.runs.values()) {
      if (run.clock !== TimelineClock.GAME || run.steps.length === 0) continue
      this.agenda.drop(run)
      run.elapsed = this.time(run)
      run.since = paused ? null : this.host.now()
      this.wait(run)
    }
  }

  /** state names a timeline's state in Timeline.tla's terms. */
  state(id: string): 'idle' | 'running' | 'held' | 'done' {
    const run = this.runs.get(id)
    if (!run) return 'idle'
    if (run.steps.length === 0) return 'done'
    return run.since === null ? 'held' : 'running'
  }

  /** look returns measure's look, a later timeline's style on top. */
  look(measure: string): TimedLook | null {
    const looks = [...this.runs.values()].flatMap(
      (run) => run.looks.get(measure) ?? [],
    )
    if (looks.length === 0) return null
    return {
      classes: [...new Set(looks.flatMap(({ classes }) => classes))],
      style: Object.assign({}, ...looks.map(({ style }) => style)) as Style,
    }
  }

  /** release clears every timeline, as the mod's interface goes. */
  release(): void {
    for (const run of this.runs.values()) this.clear(run)
    this.runs.clear()
  }

  /** start makes a run of timeline at its start, held if the game is paused. */
  private start(timeline: Timeline): Run {
    const clock = timeline.clock ?? TimelineClock.WALL
    const held = clock === TimelineClock.GAME && this.paused
    return {
      number: timeline.run ?? 0,
      clock,
      steps: [...(timeline.steps ?? [])].sort((a, b) => at(a) - at(b)),
      elapsed: 0,
      since: held ? null : this.host.now(),
      looks: new Map(),
    }
  }

  /** time returns the seconds run's clock has counted. */
  private time(run: Run): number {
    return run.elapsed + (run.since === null ? 0 : this.host.now() - run.since)
  }

  /** advance applies the steps whose time has come, then waits for the next. */
  private advance(run: Run): void {
    if (run.since === null) return
    this.apply(run, this.time(run), true)
    this.wait(run)
  }

  /** wait wakes the run at its next step, unless it is held or done. */
  private wait(run: Run): void {
    const [step] = run.steps
    if (!step || run.since === null) return
    const seconds = Math.max(0, at(step) - this.time(run))
    this.agenda.set(run, seconds, () => this.advance(run))
  }

  /** apply applies run's steps up to time, playing their sounds if sounding. */
  private apply(run: Run, time: number, sounding: boolean): void {
    // Take the steps that are due; the last look of each measure stands.
    const due = run.steps.filter((step) => at(step) <= time)
    run.steps = run.steps.slice(due.length)
    const changed = new Set<string>()
    for (const { measure, classes = [], style, sound, seconds } of due) {
      if (measure) {
        run.looks.set(measure, { classes, style })
        changed.add(measure)
      }
      if (sounding && sound) this.host.play(sound, seconds ?? 0)
    }
    for (const measure of changed) this.host.look(measure)
  }

  /** clear ends run and takes back its looks. */
  private clear(run: Run): void {
    // Drop the looks before telling the host, which reads them again.
    this.agenda.drop(run)
    run.steps = []
    const measures = [...run.looks.keys()]
    run.looks.clear()
    for (const measure of measures) this.host.look(measure)
  }
}

/** at reads a step's time, bounded as the host bounds it. */
function at(step: TimelineStep): number {
  return Math.min(Math.max(step.at ?? 0, 0), maxAt)
}
