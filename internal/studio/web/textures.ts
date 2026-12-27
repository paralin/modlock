// Loads game textures into three.js as stored: block-compressed formats go
// to the GPU unchanged with their whole mip chain. Only a GPU without a
// format's extension, such as BC7 on many Macs, gets them decoded in the
// page, as does a texture that holds YCoCg in place of colors.
import * as THREE from 'three'
import { Texture } from '../studio.pb.js'
import { fetchBytes, fetchMessage, route } from './api.js'
import { canDecode, colorsOfYCoCg, decode } from './bc.js'

// texel returns a one-texel texture, bound until a stored one loads so that
// swapping it in needs no recompile.
export function texel(r: number, g: number, b: number, a: number) {
  const texture = new THREE.DataTexture(new Uint8Array([r, g, b, a]), 1, 1)
  texture.needsUpdate = true
  return texture
}

// layered returns a one-texel array, bound until an array loads.
export function layered() {
  const texture = new THREE.DataArrayTexture(
    new Uint8Array([0, 0, 0, 255]),
    1,
    1,
    1,
  )
  texture.needsUpdate = true
  return texture
}

// white, flat and black stand in for a surface's textures: untinted, facing
// straight out and fairly rough, and unlit or dielectric. Every material shares
// them, so nothing frees them.
export const white = texel(255, 255, 255, 255)
export const flat = texel(128, 128, 204, 255)
export const black = texel(0, 0, 0, 255)

// swapIn hands a texture to set once it loads. One that cannot be drawn
// leaves its stand-in bound.
export function swapIn<T extends THREE.Texture>(
  load: Promise<T | null>,
  set: (texture: T) => void,
) {
  void load.then((texture) => texture && set(texture))
}

// Unavailable is a texture this browser or server cannot draw, as opposed to
// one that failed to load.
export class Unavailable extends Error {}

// compressed maps a block-compressed texture format to the three.js format
// it uploads as unchanged, the WebGL extension that draws it, and the bytes
// in each 4x4 block.
const compressed: Record<
  number,
  [THREE.CompressedPixelFormat, string, number]
> = {
  1: [THREE.RGBA_S3TC_DXT1_Format, 'WEBGL_compressed_texture_s3tc', 8],
  2: [THREE.RGBA_S3TC_DXT5_Format, 'WEBGL_compressed_texture_s3tc', 16],
  19: [THREE.RGB_BPTC_UNSIGNED_Format, 'EXT_texture_compression_bptc', 16],
  20: [THREE.RGBA_BPTC_Format, 'EXT_texture_compression_bptc', 16],
  21: [THREE.RED_GREEN_RGTC2_Format, 'EXT_texture_compression_rgtc', 16],
  27: [THREE.RED_RGTC1_Format, 'EXT_texture_compression_rgtc', 8],
}

// bgra8888 is the format of texels stored blue first.
const bgra8888 = 28

// formatNames names the texture formats the page knows.
const formatNames: Record<number, string> = {
  1: 'DXT1',
  2: 'DXT5',
  4: 'RGBA8888',
  19: 'BC6H',
  20: 'BC7',
  21: 'BC5',
  27: 'BC4',
  28: 'BGRA8888',
}

// formatName names a texture format.
export const formatName = (format: number) =>
  formatNames[format] ?? `Format ${format}`

// holdsColor reports whether a format stores colors, rather than the one or two
// channels of data that BC4 and BC5 hold.
export const holdsColor = (format: number) => format !== 21 && format !== 27

// Loaded is a texture ready to draw and the size of its largest mip.
export interface Loaded {
  texture: THREE.Texture
  width: number
  height: number
}

// layersOf counts the images one mip holds: a volume's slices, which halve
// with each mip, or every texture of an array and every face of a cube.
function layersOf(header: Texture, mip: number) {
  const depth = header.depth || 1
  if (header.volume) return Math.max(1, depth >> mip)
  return header.cube ? depth * 6 : depth
}

// mipSize is the size in texels of one of a texture's mips.
const mipSize = (header: Texture, mip: number) => ({
  width: Math.max(1, (header.width ?? 0) >> mip),
  height: Math.max(1, (header.height ?? 0) >> mip),
})

// Levels are a texture's mips as the GPU takes them, largest first.
type Levels = NonNullable<THREE.CompressedTexture['mipmaps']>

