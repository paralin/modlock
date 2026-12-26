// What every lighting shader shares: the buffers, reached by address, the
// random sequence, and the light a ray finds where it lands.
#ifndef USE_BVH
#extension GL_EXT_ray_query : require
#endif
#extension GL_EXT_buffer_reference : require
#extension GL_EXT_scalar_block_layout : require
#extension GL_EXT_shader_explicit_arithmetic_types_int64 : require

layout(local_size_x = 64) in;

const float PI = 3.14159265359;
const uint NONE = 0xffffffffu;

// Triangle is one surface triangle. A lightmapped one has three atlas
// coordinates in texels; any other has one light sample of its own.
struct Triangle {
  vec3 position[3];
  vec3 normal[3];
  vec2 uv[3];
  uint albedo;    // unorm 8 bit RGB
  uint emission;  // shared exponent RGB
  uint texel;     // its own light sample, or NONE when lightmapped
};

// Texel is one light sample: a lightmap texel, or a whole triangle.
struct Texel {
  uint pixel;     // x | y << 16, or NONE for a whole triangle
  uint triangle;
};

// Light is one light source. kind 0 is a distant disk, 1 a sphere, 2 a
// rectangle that shines along its direction, and 3 a patch of glowing
// triangles.
struct Light {
  vec3 position;  // or the direction toward a distant disk
  uint kind;
  vec3 direction;
  float radius;   // a sphere's radius, or a distant disk's angular radius
  vec3 color;     // the light arriving face on at a unit distance
  float range;    // fades to none here; zero never fades
  vec3 axisU;     // a rectangle's half extents
  float cosInner;
  vec3 axisV;
  float cosOuter;
  uint bounceOnly; // leave its own light out, as the game draws it live
  uint firstGlow;  // a patch's run of glowing triangles
  uint glowCount;
};

// Glow is one glowing triangle and its patch's area up to its end.
struct Glow {
  uint triangle;
  float area;
};

// BVHNode is one node of the binary BVH used when hardware ray queries are not
// available. When count > 0 it is a leaf covering count triangles at first;
// otherwise first is the left child and first + 1 is the right child.
struct BVHNode {
  vec3 bmin;
  uint first;
  vec3 bmax;
  uint count;
};

// BVHTri is one triangle laid out for Möller-Trumbore intersection.
struct BVHTri {
  vec3 v0;
  vec3 e1;
  vec3 e2;
  uint index;
};

layout(buffer_reference, scalar) readonly buffer Positions { vec3 at[]; };
layout(buffer_reference, scalar) readonly buffer Triangles { Triangle at[]; };
layout(buffer_reference, scalar) readonly buffer Texels { Texel at[]; };
layout(buffer_reference, scalar) readonly buffer Lights { Light at[]; };
layout(buffer_reference, scalar) readonly buffer Glows { Glow at[]; };
layout(buffer_reference, scalar) readonly buffer BVHNodes { BVHNode at[]; };
layout(buffer_reference, scalar) readonly buffer BVHTriangles { BVHTri at[]; };
layout(buffer_reference, scalar) buffer Words { uint at[]; };
layout(buffer_reference, scalar) buffer Pairs { uvec2 at[]; };
layout(buffer_reference, scalar) buffer Floats { float at[]; };

// Job is everything a pass reads, filled once per bake.
layout(buffer_reference, scalar) buffer Job {
  uint64_t scene;
  Triangles triangles;
  Texels texels;
  Words atlas;        // atlas pixel to texel, or NONE
  Lights lights;
  Glows glows;
  Words cells;        // the light grid: each cell's first item, then one past the last
  Words cellLights;   // the light of each item
  Pairs direct;       // three pairs per texel, as Sum packs them
  Pairs indirect;
  Pairs scratch;
  Words radiosity;    // the light each texel sends out, shared exponent RGB
  Floats probes;
  BVHNodes bvhNodes;
  BVHTriangles bvhTriangles;
  vec3 gridOrigin;
  float gridCell;
  uvec3 gridSize;
  uint lightCount;
  vec3 sky;           // the sky's light, by the vertical direction
  uint width;
  vec3 ground;
  float bias;
};

// sum is the light a sample gathers: its total per color, the direction it
// comes from by luminance, and the light the surface itself receives.
struct Sum {
  vec3 total;
  vec3 toward;
  vec3 received;
};

