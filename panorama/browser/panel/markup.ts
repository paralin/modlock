// A label's markup, as the game reads the HTML of a label with html="true".

import { PanelStyle } from '../style/panel-style.js'

/** AddPicture makes the panel that shows the image at source in a label. */
export type AddPicture = (source: string) => HTMLElement

/** kept are the tags the game reads in a label. */
const kept = new Set(
  'img a b i em strong u span font br p ul ol li h1 h2 h3 h4 h5 h6'.split(' '),
)

/** blocks matches the tags that start a line and end it. */
const blocks = 'p, ul, ol, li, h1, h2, h3, h4, h5, h6'

/**
 * markupNodes reads a label's markup into the nodes the label shows. Each img
 * becomes a panel of its own, which the style sheets size by its class, and
 * every other element takes the text styles its class has in them. The game
 * drops a style attribute, shows a tag it does not know as the text inside, and
 * leaves a script out. Nothing else of the markup reaches the page either, since
 * it may hold a name a player chose.
 */
export function markupNodes(markup: string, addPicture: AddPicture): Node[] {
  // Read it in a template, which loads and runs nothing, and whose content no
  // name in the markup can hide as it can a document's body.
  const template = document.createElement('template')
  template.innerHTML = markup.replace(/^[ \t\r\n]+/, '')
  const { content } = template

  // Take the names away, since a field's would hide what its form can do.
  const named = ':is([name], [id]):not(form)'
  for (const each of content.querySelectorAll(named)) {
    each.removeAttribute('name')
    each.removeAttribute('id')
  }

  // Drop the tags the game does not know.
  for (const each of content.querySelectorAll('*')) {
    if (each.matches('script, style')) each.remove()
    else if (!(each instanceof HTMLElement) || !kept.has(each.localName))
      each.replaceWith(...each.childNodes)
  }
  content.normalize()

  // Make the pictures, and style the rest by class.
  for (const each of content.querySelectorAll('*')) {
    if (each instanceof HTMLImageElement) {
      const picture = addPicture(each.getAttribute('src') ?? '')
      picture.classList.add(...each.classList)
      each.replaceWith(picture)
      keepWord(keepJoined(picture))
    } else if (each instanceof HTMLElement) {
      for (const name of each.getAttributeNames())
        if (name !== 'class' && name !== 'color') each.removeAttribute(name)
      if (!each.classList.length) continue
      each.classList.add('words')
      new PanelStyle(each)
    }
  }
  spaceBlocks(content)
  return [...content.childNodes]
}

/**
 * spaceBlocks gives a label that starts with a paragraph no empty line above
 * it, and one that ends with a block an empty line below, as the game does.
 */
function spaceBlocks(content: DocumentFragment): void {
  const { firstChild: first, lastChild: last } = content
  if (first instanceof HTMLParagraphElement) first.style.marginTop = '0px'
  if (last instanceof HTMLElement && last.matches(blocks))
    content.append(document.createElement('br'))
}

/**
 * keepJoined keeps a picture on the line of a word that a word joiner ties to
 * its end, where a browser may break all the same. It returns the picture, or
 * the run that now holds both.
 */
function keepJoined(picture: HTMLElement): HTMLElement {
  // Find the word, if one is tied to the picture.
  const after = picture.nextSibling
  if (!(after instanceof Text) || !after.data.startsWith('\u2060'))
    return picture

  // Put both in a run that does not break.
  const end = after.data.search(/\s/)
  if (end > 0) after.splitText(end)
  const run = document.createElement('span')
  run.className = 'unbroken'
  picture.replaceWith(run)
  run.append(picture, after)
  return run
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
