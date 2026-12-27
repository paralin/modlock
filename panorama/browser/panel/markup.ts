// A label's markup, as the game reads the HTML of a label with html="true".

import { PanelStyle } from '../style/panel-style.js'

/** AddPicture makes the panel that shows the image at source in a label. */
export type AddPicture = (source: string) => HTMLElement

/**
 * markupNodes reads a label's markup into the nodes the label shows. Each img
 * becomes a panel of its own, which the style sheets size by its class, and
 * every other element takes the text styles its class has in them. The game
 * drops a style attribute.
 */
export function markupNodes(markup: string, addPicture: AddPicture): Node[] {
  // Read it in a document that loads nothing, since a browser cannot fetch an
  // image by its game path.
  const { body } = new DOMParser().parseFromString(markup, 'text/html')
  for (const each of body.querySelectorAll('*')) {
    if (each instanceof HTMLImageElement) {
      const picture = addPicture(each.getAttribute('src') ?? '')
      picture.classList.add(...each.classList)
      each.replaceWith(picture)
      keepWord(picture)
    } else if (each instanceof HTMLElement) {
      each.removeAttribute('style')
      if (!each.classList.length) continue
      each.classList.add('words')
      new PanelStyle(each)
    }
  }
  return [...body.childNodes]
}

/**
 * keepWord keeps a picture on the line of the word before it, as the game does
 * though a space comes between them.
 */
function keepWord(picture: HTMLElement): void {
  // Find the text before the picture, out of the elements it starts.
  let first: Node = picture
  while (!first.previousSibling && first.parentElement?.localName === 'span')
    first = first.parentElement
  const before = first.previousSibling
  if (!(before instanceof Text)) return

  // Put its last word and what follows it in a run that does not break there.
  const start = before.data.search(/\S+[ ]*$/)
  if (start < 0) return
  const run = document.createElement('span')
  run.className = 'unbroken'
  const word = before.splitText(start)
  word.replaceWith(run)
  run.append(word, first)
}