float luminance(vec3 c) { return dot(c, vec3(0.2126, 0.7152, 0.0722)); }

void add(inout Sum sum, vec3 light, vec3 toward, float facing) {
  sum.total += light;
  sum.toward += luminance(light) * toward;
  sum.received += light * facing;
}

// half floats hold a sum: nine of them and three to spare in three pairs.
void store(Pairs to, uint i, Sum s) {
  to.at[i * 3] = uvec2(packHalf2x16(s.total.xy), packHalf2x16(vec2(s.total.z, s.toward.x)));
  to.at[i * 3 + 1] = uvec2(packHalf2x16(s.toward.yz), packHalf2x16(s.received.xy));
  to.at[i * 3 + 2] = uvec2(packHalf2x16(vec2(s.received.z, 0.0)), 0u);
}

Sum load(Pairs from, uint i) {
  uvec2 a = from.at[i * 3], b = from.at[i * 3 + 1], c = from.at[i * 3 + 2];
  vec2 zx = unpackHalf2x16(a.y), yz = unpackHalf2x16(b.x);
  return Sum(vec3(unpackHalf2x16(a.x), zx.x), vec3(zx.y, yz),
             vec3(unpackHalf2x16(b.y), unpackHalf2x16(c.x).x));
}

uint packShared(vec3 c) {
  c = clamp(c, vec3(0.0), vec3(65408.0));
  float top = max(max(c.r, c.g), max(c.b, 1.52587890625e-5));
  float e = floor(log2(top)) + 1.0;
  float scale = exp2(9.0 - e);
  if (floor(top * scale + 0.5) >= 512.0) { e += 1.0; scale *= 0.5; }
  uvec3 m = uvec3(min(floor(c * scale + 0.5), vec3(511.0)));
  return m.r | m.g << 9 | m.b << 18 | uint(e + 15.0) << 27;
}

vec3 unpackShared(uint v) {
  return vec3(v & 511u, v >> 9 & 511u, v >> 18 & 511u) * exp2(float(v >> 27) - 24.0);
}

// The random numbers: a hash seeds each sample's place in a low discrepancy
// sequence, so its samples spread evenly and neighbors differ.
uint hash(uint x) {
  x = x * 747796405u + 2891336453u;
  x = ((x >> ((x >> 28) + 4u)) ^ x) * 277803737u;
  return (x >> 22) ^ x;
}

vec2 sequence(uint seed, uint i) {
  vec2 shift = vec2(hash(seed), hash(seed ^ 0x9e3779b9u)) * 2.3283064365386963e-10;
  return fract(shift + vec2(0.7548776662466927, 0.5698402909980532) * float(i & 0xffffu));
}

// draw is one random number of a seed's.
float draw(uint seed, uint i) {
  return float(hash(seed ^ (i * 0x9e3779b9u))) * 2.3283064365386963e-10;
}

mat3 basis(vec3 n) {
  float s = n.z >= 0.0 ? 1.0 : -1.0;
  float a = -1.0 / (s + n.z);
  float b = n.x * n.y * a;
  return mat3(vec3(1.0 + s * n.x * n.x * a, s * b, -s * n.x),
              vec3(b, s + n.y * n.y * a, -n.y), n);
}

// Surface is where a light sample sits.
struct Surface {
  vec3 position;
  vec3 normal;     // the shading normal
  vec3 geometric;
};

