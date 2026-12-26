// A map's light as its surfaces' shader reads it: the lightmaps, or the probe
// volumes for what has none, the lights the game draws at runtime over both,
// the baked reflections and the fog. Every surface of a map shares one set of
// uniforms, filled in as the textures load.
import * as THREE from 'three'
import {
  type CubemapFog,
  type GradientFog,
  type Light,
  Light_Kind,
  type ProbeVolume,
  type Sky,
  type World,
} from '../../studio.pb.js'
import { layered, swapIn, texel, type TextureCache } from '../textures.js'
import { inverseRows, matrixOf } from '../transform.js'

// The table holds a row of texels for each light and then for each volume.
const tableWidth = 8

// leanUnits is how many textures one surface may read on a GPU that draws
// every part of a map's light. Below it, surfaces leave out the reflections
// and the sky's fog, so the deepest layered material still fits.
const leanUnits = 24

// luminance is how bright a linear color reads.
const luminance = ([r = 0, g = 0, b = 0]: number[] = []) =>
  0.2126 * r + 0.7152 * g + 0.0722 * b

// cosine is the cosine of a cone's half angle in degrees.
const cosine = (degrees: number | undefined) =>
  Math.cos(THREE.MathUtils.degToRad(Math.min(degrees ?? 180, 180)))

// lightRow packs a light into the table: its origin and kind, direction and
// range, color and shadow channel, cone and whether it has bounds, the bounds'
// three rows and how it dims.
function lightRow(light: Light): number[] {
  const {
    origin = [],
    direction = [],
    color = [],
    bounds = [],
    attenuation = [],
  } = light
  return [
    origin[0] ?? 0,
    origin[1] ?? 0,
    origin[2] ?? 0,
    light.kind ?? Light_Kind.SUN,
    direction[0] ?? 0,
    direction[1] ?? 0,
    direction[2] ?? -1,
    light.range ?? 0,
    color[0] ?? 0,
    color[1] ?? 0,
    color[2] ?? 0,
    light.shadow ?? 0,
    cosine(light.inner),
    cosine(light.outer),
    bounds.length / 12,
    0,
    ...(bounds.length ? bounds : Array<number>(12).fill(0)),
    attenuation[0] ?? 1,
    attenuation[1] ?? 0,
    attenuation[2] ?? 0,
    0,
  ]
}

// volumeRow packs a volume into the table: the transform from the world into
// its box, the box's corners and fade, its grid's place and size, and its cube.
function volumeRow(volume: ProbeVolume): number[] {
  // Lead with the transform, then the corners, the fade and the two textures'
  // places.
  const three = (v: number[] | undefined) => [
    v?.[0] ?? 0,
    v?.[1] ?? 0,
    v?.[2] ?? 0,
  ]
  return [
    ...inverseRows(matrixOf(volume.transform)),
    ...three(volume.mins),
    volume.cubemap ?? 0,
    ...three(volume.maxs),
    volume.grid?.length ? 1 : 0,
    ...three(volume.fade),
    0,
    ...three(volume.atlas),
    0,
    ...three(volume.grid),
    0,
  ]
}

// tableOf packs rows of vectors into one float texture.
export function tableOf(rows: number[][]) {
  // Lay each row's vectors along one line of texels.
  const height = Math.max(1, rows.length)
  const data = new Float32Array(tableWidth * height * 4)
  for (const [i, row] of rows.entries()) data.set(row, i * tableWidth * 4)
  const texture = new THREE.DataTexture(
    data,
    tableWidth,
    height,
    THREE.RGBAFormat,
    THREE.FloatType,
  )
  texture.needsUpdate = true
  return texture
}

// skyUniforms returns the uniforms that sample one sky: its cube map's faces,
// its color and its turn as a cosine and sine.
export function skyUniforms(sky: Sky | undefined) {
  const yaw = THREE.MathUtils.degToRad(sky?.yaw ?? 0)
  const [r = 0, g = 0, b = 0] = sky?.color ?? []
  return {
    faces: { value: layered() as THREE.Texture },
    color: { value: new THREE.Vector3(r, g, b) },
    turn: { value: new THREE.Vector2(Math.cos(yaw), Math.sin(yaw)) },
  }
}

