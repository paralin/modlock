import { expect, test } from 'bun:test'

import { fillPlaces, localize } from './places.js'

test('a label fills its dialog variable places', () => {
  // A place with a value fills, and one without stays as written.
  const values: Record<string, string> = { score: '3', hero: '7' }
  const lookup = (name: string) => values[name]
  expect(fillPlaces('{d:score} / {s:goal}', lookup)).toBe('3 / {s:goal}')
  expect(fillPlaces('{g:citadel_hero_name:hero}', lookup)).toBe('hero 7')

  // A bare token shows the panel's own values, and one with places fills them.
  expect(localize('#hud_score', { score: '3' }, lookup)).toBe('#hud_score 3')
  expect(localize('#hud_score', {}, lookup)).toBe('#hud_score')
  expect(localize('Score {d:score}', { score: '3' }, lookup)).toBe('Score 3')
})
