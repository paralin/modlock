// SoundCues tracks per-mod sound cues and timelines' sounds so each cue plays
// once per UI lifetime and active sounds stop when the mod leaves or resets.

import type { Cue } from '../../../src/wasm/ui/ui.pb.js'
import type { Panorama } from './panel.js'

/**
 * keptSounds is how many of a mod's sounds the drawing can stop: a sound
 * older than its last few cues has played out.
 */
const keptSounds = 8

/** SoundCues owns the active sound handles and cue counters for each mod. */
export class SoundCues {
  /**
   * cues holds, for each mod, the lifetime its cues belong to, the newest
   * cue played or passed over, and the sounds lately started, to stop.
   */
  private readonly cues = new Map<
    string,
    { generation: bigint; heard: number; playing: number[] }
  >()

  constructor(private readonly panorama: Panorama) {}

  /**
   * sync plays each of a mod's cues once: those numbered above the newest it
   * heard in the same lifetime, all of a new lifetime's, and none on the
   * first screen it reads, whose cues may be long over. A new lifetime stops
   * the old one's sounds.
   */
  sync(mod: string, generation: bigint, cues: readonly Cue[]): void {
    // Note the first screen's cues; a new lifetime starts its count again.
    const newest = Math.max(0, ...cues.map((each) => each.number ?? 0))
    const memory = this.cues.get(mod)
    if (memory === undefined) {
      this.cues.set(mod, {
        generation,
        heard: newest,
        playing: [],
      })
      return
    }
    if (memory.generation !== generation) {
      this.silence(mod)
      memory.generation = generation
      memory.heard = 0
    }

    // Play the cues not yet heard, oldest first.
    const fresh = cues
      .filter((each) => (each.number ?? 0) > memory.heard)
      .sort((a, b) => (a.number ?? 0) - (b.number ?? 0))
    memory.heard = Math.max(memory.heard, newest)
    for (const each of fresh) {
      this.playCue(memory, each)
    }
  }

  /** play starts one timeline sound under mod's active sound memory. */
  play(mod: string, sound: string, seconds: number): void {
    const memory = this.cues.get(mod)
    if (memory) {
      this.playCue(memory, { number: 0, sound, seconds })
    }
  }

  /** prune stops and forgets every mod absent from active. */
  prune(active: ReadonlyMap<string, unknown>): void {
    for (const mod of this.cues.keys()) {
      if (!active.has(mod)) {
        this.silence(mod)
        this.cues.delete(mod)
      }
    }
  }

  /** release stops every sound any mod's cues or timelines started. */
  release(): void {
    for (const mod of this.cues.keys()) {
      this.silence(mod)
    }
  }

  /** playCue plays one cue, keeping its sound to stop and cutting a short one. */
  private playCue(memory: { playing: number[] }, each: Cue): void {
    // Play the sound, or nothing where the game cannot.
    const playing = this.panorama.PlaySound?.(each.sound ?? '')
    if (typeof playing !== 'number') {
      return
    }

    // Keep it to stop, and cut it after its seconds.
    memory.playing = [...memory.playing, playing].slice(-keptSounds)
    const seconds = each.seconds ?? 0
    if (seconds > 0) {
      this.panorama.Schedule?.(seconds, () => {
        if (memory.playing.includes(playing)) {
          memory.playing = memory.playing.filter((one) => one !== playing)
          this.panorama.StopSound?.(playing)
        }
      })
    }
  }

  /** silence stops the sounds a mod's cues and timelines lately started. */
  private silence(mod: string): void {
    // Find the mod's cues; a mod that never played one has nothing to stop.
    const memory = this.cues.get(mod)
    if (memory === undefined) {
      return
    }

    // Stop what plays.
    for (const playing of memory.playing) {
      this.panorama.StopSound?.(playing)
    }
    memory.playing = []
  }
}

/** soundOf returns a sound event's name, or nothing for a name the game cannot hold. */
export function soundOf(sound: string | undefined): string {
  return sound && /^[\w.-]{1,128}$/.test(sound) ? sound : ''
}
