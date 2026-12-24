// What the player does in the preview reaches the mods as the Input that
// modlock dev reads, the same as the game's console command would.

import { Input } from '../../cli/cli.pb.js'
import type { DrawingReport } from '../src/draw.js'

/** inputOf returns the player's input that report is. */
export function inputOf(report: DrawingReport): Input {
  switch (report.case) {
    case 'press':
    case 'action':
      return { body: { case: 'press', value: report.value } }
    case 'input': {
      const { mod, node, value } = report.value
      const event = { player: 0, node, value }
      return { body: { case: 'change', value: { mod, event } } }
    }
    case 'window': {
      const { mod, ...rows } = report.value
      const event = { player: 0, ...rows }
      return { body: { case: 'window', value: { mod, event } } }
    }
  }
}
