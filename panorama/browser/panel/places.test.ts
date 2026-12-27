import { expect, test } from 'bun:test'

import { fillPlaces, localize } from './places.js'

test('a label fills its dialog variable places', () => {
  // A place with a value fills, one without stays as written unless the caller
  // says otherwise, and a kind with no words shows its name.
  const values: Record<string, string | number> = { score: '3', hero: 7 }
  const lookup = (name: string) => values[name]
  expect(fillPlaces('{d:score} / {s:goal}', lookup)).toBe('3 / {s:goal}')
  expect(fillPlaces('{i:score}{s:goal}', lookup, undefined, () => '')).toBe('3')
  const format = (kind: string, value: string | number) =>
    kind === 'citadel_hero_name' ? `hero ${value}` : undefined
  const places = '{g:citadel_hero_name:hero} {g:other:hero}'
  expect(fillPlaces(places, lookup, format)).toBe('hero 7 other 7')

  // A bare token shows the panel's own values, and one with places fills them.
  expect(localize('#hud_score', { score: '3' }, lookup)).toBe('#hud_score 3')
  expect(localize('#hud_score', {}, lookup)).toBe('#hud_score')
  expect(localize('Score {d:score}', { score: '3' }, lookup)).toBe('Score 3')
})
