// Draws a compiled map from cameras placed as the game places them, one
// opaque picture for each. The map loads once and stays for every shot that
// names it.
import * as THREE from 'three'
import { type MapShot, ShotResult, World } from '../../studio.pb.js'
import { fetchMessage, route } from '../api.js'
import { Frame } from '../scene/frame.js'
import { MapLight } from '../light/lighting.js'
import { Materials } from '../scene/models.js'
import { TextureCache } from '../textures.js'
import { buildWorld } from '../scene/world.js'

// Map textures load up to this size, so a large map fits a common GPU.
const textureLimit = 1024

// The camera's clip planes in units, wide enough for a map's far scenery.
const near = 2
const far = 200_000

// LoadedMap is the map on the stage.
interface LoadedMap {
  world: string
  group: THREE.Group
  materials: Materials
  frame: Frame
}

// cameraMatrix places a camera at a game position looking along Source
// pitch, yaw and roll in degrees. The map keeps the game's axes in its own
// space, x forward, y left and z up, and three.js looks along -z with y up.
export function cameraMatrix(
  position: number[],
  pitch: number,
  yaw: number,
  roll: number,
): THREE.Matrix4 {
  // Turn by yaw, then pitch, then roll, each about the turned axes.
  const radians = THREE.MathUtils.degToRad
  const turn = new THREE.Matrix4()
    .makeRotationZ(radians(yaw))
    .multiply(new THREE.Matrix4().makeRotationY(radians(pitch)))
    .multiply(new THREE.Matrix4().makeRotationX(radians(roll)))

  // The camera's right, up and back are the game's -y, z and -x.
  const axes = new THREE.Matrix4().makeBasis(
    new THREE.Vector3(0, -1, 0),
    new THREE.Vector3(0, 0, 1),
    new THREE.Vector3(-1, 0, 0),
  )
  const [x = 0, y = 0, z = 0] = position
  return new THREE.Matrix4()
    .makeTranslation(x, y, z)
    .multiply(turn)
    .multiply(axes)
}

// MapStage owns the renderer and the map last drawn.
export class MapStage {
  private canvas = document.createElement('canvas')
  private renderer = new THREE.WebGLRenderer({
    canvas: this.canvas,
    alpha: false,
    preserveDrawingBuffer: true,
    powerPreference: 'high-performance',
  })
  private scene = new THREE.Scene()
  private camera = new THREE.PerspectiveCamera()
  private loaded: LoadedMap | null = null

  constructor() {
    this.renderer.setPixelRatio(1)
    this.camera.matrixAutoUpdate = false
  }

  // shoot draws one shot and returns its answer.
  async shoot(shot: MapShot, signal: AbortSignal): Promise<ShotResult> {
    // Load the map unless the last shot drew it.
    const started = performance.now()
    const name = shot.world ?? ''
    let loadMs = 0
    let missing: string[] = []
    if (this.loaded?.world !== name) {
      missing = await this.load(name, signal)
      loadMs = performance.now() - started
    }

    // Fit the camera to the picture.
    const { group, frame } = this.loaded!
    const width = shot.width || 1920
    const height = shot.height || 1080
    this.camera.fov = shot.fov || 60
    this.camera.aspect = width / height
    this.camera.near = near
    this.camera.far = far
    this.camera.updateProjectionMatrix()

    // Place it in the map, which the stage turns y up.
    this.camera.matrix
      .copy(group.matrixWorld)
      .multiply(
        cameraMatrix(
          shot.position ?? [],
          shot.pitch ?? 0,
          shot.yaw ?? 0,
          shot.roll ?? 0,
        ),
      )
    this.camera.updateMatrixWorld(true)

    // Draw it and encode it as a PNG.
    this.renderer.setSize(width, height, false)
    frame.render(this.camera, shot.exposure ?? 0)
    signal.throwIfAborted()
    const png = await new Promise<Blob>((resolve, reject) =>
      this.canvas.toBlob(
        (blob) => (blob ? resolve(blob) : reject(new Error('No PNG'))),
        'image/png',
      ),
    )
    this.throwIfLost()
    return ShotResult.create({
      png: new Uint8Array(await png.arrayBuffer()),
      missing,
      loadMs: Math.round(loadMs),
      drawMs: Math.round(performance.now() - started - loadMs),
    })
  }

  // throwIfLost fails when the browser took the GPU away, as it does when a
  // map needs more memory than it allows. Every later picture would be black.
  private throwIfLost() {
    if (this.renderer.getContext().isContextLost())
      throw new Error('The browser ran out of GPU memory or lost the GPU')
  }

  // load replaces the stage's map with the world at name, once every model
  // and texture has loaded or failed, and returns what the map drew without.
  // A map that fails to load leaves the stage empty.
  private async load(name: string, signal: AbortSignal): Promise<string[]> {
    this.unload()
    try {
      return await this.build(name, signal)
    } catch (error) {
      this.unload()
      throw error
    }
  }

  // build reads the world at name onto the empty stage.
  private async build(name: string, signal: AbortSignal): Promise<string[]> {
    // Read the world and keep a note of what cannot be drawn.
    const world = await fetchMessage(World, route('world', name), signal)
    const missing: string[] = []
    const note = (what: string, reason: string) =>
      missing.push(`${what}: ${reason}`)

    // Set the stage, turning Source 2's z up into three.js's y up.
    const group = new THREE.Group()
    group.rotation.x = -Math.PI / 2
    group.updateMatrixWorld(true)
    const materials = new Materials(
      new TextureCache(this.renderer, textureLimit, signal, note),
    )
    materials.lightWith(
      new MapLight(
        world,
        materials.textures,
        group,
        this.renderer.capabilities.maxTextures,
      ),
    )
    this.scene.add(group)
    const frame = new Frame(
      this.renderer,
      this.scene,
      world,
      materials.textures,
      group,
    )
    this.loaded = { world: name, group, materials, frame }

    // Build every model.
    const stats = await buildWorld(
      world,
      materials,
      signal,
      (mesh) => group.add(mesh),
      () => {},
      note,
    )
    if (!stats.drawCalls) throw new Error('The map draws nothing')

    // Wait for the textures and the shaders, so the first picture is complete.
    await materials.textures.settled()
    signal.throwIfAborted()
    group.updateMatrixWorld(true)
    await frame.compile(this.camera)
    return missing
  }

  // unload frees the stage's map.
  private unload() {
    // Free every mesh, then the materials, textures and buffers they share.
    if (!this.loaded) return
    this.scene.remove(this.loaded.group)
    this.loaded.group.traverse((object) => {
      if (!(object instanceof THREE.InstancedMesh)) return
      ;(object as THREE.InstancedMesh).geometry.dispose()
      object.dispose()
    })
    this.loaded.materials.dispose()
    this.loaded.frame.dispose()
    this.loaded = null
  }
}
