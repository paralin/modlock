// The looks stock controls start from. A panel the drawing makes sits under the
// HUD, where the sheets that dress the game's own controls either miss it or
// dress it wrongly, so each control wears these inline, under its mod's style.

/**
 * buttonRest is the inline style every Button panel the drawing makes starts
 * from: a button rests like a plain panel, with no fill and no border. The
 * game's HUD style sheet gives every stock Button a #999999 fill (Button in
 * hud.css) and a 4px white border while the pointer is over it (Button:hover),
 * so without inline values of its own a button rests grey, grows by 8px on
 * hover and pushes its neighbors aside. An inline value outranks the sheet,
 * and a button's own fill and border, from its node's style or hover, are
 * written over it.
 */
export const buttonRest: Readonly<Record<string, string>> = {
  backgroundColor: 'none',
  border: '0px none',
}

/**
 * entryLook is the game's own text box, which a text entry wears under its
 * mod's style. The stock styles that draw the box, and hide the placeholder
 * under typed text, reach no panel the drawing makes, so a bare entry would
 * show only small unboxed text.
 */
export const entryLook: Record<string, string> = {
  width: '352px',
  height: '44px',
  padding: '8px 12px 8px 12px',
  backgroundColor: 'rgba(26, 26, 26, 0.900)',
  border: '2px solid rgba(198, 198, 198, 0.200)',
  borderRadius: '4px',
  color: 'rgba(255, 239, 215, 1.000)',
  fontSize: '18px',
  fontWeight: 'semi-bold',
  whiteSpace: 'nowrap',
  textOverflow: 'clip',
}

/** entryFocused brightens a text entry's border while it holds the keyboard. */
export const entryFocused: Record<string, string> = {
  border: '2px solid rgba(255, 239, 215, 0.700)',
}

/** entryDisabled dims a text entry that takes no edits. */
export const entryDisabled: Record<string, string> = {
  backgroundColor: 'rgba(26, 26, 26, 0.500)',
  color: 'rgba(255, 239, 215, 0.500)',
}

/** documentInputLook stacks a document's entry, button and status line. */
export const documentInputLook: Record<string, string> = {
  width: '360px',
  height: 'fit-children',
  flowChildren: 'down',
}

/** documentOutputLook is a text box that wraps its text and scrolls. */
export const documentOutputLook: Record<string, string> = {
  ...entryLook,
  height: '130px',
  whiteSpace: 'normal',
  overflow: 'squish scroll',
}
