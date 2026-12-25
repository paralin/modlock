// The bridge reads the local player's screen from the controller on loopback.
// Deadlock loads only https pages into HTML panels, so the panel loads a relay
// page from an https origin that reaches the controller and streams each
// screen into its title in acknowledged parts.

import { Screen } from '../../../src/wasm/ui/ui.pb.js'
import { unpackBytes } from '../packed.js'

/**
 * titlePrefix marks a part of a packed screen in the state page's title:
 * "<prefix><id>:<offset>:<total>:<sequence>:<chunk>", with the offset and
 * total counted in characters.
 */
const titlePrefix = 'modlock:frame:'

/**
 * linePrefix marks a part of any other line the relay streams, as JSON. The
 * relay sends the line "alive" every few seconds while the server lists the
 * player and the screen is unchanged, so the renderer can tell a quiet stream
 * from one gone dead.
 */
const linePrefix = 'modlock:snapshot:'

/** aliveLine is the relay's keepalive. */
const aliveLine = 'alive'

/** loadDeadline is how long a page may take to load before it is loaded again. */
const loadDeadline = 10

/** Bridge connects the renderer to the controller through a relay page. */
export class Bridge {
  /** parts holds the parts of the screen arriving now. */
  private parts: { id: number; total: number; text: string } | null = null
  /** lastTitle is the last part read; navigating to a fragment repeats it. */
  private lastTitle = ''
  /** loading is the deadline of the state page's load, if it is loading. */
  private loading: number | undefined
  /** acked flips with each acknowledgment, between the fragments #0 and #1. */
  private acked = false

  constructor(
    private readonly statePanel: Panel,
    private readonly stateURL: string,
    private readonly show: (screen: Screen | null) => void,
    private readonly alive: () => void = () => {},
  ) {
    // Registering the navigation event lets the panel navigate.
    $.RegisterEventHandler('HTMLStartRequest', statePanel, () => false)
    $.RegisterEventHandler('HTMLTitle', statePanel, (_: never, title: string) =>
      this.read(title),
    )
    this.load()
  }

  /** load loads the state page, and loads it again if no title arrives in time. */
  private load(): void {
    this.statePanel.SetURL(this.stateURL)
    this.loading = $.Schedule(loadDeadline, () => {
      this.loading = undefined
      this.load()
    })
  }

  /** acknowledge tells the page the title was read, so it sends the next. */
  private acknowledge(): void {
    this.acked = !this.acked
    this.statePanel.SetURL(`${this.stateURL}#${this.acked ? 1 : 0}`)
  }

  /** read takes one state title: a part of a screen, or the page's status. */
  private read(title: string): boolean {
    // A title means the page loaded; cancel its load deadline.
    if (this.loading !== undefined) {
      $.CancelScheduled(this.loading)
      this.loading = undefined
    }

    // A status title means the stream is not delivering; drop the screen
    // when it ended.
    const line = title.startsWith(linePrefix)
    if (!line && !title.startsWith(titlePrefix)) {
      this.parts = null
      this.lastTitle = ''
      if (title === '') this.show(null)
      return false
    }

    // Read each part of a line or a screen once.
    if (title === this.lastTitle) return false
    this.lastTitle = title
    if (line) this.readLine(title.slice(linePrefix.length))
    else this.readPart(title.slice(titlePrefix.length))
    return false
  }

  /**
   * readLine reads a line that is no screen, such as the keepalive. It is
   * acknowledged like a part, so the page reads on.
   */
  private readLine(line: string): void {
    this.acknowledge()
    try {
      const part = JSON.parse(line) as { chunk?: unknown }
      if (part.chunk === aliveLine) this.alive()
    } catch {
      $.Msg('[Modlock] could not read a line from the relay')
    }
  }

  /** readPart reads one part of a screen, and draws the screen it completes. */
  private readPart(part: string): void {
    // Join it to its screen. The page times out a part left unacknowledged and
    // sends the screen again.
    let screen: Screen | null
    try {
      screen = this.join(part)
    } catch (error) {
      $.Msg('[Modlock] could not read the screen: ', String(error))
      this.parts = null
      return
    }

    // Draw the complete screen.
    if (!screen) return
    try {
      this.show(screen)
    } catch (error) {
      $.Msg('[Modlock] could not draw the screen: ', String(error))
    }
  }

  /**
   * join adds a part to the screen it belongs to and acknowledges it, and
   * returns the screen once whole, or null while more is to come. The relay
   * waits for the fragment to change; two fixed fragments keep the panel's
   * history from growing with each part. It throws on a part it cannot place.
   */
  private join(part: string): Screen | null {
    // Read the part's place. A screen with nothing on it, as after the player
    // leaves, packs to no characters and arrives as one empty part.
    const fields = part.split(':', 4)
    const [id, offset, total] = fields.map(Number)
    const chunk = part.slice(fields.join(':').length + 1)
    if (fields.length !== 4 || !id || total === undefined || !(total >= 0)) {
      throw new Error('a part of the screen is malformed')
    }

    // Add it where the parts before it end.
    if (offset === 0) this.parts = { id, total, text: '' }
    const parts = this.parts
    if (!parts || parts.id !== id || parts.text.length !== offset) {
      throw new Error('a part of the screen is missing')
    }
    parts.text += chunk
    this.acknowledge()

    // Unpack the whole screen.
    if (parts.text.length < parts.total) return null
    this.parts = null
    const bytes = unpackBytes(parts.text)
    if (!bytes) throw new Error('the screen is not packed bytes')
    return Screen.fromBinary(bytes)
  }
}