// skyFogUniforms returns the uniforms of the fog that takes the sky's colors:
// its sky, its distances and power, and its height and power.
function skyFogUniforms(fog: CubemapFog | undefined) {
  const sky = skyUniforms(fog?.sky)
  const start = fog?.start ?? 0
  return {
    s2Mist: sky.faces,
    s2MistColor: sky.color,
    s2MistTurn: sky.turn,
    s2MistRange: {
      value: new THREE.Vector4(
        start,
        Math.max(fog?.end ?? 0, start + 1),
        fog?.falloff ?? 1,
        fog?.blur ?? 0,
      ),
    },
    s2MistHeight: {
      value: new THREE.Vector3(
        fog?.heightStart ?? 0,
        fog?.heightWidth ?? 0,
        fog?.heightFalloff ?? 1,
      ),
    },
  }
}

// plainFogUniforms returns the uniforms of the fog of one color: its color and
// opacity, its distances and power, and its heights and power.
function plainFogUniforms(fog: GradientFog | undefined) {
  const [r = 0, g = 0, b = 0] = fog?.color ?? []
  const start = fog?.start ?? 0
  return {
    s2Haze: { value: new THREE.Vector4(r, g, b, fog?.opacity ?? 0) },
    s2HazeRange: {
      value: new THREE.Vector3(
        start,
        Math.max(fog?.end ?? 0, start + 1),
        fog?.falloff ?? 1,
      ),
    },
    s2HazeHeight: {
      value: new THREE.Vector3(
        fog?.bottom ?? 0,
        fog?.top ?? 0,
        fog?.verticalFalloff ?? 1,
      ),
    },
  }
}

// mapUniforms returns the uniforms of a map's light, over the packed table.
// space is the group that places the map. Every texture is a stand-in.
function mapUniforms(
  world: World,
  table: THREE.DataTexture,
  space: THREE.Object3D,
) {
  // Read the transforms between three.js's world and the game's.
  space.updateWorldMatrix(true, false)
  const source = space.matrixWorld.clone().invert()
  const turn = new THREE.Matrix3().setFromMatrix4(space.matrixWorld)

  // The sky lights a surface no volume reaches, and stands in for the
  // reflections of a map without any.
  const [u = 1, v = 1] = world.lighting?.uvScale ?? []
  const sky = skyUniforms(world.sky)
  return {
    s2Source: { value: source },
    s2World: { value: turn },
    s2Table: { value: table },
    s2Irradiance: { value: texel(0, 0, 0, 255) as THREE.Texture },
    s2Direction: { value: texel(128, 128, 128, 255) as THREE.Texture },
    s2Shadows: { value: texel(0, 0, 0, 0) as THREE.Texture },
    s2LightmapScale: { value: new THREE.Vector2(u, v) },
    s2ProbeLight: { value: layered() as THREE.Texture },
    s2ProbeShadow: { value: layered() as THREE.Texture },
    s2Cubes: { value: layered() as THREE.Texture },
    s2Sky: sky.faces,
    s2SkyColor: sky.color,
    s2SkyTurn: sky.turn,
    ...skyFogUniforms(world.cubemapFog),
    ...plainFogUniforms(world.gradientFog),
  }
}

// mapDefines leaves out of the shader what a map lacks and what a GPU that
// reads only units textures at once has no room for.
function mapDefines(world: World, units: number): Record<string, string> {
  // Count the table's rows.
  const { lighting, probes } = world
  const defines: Record<string, string> = {
    S2_LIGHTS: String(world.lights?.length ?? 0),
    S2_VOLUMES: String(probes?.volumes?.length ?? 0),
  }

  // Turn on each part the map has.
  const rich = units >= leanUnits
  const baked = !!lighting || !!probes?.irradiance
  const flags: Record<string, boolean> = {
    S2_PROBES: !!probes?.irradiance,
    S2_CUBES: rich && !!probes?.cubemaps,
    S2_SKY: rich && baked && !!world.sky,
    S2_MIST: rich && !!world.cubemapFog,
    S2_HAZE: !!world.gradientFog,
  }
  for (const [name, on] of Object.entries(flags)) if (on) defines[name] = ''
  return defines
}

