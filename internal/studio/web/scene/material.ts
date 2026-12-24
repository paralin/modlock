// The game's physically based surface shader, as three.js's standard
// material patched to read Source 2's textures and parameters: a hemi
// octahedral normal with roughness in its blue channel, metalness in the
// color's alpha, a masked color tint, the scene object's tint and self
// illumination.
import * as THREE from 'three'
import type { Material } from '../../studio.pb.js'
import { type MapLight, mapFragment, mapVertex } from '../light/lighting.js'
import type { TextureCache } from '../textures.js'
import { createEnvironmentLayers } from '../environment.js'

// Params reads a material's parameters, by the name with or without the
// layer suffix 1 the game's shaders use.
class Params {
  constructor(private material: Material | undefined) {}

  // lookup finds a parameter in one of the material's maps.
  private lookup<T>(map: { [key: string]: T } | undefined, name: string) {
    return map?.[name] ?? map?.[`${name}1`] ?? map?.[name.replace(/1$/, '')]
  }

  int(name: string, fallback = 0): number {
    const value = this.lookup(this.material?.ints, name)
    return value === undefined ? fallback : Number(value)
  }

  // float reads a number. The material compiler stores one written without a
  // decimal point as an integer.
  float(name: string, fallback: number): number {
    return this.lookup(this.material?.floats, name) ?? this.int(name, fallback)
  }

  // color reads an sRGB vector parameter as a linear color.
  color(name: string, fallback: number): THREE.Color {
    const v = this.lookup(this.material?.vectors, name)
    const color = new THREE.Color(fallback)
    if (v) color.setRGB(v.x ?? 0, v.y ?? 0, v.z ?? 0, THREE.SRGBColorSpace)
    return color
  }

  vector(name: string, fallback: THREE.Vector3): THREE.Vector3 {
    const v = this.lookup(this.material?.vectors, name)
    return v ? new THREE.Vector3(v.x ?? 0, v.y ?? 0, v.z ?? 0) : fallback
  }

  texture(name: string): string | undefined {
    return this.lookup(this.material?.textures, name)
  }
}

// placeholder returns a one-texel texture, so every sampler is bound from
// the first frame and a real texture swaps in without a recompile.
function placeholder(r: number, g: number, b: number, a: number) {
  const texture = new THREE.DataTexture(new Uint8Array([r, g, b, a]), 1, 1)
  texture.needsUpdate = true
  return texture
}

// The placeholders draw as a flat, rough, untinted, unlit, dielectric
// surface.
const white = placeholder(255, 255, 255, 255)
const flat = placeholder(128, 128, 204, 255)
const black = placeholder(0, 0, 0, 255)

// noColor is the surface color of a material without a color texture.
const noColor = 0xc9c1b4