// surface places a texel's sample, jittered within the texel and kept inside
// its triangle.
Surface surface(Job job, Texel texel, vec2 jitter) {
  Triangle t = job.triangles.at[texel.triangle];
  vec3 w = vec3(1.0 / 3.0);
  if (texel.pixel != NONE) {
    // Solve for the point's barycentric weights in the atlas.
    vec2 p = vec2(texel.pixel & 0xffffu, texel.pixel >> 16) + jitter;
    vec2 a = t.uv[1] - t.uv[0], b = t.uv[2] - t.uv[0], c = p - t.uv[0];
    float area = a.x * b.y - a.y * b.x;
    if (abs(area) > 1e-9) {
      w.y = (c.x * b.y - c.y * b.x) / area;
      w.z = (a.x * c.y - a.y * c.x) / area;
      w.x = 1.0 - w.y - w.z;

      // Pull a point outside the triangle back to it, a little inside the edge.
      w = max(w, vec3(0.002));
      w /= w.x + w.y + w.z;
    }
  }
  Surface s;
  s.position = t.position[0] * w.x + t.position[1] * w.y + t.position[2] * w.z;
  s.normal = t.normal[0] * w.x + t.normal[1] * w.y + t.normal[2] * w.z;
  s.geometric = cross(t.position[1] - t.position[0], t.position[2] - t.position[0]);
  float size = length(s.geometric), bent = length(s.normal);
  s.geometric = size > 0.0 ? s.geometric / size : vec3(0.0, 0.0, 1.0);
  s.normal = bent > 0.0 ? s.normal / bent : s.geometric;
  if (dot(s.geometric, s.normal) < 0.0) s.geometric = -s.geometric;
  return s;
}

// Found is what a gathering ray brings back.
struct Found {
  vec3 light;
  float distance;  // negative when the ray met a surface's back
};

#ifdef USE_BVH
// bvhInvDir returns the safe component-wise reciprocal of a ray direction.
vec3 bvhInvDir(vec3 d) {
  return 1.0 / mix(d, vec3(1e-12), lessThan(abs(d), vec3(1e-12)));
}

// bvhHitBox returns the entry distance if the ray meets the box in [tMin, tMax],
// or 1e30 on a miss.
float bvhHitBox(vec3 orig, vec3 invDir, float tMin, float tMax, vec3 bmin, vec3 bmax) {
  vec3 t0 = (bmin - orig) * invDir;
  vec3 t1 = (bmax - orig) * invDir;
  vec3 near = min(t0, t1);
  vec3 far = max(t0, t1);
  float enter = max(max(near.x, near.y), max(near.z, tMin));
  float leave = min(min(far.x, far.y), min(far.z, tMax));
  return enter <= leave ? enter : 1e30;
}

// bvhHitTri tests one triangle with Möller-Trumbore. det > 0 is a front face.
bool bvhHitTri(vec3 orig, vec3 dir, float tMin, float tMax, BVHTri t, bool cullBack,
               out float hitT, out vec2 bary, out bool front) {
  vec3 pvec = cross(dir, t.e2);
  float det = dot(t.e1, pvec);
  if (cullBack) {
    if (det <= 1e-8) return false;
  } else {
    if (abs(det) <= 1e-8) return false;
  }
  float invDet = 1.0 / det;
  vec3 tvec = orig - t.v0;
  float u = dot(tvec, pvec) * invDet;
  if (u < 0.0 || u > 1.0) return false;
  vec3 qvec = cross(tvec, t.e1);
  float v = dot(dir, qvec) * invDet;
  if (v < 0.0 || u + v > 1.0) return false;
  float d = dot(t.e2, qvec) * invDet;
  if (d < tMin || d > tMax) return false;
  hitT = d;
  bary = vec2(u, v);
  front = det > 0.0;
  return true;
}

// blocked reports whether anything stands between a point and reach along a
// direction.
bool blocked(Job job, vec3 from, vec3 toward, float reach) {
  vec3 invDir = bvhInvDir(toward);
  uint stack[64];
  int sp = 0;
  BVHNode root = job.bvhNodes.at[0];
  if (bvhHitBox(from, invDir, 0.0, reach, root.bmin, root.bmax) >= 1e30) return false;
  stack[sp++] = 0u;
  while (sp > 0) {
    BVHNode node = job.bvhNodes.at[stack[--sp]];
    if (node.count > 0u) {
      for (uint k = 0u; k < node.count; k++) {
        float hitT; vec2 bary; bool front;
        if (bvhHitTri(from, toward, 0.0, reach, job.bvhTriangles.at[node.first + k], false, hitT, bary, front))
          return true;
      }
    } else {
      BVHNode left = job.bvhNodes.at[node.first];
      BVHNode right = job.bvhNodes.at[node.first + 1u];
      float tl = bvhHitBox(from, invDir, 0.0, reach, left.bmin, left.bmax);
      float tr = bvhHitBox(from, invDir, 0.0, reach, right.bmin, right.bmax);
      if (tl < tr) {
        if (tr < 1e30) stack[sp++] = node.first + 1u;
        if (tl < 1e30) stack[sp++] = node.first;
      } else {
        if (tl < 1e30) stack[sp++] = node.first;
        if (tr < 1e30) stack[sp++] = node.first + 1u;
      }
    }
  }
  return false;
}

