// The game rebuilds its HUD's panels as it runs, so the guard looks for them
// again and again. A look reaches many panels, the whole HUD's thousands, too
// many for each tick.

/**
 * Kept keeps what the last look found until it is keep seconds old or whole
 * no longer accepts it, such as when the game deleted one of its panels.
 */
export class Kept<T> {
  private last: { readonly found: T; readonly at: number } | null = null

  /** look looks again, given what the last look found. */
  constructor(
    private readonly now: () => number,
    private readonly keep: number,
    private readonly whole: (found: T) => boolean,
    private readonly look: (before: T | null) => T,
  ) {}

  /** get returns what the last look found, looking again if it must. */
  get(): T {
    // Keep the last look while it is new and whole.
    const now = this.now()
    const last = this.last
    if (last && now - last.at < this.keep && this.whole(last.found)) {
      return last.found
    }

    // Look again.
    const found = this.look(last?.found ?? null)
    this.last = { found, at: now }
    return found
  }

  /** forget makes the next get look afresh. */
  forget(): void {
    this.last = null
  }
}