// fragment is the patched shader's code, by the three.js chunk it replaces.
const fragment: Record<string, string> = {
  color_fragment: /* glsl */ `
    // Correct, tint and light the color as the game's shader does.
    vec3 s2Albedo = diffuseColor.rgb;
    float s2Mask = texture2D(s2TintMask, vMapUv).x;
    float s2Luma = dot(s2Albedo, vec3(0.2126, 0.7152, 0.0722));
    s2Albedo = mix(vec3(s2Luma), s2Albedo, s2Csb.y) * s2Csb.z;
    s2Albedo = mix(s2Albedo, s2Albedo * s2Tint, s2MaskTint ? s2Mask : 1.0);
    vec3 s2VertexColor = s2ModelTint;
    #ifdef S2_CALL_TINT
      s2VertexColor *= vS2Call.rgb;
    #endif
    #if defined(USE_COLOR) || defined(USE_INSTANCING_COLOR)
      s2VertexColor *= vColor.rgb;
    #endif
    s2Albedo = mix(s2Albedo, s2Albedo * s2VertexColor,
      (s2MaskVertexTint ? s2Mask : 1.0) * s2VertexTintStrength);
    vec3 s2Emissive = vec3(0.0);
    #ifdef S2_SELF_ILLUM
      float s2IllumMask = texture2D(s2SelfIllumMask, vMapUv).x;
      vec3 s2IllumColor = mix(s2IllumTint, s2IllumTint * s2Albedo, s2IllumAlbedo);
      s2Albedo = mix(s2Albedo, s2IllumColor, s2IllumMask * saturate(s2IllumScale));
      s2Emissive = s2Albedo * s2IllumMask * s2IllumScale;
    #endif

    // A layered window shows its second layer through the holes in its first
    // and its third through the holes in both. The colors' alpha says which
    // panes are lit.
    #ifdef S2_WINDOW
      vec4 s2Second = texture2D(s2Color2, vMapUv);
      vec4 s2Third = texture2D(s2Color3, vMapUv);
      float s2Front = texture2D(s2Mask1, vMapUv).x;
      float s2Middle = texture2D(s2Mask2, vMapUv).x;
      s2Second.rgb *= s2Bright2;
      s2Third.rgb *= s2Bright3;
      s2Albedo = mix(mix(s2Third.rgb, s2Second.rgb, s2Middle), s2Albedo, s2Front);
      s2Emissive += (1.0 - s2Front) * mix(s2Third.rgb * s2Third.a * s2Glow3,
        s2Second.rgb * s2Second.a * s2Glow2, s2Middle);
    #endif
    diffuseColor.rgb = s2Albedo;

    // Opaque physically based surfaces keep metalness in the color's
    // alpha, and every opaque surface covers what is behind it whatever its
    // color's alpha holds.
    #ifdef S2_METALNESS_TEXTURE
      float s2Metal = texture2D(s2Metalness, vMapUv).x;
    #else
      float s2Metal = sampledDiffuseColor.a;
    #endif
    #ifndef S2_SEE_THROUGH
      diffuseColor.a = opacity;
    #else
      #ifdef S2_CALL_TINT
        diffuseColor.a *= vS2Call.a;
      #endif
      #if defined(USE_COLOR_ALPHA) && !defined(USE_ALPHATEST)
        diffuseColor.a *= vColor.a;
      #endif
    #endif
  `,
  alphatest_fragment: /* glsl */ `
    // A cut out surface covers fully where it is kept.
    #ifdef USE_ALPHATEST
      if (diffuseColor.a < alphaTest) discard;
      diffuseColor.a = opacity;
    #endif
  `,
  roughnessmap_fragment: /* glsl */ `
    float roughnessFactor = texture2D(normalMap, vNormalMapUv).b;
  `,
  metalnessmap_fragment: /* glsl */ `
    float metalnessFactor = s2Metal;
  `,
  normal_fragment_maps: /* glsl */ `
    // Unfold the hemi octahedral normal.
    vec2 s2Oct = texture2D(normalMap, vNormalMapUv).xy;
    vec2 s2Fold = vec2(s2Oct.x + s2Oct.y - 1.003922, s2Oct.x - s2Oct.y);
    vec3 mapN = normalize(vec3(s2Fold, 1.0 - abs(s2Fold.x) - abs(s2Fold.y)));
    mapN.y = -mapN.y;
    mapN.xy *= normalScale;
    normal = normalize(tbn * mapN);

    // Fade a face by how far it turns from the camera's direction: out edge on
    // for a positive power, out face on for a negative one.
    #ifdef S2_ANGLE_FADE
      float s2Facing = abs(normal.z);
      if (s2AnglePower < 0.0) s2Facing = 1.0 - s2Facing;
      diffuseColor.a *= pow(max(s2Facing, 0.001), abs(s2AnglePower));
    #endif
  `,
  emissivemap_fragment: /* glsl */ `
    totalEmissiveRadiance += s2Emissive;
  `,
  opaque_fragment: /* glsl */ `
    // An unlit surface shows its color whatever shines on it.
    #ifdef S2_UNLIT
      outgoingLight = s2Albedo;
    #endif
    #ifdef S2_ADDITIVE
      outgoingLight *= s2AdditiveScale;
    #endif
    #include <opaque_fragment>
  `,
}

// declarations are the patched shader's own uniforms.
const declarations = /* glsl */ `
  #ifdef S2_CALL_TINT
    varying vec4 vS2Call;
  #endif
  uniform sampler2D s2TintMask;
  uniform sampler2D s2SelfIllumMask;
  uniform sampler2D s2Metalness;
  uniform vec3 s2Tint;
  uniform vec3 s2ModelTint;
  uniform bool s2MaskTint;
  uniform bool s2MaskVertexTint;
  uniform float s2VertexTintStrength;
  uniform vec3 s2Csb;
  uniform vec3 s2IllumTint;
  uniform float s2IllumAlbedo;
  uniform float s2IllumScale;
  uniform float s2AnglePower;
  uniform float s2AdditiveScale;
  #ifdef S2_WINDOW
    uniform sampler2D s2Color2, s2Color3, s2Mask1, s2Mask2;
    uniform vec3 s2Glow2, s2Glow3;
    uniform float s2Bright2, s2Bright3;
  #endif
`

// inject adds declarations before a shader's main and replaces each chunk
// it names.
function inject(
  code: string,
  { declarations, ...chunks }: Record<string, string>,
) {
  code = code.replace('void main() {', `${declarations}\nvoid main() {`)
  for (const [chunk, replacement] of Object.entries(chunks))
    code = code.replace(`#include <${chunk}>`, replacement)
  return code
}

