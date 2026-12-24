import type { Child, Component, UiElement } from './element.js'
import type { Props } from './types.gen.js'

// The JSX runtime a mod calls. Its declarations ship to mods, so it is apart
// from the layout in tree.ts, whose types use messages that do not ship.

/** fragment is the type of a component's element. */
export const fragment = 'fragment'

/**
 * jsx builds one element, rendering a component in place; the TypeScript
 * compiler calls it for JSX.
 */
export function jsx(
  type: string | Component<Props>,
  props: Props,
  key?: string | number,
): UiElement {
  const named = key === undefined ? undefined : String(key)
  if (typeof type === 'function') {
    return { type: fragment, props: { children: type(props) }, key: named }
  }
  return { type, props, key: named }
}

/** jsxs builds an element with several children, as jsx does. */
export const jsxs = jsx

/** Fragment groups children without a panel of its own. */
export function Fragment(props: { children?: Child }): Child {
  return props.children
}
