// The answer to one shot: its picture as a PNG and how long it took.
import { ShotResult } from '../../studio.pb.js'

// Timing is when a shot started and how much of the time since loaded what it
// draws, in milliseconds.
export interface Timing {
  started: number
  loadMs: number
}

// answer returns the picture on a canvas as a shot's result, with what it was
// drawn without.
export async function answer(
  canvas: HTMLCanvasElement,
  missing: string[],
  { started, loadMs }: Timing,
): Promise<ShotResult> {
  const png = await new Promise<Blob>((resolve, reject) =>
    canvas.toBlob(
      (blob) => (blob ? resolve(blob) : reject(new Error('No PNG'))),
      'image/png',
    ),
  )
  return ShotResult.create({
    png: new Uint8Array(await png.arrayBuffer()),
    missing,
    loadMs: Math.round(loadMs),
    drawMs: Math.round(performance.now() - started - loadMs),
  })
}
