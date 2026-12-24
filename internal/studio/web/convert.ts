// Turns the server's lists of numbers into three.js values.
import * as THREE from 'three'

// triple returns a list's first three numbers, with fallback for each it lacks.
export const triple = (
  [x, y, z]: number[] = [],
  fallback = 0,
): [number, number, number] => [x ?? fallback, y ?? fallback, z ?? fallback]

// matrixOf reads a 3x4 row-major transform, or the identity for none.
export function matrixOf(rows: number[] = []): THREE.Matrix4 {
  const matrix = new THREE.Matrix4()
  return rows.length === 12
    ? matrix.fromArray([...rows, 0, 0, 0, 1]).transpose()
    : matrix
}

// srgb returns an sRGB color as a linear one, white for none.
export const srgb = (color?: number[]) =>
  new THREE.Color().setRGB(...triple(color, 1), THREE.SRGBColorSpace)