// traceClosest finds the nearest hit in [tMin, tMax].
bool traceClosest(Job job, vec3 from, vec3 toward, float tMin, float tMax, bool cullBack,
                  out uint prim, out vec2 bary, out float dist, out bool front) {
  vec3 invDir = bvhInvDir(toward);
  uint stack[64];
  int sp = 0;
  bool hit = false;
  dist = tMax;
  prim = 0u;
  bary = vec2(0.0);
  front = true;
  BVHNode root = job.bvhNodes.at[0];
  if (bvhHitBox(from, invDir, tMin, dist, root.bmin, root.bmax) >= 1e30) return false;
  stack[sp++] = 0u;
  while (sp > 0) {
    BVHNode node = job.bvhNodes.at[stack[--sp]];
    if (node.count > 0u) {
      for (uint k = 0u; k < node.count; k++) {
        BVHTri tri = job.bvhTriangles.at[node.first + k];
        float hitT; vec2 b; bool f;
        if (bvhHitTri(from, toward, tMin, dist, tri, cullBack, hitT, b, f)) {
          hit = true;
          dist = hitT;
          prim = tri.index;
          bary = b;
          front = f;
        }
      }
    } else {
      BVHNode left = job.bvhNodes.at[node.first];
      BVHNode right = job.bvhNodes.at[node.first + 1u];
      float tl = bvhHitBox(from, invDir, tMin, dist, left.bmin, left.bmax);
      float tr = bvhHitBox(from, invDir, tMin, dist, right.bmin, right.bmax);
      if (tl < tr) {
        if (tr < 1e30) stack[sp++] = node.first + 1u;
        if (tl < 1e30) stack[sp++] = node.first;
      } else {
        if (tl < 1e30) stack[sp++] = node.first;
        if (tr < 1e30) stack[sp++] = node.first + 1u;
      }
    }
  }
  return hit;
}

// find follows a ray to the light its first surface sends back, or the sky.
Found find(Job job, vec3 from, vec3 toward) {
  uint index; vec2 b; float d; bool front;
  if (!traceClosest(job, from, toward, 0.0, 1e6, false, index, b, d, front))
    return Found(mix(job.ground, job.sky, smoothstep(-0.05, 0.05, toward.z)), 1e6);
  if (!front) return Found(vec3(0.0), -d);

  // Read the light the surface sends out where the ray met it.
  Triangle t = job.triangles.at[index];
  uint texel = t.texel;
  if (texel == NONE) {
    uvec2 p = uvec2(t.uv[0] * (1.0 - b.x - b.y) + t.uv[1] * b.x + t.uv[2] * b.y);
    texel = job.atlas.at[p.y * job.width + p.x];
  }
  return Found(texel == NONE ? vec3(0.0) : unpackShared(job.radiosity.at[texel]), d);
}

// traceView finds the nearest front-facing surface from a camera ray.
bool traceView(Job job, vec3 from, vec3 toward, out uint prim, out vec2 bary) {
  float d; bool front;
  return traceClosest(job, from, toward, 1.0, 1e6, true, prim, bary, d, front);
}
#else
// blocked reports whether anything stands between a point and reach along a
// direction.
bool blocked(Job job, vec3 from, vec3 toward, float reach) {
  rayQueryEXT ray;
  rayQueryInitializeEXT(ray, accelerationStructureEXT(job.scene),
    gl_RayFlagsOpaqueEXT | gl_RayFlagsTerminateOnFirstHitEXT, 0xff, from, 0.0, toward, reach);
  while (rayQueryProceedEXT(ray)) {}
  return rayQueryGetIntersectionTypeEXT(ray, true) != gl_RayQueryCommittedIntersectionNoneEXT;
}

