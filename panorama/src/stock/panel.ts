// The game's own panels as the stock guard sees them, and the ways it looks
// through them.

/** GuardPanel is the part of a game panel the guard uses. */
export interface GuardPanel {
  readonly id: string
  readonly paneltype: string
  visible: boolean
  hittest: boolean
  text?: string
  readonly style: Record<string, string | null>
  IsValid(): boolean
  FindChild(id: string): GuardPanel | null
  FindChildTraverse(id: string): GuardPanel | null
  FindChildrenWithClassTraverse(name: string): GuardPanel[]
  GetChildCount(): number
  GetChild(index: number): GuardPanel | null
  MoveChildAfter?(child: GuardPanel, after: GuardPanel): void
  BHasClass(name: string): boolean
  GetParent(): GuardPanel | null
  GetAttributeString(name: string, fallback: string): string
  SetAttributeString(name: string, value: string): void
  SetImage(path: string): void
  SetPanelEvent(event: string, handler: () => void): void
  ClearPanelEvent(event: string): void
  DeleteAsync(seconds: number): void
}

/** children returns panel's children. */
export function children(panel: GuardPanel): GuardPanel[] {
  const list: GuardPanel[] = []
  for (let index = 0; index < panel.GetChildCount(); index++) {
    const child = panel.GetChild(index)
    if (child) list.push(child)
  }
  return list
}

/**
 * inOrder returns the panels under root, at most depth levels down, that
 * wanted takes, in the order they sit, without looking inside them.
 */
export function inOrder(
  root: GuardPanel,
  depth: number,
  wanted: (panel: GuardPanel) => boolean,
): GuardPanel[] {
  const found: GuardPanel[] = []
  const walk = (panel: GuardPanel, levels: number) => {
    for (const child of children(panel)) {
      if (wanted(child)) found.push(child)
      else if (levels > 0) walk(child, levels - 1)
    }
  }
  walk(root, depth)
  return found
}

/** ICON_DEPTH bounds how deep under an icon or its pips a panel is looked for. */
const ICON_DEPTH = 8

/** firstWithClass returns the first panel in an icon or its pips with class name. */
export function firstWithClass(
  root: GuardPanel,
  name: string,
): GuardPanel | null {
  return inOrder(root, ICON_DEPTH, (panel) => panel.BHasClass(name))[0] ?? null
}

/** top returns the root of the interface panel sits in. */
export function top(panel: GuardPanel): GuardPanel {
  let root = panel
  for (let up = root.GetParent(); up; up = up.GetParent()) root = up
  return root
}

/** rgbaColor formats a packed 0xRRGGBBAA color as a CSS rgba() string. */
export function rgbaColor(value: number): string {
  // Unpack each 8-bit channel from the big-endian RGBA word.
  const red = (value >>> 24) & 0xff
  const green = (value >>> 16) & 0xff
  const blue = (value >>> 8) & 0xff
  const alpha = (value & 0xff) / 255
  return `rgba(${red}, ${green}, ${blue}, ${alpha.toFixed(3)})`
}
