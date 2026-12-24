// Lays a map's volumetric fog over its frame: haze that hangs in boxes and
// glows with the light baked at each point. The game fills a grid along the
// view and samples it; this marches each pixel's ray to the surface behind it.
// The haze of runtime lights and the sun is not drawn, nor is moving noise.
import * as THREE from 'three'
import { type FogVolume, type VolumetricFog } from '../../studio.pb.js'
import { layered, tableOf } from './lighting.js'
import type { TextureCache } from '../textures.js'

// density is the share of light that a unit of the thickest haze stops at a
// strength of one: the engine's own constant.
const density = 0.0022

// steps is how many points along a ray the haze is read at.
const steps = 48

// maxHits is how many of the map's volumes one ray may pass through.
const maxHits = 24

// color is a linear color as three numbers.
const color = ([r = 1, g = 1, b = 1]: number[] = []) => [r, g, b]

// point is a position as a vector.
const point = ([x = 0, y = 0, z = 0]: number[] = []) =>
  new THREE.Vector3(x, y, z)

// volumeRow packs a volume into a row of the table: the transform from the
// world into its box as zero to one, its shape, falloff, strength and own
// scale of the baked light, its own color, and how fast its top and sides thin.
function volumeRow(volume: FogVolume): number[] {
  // Invert the transform from the unit box into three rows.
  const rows = volume.transform ?? []
  const mins = point(volume.mins)
  const size = point(volume.maxs).sub(mins)
  const into = new THREE.Matrix4()
    .set(...([...rows, 0, 0, 0, 1] as Parameters<THREE.Matrix4['set']>))
    .multiply(new THREE.Matrix4().makeTranslation(mins))
    .multiply(new THREE.Matrix4().makeScale(size.x, size.y, size.z))
    .invert()
    .transpose()

  // A negative scale or flag keeps the fog's own light or color.
  return [
    ...into.elements.slice(0, 12),
    volume.shape ?? 0,
    volume.falloff ?? 0,
    volume.strength ?? 0,
    volume.relit ? (volume.indirect ?? 0) : -1,
    ...color(volume.color),
    volume.color?.length ? 1 : 0,
    size.z / Math.max(volume.depth ?? 0, 1),
    Math.min(size.x, size.y) / 2 / Math.max(volume.edgeWidth ?? 0, 1),
    0,
    0,
  ]
}

// hazeUniforms returns the uniforms of a map's haze. space is the group that
// places the map.
export function hazeUniforms(
  fog: VolumetricFog,
  textures: TextureCache,
  space: THREE.Object3D,
) {
  // Place the baked light, the volumes and the fades.
  space.updateWorldMatrix(true, false)
  const start = fog.fadeStart ?? 0
  const uniforms = {
    source: { value: null as THREE.Texture | null },
    depth: { value: null as THREE.Texture | null },
    light: { value: layered() as THREE.Texture },
    mins: { value: point(fog.mins) },
    maxs: { value: point(fog.maxs) },
    volumes: { value: tableOf((fog.volumes ?? []).map(volumeRow)) },
    tint: { value: new THREE.Vector3(...color(fog.color)) },
    strength: { value: (fog.strength ?? 0) * density },
    indirect: { value: fog.indirect ?? 0 },
    reach: {
      value: new THREE.Vector3(
        start,
        Math.max(fog.fadeEnd ?? 0, start + 1),
        fog.drawDistance ?? 0,
      ),
    },
    unproject: { value: new THREE.Matrix4() },
    view: { value: new THREE.Matrix4() },
    space: { value: space.matrixWorld.clone().invert() },
  }

  // Swap the baked light in once it loads.
  void textures.layers(fog.irradiance ?? '').then((texture) => {
    if (texture) uniforms.light.value = texture
  })
  return uniforms
}

