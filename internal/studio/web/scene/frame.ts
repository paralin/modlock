// Draws a map's frame as the game finishes one: the scene in linear light,
// the haze over it, the glow of what is brighter than the screen, then the map's exposure, tone
// curve and color lookup.
import * as THREE from 'three'
import type { PostProcess, Sky, Tonemap, World } from '../../studio.pb.js'
import { hazeFragment, hazeUniforms } from '../light/haze.js'
import { cubeSampling, layered, skyUniforms } from '../light/lighting.js'
import type { TextureCache } from '../textures.js'

// engineCurve is the tone curve a map gets when its volume names none.
const engineCurve: Required<Tonemap> = {
  exposureBias: 0,
  shoulderStrength: 0.15,
  linearStrength: 0.5,
  linearAngle: 0.1,
  toeStrength: 0.2,
  toeNum: 0.02,
  toeDenom: 0.3,
  whitePoint: 4,
}

// curveScale is the engine's gain ahead of the tone curve.
const curveScale = 2.8

// The glow is blurred over this many halvings of the frame.
const bloomLevels = 6

// quadVertex covers the screen at the far plane.
const quadVertex = /* glsl */ `
  varying vec2 vUv;
  void main() {
    vUv = position.xy * 0.5 + 0.5;
    gl_Position = vec4(position.xy, 1.0, 1.0);
  }
`

// pass makes a material that draws one full screen step.
const pass = (
  uniforms: Record<string, THREE.IUniform>,
  fragmentShader: string,
) =>
  new THREE.ShaderMaterial({
    uniforms,
    vertexShader: quadVertex,
    fragmentShader,
    depthTest: false,
    depthWrite: false,
    toneMapped: false,
  })

// createSky returns the map's sky as a mesh that fills what nothing covers.
// space is the group that places the map.
function createSky(
  sky: Sky,
  textures: TextureCache,
  space: THREE.Object3D,
): THREE.Mesh {
  // Look up each pixel's direction in the game's space.
  const { faces, color, turn } = skyUniforms(sky)
  space.updateWorldMatrix(true, false)
  const unproject = { value: new THREE.Matrix4() }
  const view = { value: new THREE.Matrix4() }
  const material = pass(
    {
      faces,
      color,
      turn,
      space: { value: space.matrixWorld.clone().invert() },
      unproject,
      view,
    },
    /* glsl */ `
      precision highp sampler2DArray;
      uniform sampler2DArray faces;
      uniform vec3 color;
      uniform vec2 turn;
      uniform mat4 space, unproject, view;
      varying vec2 vUv;
      ${cubeSampling}
      void main() {
        vec4 far = unproject * vec4(vUv * 2.0 - 1.0, 1.0, 1.0);
        vec3 d = mat3(space) * mat3(view) * normalize(far.xyz / far.w);
        gl_FragColor = vec4(s2SkyLight(faces, color, turn, d, 0.0), 1.0);
      }
    `,
  )

  // Draw it before everything else, following the camera.
  const mesh = new THREE.Mesh(new THREE.PlaneGeometry(2, 2), material)
  mesh.name = 'Sky'
  mesh.frustumCulled = false
  mesh.renderOrder = -1
  mesh.onBeforeRender = (_renderer, _scene, camera) => {
    unproject.value.copy(camera.projectionMatrixInverse)
    view.value.copy(camera.matrixWorld)
  }

  // Swap the faces in once they load.
  void textures.layers(sky.texture ?? '').then((texture) => {
    if (texture) faces.value = texture
  })
  return mesh
}

// Frame owns a map's sky and the buffers its frame passes through.
export class Frame {
  private scene = new THREE.Scene()
  private camera = new THREE.Camera()
  private quad = new THREE.Mesh(new THREE.PlaneGeometry(2, 2))
  private target = new THREE.WebGLRenderTarget(1, 1, {
    type: THREE.HalfFloatType,
    samples: 4,
  })
  private levels: THREE.WebGLRenderTarget[] = []
  private lut: THREE.Data3DTexture | null = null

  // texel is the size of a texel of the level a blur reads.
  private texel = new THREE.Vector2()

  private down = pass(
    {
      source: { value: null },
      texel: { value: this.texel },
      exposure: { value: 1 },
      threshold: { value: 0 },
    },
    /* glsl */ `
      uniform sampler2D source;
      uniform vec2 texel;
      uniform float exposure, threshold;
      varying vec2 vUv;

      // tap reads the source, keeping only what is over the threshold.
      vec3 tap(vec2 offset) {
        vec3 color = min(texture2D(source, vUv + offset * texel).rgb, 64.0) * exposure;
        float peak = max(color.r, max(color.g, color.b));
        return color * max(peak - threshold, 0.0) / max(peak, 1e-4);
      }

      // Average a wide footprint, so a small light does not flicker.
      void main() {
        vec3 sum = tap(vec2(0.0)) * 4.0;
        sum += (tap(vec2(-1.0, -1.0)) + tap(vec2(1.0, -1.0)) +
          tap(vec2(-1.0, 1.0)) + tap(vec2(1.0, 1.0))) * 2.0;
        sum += tap(vec2(-2.0, 0.0)) + tap(vec2(2.0, 0.0)) +
          tap(vec2(0.0, -2.0)) + tap(vec2(0.0, 2.0));
        gl_FragColor = vec4(sum / 16.0, 1.0);
      }
    `,
  )

