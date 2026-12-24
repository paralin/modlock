// Environment layers use TEXCOORD4 for blend paint and COLOR for tint. Their
// color alpha is a tint mask; the packed texture holds emission and metalness.
import * as THREE from 'three'
import type { Material } from '../studio.pb.js'
import { black, flat, swapIn, type TextureCache, white } from './textures.js'

// Uniforms are a shader's uniforms by name.
type Uniforms = Record<string, THREE.IUniform>

// tintScale is how much a texture tint mode scales the tint: the game's mode 2
// doubles it, and mode 1's saturation-preserving tint is drawn as a plain one.
export const tintScale = (mode: number) => [1, 1, 2][mode] ?? 1

// LayerParams reads layer parameters by their exact names, without falling back
// from one layer to another.
class LayerParams {
  constructor(private material: Material) {}

  number(name: string, fallback: number): number {
    const { floats, ints } = this.material
    return floats?.[name] ?? Number(ints?.[name] ?? fallback)
  }

  flag(name: string, fallback: number): boolean {
    return this.number(name, fallback) !== 0
  }

  // vector reads four components, or returns fallback for none stored.
  private vector(name: string, fallback: number[]): number[] {
    const value = this.material.vectors?.[name]
    return value
      ? [value.x ?? 0, value.y ?? 0, value.z ?? 0, value.w ?? 0]
      : fallback
  }

  vector2(name: string, x: number, y: number): THREE.Vector2 {
    return new THREE.Vector2().fromArray(this.vector(name, [x, y]))
  }

  // vector3 reads three components, each one by default.
  vector3(name: string): THREE.Vector3 {
    return new THREE.Vector3().fromArray(this.vector(name, [1, 1, 1]))
  }

  // transform reads a texture coordinate's scale, turn in degrees and offset.
  transform(name: string): THREE.Vector4 {
    return new THREE.Vector4().fromArray(this.vector(name, [1, 0, 0, 0]))
  }

  // color reads an sRGB vector as a linear color, white by default.
  color(name: string): THREE.Color {
    const { x, y, z } = this.vector3(name)
    return new THREE.Color().setRGB(x, y, z, THREE.SRGBColorSpace)
  }

  texture(name: string): string | undefined {
    return this.material.textures?.[name]
  }
}

// bind returns the uniform of the texture at path, which draws with standIn
// until it loads and loaded hears of it.
function bind(
  textures: TextureCache,
  path: string | undefined,
  srgb: boolean,
  standIn: THREE.Texture,
  loaded?: (texture: THREE.Texture) => void,
): THREE.IUniform {
  const uniform = { value: standIn }
  if (path)
    swapIn(textures.get(path, srgb), (texture) => {
      uniform.value = texture
      loaded?.(texture)
    })
  return uniform
}

// surfaceUniforms returns the uniforms of layer i's own surface: its texture
// coordinates, color, tint and packed data.
function surfaceUniforms(
  p: LayerParams,
  i: number,
  textures: TextureCache,
): Uniforms {
  // A color's contrast turns around the mean its texture stores.
  const average = new THREE.Vector3(1, 1, 1)
  const tint = p
    .color(`g_vColorTint${i}`)
    .multiplyScalar(tintScale(p.number(`g_nTextureColorTintMode${i}`, 0)))
  const adjust = (name: string) => ({
    value: p.vector2(`g_vLayer${name}ContrastBrightness${i}`, 1, 0),
  })
  return {
    // Its color and what tints it.
    Tint: { value: tint },
    Average: { value: average },
    Csb: { value: p.vector3(`g_vAlbedoContrastSaturationBrightness${i}`) },
    TintMaskAdjust: adjust('TintMask'),
    MaskTint: { value: p.flag(`g_bMaskColorTint${i}`, 1) },
    VertexTint: {
      value:
        p.number(`g_fVertexColorStrength${i}`, 1) *
        p.number(`g_bModelTint${i}`, 1),
    },
    MaskVertexTint: { value: p.flag(`g_bMaskVertexColorTint${i}`, 1) },

    // How it catches and gives off light.
    RoughnessAdjust: adjust('Roughness'),
    MetalnessAdjust: adjust('Metalness'),
    NormalStrength: { value: p.number(`g_fLayerNormalStrength${i}`, 1) },
    EmissionScale: { value: p.number(`g_fLayerSelfIllumScale${i}`, 1) },
    EmissionTint: { value: p.vector3(`g_vLayerSelfIllumTint${i}`) },

    // Its textures and where they lie.
    Transform: { value: p.transform(`g_vScaleRotationTranslation${i}`) },
    Color: bind(textures, p.texture(`g_tColor${i}`), true, white, (texture) =>
      average.copy(texture.userData.s2AverageColor as THREE.Vector3),
    ),
    Normal: bind(textures, p.texture(`g_tNormalRoughness${i}`), false, flat),
    Packed: bind(textures, p.texture(`g_tPacked${i}`), false, black),
  }
}