// find follows a ray to the light its first surface sends back, or the sky.
Found find(Job job, vec3 from, vec3 toward) {
  rayQueryEXT ray;
  rayQueryInitializeEXT(ray, accelerationStructureEXT(job.scene), gl_RayFlagsOpaqueEXT, 0xff,
    from, 0.0, toward, 1e6);
  while (rayQueryProceedEXT(ray)) {}
  if (rayQueryGetIntersectionTypeEXT(ray, true) == gl_RayQueryCommittedIntersectionNoneEXT)
    return Found(mix(job.ground, job.sky, smoothstep(-0.05, 0.05, toward.z)), 1e6);
  float d = rayQueryGetIntersectionTEXT(ray, true);
  if (!rayQueryGetIntersectionFrontFaceEXT(ray, true)) return Found(vec3(0.0), -d);

  // Read the light the surface sends out where the ray met it.
  uint index = rayQueryGetIntersectionPrimitiveIndexEXT(ray, true);
  Triangle t = job.triangles.at[index];
  uint texel = t.texel;
  if (texel == NONE) {
    vec2 b = rayQueryGetIntersectionBarycentricsEXT(ray, true);
    uvec2 p = uvec2(t.uv[0] * (1.0 - b.x - b.y) + t.uv[1] * b.x + t.uv[2] * b.y);
    texel = job.atlas.at[p.y * job.width + p.x];
  }
  return Found(texel == NONE ? vec3(0.0) : unpackShared(job.radiosity.at[texel]), d);
}

// traceView finds the nearest front-facing surface from a camera ray.
bool traceView(Job job, vec3 from, vec3 toward, out uint prim, out vec2 bary) {
  rayQueryEXT ray;
  rayQueryInitializeEXT(ray, accelerationStructureEXT(job.scene),
    gl_RayFlagsOpaqueEXT | gl_RayFlagsCullBackFacingTrianglesEXT, 0xff, from, 1.0, toward, 1e6);
  while (rayQueryProceedEXT(ray)) {}
  if (rayQueryGetIntersectionTypeEXT(ray, true) == gl_RayQueryCommittedIntersectionNoneEXT)
    return false;
  prim = rayQueryGetIntersectionPrimitiveIndexEXT(ray, true);
  bary = rayQueryGetIntersectionBarycentricsEXT(ray, true);
  return true;
}
#endif

// Shine is the light one point of a light sends to a place, before anything
// in the way.
struct Shine {
  vec3 color;
  vec3 toward;
  float reach;
};

// shine picks the point of a light at u, and in a patch the triangle at
// choice, and returns what it sends to position.
Shine shine(Job job, Light light, vec3 position, vec2 u, float choice) {
  float angle = 2.0 * PI * u.y;
  vec3 toward;
  float reach = 1e6;
  vec3 color = light.color;
  if (light.kind == 0) {
    vec2 disk = sqrt(u.x) * light.radius * vec2(cos(angle), sin(angle));
    toward = normalize(light.position + basis(light.position) * vec3(disk, 0.0));
  } else if (light.kind == 3) {
    // Pick a triangle of the patch by its area, then a point on it.
    float area = job.glows.at[light.firstGlow + light.glowCount - 1u].area;
    uint low = light.firstGlow, high = light.firstGlow + light.glowCount - 1u;
    while (low < high) {
      uint middle = (low + high) / 2u;
      if (job.glows.at[middle].area < choice * area) low = middle + 1u;
      else high = middle;
    }
    Triangle t = job.triangles.at[job.glows.at[low].triangle];
    float r = sqrt(u.x);
    vec3 on = t.position[0] * (1.0 - r) + t.position[1] * (r * (1.0 - u.y)) + t.position[2] * (r * u.y);

    // Its light spreads from its face by the cosine, over its area. Very
    // close points count as a little farther, or they would sparkle.
    vec3 to = on - position;
    float squared = dot(to, to);
    reach = sqrt(max(squared, 1e-4));
    toward = to / reach;
    vec3 out_ = normalize(cross(t.position[1] - t.position[0], t.position[2] - t.position[0]));
    color *= max(dot(-toward, out_), 0.0) * area / max(squared, 0.05 * area + 1.0);
    float fade = min(length(light.position - position) / light.range, 1.0);
    color *= (1.0 - fade * fade * fade * fade) * (1.0 - fade * fade * fade * fade);
    reach -= 1.0;
  } else {
    vec3 offset;
    if (light.kind == 1) {
      float z = 1.0 - 2.0 * u.x;
      offset = light.radius * vec3(sqrt(max(0.0, 1.0 - z * z)) * vec2(cos(angle), sin(angle)), z);
    } else {
      offset = light.axisU * (2.0 * u.x - 1.0) + light.axisV * (2.0 * u.y - 1.0);
    }
    vec3 to = light.position + offset - position;
    float squared = max(dot(to, to), 1.0);
    reach = sqrt(squared);
    toward = to / reach;

    // Dim it with distance, by its range and by its cone.
    color /= max(squared, light.radius * light.radius + 1.0);
    if (light.range > 0.0) {
      float r = min(reach / light.range, 1.0);
      float window = 1.0 - r * r * r * r;
      color *= window * window;
    }
    if (light.cosOuter > -1.0) {
      float along = dot(-toward, light.direction);
      color *= smoothstep(light.cosOuter, max(light.cosInner, light.cosOuter + 1e-3), along);
    }
    if (light.kind == 2) color *= max(dot(-toward, light.direction), 0.0);
    reach -= light.radius;
  }
  return Shine(color, toward, reach);
}