// splitMips cuts the stored bytes of the mips from one down to the last, which
// run smallest first, into levels. Each level holds every image of its mip, or
// just the first.
function splitMips(
  header: Texture,
  data: Uint8Array,
  from: number,
  mips: number,
  every: boolean,
): Levels {
  // Walk back from the end, where the largest lies.
  const block = compressed[header.format ?? 0]
  const levels: Levels = []
  let end = data.length
  for (let mip = from; mip < mips; mip++) {
    const { width, height } = mipSize(header, mip)
    const bytes = block
      ? Math.ceil(width / 4) * Math.ceil(height / 4) * block[2]
      : width * height * 4
    const start = end - bytes * layersOf(header, mip)
    levels.push({
      data: data.subarray(start, every ? end : start + bytes),
      width,
      height,
    })
    end = start
  }
  return levels
}

// plainTexture makes a texture of RGBA texels from levels, decoding block
// formats, turning YCoCg into colors, and swapping the red and blue of BGRA
// ones in place.
function plainTexture(header: Texture, levels: Levels): THREE.DataTexture {
  // Turn each level's texels into RGBA.
  const format = header.format ?? 0
  for (const level of levels) {
    const data = level.data as Uint8Array
    if (compressed[format]) {
      const texels = decode(format, data, level.width, level.height)
      if (header.ycocg) colorsOfYCoCg(texels)
      level.data = texels
    } else if (format === bgra8888)
      for (let i = 0; i < data.length; i += 4)
        [data[i], data[i + 2]] = [data[i + 2]!, data[i]!]
  }

  // Upload the whole chain.
  const { data, width, height } = levels[0]!
  const texture = new THREE.DataTexture(data, width, height, THREE.RGBAFormat)
  texture.mipmaps = levels
  return texture
}

// loadLayers loads every image a block compressed texture holds, in every
// mip, as the layers of one array: each slice of a volume, or the six faces
// of each cube in turn. A shader blends slices and picks faces itself, since
// WebGL has neither compressed volumes nor arrays of cubes.
async function loadLayers(
  renderer: THREE.WebGLRenderer,
  name: string,
  signal: AbortSignal,
): Promise<THREE.CompressedArrayTexture> {
  // Check that the GPU draws the format and holds that many layers.
  const header = await fetchMessage(Texture, route('texture', name), signal)
  const block = compressed[header.format ?? 0]
  const gl = renderer.getContext() as WebGL2RenderingContext
  if (!block || !gl.getExtension(block[1]))
    throw new Unavailable(
      `This browser cannot layer ${formatName(header.format ?? 0)} textures`,
    )
  const count = layersOf(header, 0)
  if (count > (gl.getParameter(gl.MAX_ARRAY_TEXTURE_LAYERS) as number))
    throw new Unavailable(`This browser's GPU cannot hold ${count} layers`)

  // Read the mips, keeping those that hold every layer.
  const mips = header.volume ? 1 : header.mips || 1
  const data = await fetchBytes(route('mips/0', name), signal)
  const levels = splitMips(header, data, 0, mips, true)

  // Blend between texels and mips, and stop at each layer's edges.
  const texture = new THREE.CompressedArrayTexture(
    levels,
    header.width ?? 1,
    header.height ?? 1,
    count,
    block[0],
  )
  texture.minFilter =
    levels.length > 1 ? THREE.LinearMipmapLinearFilter : THREE.LinearFilter
  texture.magFilter = THREE.LinearFilter
  texture.wrapS = texture.wrapT = THREE.ClampToEdgeWrapping
  texture.needsUpdate = true
  return texture
}

