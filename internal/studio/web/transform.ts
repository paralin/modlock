// The transforms the server sends, as three.js reads them.
import * as THREE from 'three'

// matrixOf reads a 3x4 row-major transform, or the identity for none.
export function matrixOf(rows: number[] = []): THREE.Matrix4 {
  const matrix = new THREE.Matrix4()
  if (rows.length === 12)
    matrix.set(...([...rows, 0, 0, 0, 1] as Parameters<THREE.Matrix4['set']>))
  return matrix
}

// inverseRows returns the 3x4 row-major transform that undoes a matrix, which
// the shaders use to move a point into a box.
export const inverseRows = (matrix: THREE.Matrix4) =>
  matrix.clone().invert().transpose().elements.slice(0, 12)