// brightness is the size of a light's color.
float brightness(vec3 color) { return max(color.r, max(color.g, color.b)); }

// lit adds one light's direct light at a point to a sum. facing is the
// surface's normal, or zero for a point in the air. It casts samples rays,
// starting at the given place in the seed's sequence, so that the points of
// one texel share out the light between them.
//
// Most of the grain in an area light comes from where on it the few rays
// happen to go, not from shadows. So the light it would send unblocked is
// averaged over many of its points, which takes no rays, and the rays only
// measure the share of it that arrives.
void lit(Job job, inout Sum sum, Light light, vec3 position, vec3 normal, vec3 geometric,
         uint seed, uint first, uint samples, out vec3 mean) {
  mean = vec3(0.0);
  bool air = dot(normal, normal) == 0.0;

  // A light that is small from here needs few points.
  vec3 to = light.position - position;
  float size = light.kind == 0 ? 0.0 : light.kind == 1 ? light.radius
    : light.kind == 2 ? length(light.axisU) + length(light.axisV)
    : 2.0 * sqrt(job.glows.at[light.firstGlow + light.glowCount - 1u].area);
  uint points = max(samples, size * size < 0.01 * dot(to, to) ? 1u : 16u);
  Sum open = Sum(vec3(0.0), vec3(0.0), vec3(0.0));
  float share = 1.0 / float(points);
  for (uint i = 0; i < points; i++) {
    uint n = first * points + i;
    Shine s = shine(job, light, position, sequence(seed, n), draw(seed, n));
    float facing = air ? 1.0 : dot(s.toward, normal);
    if (!air && (facing <= 0.0 || dot(s.toward, geometric) <= 0.0)) continue;
    add(open, s.color * share, s.toward, facing);
    mean += s.color * share;
  }
  if (brightness(mean) < 1e-6) return;

  // Cast rays for the share of it that arrives.
  float sent = 0.0, arrived = 0.0;
  vec3 from = position + geometric * job.bias;
  for (uint i = 0; i < samples; i++) {
    uint n = first * samples + i;
    Shine s = shine(job, light, position, sequence(seed ^ 0x2545f491u, n), draw(seed ^ 0x2545f491u, n));
    float facing = air ? 1.0 : dot(s.toward, normal);
    if (!air && (facing <= 0.0 || dot(s.toward, geometric) <= 0.0)) continue;
    float strength = brightness(s.color) * facing;
    if (strength <= 0.0) continue;
    sent += strength;
    if (s.reach > job.bias && blocked(job, from, s.toward, s.reach - job.bias)) continue;
    arrived += strength;
  }
  float seen = sent > 0.0 ? arrived / sent : 0.0;
  mean *= seen;
  sum.received += open.received * seen;
  if (light.bounceOnly != 0u) return;
  sum.total += open.total * seen;
  sum.toward += open.toward * seen;
}

// cell returns the light grid cell a point falls in.
uint cell(Job job, vec3 position) {
  uvec3 c = uvec3(clamp((position - job.gridOrigin) / job.gridCell, vec3(0.0), vec3(job.gridSize - 1u)));
  return (c.z * job.gridSize.y + c.y) * job.gridSize.x + c.x;
}
