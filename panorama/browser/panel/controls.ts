// The form elements the stand-in draws a panel on, and the bounds and step each
// keeps. A slider's are its element's own. A number entry's field is text, so
// it keeps them as data.

/**
 * control returns the form element a panel of type draws on, made with
 * properties as the game makes it, or undefined for a plain panel.
 */
export function control(
  type: string,
  properties: Record<string, string>,
): HTMLElement | undefined {
  switch (type) {
    case 'TextEntry': {
      const entry = document.createElement('input')
      entry.maxLength = Number(properties.maxchars ?? 100)
      entry.placeholder = properties.placeholder ?? ''
      return entry
    }
    case 'Slider': {
      // A zero increment slides smoothly.
      const slider = document.createElement('input')
      slider.type = 'range'
      slider.min = properties.min ?? '0'
      slider.max = properties.max ?? '1'
      slider.step =
        Number(properties.increment) > 0 ? properties.increment! : 'any'
      return slider
    }
    case 'NumberEntry':
      return numberEntry(properties)
    case 'ToggleButton': {
      const toggle = document.createElement('button')
      toggle.textContent = properties.text ?? ''
      return toggle
    }
    case 'DropDown':
      return document.createElement('select')
    default:
      return undefined
  }
}

/**
 * numberEntry returns the game's number entry: a text field with stacked + and
 * - buttons, blank until a value is set, whose bounds and increment are kept as
 * data.
 */
function numberEntry(properties: Record<string, string>): HTMLElement {
  // Make the field and keep its bounds and increment.
  const field = document.createElement('input')
  field.type = 'text'
  field.inputMode = 'numeric'
  field.className = 'p-NumberEntryField'
  field.value = properties.value ?? ''
  if (properties.min !== undefined) field.dataset.min = properties.min
  if (properties.max !== undefined) field.dataset.max = properties.max
  field.dataset.increment =
    Number(properties.increment) > 0 ? properties.increment! : '1'

  // Make the buttons, which step the field and are no click on the entry.
  const buttons = document.createElement('span')
  buttons.className = 'p-NumberEntryButtons'
  for (const [sign, label] of [
    [1, '+'],
    [-1, '\u2212'],
  ] as const) {
    const button = document.createElement('button')
    button.type = 'button'
    button.className = 'p-NumberEntryStep'
    button.tabIndex = -1
    button.textContent = label
    button.addEventListener('click', (event) => {
      event.stopPropagation()
      stepNumberEntry(field, sign)
    })
    buttons.append(button)
  }

  // Lay the buttons beside the field.
  const entry = document.createElement('div')
  entry.append(field, buttons)
  return entry
}

/**
 * stepNumberEntry moves a number entry's field by its increment, within its
 * bounds, and raises the input event a typed edit raises. A blank field
 * starts from its minimum, or zero.
 */
function stepNumberEntry(field: HTMLInputElement, sign: 1 | -1) {
  // Read the step, the bounds and the current value from the field.
  const increment = Number(field.dataset.increment) || 1
  const min =
    field.dataset.min === undefined ? undefined : Number(field.dataset.min)
  const max =
    field.dataset.max === undefined ? undefined : Number(field.dataset.max)
  const typed = field.value.trim()
  const current = typed === '' ? (min ?? 0) : Number(typed)

  // Step, clamp to the bounds, and raise the edit.
  let next = (Number.isFinite(current) ? current : 0) + sign * increment
  if (min !== undefined && Number.isFinite(min)) next = Math.max(min, next)
  if (max !== undefined && Number.isFinite(max)) next = Math.min(max, next)
  field.value = String(next)
  field.dispatchEvent(new Event('input', { bubbles: true }))
}

/**
 * isNumberField is the text portion of a number entry. A right click there is
 * the browser's paste menu, not the entry's oncontextmenu.
 */
export function isNumberField(target: EventTarget | null): boolean {
  return (
    target instanceof Element && target.classList.contains('p-NumberEntryField')
  )
}

/** numberField returns the text field inside a number entry's element. */
export function numberField(entry: HTMLElement): HTMLInputElement | null {
  return entry.querySelector<HTMLInputElement>('input.p-NumberEntryField')
}

/** bound returns a field's lowest or highest value. */
export function bound(field: HTMLInputElement, name: 'min' | 'max'): number {
  return Number(isNumberField(field) ? (field.dataset[name] ?? 0) : field[name])
}

/** setBound sets a field's lowest or highest value. */
export function setBound(
  field: HTMLInputElement,
  name: 'min' | 'max',
  value: number,
): void {
  if (isNumberField(field)) field.dataset[name] = String(value)
  else field[name] = String(value)
}

/** increment returns how far one step moves a field, or 0 when it is smooth. */
export function increment(field: HTMLInputElement): number {
  const step = isNumberField(field) ? field.dataset.increment : field.step
  return Number(step) || 0
}

/**
 * setIncrement sets how far one step moves a field. Zero makes a slider smooth
 * and a number entry step by one.
 */
export function setIncrement(field: HTMLInputElement, value: number): void {
  if (isNumberField(field))
    field.dataset.increment = value > 0 ? String(value) : '1'
  else field.step = value > 0 ? String(value) : 'any'
}