  private up = pass(
    {
      source: { value: null },
      texel: { value: this.texel },
      radius: { value: 1 },
    },
    /* glsl */ `
      uniform sampler2D source;
      uniform vec2 texel;
      uniform float radius;
      varying vec2 vUv;
      void main() {
        vec3 sum = texture2D(source, vUv).rgb * 4.0;
        for (int i = 0; i < 4; i++) {
          vec2 side = i < 2 ? vec2(float(i) * 2.0 - 1.0, 0.0) : vec2(0.0, float(i) * 2.0 - 5.0);
          vec2 corner = vec2(i < 2 ? -1.0 : 1.0, i % 2 == 0 ? -1.0 : 1.0);
          sum += texture2D(source, vUv + side * texel).rgb * 2.0;
          sum += texture2D(source, vUv + corner * texel).rgb;
        }
        gl_FragColor = vec4(sum / 16.0 * radius, 1.0);
      }
    `,
  )

  private finish: THREE.ShaderMaterial

  private sky: THREE.Mesh | null = null

  // haze draws the target through the map's fog into hazed, reading fog. A map
  // without fog has none of them.
  private fog: ReturnType<typeof hazeUniforms> | null = null
  private haze: THREE.ShaderMaterial | null = null
  private hazed: THREE.WebGLRenderTarget | null = null

  private post: PostProcess | undefined

  // Frame draws scene, which it gives world's sky. space is the group that
  // places the map.
  constructor(
    private renderer: THREE.WebGLRenderer,
    private stage: THREE.Scene,
    world: World,
    textures: TextureCache,
    space: THREE.Object3D,
  ) {
    // Hang the sky behind the map.
    if (world.sky) stage.add((this.sky = createSky(world.sky, textures, space)))
    const post = (this.post = world.postProcess)

    // Lay the haze over the frame up to the surfaces its depth gives.
    const fog = world.volumetricFog
    if (fog) {
      const depth = new THREE.DepthTexture(1, 1)
      this.target.depthTexture = depth
      this.fog = hazeUniforms(fog, textures, space)
      this.fog.source.value = this.target.texture
      this.fog.depth.value = depth
      this.haze = pass(this.fog, hazeFragment(fog.volumes?.length ?? 0))
      this.hazed = new THREE.WebGLRenderTarget(1, 1, {
        type: THREE.HalfFloatType,
        depthBuffer: false,
      })
    }

    // Add the finer blurs of the glow to the coarser.
    this.up.blending = THREE.CustomBlending
    this.up.blendSrc = this.up.blendDst = THREE.OneFactor
    this.scene.add(this.quad)
    this.quad.frustumCulled = false

    // Read the color lookup cube, whose red changes fastest.
    const size = post?.lutSize ?? 0
    if (size && post?.lut) {
      this.lut = new THREE.Data3DTexture(post.lut.slice(), size, size, size)
      this.lut.minFilter = this.lut.magFilter = THREE.LinearFilter
      this.lut.unpackAlignment = 1
      this.lut.needsUpdate = true
    }

    // Expose, map the tones, encode and look the color up.
    const curve = { ...engineCurve, ...post?.tonemap }
    this.finish = pass(
      {
        source: { value: (this.hazed ?? this.target).texture },
        glow: { value: null },
        strength: { value: post?.bloom?.strength ?? 0 },
        exposure: { value: 1 },
        shoulder: {
          value: new THREE.Vector4(
            curve.shoulderStrength,
            curve.linearStrength,
            curve.linearAngle,
            curve.whitePoint,
          ),
        },
        toe: {
          value: new THREE.Vector3(
            curve.toeStrength,
            curve.toeNum,
            curve.toeDenom,
          ),
        },
        bias: { value: 2 ** curve.exposureBias },
        lut: { value: this.lut ?? layered() },
      },
      /* glsl */ `
        precision highp sampler3D;
        uniform sampler2D source, glow;
        uniform float strength, exposure, bias;
        uniform vec4 shoulder;
        uniform vec3 toe;
        ${this.lut ? 'uniform sampler3D lut;' : ''}
        varying vec2 vUv;

        // curve is the filmic curve of the map's tone parameters.
        vec3 curve(vec3 x) {
          return (x * (shoulder.x * x + shoulder.z * shoulder.y) + toe.x * toe.y) /
            (x * (shoulder.x * x + shoulder.y) + toe.x * toe.z) - toe.y / toe.z;
        }

        void main() {
          // Expose the frame and add its glow.
          vec3 color = texture2D(source, vUv).rgb * exposure;
          if (strength > 0.0) color += texture2D(glow, vUv).rgb * strength;

          // Map the tones up to the white point, and encode for the screen.
          float white = exp2(shoulder.w);
          color = curve(min(color * bias * ${curveScale.toFixed(1)}, white)) / curve(vec3(white));
          color = clamp(color, 0.0, 1.0);
          color = mix(color * 12.92, 1.055 * pow(color, vec3(1.0 / 2.4)) - 0.055,
            step(0.0031308, color));
          ${
            this.lut
              ? `float size = ${size.toFixed(1)};
                color = texture(lut, color * (size - 1.0) / size + 0.5 / size).rgb;`
              : ''
          }

          // Break up bands by less than one step of the screen's.
          float noise = fract(52.9829189 * fract(dot(gl_FragCoord.xy, vec2(0.06711056, 0.00583715))));
          gl_FragColor = vec4(color + (noise - 0.5) / 255.0, 1.0);
        }
      `,
    )
  }

