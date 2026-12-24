// What every stage that draws an asset shares: its soft room light, a map's
// own light, freeing the meshes drawn, and encoding the picture.
import * as THREE from 'three'
import { RoomEnvironment } from 'three/examples/jsm/environments/RoomEnvironment.js'
import { ShotResult, type World } from '../studio.pb.js'
import { Frame } from './frame.js'
import { MapLight } from './lighting.js'
import type { Materials } from './models.js'

// lightRoom lights a scene from a soft studio room, for fill and reflections,
// and returns the room's light.
export function lightRoom(renderer: THREE.WebGLRenderer, scene: THREE.Scene) {
  // Bake the room once; the generator is not needed after.
  const pmrem = new THREE.PMREMGenerator(renderer)
  const room = pmrem.fromScene(new RoomEnvironment(), 0.04).texture
  scene.environment = room
  scene.environmentIntensity = 0.55
  pmrem.dispose()
  return room
}

// lightMap lights a map's materials with its own light and returns the frame
// that finishes its picture. group places the map in the scene.
export function lightMap(
  renderer: THREE.WebGLRenderer,
  scene: THREE.Scene,
  world: World,
  materials: Materials,
  group: THREE.Group,
) {
  const { textures } = materials
  const { maxTextures } = renderer.capabilities
  materials.lightWith(new MapLight(world, textures, group, maxTextures))
  return new Frame(renderer, scene, world, textures, group)
}

// freeMeshes frees the geometry and instances of every mesh under group.
export function freeMeshes(group: THREE.Object3D) {
  group.traverse((object) => {
    if (!(object instanceof THREE.Mesh)) return
    ;(object as THREE.Mesh).geometry.dispose()
    if (object instanceof THREE.InstancedMesh) object.dispose()
  })
}

// answerShot encodes a drawn canvas as a PNG and answers its shot, which
// started when the timer read started and spent loadMs loading.
export async function answerShot(
  canvas: HTMLCanvasElement,
  missing: string[],
  started: number,
  loadMs: number,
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
