import { describe, expect, test } from 'bun:test'
import { pawnCacheRebuilds, resetPawnBatchReads } from '../src/pawns.js'
import { lastFramePhases } from '../src/index.js'

describe('frame phase telemetry', () => {
  test('lastFramePhases and pawnCacheRebuilds start at zero', () => {
    resetPawnBatchReads()
    expect(pawnCacheRebuilds()).toBe(0)
    const phases = lastFramePhases()
    expect(phases.timersMicros >= 0).toBe(true)
    expect(phases.uiAdvanceMicros >= 0).toBe(true)
    expect(phases.modFramesMicros >= 0).toBe(true)
    expect(phases.pawnCacheRebuilds).toBe(0)
  })
})
