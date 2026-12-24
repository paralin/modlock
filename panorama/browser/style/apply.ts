import { gradient } from './gradient.js'
import { clip, filter, wash } from './image.js'
import { applyMargin } from './margin.js'
import { camel, kebab } from './names.js'
import { lineRatio, shrink } from './font.js'

/** weights maps Panorama's font weights to CSS's. */
const weights: Record<string, string> = {
  thin: '100',
  light: '300',
  normal: '400',
  medium: '500',
  'semi-bold': '600',
  bold: '700',
  black: '900',
}

/**
 * applyStyle translates one Panorama style property, named in either case the
 * engine accepts, into CSS.
 */
export function applyStyle(
  element: HTMLElement,
  property: string,
  value: string,
): void {
  const css = element.style
  const name = camel(property)
  switch (name) {
    case 'flowChildren': {
      element.classList.remove(
        'flow-none',
        'flow-down',
        'flow-up',
        'flow-right',
        'flow-left',
        'flow-right-wrap',
        'flow-down-wrap',
        'flow-up-wrap',
        'flow-left-wrap',
      )
      element.classList.add(`flow-${value || 'none'}`)
      return
    }
    case 'horizontalAlign':
    case 'verticalAlign': {
      const key = name === 'horizontalAlign' ? 'ha' : 'va'
      if (value) element.dataset[key] = value
      else delete element.dataset[key]
      return
    }
    case 'width':
    case 'height': {
      const grow = /^fill-parent-flow\(\s*([\d.]+)\s*\)$/.exec(value)
      element.classList.toggle(`grow-${name}`, !!grow)
      if (grow) {
        css.setProperty('--grow', grow[1] ?? '1')
        css.removeProperty(name)
      } else {
        css.setProperty(name, value === 'fit-children' ? '' : value)
      }
      return
    }
    case 'overflow': {
      const [x = '', y = x] = value.split(/\s+/)
      const map = (part: string) =>
        part === 'scroll' ? 'auto' : part === 'noclip' ? 'visible' : 'hidden'
      css.overflowX = value ? map(x) : ''
      css.overflowY = value ? map(y) : ''
      return
    }
    case 'x':
    case 'y': {
      // A panel outside its parent's flow sits at its offset.
      const side = name === 'x' ? 'left' : 'top'
      if (value) {
        css.position = 'absolute'
        css[side] = value
      } else {
        css.removeProperty(side)
        if (
          !element.classList.contains('ignore-parent-flow') &&
          !css.left &&
          !css.top
        ) {
          css.removeProperty('position')
        }
      }
      return
    }
    case 'textShadow': {
      // Panorama adds a strength term after the blur radius.
      css.textShadow = value.replace(/^(\S+ \S+ \S+) [\d.]+ (\S+)$/, '$1 $2')
      return
    }
    case 'textOverflow': {
      element.classList.toggle('ellipsis', value === 'ellipsis')
      element.classList.toggle('shrink', value === 'shrink')
      shrink(element)
      return
    }
    case 'fontFamily': {
      css.fontFamily = value
      lineRatio(element, value)
      return
    }
    case 'fontSize': {
      css.fontSize = value
      element.dataset.fontSize = value
      shrink(element)
      return
    }
    case 'brightness':
    case 'saturation':
    case 'contrast':
    case 'blur': {
      filter(element, name === 'saturation' ? 'saturate' : name, value)
      return
    }
    case 'fontWeight': {
      css.fontWeight = weights[value] ?? value
      return
    }
    case 'backgroundColor': {
      css.background = value === 'none' ? '' : gradient(value)
      return
    }
    case 'border': {
      css.border = value === '0px none' ? '' : value
      return
    }
    case 'preTransformRotate2d': {
      // CSS's rotate turns before the transform, as the game's does.
      css.rotate = value
      return
    }
    case 'transitionProperty': {
      css.transitionProperty = value.replace(
        /pre-transform-rotate2d/g,
        'rotate',
      )
      return
    }
    case 'clip': {
      clip(element, value)
      return
    }
    case 'visibility': {
      // Panorama's collapse hides the panel and every descendant, and
      // removes it from flow. CSS visibility is inherited and a child may
      // override it with visible, so the stand-in uses display:none.
      if (value === 'collapse') css.display = 'none'
      else css.removeProperty('display')
      css.removeProperty('visibility')
      return
    }
    case 'ignoreParentFlow': {
      // A panel that ignores its parent's flow is taken out of
      // flow-children and sits at its x/y offsets and margins.
      element.classList.toggle('ignore-parent-flow', value === 'true')
      return
    }
    case 'washColor':
      element.dataset.wash = value
      wash(element)
      return
    case 'soundOut':
      return
    case 'margin':
    case 'marginTop':
    case 'marginRight':
    case 'marginBottom':
    case 'marginLeft': {
      applyMargin(element, name, value)
      return
    }
    default:
      css.setProperty(kebab(name), value)
  }
}
