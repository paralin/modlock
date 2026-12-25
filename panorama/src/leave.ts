// A Modlock server changes replicated console variables on its players, and a
// client keeps them when it disconnects: it reverts them only when it next
// connects to a remote server, and its own local games, such as the hideout,
// read the same variables. So the server undoes them as it releases a player.
// The stock Leave button disconnects at once, before the server hears of it.
// While a screen is live, the renderer puts its own Leave in the escape menu
// in the stock one's place: a press asks the server to release the player,
// which restores the variables and then disconnects them. When no answer
// comes, the stock disconnect runs after LEAVE_FALLBACK_SECONDS.

import { clearVisibility } from './stock/visibility.js'

/** LEAVE_COMMAND is the console command that asks the server to release us. */
export const LEAVE_COMMAND = 'modlockleave'

/** LEAVE_FALLBACK_SECONDS is how long a press waits for the server. */
export const LEAVE_FALLBACK_SECONDS = 2

/** STOCK_LEAVE_ID is the escape menu's own Leave button. */
export const STOCK_LEAVE_ID = 'disconnect'

/** LEAVE_ID is the renderer's Leave button, the stock one's sibling. */
export const LEAVE_ID = 'ModlockLeave'

/** LeavePanel is the part of a game panel the Leave button uses. */
export interface LeavePanel {
  readonly style: Record<string, string | null>
  IsValid(): boolean
  GetParent(): LeavePanel | null
  FindChild(id: string): LeavePanel | null
  FindChildTraverse(id: string): LeavePanel | null
  MoveChildBefore(child: LeavePanel, before: LeavePanel): void
  SetPanelEvent(event: string, handler: () => void): void
  DeleteAsync(seconds: number): void
}

/** LeaveHost is what the Leave button reaches in the game. */
export interface LeaveHost {
  /** create makes a panel as $.CreatePanel does. */
  create(
    type: string,
    parent: LeavePanel,
    id: string,
    properties: Record<string, string>,
  ): LeavePanel
  /** command runs a console command, which reaches the server. */
  command(line: string): void
  /** disconnect leaves the game as the stock button does. */
  disconnect(): void
  /** Schedule runs callback once after seconds, as $.Schedule does. */
  Schedule(seconds: number, callback: () => void): void
}

/**
 * LeaveButton owns the renderer's Leave button and the stock one's
 * visibility. hold shows ours in place of the stock button; release deletes
 * ours and hands the stock button's visibility back to its style sheets.
 * Both are idempotent and find the panels by id each time, so a button an
 * earlier script left is released by the next one.
 */
export class LeaveButton {
  private leaving = false

  constructor(
    private readonly hud: LeavePanel,
    private readonly host: LeaveHost,
  ) {}

  /** hold puts our Leave in the escape menu, once the menu exists. */
  hold(): void {
    // Wait for the escape menu, then build our button once beside the stock one.
    const stock = this.hud.FindChildTraverse(STOCK_LEAVE_ID)
    const parent = stock?.GetParent()
    if (!stock?.IsValid() || !parent) return
    if (!parent.FindChild(LEAVE_ID)?.IsValid()) {
      const own = this.host.create('Button', parent, LEAVE_ID, {
        class: 'nav_menu_item primary',
      })
      this.host.create('Label', own, '', {
        class: 'menuButtonLabel',
        text: '#menu_disconnect',
      })
      own.SetPanelEvent('onactivate', () => {
        this.press()
      })
      parent.MoveChildBefore(own, stock)
    }
    stock.style.visibility = 'collapse'
  }

  /** release gives the escape menu back its own Leave. */
  release(): void {
    const stock = this.hud.FindChildTraverse(STOCK_LEAVE_ID)
    if (stock?.IsValid()) clearVisibility(stock)
    const own =
      stock?.GetParent()?.FindChild(LEAVE_ID) ??
      this.hud.FindChildTraverse(LEAVE_ID)
    if (own?.IsValid()) own.DeleteAsync(0)
  }

  /**
   * press asks the server to release the player. The server's disconnect
   * ends the game; until then a press does nothing more.
   */
  private press(): void {
    if (this.leaving) return
    this.leaving = true
    this.host.command(LEAVE_COMMAND)
    this.host.Schedule(LEAVE_FALLBACK_SECONDS, () => {
      this.host.disconnect()
    })
  }
}