  // compile readies the scene's shaders without blocking the page.
  async compile(camera: THREE.Camera) {
    this.renderer.setRenderTarget(this.target)
    const compiled = this.renderer.compileAsync(this.stage, camera)
    this.renderer.setRenderTarget(null)
    await compiled
  }

  // render draws the scene into the canvas, exposed by stops over the map's
  // own exposure.
  render(camera: THREE.Camera, stops = 0) {
    // Fit the buffers to the canvas.
    const { renderer } = this
    const size = renderer.getDrawingBufferSize(new THREE.Vector2())
    if (this.target.width !== size.x || this.target.height !== size.y)
      this.resize(size)

    // Draw the scene in linear light, tone mapping only at the end.
    const mapping = renderer.toneMapping
    renderer.toneMapping = THREE.NoToneMapping
    renderer.setRenderTarget(this.target)
    renderer.render(this.stage, camera)

    // Lay the haze over it.
    if (this.fog && this.haze) {
      this.fog.unproject.value.copy(camera.projectionMatrixInverse)
      this.fog.view.value.copy(camera.matrixWorld)
      this.draw(this.haze, this.hazed)
    }

    // Gather the glow, then finish the picture on the canvas.
    const exposure = 2 ** ((this.post?.exposure ?? 0) + stops)
    if (this.post?.bloom?.strength) this.bloom(exposure)
    this.finish.uniforms.exposure!.value = exposure
    this.draw(this.finish, null)
    renderer.toneMapping = mapping
  }

  // bloom blurs what is over the threshold down the levels and back up.
  private bloom(exposure: number) {
    // Halve the frame level by level, cutting at the threshold on the first.
    const { down, up, levels } = this
    let source = this.hazed ?? this.target
    for (const [i, level] of levels.entries()) {
      down.uniforms.source!.value = source.texture
      this.texel.set(1 / source.width, 1 / source.height)
      down.uniforms.exposure!.value = i ? 1 : exposure
      down.uniforms.threshold!.value = i
        ? 0
        : (this.post!.bloom!.threshold ?? 1)
      this.draw(down, level)
      source = level
    }

    // Add each level to the one above it, wider for a larger radius.
    up.uniforms.radius!.value = this.post!.bloom!.radius ?? 1
    this.renderer.autoClear = false
    for (let i = levels.length - 1; i > 0; i--) {
      const from = levels[i]!
      up.uniforms.source!.value = from.texture
      this.texel.set(1 / from.width, 1 / from.height)
      this.draw(up, levels[i - 1]!)
    }
    this.renderer.autoClear = true
    this.finish.uniforms.glow!.value = levels[0]!.texture
  }

  // draw runs one full screen step into target, or the canvas for null.
  private draw(
    material: THREE.ShaderMaterial,
    target: THREE.WebGLRenderTarget | null,
  ) {
    this.quad.material = material
    this.renderer.setRenderTarget(target)
    this.renderer.render(this.scene, this.camera)
  }

  // resize fits the frame and the glow's levels to size.
  private resize(size: THREE.Vector2) {
    this.target.setSize(size.x, size.y)
    this.hazed?.setSize(size.x, size.y)
    for (const level of this.levels) level.dispose()
    this.levels = Array.from(
      { length: bloomLevels },
      (_, i) =>
        new THREE.WebGLRenderTarget(
          Math.max(1, size.x >> (i + 1)),
          Math.max(1, size.y >> (i + 1)),
          { type: THREE.HalfFloatType, depthBuffer: false },
        ),
    )
  }

  // dispose takes the sky down and frees the buffers and shaders.
  dispose() {
    // Take down the sky.
    if (this.sky) {
      this.stage.remove(this.sky)
      this.sky.geometry.dispose()
      ;(this.sky.material as THREE.Material).dispose()
    }

    // Free the frame.
    for (const each of [
      this.target,
      this.target.depthTexture,
      this.hazed,
      this.fog?.volumes.value,
      this.haze,
      ...this.levels,
      this.lut,
      this.down,
      this.up,
      this.finish,
      this.quad.geometry,
    ])
      each?.dispose()
  }
}
