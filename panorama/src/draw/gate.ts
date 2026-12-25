// Some nodes show by what the game does: one that hides in chat gives way
// while the game's chat box is open, which shows the chat history itself, and
// one that follows a voice shows while its player is heard. The game marks
// both with classes and says nothing as they change, so Gates reads them each
// tenth of a second while such a node is drawn.

import { Voices } from '../stock/voice.js'
import { now } from './clock.js'
import type { Drawn } from './drawn.js'
import type { Panel, Panorama } from './panel.js'

/**
 * followTick is how often the drawing reads the chat box and the voice marks
 * while a node that follows them is drawn, in seconds.
 */
const followTick = 0.1

/** nobody is the names heard where no node follows a voice. */
const nobody: ReadonlySet<string> = new Set()

/** CHAT_BOX is the id of the game's chat box, a CitadelChat, in its HUD. */
const CHAT_BOX = 'Chat'

/**
 * CHAT_OPEN is the class the game keeps on its chat box while the player
 * types in it and reads its history.
 */
export const CHAT_OPEN = 'ChatExpanded'

/**
 * findChatBox returns the game's chat box in the interface panel sits in, or
 * null where there is none.
 */
function findChatBox(panel: Panel): Panel | null {
  let top = panel
  for (let up = top.GetParent?.(); up; up = up.GetParent?.()) top = up
  const box = top.FindChildTraverse(CHAT_BOX)
  return box?.paneltype === 'CitadelChat' ? box : null
}

/** Gates shows and hides the nodes that follow the chat box or a voice. */
export class Gates {
  /** nodes are the drawn nodes the player's game shows or hides. */
  private nodes: readonly Drawn[] = []

  /** chatBox is the game's chat box, once found. */
  private chatBox: Panel | null = null

  /** voices reads who the player hears, once a node follows a voice. */
  private voices: Voices | null = null

  /** following is true while the next read is scheduled. */
  private following = false

  constructor(
    private readonly panorama: Panorama,
    private readonly parent: Panel,
  ) {}

  /** hold takes the nodes the last draw gated and shows them as the game is now. */
  hold(nodes: readonly Drawn[]): void {
    this.nodes = nodes
    this.follow()
  }

  /**
   * follow shows or hides each gated node. It reads again shortly while a
   * node follows a voice, or while one hides in chat and the chat box is
   * found.
   */
  private follow(): void {
    // Nothing gated: nothing to read.
    const gated = this.nodes.filter((each) => each.panel.IsValid())
    if (gated.length === 0) return

    // Read the chat box, finding it again once the game rebuilt it, and the
    // voice marks, each only where a node follows it.
    const chat = gated.some((each) => each.hideInChat)
    if (chat && !this.chatBox?.IsValid()) {
      this.chatBox = findChatBox(this.parent)
    }
    const open = chat && (this.chatBox?.BHasClass?.(CHAT_OPEN) ?? false)
    const voice = gated.some((each) => each.speaking !== '')
    const heard = voice
      ? (this.voices ??= new Voices(this.parent)).read(now())
      : nobody
    for (const each of gated) {
      const shown =
        !(each.hideInChat && open) &&
        (each.speaking === '' || heard.has(each.speaking))
      if (each.panel.visible !== shown) each.panel.visible = shown
    }

    // Read again shortly, while there is something to read.
    if (this.following || !this.panorama.Schedule) return
    if (!voice && !this.chatBox) return
    this.following = true
    this.panorama.Schedule(followTick, () => {
      this.following = false
      this.follow()
    })
  }
}

/** isGated reports whether a node follows the chat box or a voice. */
export function isGated(node: Drawn): boolean {
  return node.hideInChat || node.speaking !== ''
}
