// Who the player hears on voice chat, read from the game's own interface.
//
// The game keeps no voice event a script can hear. Its client marks each
// player's panel in the stock top bar while it plays that player's voice, and
// the marks stay while a mod hides the top bar, so the reader takes them there.
// A player is known by the name the top bar shows, the same name the server
// holds for their connection.

import { type PanelTree, topOf } from './panel.js'

/** voiceMarks are the classes the top bar keeps on a player it plays. */
const voiceMarks = ['VoiceActive', 'PartyVoiceActive']

/** VoicePanel is the part of a game panel the reader touches. */
export interface VoicePanel
  extends
    Pick<PanelTree<VoicePanel>, 'IsValid' | 'FindChildTraverse'>,
    Partial<
      Pick<
        PanelTree<VoicePanel>,
        'BHasClass' | 'GetParent' | 'FindChildrenWithClassTraverse'
      >
    > {
  readonly text?: string
}

/**
 * holdSeconds is how long a name stays heard after its mark goes off, so a
 * pause between words does not blink what shows it.
 */
export const holdSeconds = 0.8

/** rescanReads is the reads between walks for the top bar's player panels. */
const rescanReads = 10

/**
 * Voices reads who the player hears from the top bar in the interface root
 * sits in. Each read returns the names heard now or within holdSeconds.
 */
export class Voices {
  private topBar: VoicePanel | null = null
  /** players are the top bar's player panels, from the last walk. */
  private players: VoicePanel[] = []
  private reads = 0
  /** last holds when each heard name's mark was last on, in seconds. */
  private readonly last = new Map<string, number>()

  constructor(private readonly root: VoicePanel) {}

  /** count is how many players the top bar showed at the last read. */
  get count(): number {
    return this.players.length
  }

  /**
   * read takes the top bar's marks at time now, in seconds, and returns the
   * names heard. It returns none while no top bar is found.
   */
  read(now: number): ReadonlySet<string> {
    // Find the top bar, and walk it for player panels now and then, since
    // players join and the game rebuilds its HUD.
    if (!this.topBar?.IsValid()) {
      this.topBar = topOf(this.root).FindChildTraverse('TopBar')
      this.players = []
    }
    const due = this.reads++ % rescanReads === 0
    const whole = this.players.every((player) => player.IsValid())
    if (this.topBar && (due || !whole)) {
      this.players = topBarPlayers(this.topBar)
    }

    // Note the names marked now, then forget those past the hold.
    for (const player of this.players) {
      const marked =
        player.IsValid() && voiceMarks.some((mark) => player.BHasClass?.(mark))
      const name = marked ? playerName(player) : ''
      if (name) this.last.set(name, now)
    }
    for (const [name, at] of this.last) {
      if (now - at > holdSeconds) this.last.delete(name)
    }
    return new Set(this.last.keys())
  }
}

/**
 * topBarPlayers returns the top bar's player panels: the parent of each voice
 * bar the player layout carries.
 */
export function topBarPlayers(topBar: VoicePanel): VoicePanel[] {
  const bars = topBar.FindChildrenWithClassTraverse?.('VoiceBar') ?? []
  return bars.flatMap((bar) => bar.GetParent?.() ?? [])
}

/** playerName reads the name a top bar player panel shows. */
function playerName(player: VoicePanel): string {
  const [label] = player.FindChildrenWithClassTraverse?.('PlayerName') ?? []
  return label?.text?.trim() ?? ''
}
