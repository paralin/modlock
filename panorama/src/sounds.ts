// Each of a mod's cues plays once in its interface's lifetime, and the sounds
// it started stop as the mod leaves or starts anew.

import type { Cue } from '../../src/wasm/ui/ui.pb.js'
import type { Schedule } from './agenda.js'
import type { Panorama } from './panel.js'

/**
 * keptSounds is how many of a mod's sounds the drawing can stop: a sound
 * older than its last few cues has played out.
 */
const keptSounds = 8

/** Heard is what one mod's cues have played. */
interface Heard {
  generation: bigint
  /** newest is the highest cue number played or passed over. */
  newest: number
  /** playing holds the sounds lately started, to stop. */
  playing: number[]
}

/** Sounds plays every mod's cues and its timelines' sounds. */
export class Sounds {
  private readonly mods = new Map<string, Heard>()

  constructor(
    private readonly panorama: Pick<Panorama, 'PlaySound' | 'StopSound'>,
    private readonly schedule: Schedule | undefined,
  ) {}

  /**
   * draw plays the cues that mod has added. It plays none on the first screen
   * it reads, whose cues may be long over, and all of a new lifetime's.
   */
  draw(mod: string, generation: bigint, cues: readonly Cue[]): void {
    // Note the first screen's cues; a new lifetime starts its count again.
    const newest = Math.max(0, ...cues.map(numberOf))
    const heard = this.mods.get(mod)
    if (!heard) {
      this.mods.set(mod, { generation, newest, playing: [] })
      return
    }
    if (heard.generation !== generation) {
      this.silence(heard)
      heard.generation = generation
      heard.newest = 0
    }

    // Play the cues not yet heard, oldest first.
    const fresh = cues
      .filter((cue) => numberOf(cue) > heard.newest)
      .sort((a, b) => numberOf(a) - numberOf(b))
    heard.newest = Math.max(heard.newest, newest)
    for (const cue of fresh) this.play(mod, cue.sound ?? '', cue.seconds ?? 0)
  }

  /** play plays a sound for mod, cut after seconds unless seconds is zero. */
  play(mod: string, sound: string, seconds: number): void {
    // Keep the sound to stop, where the game can play one.
    const heard = this.mods.get(mod)
    const playing = heard && this.panorama.PlaySound?.(sound)
    if (!heard || typeof playing !== 'number') return
    heard.playing = [...heard.playing, playing].slice(-keptSounds)

    // Cut it, unless it stopped or was forgotten since.
    if (seconds <= 0) return
    this.schedule?.(seconds, () => {
      if (!heard.playing.includes(playing)) return
      heard.playing = heard.playing.filter((each) => each !== playing)
      this.panorama.StopSound?.(playing)
    })
  }

  /** drop stops mod's sounds and forgets its cues. */
  drop(mod: string): void {
    const heard = this.mods.get(mod)
    if (heard) this.silence(heard)
    this.mods.delete(mod)
  }

  /** release stops every sound. */
  release(): void {
    for (const heard of this.mods.values()) this.silence(heard)
  }

  private silence(heard: Heard): void {
    for (const playing of heard.playing) this.panorama.StopSound?.(playing)
    heard.playing = []
  }
}

/** numberOf returns a cue's place in its mod's count. */
function numberOf(cue: Cue): number {
  return cue.number ?? 0
}
