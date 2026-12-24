// Where a context menu goes beside its anchor: the first side in the anchor's
// order that has room for it.

const sides = ['right', 'left', 'bottom', 'top'] as const

/** Side is where a menu sits beside its anchor. */
export type Side = (typeof sides)[number]

const opposite: Record<Side, Side> = {
  right: 'left',
  left: 'right',
  bottom: 'top',
  top: 'bottom',
}

/** Size is a box's extent, in the stage's units. */
export interface Size {
  readonly width: number
  readonly height: number
}

/** Point is a position on the stage, in the stage's units. */
export interface Point {
  readonly x: number
  readonly y: number
}

/** Box is a panel's place and size on the stage. */
export interface Box extends Point, Size {}

function isSide(value: string): value is Side {
  return (sides as readonly string[]).includes(value)
}

/**
 * positionOrder is the sides a menu tries, from the anchor's
 * contextMenuPosition. An empty value is the game's default: right, left,
 * bottom, then top. A shorter list tries each named side, then its
 * opposite, then the rest of that default.
 */
export function positionOrder(specified: string | undefined): Side[] {
  const named = (specified ?? '').trim().split(/\s+/).filter(isSide)
  return [
    ...new Set([...named, ...named.map((side) => opposite[side]), ...sides]),
  ]
}

/**
 * placeMenu is where a menu of size menu goes beside anchor: the first side
 * in the anchor's order on which it fits on screen, or the first side when
 * none fits.
 */
export function placeMenu(
  position: string | undefined,
  anchor: Box,
  menu: Size,
  screen: Size,
): Point {
  const order = positionOrder(position)
  const side =
    order.find((each) => fits(at(each, anchor, menu), menu, screen)) ??
    order[0] ??
    'right'
  return at(side, anchor, menu)
}

function at(side: Side, anchor: Box, menu: Size): Point {
  switch (side) {
    case 'right':
      return { x: anchor.x + anchor.width, y: anchor.y }
    case 'left':
      return { x: anchor.x - menu.width, y: anchor.y }
    case 'bottom':
      return { x: anchor.x, y: anchor.y + anchor.height }
    case 'top':
      return { x: anchor.x, y: anchor.y - menu.height }
  }
}

function fits(spot: Point, menu: Size, screen: Size): boolean {
  return (
    spot.x >= 0 &&
    spot.y >= 0 &&
    spot.x + menu.width <= screen.width &&
    spot.y + menu.height <= screen.height
  )
}
