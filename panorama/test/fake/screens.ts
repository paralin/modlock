// Screens more than one test file draws.

import { Screen } from '../../../src/wasm/ui/ui.pb.js'
import { screen } from './panorama.js'

/** menuScreen draws the same native controls across ordinary screen revisions. */
export function menuScreen(
  mode: string,
  openRequest = 0,
  control = '41',
): Screen {
  return screen(
    { id: '', children: ['surface'] },
    {
      id: 'surface',
      kind: 'KIND_MENU',
      menu: { mode, openRequest, openLabel: 'Settings' },
      children: ['close', 'go', 'form', 'output'],
    },
    { id: 'close', kind: 'KIND_MENU_CLOSE' },
    { id: 'go', kind: 'KIND_BUTTON' },
    { id: 'form', kind: 'KIND_DOCUMENT_INPUT', documentInput: { control } },
    {
      id: 'output',
      kind: 'KIND_DOCUMENT_OUTPUT',
      documentText: '雪🙂\n<b>Teaching text</b>',
    },
  )
}
