import type { ElementContent } from 'hast'
import type { Root, RootContent } from 'mdast'

const types = new Set([
  'Vector',
  'Angles',
  'Lane',
  'Pawn',
  'PlayerScore',
  'BotOptions',
  'Ability',
  'AbilityOptions',
  'CameraOptions',
  'CameraParam',
  'SoundOptions',
  'SoundField',
  'SoundValue',
  'SoundEntity',
  'CueRule',
  'Entity',
  'WorldObject',
  'TextOptions',
  'TextAlign',
  'TextVerticalAlign',
  'ModelOptions',
  'ParticleOptions',
  'ParticlePoint',
  'ParticleAnchor',
  'FogOptions',
  'PrecacheOptions',
  'EntityClassName',
  'FieldType',
  'FieldValue',
])

function linked(text: string): ElementContent[] {
  return text
    .split(/(\b[A-Z]\w*\b)/)
    .filter(Boolean)
    .map((value) => {
      const page = types.has(value)
        ? 'sdk-types'
        : ['Player', 'Connection', 'Buttons'].includes(value)
          ? 'game-types'
          : undefined
      if (!page) return { type: 'text', value }
      return {
        type: 'element',
        tagName: 'a',
        properties: { href: '/reference/' + page + '#' + value.toLowerCase() },
        children: [{ type: 'text', value }],
      }
    })
}

/** Keep each argument together when a long declaration wraps. */
function signature(value: string): ElementContent[] {
  // Only method declarations need a bold name and grouped arguments.
  const open = value.indexOf('(')
  const close = value.lastIndexOf(')')
  if (open < 1 || close < open || !/^[\w.:]+$/.test(value.slice(0, open)))
    return linked(value)
  const children: ElementContent[] = [
    {
      type: 'element',
      tagName: 'b',
      properties: {},
      children: [{ type: 'text', value: value.slice(0, open) }],
    },
    { type: 'text', value: '(' },
  ]

  // Keep spaces outside the spans so browsers can break at commas.
  const args = value.slice(open + 1, close)
  if (args) {
    for (const part of args.split(/(?<=,) /)) {
      if (children.length > 2) children.push({ type: 'text', value: ' ' })
      children.push({
        type: 'element',
        tagName: 'span',
        properties: { className: ['argument'] },
        children: linked(part),
      })
    }
  }
  return [...children, ...linked(value.slice(close))]
}

/** Keep signatures searchable as plain code. Emphasize the call name in HTML. */
export function remarkSignatures() {
  return (tree: Root): void => visit(tree.children, false)
}

function visit(nodes: RootContent[], members: boolean): void {
  for (const node of nodes) {
    if (members && node.type === 'inlineCode') {
      node.data = { ...node.data, hChildren: signature(node.value) }
    }
    if ('children' in node) {
      const group =
        node.type === 'mdxJsxFlowElement' &&
        node.attributes.some(
          (attr) =>
            attr.type === 'mdxJsxAttribute' &&
            attr.name === 'className' &&
            typeof attr.value === 'string' &&
            attr.value.split(' ').includes('api-members'),
        )
      visit(node.children, members || group)
    }
  }
}