// revealUniforms returns the uniforms of how layer i shows over those under
// it. Reveal masks gate the raw blend paint; they are data rather than sRGB
// color.
const revealUniforms = (
  p: LayerParams,
  i: number,
  textures: TextureCache,
): Uniforms => ({
  Reveal: bind(textures, p.texture(`g_tRevealMask${i}`), false, white),
  RevealTransform: {
    value: p.transform(`g_vRevealScaleRotationTranslation${i}`),
  },
  RevealOffset: { value: p.number(`g_flRevealOffset${i}`, 0) },
  RevealSoftness: { value: p.number(`g_flRevealSoftness${i}`, 0.125) },
  RevealInvert: { value: p.flag(`g_bRevealInvert${i}`, 0) },
  RevealSecondary: { value: p.flag(`g_bRevealUseSecondaryUv${i}`, 0) },
})

// surfaceCode declares layer i's uniforms and samples its surface.
const surfaceCode = (i: number, prefix: string) => /* glsl */ `
  uniform sampler2D ${prefix}Color, ${prefix}Normal, ${prefix}Packed;
  uniform vec3 ${prefix}Tint, ${prefix}Csb, ${prefix}Average, ${prefix}EmissionTint;
  uniform vec2 ${prefix}RoughnessAdjust, ${prefix}TintMaskAdjust, ${prefix}MetalnessAdjust;
  uniform float ${prefix}EmissionScale;
  uniform vec4 ${prefix}Transform;
  uniform bool ${prefix}MaskTint, ${prefix}MaskVertexTint;
  uniform float ${prefix}VertexTint, ${prefix}NormalStrength;
  S2Surface s2Sample${i}(vec3 vertexTint) {
    vec2 uv = s2Transform(vMapUv, ${prefix}Transform);
    vec4 color = texture2D(${prefix}Color, uv);
    vec3 corrected = ((color.rgb - ${prefix}Average) * ${prefix}Csb.x + ${prefix}Average) * ${prefix}Csb.z;
    vec3 luminance = normalize(vec3(0.2125, 0.7154, 0.0721));
    vec3 albedo = mix(vec3(dot(corrected, luminance * luminance)), corrected, ${prefix}Csb.y);
    float tintMask = s2Adjust(color.a, ${prefix}TintMaskAdjust);
    albedo = mix(albedo, albedo * ${prefix}Tint, ${prefix}MaskTint ? tintMask : 1.0);
    albedo = mix(albedo, albedo * vertexTint, (${prefix}MaskVertexTint ? tintMask : 1.0) * ${prefix}VertexTint);
    vec3 normalRoughness = texture2D(${prefix}Normal, uv).rgb;
    vec2 oct = normalRoughness.xy;
    vec2 fold = vec2(oct.x + oct.y - 1.003922, oct.x - oct.y);
    vec3 normal = normalize(vec3(fold, 1.0 - abs(fold.x) - abs(fold.y)));
    normal.xy *= vec2(1.0, -1.0) * ${prefix}NormalStrength;
    vec2 packed = texture2D(${prefix}Packed, uv).rg;
    return S2Surface(albedo, normal, s2Adjust(normalRoughness.b, ${prefix}RoughnessAdjust), s2Adjust(packed.g, ${prefix}MetalnessAdjust), albedo * packed.r * ${prefix}EmissionScale * ${prefix}EmissionTint);
  }
`

// revealCode declares how layer i shows and weighs it by its blend paint.
const revealCode = (i: number, prefix: string) => /* glsl */ `
  uniform sampler2D ${prefix}Reveal;
  uniform vec4 ${prefix}RevealTransform;
  uniform float ${prefix}RevealOffset, ${prefix}RevealSoftness;
  uniform bool ${prefix}RevealInvert, ${prefix}RevealSecondary;
  float s2Weight${i}(float paint) {
    if (paint <= 0.00001) return 0.0;
    if (paint >= 1.0) return 1.0;
    vec2 uv = ${prefix}RevealSecondary ? vS2SecondaryUv : vMapUv;
    float reveal = texture2D(${prefix}Reveal, s2Transform(uv, ${prefix}RevealTransform)).r;
    if (${prefix}RevealInvert) reveal = 1.0 - reveal;
    float midpoint = 0.5 + ${prefix}RevealOffset * 0.5;
    float threshold = reveal < 0.5 ? reveal * 2.0 * midpoint : (reveal - 0.5) * 2.0 * (1.0 - midpoint) + midpoint;
    float softness = max(${prefix}RevealSoftness, 0.00001);
    threshold = clamp(threshold, 0.0001, 0.9999) * (1.0 - 2.0 * softness) + softness;
    return smoothstep(-softness, softness, paint - threshold);
  }
`