// MapLight holds the uniforms every surface of one map shares.
export class MapLight {
  // defines fix, when a shader compiles, what the map has.
  readonly defines: Record<string, string>

  readonly uniforms: ReturnType<typeof mapUniforms>

  constructor(
    world: World,
    textures: TextureCache,
    space: THREE.Object3D,
    units: number,
  ) {
    // Pack the lights, brightest first, and the volumes into the table.
    const lights = [...(world.lights ?? [])].sort(
      (a, b) => luminance(b.color) - luminance(a.color),
    )
    const volumes = world.probes?.volumes ?? []
    const table = tableOf([...lights.map(lightRow), ...volumes.map(volumeRow)])
    this.uniforms = mapUniforms(world, table, space)
    this.defines = mapDefines(world, units)
    this.load(world, textures)
  }

  // load swaps each of the map's own textures in as it loads.
  private load(world: World, textures: TextureCache) {
    // The lightmaps are flat atlases, and the rest have layers.
    const { lighting, probes, sky, cubemapFog } = world
    const { uniforms } = this
    const swap = (
      name: string | undefined,
      uniform: { value: THREE.Texture },
      flat = false,
    ) => {
      if (!name) return
      const load = flat ? textures.lightmap(name) : textures.layers(name)
      swapIn(load, (texture) => (uniform.value = texture))
    }
    swap(lighting?.irradiance, uniforms.s2Irradiance, true)
    swap(lighting?.direction, uniforms.s2Direction, true)
    swap(lighting?.shadows, uniforms.s2Shadows, true)

    // The probe volumes, the cube maps and the skies.
    swap(probes?.irradiance, uniforms.s2ProbeLight)
    swap(probes?.shadows, uniforms.s2ProbeShadow)
    swap(probes?.cubemaps, uniforms.s2Cubes)
    swap(sky?.texture, uniforms.s2Sky)
    swap(cubemapFog?.sky?.texture, uniforms.s2Mist)
  }

  // dispose frees the table; the texture cache owns the rest.
  dispose() {
    this.uniforms.s2Table.value.dispose()
  }
}

// cubeSampling is the shader's cube map lookup. The game stores a cube as six
// faces, +x, -x, +y, -y, +z and -z in its own axes.
export const cubeSampling = /* glsl */ `
  vec4 s2Cube(sampler2DArray faces, float cube, vec3 d, float lod) {
    // Pick the face the direction meets and where.
    vec3 a = abs(d);
    vec3 at;
    float face;
    if (a.x >= a.y && a.x >= a.z) {
      face = d.x > 0.0 ? 0.0 : 1.0;
      at = vec3(d.x > 0.0 ? -d.z : d.z, -d.y, a.x);
    } else if (a.y >= a.z) {
      face = d.y > 0.0 ? 2.0 : 3.0;
      at = vec3(d.x, d.y > 0.0 ? d.z : -d.z, a.y);
    } else {
      face = d.z > 0.0 ? 4.0 : 5.0;
      at = vec3(d.z > 0.0 ? d.x : -d.x, -d.y, a.z);
    }

    // Keep half a texel off the face's edges, so no mip blends past them.
    vec2 uv = at.xy / max(at.z, 1e-6) * 0.5 + 0.5;
    float half_ = 0.5 * exp2(ceil(lod)) / float(textureSize(faces, 0).x);
    uv = clamp(uv, half_, 1.0 - half_);
    return textureLod(faces, vec3(uv, cube * 6.0 + face), lod);
  }

  // s2SkyLight is a sky's light from a direction in the game's space, turned
  // and scaled as its entity asks and blurred from zero to one.
  vec3 s2SkyLight(sampler2DArray faces, vec3 color, vec2 turn, vec3 d, float blur) {
    vec3 at = vec3(turn.x * d.x + turn.y * d.y, turn.x * d.y - turn.y * d.x, d.z);
    float mips = log2(float(textureSize(faces, 0).x)) - 2.0;
    return color * s2Cube(faces, 0.0, at, max(blur * mips, 0.0)).rgb;
  }
`

