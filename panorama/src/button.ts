// The game's HUD style sheet styles every stock Button panel: a #999999 fill
// (Button in hud.css) and a 4px white border while the pointer is over it
// (Button:hover). A button the drawing makes sits under the HUD, so without
// inline values of its own it rests grey, grows by 8px on hover and pushes its
// neighbors aside. An inline value outranks the sheet.

/**
 * buttonRest is the inline style every Button panel the drawing makes starts
 * from, so the HUD sheet's fill and hover border never reach it: a button rests
 * like a plain panel, with no fill and no border. A button's own fill and
 * border, from its node's style or hover, are written over it.
 */
export const buttonRest: Readonly<Record<string, string>> = {
  backgroundColor: 'none',
  border: '0px none',
}
