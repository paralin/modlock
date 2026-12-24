// The light a model stands in, the same in the viewport and in its shots: a
// soft studio room for fill and reflections, and a warm lamp for shape.
import * as THREE from 'three'
import { RoomEnvironment } from 'three/examples/jsm/environments/RoomEnvironment.js'

// The room is blurred this much and lights a scene this strongly.
const roomBlur = 0.04
const roomIntensity = 0.55

// lightFromRoom lights a scene from the studio room, and returns the texture
// that holds its light.
export function lightFromRoom(
  scene: THREE.Scene,
  renderer: THREE.WebGLRenderer,
): THREE.Texture {
  // Draw the room once, blurred for every roughness.
  const pmrem = new THREE.PMREMGenerator(renderer)
  const room = pmrem.fromScene(new RoomEnvironment(), roomBlur).texture
  pmrem.dispose()

  // Light the scene from it.
  scene.environment = room
  scene.environmentIntensity = roomIntensity
  return room
}

// warmLamp returns the light that gives a model its shape.
export const warmLamp = () => new THREE.DirectionalLight(0xfff4e6, 1.8)
