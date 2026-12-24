// The game rebuilds its HUD without telling a script, and a search of it
// reaches too many panels to run each tick, so what a search found is kept for
// a while and checked instead.

/** Look keeps what a search of the game's panels found while it is new and whole. */
export class Look<T> {
  /** last holds what the last search found, and when. */
  private last: { found: T; at: number } | null = null

  /**
   * Look runs find again once what it found is keep seconds old on now's
   * clock, or whole reports that the game has dropped a part of it.
   */
  constructor(
    private readonly now: () => number,
    private readonly keep: number,
    private readonly whole: (found: T) => boolean,
    private readonly find: () => T,
  ) {}

  /** read returns what the last search found, searching again when it must. */
  read(): T {
    // Answer from the last search while it stands.
    const now = this.now()
    const last = this.last
    if (last && now - last.at < this.keep && this.whole(last.found)) {
      return last.found
    }

    // Search again.
    const found = this.find()
    this.last = { found, at: now }
    return found
  }

  /** forget makes the next read search again. */
  forget(): void {
    this.last = null
  }
}