// loadTexture loads a texture's mips from the largest no wider than limit
// down to the smallest, reading its header first when header is null.
// Color textures sample as sRGB; the others hold data.
export async function loadTexture(
  renderer: THREE.WebGLRenderer,
  name: string,
  header: Texture | null,
  limit: number,
  srgb: boolean,
  signal: AbortSignal,
): Promise<Loaded> {
  // Check that the format can be drawn before fetching any texels.
  header ??= await fetchMessage(Texture, route('texture', name), signal)
  const format = header.format ?? 0
  const block = compressed[format]
  if (!header.served)
    throw new Unavailable(`${formatName(format)} textures are not served yet`)

  // A GPU without the format's extension gets the texels decoded here, and so
  // does any GPU when they hold YCoCg, which blends and filters as colors only
  // once converted.
  const native =
    !block || (!header.ycocg && !!renderer.getContext().getExtension(block[1]))
  if (!native && !canDecode(format))
    throw new Unavailable(
      `This browser's GPU cannot draw ${formatName(format)} textures`,
    )

  // Pick the first mip and fetch it and every smaller one in one range.
  const mips = header.mips ?? 1
  let from = 0
  while (from < mips - 1) {
    const { width, height } = mipSize(header, from)
    if (Math.max(width, height) <= limit) break
    from++
  }
  const data = await fetchBytes(route(`mips/${from}`, name), signal)

  // Upload block formats as stored, or as texels when the GPU cannot draw
  // them. A mip holds each face of a cube map or slice of a volume in turn; the
  // page draws the first.
  const levels = splitMips(header, data, from, mips, false)
  const { width, height } = levels[0]!
  const texture =
    block && native
      ? new THREE.CompressedTexture(levels, width, height, block[0])
      : plainTexture(header, levels)

  // Sample between mips when the chain reaches one texel, as WebGL needs.
  const last = levels[levels.length - 1]!
  const complete = last.width === 1 && last.height === 1
  texture.minFilter = complete
    ? THREE.LinearMipmapLinearFilter
    : THREE.LinearFilter
  texture.magFilter = THREE.LinearFilter

  // Keep the stored mips, repeat as the game does and keep the rows in order.
  texture.generateMipmaps = false
  texture.anisotropy = renderer.capabilities.getMaxAnisotropy()
  texture.wrapS = texture.wrapT = THREE.RepeatWrapping
  texture.flipY = false
  if (srgb) texture.colorSpace = THREE.SRGBColorSpace
  texture.userData.s2AverageColor = new THREE.Vector3(
    ...((header.averageColor?.length === 3
      ? header.averageColor
      : [1, 1, 1]) as [number, number, number]),
  )
  texture.needsUpdate = true
  return { texture, width, height }
}

// upload hands a texture's texels to the GPU and frees the page's copy, which
// for a large map runs to gigabytes.
function upload(renderer: THREE.WebGLRenderer, texture: THREE.Texture) {
  renderer.initTexture(texture)
  texture.mipmaps = []
  if (texture instanceof THREE.DataTexture) texture.image.data = null
}

// TextureCache loads each texture once per color space for one asset, at a
// size limit, and reports each one that cannot be drawn.
export class TextureCache {
  private loads = new Map<string, Promise<THREE.Texture | null>>()

  constructor(
    private renderer: THREE.WebGLRenderer,
    private limit: number,
    private signal: AbortSignal,
    private onMissing: (texture: string, reason: string) => void,
  ) {}

  // get loads a texture, or resolves null for one that cannot be drawn.
  get(name: string, srgb: boolean): Promise<THREE.Texture | null> {
    return this.once(`${srgb ? 's' : 'l'}:${name}`, name, async () => {
      const { renderer, limit, signal } = this
      return (await loadTexture(renderer, name, null, limit, srgb, signal))
        .texture
    })
  }

  // lightmap loads a map's light atlas, which stops at its edges, or resolves
  // null for one that cannot be drawn.
  lightmap(name: string): Promise<THREE.Texture | null> {
    return this.once(`m:${name}`, name, async () => {
      // Load it whole, since charts too small to read would bleed together.
      const { renderer, signal } = this
      const { texture } = await loadTexture(
        renderer,
        name,
        null,
        Infinity,
        false,
        signal,
      )
      texture.wrapS = texture.wrapT = THREE.ClampToEdgeWrapping
      texture.anisotropy = 1
      return texture
    })
  }

  // layers loads every image of a texture as an array, or resolves null for
  // one that cannot be drawn.
  layers(name: string): Promise<THREE.Texture | null> {
    return this.once(`a:${name}`, name, () =>
      loadLayers(this.renderer, name, this.signal),
    )
  }

  // once starts the load of key the first time it is asked for, hands the
  // texels to the GPU as they arrive, and reports name when it fails.
  private once(key: string, name: string, start: () => Promise<THREE.Texture>) {
    let load = this.loads.get(key)
    if (!load) {
      load = start()
        .then((texture) => {
          upload(this.renderer, texture)
          return texture
        })
        .catch((error: Error) => {
          if (!this.signal.aborted) this.onMissing(name, error.message)
          return null
        })
      this.loads.set(key, load)
    }
    return load
  }

  // settled resolves once every texture asked for so far, and any asked for
  // while those load, has loaded or failed.
  async settled() {
    let count = -1
    while (count !== this.loads.size) {
      count = this.loads.size
      await Promise.all(this.loads.values())
    }
  }

  // dispose frees every texture loaded.
  dispose() {
    for (const load of this.loads.values())
      void load.then((texture) => texture?.dispose())
    this.loads.clear()
  }
}
