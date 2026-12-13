import type { Root, RootContent, PhrasingContent } from 'mdast'

/** Retain column labels when a narrow screen stacks the cells of each row. */
export function remarkTables() {
  return (tree: Root): void => labelTables(tree.children)
}

function labelTables(nodes: RootContent[]): void {
  for (const node of nodes) {
    if (node.type !== 'table') {
      if ('children' in node) labelTables(node.children)
      continue
    }

    // The first cell identifies the row. Wider tables need the other labels.
    const [heading, ...rows] = node.children
    if (heading.children.length < 3) continue
    const labels = heading.children.map((cell) =>
      cell.children.map(text).join(''),
    )
    for (const row of rows) {
      row.children.forEach((cell, index) => {
        if (index === 0 || !cell.children.length) return
        cell.data = {
          ...cell.data,
          hProperties: {
            ...cell.data?.hProperties,
            'data-column': labels[index],
          },
        }
      })
    }
  }
}

function text(node: PhrasingContent): string {
  if ('value' in node) return node.value
  return 'children' in node ? node.children.map(text).join('') : ''
}
