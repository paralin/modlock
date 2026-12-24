// One player's controllers as a mod reads them: nothing until the player's
// client answers the watch, then opening or unavailable while its reader
// starts, then live, unfocused or stale, and nothing again when the watch
// ends or the link drops.

type Controllers = {
  watched: boolean
  synced: boolean
  answer: 'none' | 'opening' | 'unavailable'
  stale: boolean
  hFocus: boolean
  up: boolean
  reader: 'idle' | 'opening' | 'reading' | 'unavailable'
}

export const title = 'Controllers reached through the client'

export const state = (v: Controllers) => {
  // The watch outranks the link, and the link outranks the stream's health.
  if (!v.watched)
    return v.reader === 'reading'
      ? 'Not watched: the client still reading'
      : 'Not watched'
  if (!v.synced) {
    if (!v.up) return 'Watched: no client linked'
    if (v.answer === 'opening') return 'Opening: the client starts its reader'
    if (v.answer === 'unavailable') return 'Unavailable: the reason shown'
    return 'Watched: waiting for the client'
  }
  if (v.stale) return 'Stale: last state kept'
  if (!v.hFocus) return 'Unfocused: nothing held'
  return 'Live'
}

const steps: Record<string, string> = {
  Watch: 'a mod watches the player',
  Unwatch: 'the watch ends',
  Connect: "the player's client links",
  Lose: 'the link drops or the client exits',
  Close: 'the client closes the devices',
  Receive: 'a frame arrives',
  Deadline: 'no frame before the deadline',
}

export const step = (action: string, from: Controllers, to: Controllers) => {
  if (state(from) === state(to)) return null
  return steps[action] ?? null
}