// mapVertex is the map surfaces' vertex shader code: the lightmap coordinate
// of a lightmapped one, and the position in the game's space.
export const mapVertex = {
  declarations: /* glsl */ `
    uniform mat4 s2Source;
    varying vec3 vS2Position;
    #ifdef S2_LIGHTMAPPED
      attribute vec2 lightmapUv;
      uniform vec2 s2LightmapScale;
      varying vec2 vS2Lightmap;
    #endif
  `,
  project_vertex: /* glsl */ `
    #include <project_vertex>
    #ifdef S2_LIGHTMAPPED
      vS2Lightmap = lightmapUv * s2LightmapScale;
    #endif
    vec4 s2Local = vec4(transformed, 1.0);
    #ifdef USE_INSTANCING
      s2Local = instanceMatrix * s2Local;
    #endif
    vS2Position = (s2Source * modelMatrix * s2Local).xyz;
  `,
}

// mapFragment is the map surfaces' fragment shader code. It lights a surface
// from its lightmap or the volume it stands in, adds each runtime light
// through its baked shadow, reflects the volume's cube map and lays the fog
// over the result.
export const mapFragment = {
  declarations: /* glsl */ `
    precision highp sampler2DArray;
    uniform mat4 s2Source;
    uniform mat3 s2World;
    uniform sampler2D s2Table;
    varying vec3 vS2Position;
    #ifdef S2_LIGHTMAPPED
      uniform sampler2D s2Irradiance;
      uniform sampler2D s2Direction;
      uniform sampler2D s2Shadows;
      varying vec2 vS2Lightmap;
    #elif defined(S2_PROBES)
      uniform sampler2DArray s2ProbeLight;
      uniform sampler2DArray s2ProbeShadow;
    #endif
    #ifdef S2_CUBES
      uniform sampler2DArray s2Cubes;
    #endif
    #ifdef S2_SKY
      uniform sampler2DArray s2Sky;
      uniform vec3 s2SkyColor;
      uniform vec2 s2SkyTurn;
    #endif
    #ifdef S2_MIST
      uniform sampler2DArray s2Mist;
      uniform vec3 s2MistColor;
      uniform vec2 s2MistTurn;
      uniform vec4 s2MistRange;
      uniform vec3 s2MistHeight;
    #endif
    #ifdef S2_HAZE
      uniform vec4 s2Haze;
      uniform vec3 s2HazeRange;
      uniform vec3 s2HazeHeight;
    #endif
    // s2Echo is how much of a light comes back from the walls around it.
    const float s2Echo = 0.04;
    ${cubeSampling}

    // s2Row reads one vector of a table row.
    vec4 s2Row(int row, int column) {
      return texelFetch(s2Table, ivec2(column, row), 0);
    }

    // s2Into moves a point into the box a row's first three vectors describe.
    vec3 s2Into(int row, int column, vec3 point) {
      vec4 p = vec4(point, 1.0);
      return vec3(dot(s2Row(row, column), p), dot(s2Row(row, column + 1), p),
        dot(s2Row(row, column + 2), p));
    }

    // s2Falloff is how a light dims toward a point: with distance as it asks,
    // faded out by its range, and shaped by its cone and bounds.
    float s2Falloff(int row, vec4 origin, vec4 direction, vec3 toLight) {
      // A sun does not dim.
      if (origin.w == 0.0) return 1.0;

      // Fall off with distance, to none at the range.
      float d = length(toLight);
      if (d >= direction.w) return 0.0;
      float window = 1.0 - pow2(d / max(direction.w, 1.0));
      float falloff = window * window / max(dot(s2Row(row, 7).xyz, vec3(1.0, d, d * d)), 1e-4);

      // Stay inside the bounds, softened over their last tenth.
      vec4 cone = s2Row(row, 3);
      if (cone.z > 0.0) {
        vec3 edge = abs(s2Into(row, 4, vS2Position));
        falloff *= 1.0 - smoothstep(0.9, 1.0, max(edge.x, max(edge.y, edge.z)));
      }

      // An area light lights the half space it faces; a point light its cone.
      float facing = dot(-toLight / max(d, 1e-4), direction.xyz);
      if (origin.w == 2.0) return falloff * max(facing, 0.0);
      return cone.y <= -0.999 ? falloff
        : falloff * smoothstep(cone.y, max(cone.x, cone.y + 1e-3), facing);
    }

    #if S2_VOLUMES > 0
      // s2Inside is how much of a volume a point takes: all inside its box,
      // fading to none past it. local returns the point in the box, and away how
      // far outside it is.
      float s2Inside(int row, out vec3 local, out float away) {
        local = s2Into(row, 0, vS2Position);
        vec3 over = max(s2Row(row, 3).xyz - local, local - s2Row(row, 4).xyz);
        away = max(over.x, max(over.y, over.z));
        if (away <= 0.0) return 1.0;
        vec3 kept = 1.0 - clamp(over / max(s2Row(row, 5).xyz, 1e-3), 0.0, 1.0);
        return kept.x * kept.y * kept.z;
      }
    #endif

    #if defined(S2_PROBES) && !defined(S2_LIGHTMAPPED)
      // s2Slice reads a volume texture between two of its slices.
      vec4 s2Slice(sampler2DArray slices, vec2 uv, float z) {
        float low = floor(z);
        return mix(textureLod(slices, vec3(uv, low), 0.0),
          textureLod(slices, vec3(uv, low + 1.0), 0.0), z - low);
      }

      // s2Probe reads the light and shadows at a point of a volume, for a
      // surface with the given normal.
      void s2Probe(int row, vec3 local, vec3 normal, out vec3 light, out vec4 shadow) {
        // The grid fills the box and its fade. Keep half a texel inside it, as
        // the next volume's grid starts at its edge.
        vec3 fade = s2Row(row, 5).xyz;
        vec3 mins = s2Row(row, 3).xyz - fade;
        vec3 maxs = s2Row(row, 4).xyz + fade;
        vec3 grid = s2Row(row, 7).xyz;
        vec3 at = clamp((local - mins) / (maxs - mins) * grid, vec3(0.5), grid - 0.5)
          + s2Row(row, 6).xyz;

        // Weigh the three sections the normal faces.
        vec3 size = vec3(textureSize(s2ProbeLight, 0));
        float depth = size.z / 6.0;
        vec2 uv = at.xy / size.xy;
        vec3 weight = normal * normal;
        vec3 section = vec3(0.0, 1.0, 2.0) + 3.0 * vec3(lessThan(normal, vec3(0.0)));
        light = weight.x * s2Slice(s2ProbeLight, uv, at.z - 0.5 + section.x * depth).rgb
          + weight.y * s2Slice(s2ProbeLight, uv, at.z - 0.5 + section.y * depth).rgb
          + weight.z * s2Slice(s2ProbeLight, uv, at.z - 0.5 + section.z * depth).rgb;
        shadow = s2Slice(s2ProbeShadow, uv, at.z - 0.5);
      }
    #endif

    #ifdef S2_CUBES
      // s2Reflect reads a volume's cube map where a reflected ray meets its
      // walls. A rough surface gathers from all around, so it keeps the ray.
      vec3 s2Reflect(int row, float cube, vec3 local, vec3 ray, float roughness, float lod) {
        // Turn the ray into the box and follow it to the first wall.
        vec4 x = s2Row(row, 0);
        vec4 y = s2Row(row, 1);
        vec4 z = s2Row(row, 2);
        vec3 inner = vec3(dot(x.xyz, ray), dot(y.xyz, ray), dot(z.xyz, ray));
        vec3 fade = s2Row(row, 5).xyz;
        vec3 far = max((s2Row(row, 3).xyz - fade - local) / inner,
          (s2Row(row, 4).xyz + fade - local) / inner);
        float reach = max(min(far.x, min(far.y, far.z)), 0.0);

        // Look there from the middle of the box. The cube map is drawn along
        // the box's axes, so a turned volume's turns with it.
        vec3 to = local * (1.0 - roughness) + inner * reach;
        return s2Cube(s2Cubes, cube, to, lod).rgb;
      }
    #endif
  `,
  lights_fragment_maps: /* glsl */ `
    #include <lights_fragment_maps>
    {
      // Find the surface's normal and reflected ray in the game's space.
      vec3 s2Normal = normalize(mat3(s2Source) *
        inverseTransformDirection(geometryNormal, viewMatrix));
      vec3 s2Ray = normalize(mat3(s2Source) * inverseTransformDirection(
        reflect(-geometryViewDir, geometryNormal), viewMatrix));
      vec4 s2Shade = vec4(0.0);

      // Light it from the lightmap. The direction map holds the first order
      // harmonics over the constant one as -y, z, -x, so the vector is one
      // long for a single far light and half as long for an even hemisphere,
      // and irradiance rises by twice its cosine.
      #ifdef S2_LIGHTMAPPED
        vec3 s2Sh = texture2D(s2Direction, vS2Lightmap).rgb * 2.0 - 1.0;
        vec3 s2Mean = vec3(-s2Sh.b, -s2Sh.r, s2Sh.g);
        irradiance += texture2D(s2Irradiance, vS2Lightmap).rgb *
          max(0.0, 1.0 + 2.0 * dot(s2Mean, s2Normal));
        s2Shade = texture2D(s2Shadows, vS2Lightmap);

      // Or from the volumes it stands in, blending where they fade. What stands
      // past all of them takes the edge of the nearest, and a map without
      // probes lights it from the sky. A probe holds light over pi.
      #elif defined(S2_PROBES) && S2_VOLUMES > 0
        float s2Left = 1.0;
        float s2Near = 1e9;
        int s2Nearest = -1;
        vec3 local, light;
        vec4 shadow;
        for (int i = 0; i < S2_VOLUMES && s2Left > 0.01; i++) {
          int row = S2_LIGHTS + i;
          if (s2Row(row, 4).w == 0.0) continue;
          float away;
          float weight = s2Left * s2Inside(row, local, away);
          if (away < s2Near) {
            s2Near = away;
            s2Nearest = row;
          }
          if (weight <= 0.0) continue;
          s2Probe(row, local, s2Normal, light, shadow);
          irradiance += PI * weight * light;
          s2Shade += weight * shadow;
          s2Left -= weight;
        }
        if (s2Left > 0.01 && s2Nearest >= 0) {
          s2Inside(s2Nearest, local, s2Near);
          s2Probe(s2Nearest, local, s2Normal, light, shadow);
          irradiance += PI * s2Left * light;
          s2Shade += s2Left * shadow;
        }
      #elif defined(S2_SKY)
        irradiance += PI * s2SkyLight(s2Sky, s2SkyColor, s2SkyTurn, s2Normal, 1.0);
      #endif

      // Add each runtime light, through its baked shadow when it has one.
      vec3 s2Spill = vec3(0.0);
      for (int i = 0; i < S2_LIGHTS; i++) {
        vec4 origin = s2Row(i, 0);
        vec4 direction = s2Row(i, 1);
        vec3 toLight = origin.w == 0.0 ? -direction.xyz : origin.xyz - vS2Position;
        float falloff = s2Falloff(i, origin, direction, toLight);
        if (falloff <= 0.0) continue;
        vec4 color = s2Row(i, 2);
        if (color.w > 0.0) falloff *= 1.0 - s2Shade[int(color.w) - 1];
        IncidentLight s2Light;
        s2Light.direction = normalize((viewMatrix * vec4(s2World * normalize(toLight), 0.0)).xyz);
        s2Light.color = PI * color.rgb * falloff;
        s2Light.visible = true;
        s2Spill += s2Echo * color.rgb * falloff;
        RE_Direct(s2Light, geometryPosition, geometryNormal, geometryViewDir,
          geometryClearcoatNormal, material, reflectedLight);
      }

      // Reflect the cube map of the volume it stands in, blurred by how rough
      // it is, and localized to the light that reaches the surface.
      #ifdef S2_CUBES
        float s2Rest = 1.0;
        float s2MaxLod = log2(float(textureSize(s2Cubes, 0).x)) - 2.0;
        float s2Lod = sqrt(material.roughness) * s2MaxLod;
        float s2LocalLit = dot(irradiance, vec3(0.2126, 0.7152, 0.0722)) / PI;
        for (int i = 0; i < S2_VOLUMES && s2Rest > 0.01; i++) {
          int row = S2_LIGHTS + i;
          float cube = s2Row(row, 3).w;
          if (cube == 0.0) continue;
          vec3 inner;
          float away;
          float weight = s2Rest * s2Inside(row, inner, away);
          if (weight <= 0.0) continue;
          vec3 s2CubeSample = s2Reflect(row, cube - 1.0, inner, s2Ray, material.roughness, s2Lod);
          float s2CubeLit = dot(s2Cube(s2Cubes, cube - 1.0, s2Normal, s2MaxLod).rgb,
            vec3(0.2126, 0.7152, 0.0722));
          float s2CubeScale = clamp(s2LocalLit / max(s2CubeLit, 1e-3), 0.15, 1.0);
          radiance += weight * s2CubeSample * s2CubeScale;
          s2Rest -= weight;
        }
        #ifdef S2_SKY
          radiance += s2Rest *
            s2SkyLight(s2Sky, s2SkyColor, s2SkyTurn, s2Ray, sqrt(material.roughness));
        #endif

      // A map without cube maps reflects its sky, no brighter than the light
      // that reaches the surface.
      #elif defined(S2_SKY)
        vec3 s2Seen = s2SkyLight(s2Sky, s2SkyColor, s2SkyTurn, s2Ray, sqrt(material.roughness));
        float s2Bright = dot(s2Seen, vec3(0.2126, 0.7152, 0.0722));
        float s2Lit = dot(irradiance, vec3(0.2126, 0.7152, 0.0722)) / PI;
        radiance += s2Seen * min(1.0, s2Lit / max(s2Bright, 1e-4));

      // A map without any baked light reflects what its lights spill around the
      // surface, so its metal does not turn black.
      #else
        radiance += s2Spill;
      #endif
    }
  `,
  tonemapping_fragment: /* glsl */ `
    // Lay the fog of one color over the surface, thinning with height.
    // A surface that only adds light stands clear of the fogs.
    #if !defined(S2_ADDITIVE) && (defined(S2_HAZE) || defined(S2_MIST))
      vec3 s2Sight = vS2Position - (s2Source * vec4(cameraPosition, 1.0)).xyz;
      float s2Far = length(s2Sight);
    #endif
    #if defined(S2_HAZE) && !defined(S2_ADDITIVE)
      float s2Thick = pow(clamp((s2Far - s2HazeRange.x) /
        (s2HazeRange.y - s2HazeRange.x), 0.0, 1.0), s2HazeRange.z);
      if (s2HazeHeight.y != s2HazeHeight.x)
        s2Thick *= pow(clamp((s2HazeHeight.y - vS2Position.z) /
          (s2HazeHeight.y - s2HazeHeight.x), 0.0, 1.0), s2HazeHeight.z);
      gl_FragColor.rgb = mix(gl_FragColor.rgb, s2Haze.rgb, s2Thick * s2Haze.a);
    #endif

    // Then the fog of the sky's colors, sharper the farther it is.
    #if defined(S2_MIST) && !defined(S2_ADDITIVE)
      float s2Dense = pow(clamp((s2Far - s2MistRange.x) /
        (s2MistRange.y - s2MistRange.x), 0.0, 1.0), s2MistRange.z);
      if (s2MistHeight.y > 0.0)
        s2Dense *= pow(clamp((s2MistHeight.x + s2MistHeight.y - vS2Position.z) /
          s2MistHeight.y, 0.0, 1.0), s2MistHeight.z);
      gl_FragColor.rgb = mix(gl_FragColor.rgb, s2SkyLight(s2Mist, s2MistColor,
        s2MistTurn, s2Sight / max(s2Far, 1e-3), (1.0 - s2Dense) * s2MistRange.w), s2Dense);
    #endif
    #include <tonemapping_fragment>
  `,
}