// compositeCode draws the first layer and blends each later one over it.
const compositeCode = (count: number) => /* glsl */ `
  vec3 vertexTint = vS2Tint * s2ModelTint;
  #ifdef S2_CALL_TINT
    vertexTint *= vS2Call.rgb;
  #endif
  S2Surface s2Surface = s2Sample1(vertexTint);
  ${Array.from({ length: count - 1 }, (_, n) => {
    const i = n + 2
    return `S2Surface s2Next${i} = s2Sample${i}(vertexTint);
      float s2Blend${i} = s2Weight${i}(vS2Blend.${i === 2 ? 'x' : 'y'});
      s2Surface.albedo = mix(s2Surface.albedo, s2Next${i}.albedo, s2Blend${i});
      s2Surface.normal = mix(s2Surface.normal, s2Next${i}.normal, s2Blend${i});
      s2Surface.roughness = mix(s2Surface.roughness, s2Next${i}.roughness, s2Blend${i});
      s2Surface.metalness = mix(s2Surface.metalness, s2Next${i}.metalness, s2Blend${i});
      s2Surface.emission = mix(s2Surface.emission, s2Next${i}.emission, s2Blend${i});`
  }).join('\n')}
  diffuseColor.rgb = s2Surface.albedo * diffuse;
  #ifndef S2_SEE_THROUGH
    diffuseColor.a = opacity;
  #endif
`

/** createEnvironmentLayers patches the chunks of a standard material for environment layers. */
export function createEnvironmentLayers(
  material: Material,
  textures: TextureCache,
): {
  count: number
  uniforms: Uniforms
  declarations: string
  vertex: string
  chunks: Record<string, string>
} {
  // Bind only authored layers, keeping single-layer environment materials intact.
  const count =
    material.shader === 'environment_blend.vfx'
      ? material.textures?.g_tColor3
        ? 3
        : 2
      : 1

  // Give each layer uniforms and code of its own. The first has nothing to
  // show over.
  const p = new LayerParams(material)
  const uniforms: Uniforms = {}
  const code: string[] = []
  for (let i = 1; i <= count; i++) {
    const prefix = `s2Layer${i}`
    const layer = surfaceUniforms(p, i, textures)
    code.push(surfaceCode(i, prefix))
    if (i > 1) {
      Object.assign(layer, revealUniforms(p, i, textures))
      code.push(revealCode(i, prefix))
    }
    for (const [name, uniform] of Object.entries(layer))
      uniforms[`${prefix}${name}`] = uniform
  }

  // Composite the authored layers before the standard lighting chunks run.
  return {
    count,
    uniforms,
    vertex: `attribute vec4 s2Blend; attribute vec2 s2SecondaryUv; attribute vec3 s2Tint;
      varying vec3 vS2Blend; varying vec2 vS2SecondaryUv; varying vec3 vS2Tint;`,
    declarations: `
      varying vec3 vS2Blend; varying vec2 vS2SecondaryUv; varying vec3 vS2Tint;
      struct S2Surface { vec3 albedo; vec3 normal; float roughness; float metalness; vec3 emission; };
      vec2 s2Transform(vec2 uv, vec4 transform) {
        float angle = radians(transform.y);
        return transform.x == 0.0 ? vec2(0.0) : mat2(cos(angle), sin(angle), -sin(angle), cos(angle)) * (uv * transform.x + transform.zw);
      }
      float s2Adjust(float value, vec2 adjustment) { return clamp((value - 0.5 + adjustment.y) * adjustment.x + 0.5, 0.0, 1.0); }
      ${code.join('\n')}
    `,
    chunks: {
      color_fragment: compositeCode(count),
      roughnessmap_fragment: 'float roughnessFactor = s2Surface.roughness;',
      metalnessmap_fragment: 'float metalnessFactor = s2Surface.metalness;',
      normal_fragment_maps:
        'normal = normalize(tbn * normalize(s2Surface.normal));',
      emissivemap_fragment:
        'totalEmissiveRadiance += s2Surface.emission * diffuse;',
    },
  }
}
