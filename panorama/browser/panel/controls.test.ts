import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { afterAll, expect, test } from 'bun:test'

import {
  bound,
  control,
  increment,
  isNumberField,
  numberField,
  setBound,
  setIncrement,
} from './controls.js'

// A control is made on the page's document. This module keeps none of the
// page, so the test's own does not reach the other files' tests.
GlobalRegistrator.register()
afterAll(() => GlobalRegistrator.unregister())

/** entry makes a number entry and returns what a player uses of it. */
function entry(properties: Record<string, string> = {}) {
  const element = control('NumberEntry', properties)!
  const field = numberField(element)!
  const [plus, minus] = element.querySelectorAll('button')
  const typed: string[] = []
  element.addEventListener('input', () => typed.push(field.value))
  const clicks: Event[] = []
  element.addEventListener('click', (event) => clicks.push(event))
  return { field, plus: plus!, minus: minus!, typed, clicks }
}

test('a number entry steps by its increment within its bounds', () => {
  const { field, plus, minus, typed, clicks } = entry({
    min: '1',
    max: '6',
    increment: '2',
    value: '3',
  })
  plus.click()
  plus.click()
  minus.click()
  minus.click()
  minus.click()
  expect(typed).toEqual(['5', '6', '4', '2', '1'])

  // A step is an edit of the field, not a click on the entry.
  expect(clicks).toEqual([])
  expect(field.value).toBe('1')
})

test('a blank number entry steps from its minimum, or zero', () => {
  const bounded = entry({ min: '10', max: '20' })
  expect(bounded.field.value).toBe('')
  bounded.plus.click()
  expect(bounded.field.value).toBe('11')

  const free = entry()
  free.minus.click()
  expect(free.field.value).toBe('-1')

  // What is not a number counts as zero.
  free.field.value = 'abc'
  free.plus.click()
  expect(free.field.value).toBe('1')
})

test('a number entry steps by one when its increment is no step', () => {
  for (const step of ['0', '-3', 'x']) {
    const { field, plus } = entry({ increment: step, value: '4' })
    plus.click()
    expect([step, field.value]).toEqual([step, '5'])
  }
})

test('bounds and steps read alike on a slider and a number entry', () => {
  const slider = control('Slider', { max: '5' }) as HTMLInputElement
  const { field } = entry({ max: '5' })
  for (const each of [slider, field]) {
    expect([bound(each, 'min'), bound(each, 'max')]).toEqual([0, 5])
    setBound(each, 'min', -2)
    setIncrement(each, 0.5)
    expect([bound(each, 'min'), increment(each)]).toEqual([-2, 0.5])
  }

  // Zero makes a slider smooth, and a number entry step by one.
  setIncrement(slider, 0)
  setIncrement(field, 0)
  expect([increment(slider), increment(field)]).toEqual([0, 1])
  expect(slider.step).toBe('any')
})

test('each type of panel gets its own form element', () => {
  const text = control('TextEntry', { maxchars: '12', placeholder: 'Name' })
  expect(text).toMatchObject({ maxLength: 12, placeholder: 'Name' })
  expect(control('TextEntry', {})).toMatchObject({ maxLength: 100 })
  expect(control('Slider', {})).toMatchObject({ min: '0', max: '1' })
  expect(control('ToggleButton', { text: 'On' })?.textContent).toBe('On')
  expect(control('Label', { text: 'On' })).toBeUndefined()

  // Only a number entry's text field keeps the browser's paste menu.
  expect(isNumberField(entry().field)).toBe(true)
  expect(isNumberField(entry().plus)).toBe(false)
  expect(isNumberField(null)).toBe(false)
})