// hazeFragment returns the shader that draws the frame through the haze of
// count volumes.
export const hazeFragment = (count: number) => /* glsl */ `
  precision highp sampler2DArray;
  uniform sampler2D source, depth, volumes;
  uniform sampler2DArray light;
  uniform vec3 mins, maxs, tint, reach;
  uniform float strength, indirect;
  uniform mat4 unproject, view, space;
  varying vec2 vUv;

  // row reads one vector of a volume.
  vec4 row(int volume, int column) {
    return texelFetch(volumes, ivec2(column, volume), 0);
  }

  // into moves a point or a direction into a volume's box.
  vec3 into(int volume, vec4 p) {
    return vec3(dot(row(volume, 0), p), dot(row(volume, 1), p), dot(row(volume, 2), p));
  }

  // baked is the mean light at a point.
  vec3 baked(vec3 at) {
    vec3 uvw = (at - mins) / (maxs - mins);
    float depth = float(textureSize(light, 0).z);
    float z = clamp(uvw.z * depth - 0.5, 0.0, depth - 1.0);
    float low = floor(z);
    return mix(textureLod(light, vec3(uvw.xy, low), 0.0).rgb,
      textureLod(light, vec3(uvw.xy, min(low + 1.0, depth - 1.0)), 0.0).rgb, z - low);
  }

  // thickness is how much of its strength a volume has at a point of its box.
  float thickness(int volume, vec3 p) {
    vec4 shape = row(volume, 3);
    vec3 away = abs(2.0 * p - 1.0);
    float thick = 1.0;
    if (shape.x == 0.0) thick = 1.0 - max(away.x, max(away.y, away.z));
    else if (shape.x == 1.0) thick = 1.0 - length(away);
    else if (shape.x == 2.0) {
      vec4 thin = row(volume, 5);
      thick = min(clamp((1.0 - p.z) * thin.x, 0.0, 1.0),
        (1.0 - max(away.x, away.y)) * thin.y);
    }
    thick = clamp(thick, 0.0, 1.0);
    return thick > 0.0 ? pow(thick, shape.y) : 0.0;
  }

  void main() {
    // Find the pixel's ray in the game's space, and the surface that ends it.
    vec4 frame = texture2D(source, vUv);
    vec4 seen = unproject * vec4(vec3(vUv, texture2D(depth, vUv).x) * 2.0 - 1.0, 1.0);
    seen.xyz /= seen.w;
    float end = min(length(seen.xyz), reach.z);
    vec3 ray = mat3(space) * mat3(view) * normalize(seen.xyz);
    vec3 eye = (space * vec4(view[3].xyz, 1.0)).xyz;

    // Gather the volumes the ray passes through, and where the first starts
    // and the last ends.
    int hits[${maxHits}];
    int found = 0;
    float from = end, to = reach.x;
    for (int i = 0; i < ${count} && found < ${maxHits}; i++) {
      vec3 slope = into(i, vec4(ray, 0.0));
      slope = mix(slope, vec3(1e-9), lessThan(abs(slope), vec3(1e-9)));
      vec3 a = -into(i, vec4(eye, 1.0)) / slope;
      vec3 b = a + 1.0 / slope;
      vec3 near = min(a, b), far = max(a, b);
      float enter = max(max(near.x, near.y), max(near.z, reach.x));
      float leave = min(min(far.x, far.y), min(far.z, end));
      if (enter >= leave) continue;
      hits[found++] = i;
      from = min(from, enter);
      to = max(to, leave);
    }

    // March between them front to back, starting off the grid by a step's
    // share that changes from pixel to pixel.
    float stride = (to - from) / ${steps.toFixed(1)};
    float jitter = fract(52.9829189 * fract(dot(gl_FragCoord.xy, vec2(0.06711056, 0.00583715))));
    float left = 1.0;
    vec3 glow = vec3(0.0);
    for (int s = 0; s < ${steps} && found > 0; s++) {
      // Take the thickest volume here, and the light and color each asks for.
      float at = from + (float(s) + jitter) * stride;
      vec3 here = eye + ray * at;
      float thick = 0.0, lit = indirect;
      vec3 hue = tint;
      for (int h = 0; h < found; h++) {
        vec3 p = into(hits[h], vec4(here, 1.0));
        if (p != clamp(p, 0.0, 1.0)) continue;
        float weight = thickness(hits[h], p);
        if (weight <= 0.0) continue;
        vec4 shape = row(hits[h], 3), own = row(hits[h], 4);
        thick = max(thick, min(weight * shape.z, 1.0));
        if (shape.w >= 0.0) lit = mix(lit, shape.w, weight);
        hue = mix(hue, own.rgb, weight * own.a);
      }
      if (thick <= 0.0) continue;

      // Add its light through the haze in front of it.
      float stopped = thick * strength * stride *
        clamp((at - reach.x) / (reach.y - reach.x), 0.0, 1.0);
      glow += baked(here) * lit * hue * stopped * left;
      left *= exp(-stopped);
    }
    gl_FragColor = vec4(frame.rgb * left + glow, 1.0);
  }
`
