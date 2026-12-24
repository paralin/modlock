// The game tells a script nothing about most of what a mod may follow, such as
// the chat box, a voice or where a panel lies, so the renderer reads those
// again after a while. An Agenda holds every such wake-up by name, and Kept
// holds what a search of the game's panels found between reads.

/** Schedule runs callback once after seconds. */
export type Schedule = (seconds: number, callback: () => void) => void

/** Agenda holds at most one wake-up for each key. */
export class Agenda<K = string> {
  /** waiting holds the token of each key's wake-up; an older token does nothing. */
  private readonly waiting = new Map<K, number>()
  private token = 0

  /** Without schedule, as on a host with no timers, nothing ever wakes. */
  constructor(private readonly schedule: Schedule | undefined) {}

  /** runs reports whether a wake-up set here ever comes. */
  get runs(): boolean {
    return this.schedule !== undefined
  }

  /** set runs run after seconds, in place of key's earlier wake-up. */
  set(key: K, seconds: number, run: () => void): void {
    if (!this.schedule) return
    const token = ++this.token
    this.waiting.set(key, token)
    this.schedule(seconds, () => {
      if (this.waiting.get(key) !== token) return
      this.waiting.delete(key)
      run()
    })
  }

  /** once runs run after seconds unless key already waits. */
  once(key: K, seconds: number, run: () => void): void {
    if (!this.waits(key)) this.set(key, seconds, run)
  }

  /**
   * repeat runs run every seconds until it returns false. A key that already
   * waits keeps its time, so frequent calls cannot put a read off.
   */
  repeat(key: K, seconds: number, run: () => boolean): void {
    this.once(key, seconds, () => {
      if (run()) this.repeat(key, seconds, run)
    })
  }

  /** drop forgets key's wake-up. */
  drop(key: K): void {
    this.waiting.delete(key)
  }

  /** waits reports whether key has a wake-up to come. */
  waits(key: K): boolean {
    return this.waiting.has(key)
  }
}

/**
 * Kept holds what find returned until it is keep seconds old on now's clock,
 * or until whole reports that the game dropped a part of it. A search of the
 * game's HUD reaches too many panels to run on each tick.
 */
export class Kept<T> {
  private last: { found: T; at: number } | null = null

  constructor(
    private readonly now: () => number,
    private readonly keep: number,
    private readonly whole: (found: T) => boolean,
    private readonly find: (last: T | undefined) => T,
  ) {}

  /** read returns what the last search found, searching again when it must. */
  read(): T {
    // Keep what was found while it is whole and recent.
    const now = this.now()
    const last = this.last
    if (last && now - last.at < this.keep && this.whole(last.found)) {
      return last.found
    }
    const found = this.find(last?.found)
    this.last = { found, at: now }
    return found
  }

  /** forget makes the next read search again. */
  forget(): void {
    this.last = null
  }
}

/** wallTime returns the wall time in seconds. */
export function wallTime(): number {
  return Date.now() / 1000
}