// patch rewrites a standard material's shaders into the game's, lit by the
// map's light when it is part of one.
function patch(
  shader: THREE.WebGLProgramParametersWithUniforms,
  light: MapLight | null,
) {
  // Draw the game's surface shader, with a tinted draw call's own tint.
  shader.vertexShader = inject(shader.vertexShader, {
    declarations: /* glsl */ `
      #ifdef S2_CALL_TINT
        attribute vec4 s2Call;
        varying vec4 vS2Call;
      #endif
    `,
    uv_vertex: /* glsl */ `
      #include <uv_vertex>
      #ifdef S2_CALL_TINT
        vS2Call = s2Call;
      #endif
    `,
  })
  shader.fragmentShader = inject(shader.fragmentShader, {
    declarations,
    ...fragment,
  })

  // Light it as the map does.
  if (!light) return
  Object.assign(shader.uniforms, light.uniforms)
  shader.vertexShader = inject(shader.vertexShader, mapVertex)
  shader.fragmentShader = inject(shader.fragmentShader, mapFragment)
}

// tintScale is how much each texture tint mode scales the tint: the game's
// mode 2 doubles it, and mode 1's saturation-preserving tint is drawn as a
// plain one.
const tintScale = [1, 1, 2]

// createMaterial makes the draw material for a game material, drawing at
// once with placeholders while its textures load from cache. light is the
// light of the map it is part of, or null for a model alone, and lightmapped
// says whether its vertices place it in the map's lightmaps.
export function createMaterial(
  material: Material | undefined,
  textures: TextureCache,
  light: MapLight | null = null,
  lightmapped = false,
): THREE.MeshStandardMaterial {
  // Read the shader's features.
  const p = new Params(material)
  const translucent = p.int('F_TRANSLUCENT') !== 0
  const alphaTest = p.int('F_ALPHA_TEST') !== 0
  const selfIllum = p.int('F_SELF_ILLUM') !== 0
  const additive = translucent && p.int('F_ADDITIVE_BLEND') !== 0
  const npr = p.int('F_USE_NPR_LIGHTING') !== 0

  // Only the physically based shader keeps metalness in an opaque color's
  // alpha; the environment shaders keep other data there, and overlays
  // blend by it onto the surface below.
  const shader = material?.shader ?? ''
  const overlay = shader.includes('overlay')
  const blends = translucent || overlay
  const layered = shader === 'environment_parallax_layered.vfx'
  const metalnessTexture = !shader.startsWith('pbr') || blends || alphaTest

  // The color tint is sRGB, scaled by its mode. The generic shader reads its
  // tint as linear.
  const tint = p.color('g_vColorTint1', 0xffffff)
  if (shader === 'generic.vfx') tint.convertLinearToSRGB()
  tint.multiplyScalar(tintScale[p.int('g_nTextureColorTintMode1')] ?? 1)

  // Each parameter the patched shader reads is a uniform.
  const uniforms = {
    s2TintMask: { value: white as THREE.Texture },
    s2SelfIllumMask: { value: black as THREE.Texture },
    s2Metalness: { value: black as THREE.Texture },
    s2Tint: { value: tint },
    s2ModelTint: { value: new THREE.Color(1, 1, 1) },
    s2MaskTint: { value: p.int('g_bMaskColorTint1', 1) !== 0 },
    s2MaskVertexTint: { value: p.int('g_bMaskVertexColorTint1', 1) !== 0 },
    s2VertexTintStrength: { value: p.float('g_fVertexColorStrength1', 1) },
    s2Csb: {
      value: p.vector(
        'g_vAlbedoContrastSaturationBrightness1',
        new THREE.Vector3(1, 1, 1),
      ),
    },
    s2IllumTint: { value: p.color('g_vSelfIllumTint1', 0xffffff) },
    s2IllumAlbedo: { value: p.float('g_flSelfIllumAlbedoFactor1', 1) },
    s2IllumScale: { value: p.float('g_flSelfIllumScale1', 1) },
    s2AnglePower: { value: p.float('g_flAlphaAnglePower1', 0) },
    s2AdditiveScale: { value: p.float('g_flUnlitAdditiveScale1', 1) },
  }

  // glow is the light a window's layer gives off.
  const glow = (layer: number) =>
    p
      .color(`g_vEmissiveTint${layer}`, 0xffffff)
      .multiplyScalar(p.float(`g_flEmissiveLevel${layer}`, 0))
  const bright = (layer: number) =>
    p.vector(
      `g_vAlbedoContrastSaturationBrightness${layer}`,
      new THREE.Vector3(1, 1, 1),
    ).z
  const window = {
    s2Color2: { value: black as THREE.Texture },
    s2Color3: { value: black as THREE.Texture },
    s2Mask1: { value: white as THREE.Texture },
    s2Mask2: { value: white as THREE.Texture },
    s2Glow2: { value: glow(2) },
    s2Glow3: { value: glow(3) },
    s2Bright2: { value: bright(2) },
    s2Bright3: { value: bright(3) },
  }
  if (layered) Object.assign(uniforms, window)

  // Patch a standard material that already binds a color and a normal map.
  const drawn = new THREE.MeshStandardMaterial({
    map: white,
    normalMap: flat,
    color: p.texture('g_tColor') ? 0xffffff : noColor,
    side:
      p.int('F_RENDER_BACKFACES') !== 0 ? THREE.DoubleSide : THREE.FrontSide,
  })
  drawn.userData.s2ModelTint = uniforms.s2ModelTint.value

  // Turn on the parts of the shader its features ask for.
  drawn.defines = {}
  if (layered) drawn.defines.S2_WINDOW = ''
  if (selfIllum) drawn.defines.S2_SELF_ILLUM = ''
  if (p.int('F_UNLIT') !== 0) drawn.defines.S2_UNLIT = ''
  if (additive) drawn.defines.S2_ADDITIVE = ''
  if (translucent && uniforms.s2AnglePower.value !== 0)
    drawn.defines.S2_ANGLE_FADE = ''

  // Say where its metalness and alpha are and what lights it.
  if (metalnessTexture) drawn.defines.S2_METALNESS_TEXTURE = ''
  if (blends || alphaTest) drawn.defines.S2_SEE_THROUGH = ''
  if (light) Object.assign(drawn.defines, light.defines)
  if (lightmapped) drawn.defines.S2_LIGHTMAPPED = ''

  // Bind the uniforms when three.js compiles the shader.
  drawn.onBeforeCompile = (shader) => {
    Object.assign(shader.uniforms, uniforms)
    patch(shader, light)
  }

  // Environment layers keep their blend paint separate from the vertex tint.
  if (
    material &&
    ['environment_layer.vfx', 'environment_blend.vfx'].includes(shader)
  ) {
    const layers = createEnvironmentLayers(material, textures)
    drawn.addEventListener('dispose', layers.dispose)
    drawn.defines.S2_LAYER_COUNT = layers.count
    drawn.onBeforeCompile = (shader) => {
      // Bind the layer parameters and replace the PBR surface chunks.
      Object.assign(shader.uniforms, uniforms, layers.uniforms)
      patch(shader, light)
      shader.fragmentShader = inject(shader.fragmentShader, {
        declarations: layers.declarations,
      })
      for (const [chunk, replacement] of Object.entries(layers.chunks)) {
        shader.fragmentShader = shader.fragmentShader.replace(
          fragment[chunk] ?? '',
          replacement,
        )
      }

      // Carry the authored blend paint and prepared tint to each fragment.
      shader.vertexShader = inject(shader.vertexShader, {
        declarations: layers.vertex,
        begin_vertex: `#include <begin_vertex>
          vS2Blend = s2Blend.xyz;
          vS2SecondaryUv = s2SecondaryUv;
          vS2Tint = vec3(1.0);
          #ifdef USE_COLOR
            vS2Tint = s2Tint;
          #endif
          #ifdef USE_INSTANCING_COLOR
            vS2Tint *= instanceColor;
          #endif`,
      })
    }
  }

  // Cut out or blend by the color's alpha.
  if (alphaTest) drawn.alphaTest = p.float('g_flAlphaTestReference1', 0.5)
  if (blends) {
    drawn.transparent = true
    drawn.depthWrite = false
    drawn.opacity = p.float('g_flOpacityScale1', 1)
  }
  if (additive) drawn.blending = THREE.AdditiveBlending
  if (overlay) {
    drawn.polygonOffset = true
    drawn.polygonOffsetFactor = -1
    drawn.polygonOffsetUnits = -4
  }

  // Swap each texture in as it loads.
  const swap = (
    name: string,
    srgb: boolean,
    set: (t: THREE.Texture) => void,
  ) => {
    const path = p.texture(name)
    if (path)
      void textures.get(path, srgb).then((texture) => texture && set(texture))
  }
  swap('g_tColor', true, (t) => (drawn.map = t))
  swap('g_tNormalRoughness', false, (t) => (drawn.normalMap = t))
  swap(npr ? 'g_tTintMaskRimLightMask' : 'g_tTintMask', false, (t) => {
    uniforms.s2TintMask.value = t
  })
  if (selfIllum)
    swap('g_tSelfIllumMask', false, (t) => (uniforms.s2SelfIllumMask.value = t))
  if (layered) {
    swap('g_tColor2', true, (t) => (window.s2Color2.value = t))
    swap('g_tColor3', true, (t) => (window.s2Color3.value = t))
    swap('g_tMask', false, (t) => (window.s2Mask1.value = t))
    swap('g_tMask2', false, (t) => (window.s2Mask2.value = t))
  }
  if (metalnessTexture)
    swap('g_tMetalness', false, (t) => (uniforms.s2Metalness.value = t))
  return drawn
}
