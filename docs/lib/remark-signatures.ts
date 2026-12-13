import type { Root, RootContent } from 'mdast'

/** Keep signatures searchable as plain code. Emphasize the call name in HTML. */
export function remarkSignatures() {
  return (tree: Root): void => visit(tree.children, false)
}

function visit(nodes: RootContent[], members: boolean): void {
  for (const node of nodes) {
    if (members && node.type === 'inlineCode') {
      const open = node.value.indexOf('(')
      if (open > 0 && /^[\w.:]+$/.test(node.value.slice(0, open))) {
        node.data = {
          ...node.data,
          hChildren: [
            {
              type: 'element',
              tagName: 'b',
              properties: {},
              children: [{ type: 'text', value: node.value.slice(0, open) }],
            },
            { type: 'text', value: node.value.slice(open) },
          ],
        }
      }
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
