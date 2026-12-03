// The game's HUD style sheet gives every stock Button panel a 4px white border
// while the pointer is over it (Button:hover in hud.css). A button the drawing
// makes sits under the HUD, so without a border of its own it grows by 8px on
// hover and pushes its neighbors aside. An inline border outranks the sheet.

/**
 * buttonRest is the inline style every Button panel the drawing makes starts
 * from, so the HUD sheet's hover border never reaches it. A button's own
 * border, from its node's style or hover, is written over it.
 */
export const buttonRest: Readonly<Record<string, string>> = {
  border: '0px none',
}
