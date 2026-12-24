// Random makes the same choices for the same seed, so a run can be repeated.

/** Random is a small seeded generator (mulberry32). */
export class Random {
  constructor(private state: number) {}

  /** next returns a number from 0 up to 1. */
  next(): number {
    this.state = (this.state + 0x6d2b79f5) | 0
    let mixed = Math.imul(this.state ^ (this.state >>> 15), 1 | this.state)
    mixed = (mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed)) ^ mixed
    return ((mixed ^ (mixed >>> 14)) >>> 0) / 4294967296
  }

  /** below returns a whole number from 0 up to count. */
  below(count: number): number {
    return Math.floor(this.next() * count)
  }

  /** chance returns true with the given probability. */
  chance(probability: number): boolean {
    return this.next() < probability
  }

  /** pick returns one of list. */
  pick<T>(list: readonly T[]): T {
    return list[this.below(list.length)]!
  }

  /** some returns up to most of list, in its order. */
  some<T>(list: readonly T[], most: number): T[] {
    return list.filter(() => this.chance(most / list.length)).slice(0, most)
  }
}
