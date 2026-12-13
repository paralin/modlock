// Atmosphere and model appearance helpers. Mods use these to tint and fade
// models, switch compiled material groups, and tune Deadlock's sun light, sky
// brightness, volumetric fog controller, and gradient fog at runtime.

import { findEntities, fireInput, writeField } from './host.gen.js'

/** packColor encodes 0..255 RGBA channels into Modlock's 0xRRGGBBAA integer. */
export function packColor(r: number, g: number, b: number, a = 255): number {
  // Clamp each channel to an 8-bit unsigned integer before bit-packing.
  const cr = Math.max(0, Math.min(255, Math.round(r)))
  const cg = Math.max(0, Math.min(255, Math.round(g)))
  const cb = Math.max(0, Math.min(255, Math.round(b)))
  const ca = Math.max(0, Math.min(255, Math.round(a)))
  return ((cr << 24) | (cg << 16) | (cb << 8) | ca) >>> 0
}

/**
 * setRenderColor tints a model entity with 0..255 RGB channels and optionally
 * updates its translucency alpha (0..255).
 */
export function setRenderColor(
  handle: number,
  r: number,
  g: number,
  b: number,
  alpha?: number,
): boolean {
  // Apply RGB tint first, then opacity when the caller supplied an alpha.
  const ok = fireInput(handle, 'Color', { color: packColor(r, g, b, 255) })
  if (alpha !== undefined) {
    return setRenderAlpha(handle, alpha) && ok
  }
  return ok
}

/** setRenderAlpha sets a model entity's render opacity from 0 to 255. */
export function setRenderAlpha(handle: number, alpha: number): boolean {
  // Clamp to the engine's 0..255 renderamt byte range.
  const clamped = Math.max(0, Math.min(255, Math.round(alpha)))
  return fireInput(handle, 'Alpha', { integer: clamped })
}

/**
 * setMaterialGroup switches a compiled model's material group by name or skin
 * index, letting one model swap lighting or diagnostic material sets in place.
 */
export function setMaterialGroup(
  handle: number,
  group: string | number,
): boolean {
  // Dispatch numeric indices through Skin and named groups through SetMaterialGroup.
  if (typeof group === 'number') {
    return fireInput(handle, 'Skin', { integer: Math.trunc(group) })
  }
  return fireInput(handle, 'SetMaterialGroup', { text: group })
}

/** AtmosphereOptions tunes the map's sky, sun light, and fog entities. */
export interface AtmosphereOptions {
  /** sunColor tints light_environment as 0..255 RGB. */
  sunColor?: readonly [number, number, number]
  /** sunBrightness sets light_environment's direct light brightness. */
  sunBrightness?: number
  /** skyIntensity sets light_environment's ambient sky light intensity. */
  skyIntensity?: number
  /** skyBrightness scales env_sky brightness. */
  skyBrightness?: number
  /** volumetricScattering sets env_volumetric_fog_controller scattering. */
  volumetricScattering?: number
  /** volumetricAnisotropy sets env_volumetric_fog_controller anisotropy (-1..1). */
  volumetricAnisotropy?: number
  /** volumetricDrawDistance sets env_volumetric_fog_controller draw distance. */
  volumetricDrawDistance?: number
  /** gradientFogColor tints env_gradient_fog as 0..255 RGB. */
  gradientFogColor?: readonly [number, number, number]
  /** gradientFogStart sets env_gradient_fog start distance in world units. */
  gradientFogStart?: number
  /** gradientFogEnd sets env_gradient_fog end distance in world units. */
  gradientFogEnd?: number
  /** gradientFogMaxOpacity sets env_gradient_fog max opacity (0..1). */
  gradientFogMaxOpacity?: number
}

/**
 * setAtmosphere applies any provided sky, sun, volumetric fog, and gradient
 * fog settings to the active world's matching atmosphere entities. Missing
 * entities are skipped so the call works on any map.
 */
export function setAtmosphere(options: AtmosphereOptions): void {
  // Update direct sun tint, brightness, and ambient sky light on light_environment.
  if (
    options.sunColor !== undefined ||
    options.sunBrightness !== undefined ||
    options.skyIntensity !== undefined
  ) {
    for (const light of findEntities('light_environment')) {
      if (options.sunColor !== undefined) {
        const [r, g, b] = options.sunColor
        fireInput(light, 'SetColor', { color: packColor(r, g, b, 255) })
      }
      if (options.sunBrightness !== undefined) {
        writeField(
          light,
          'CBarnLight',
          'm_flBrightness',
          'float32',
          options.sunBrightness,
        )
      }
      if (options.skyIntensity !== undefined) {
        writeField(
          light,
          'CEnvironmentLight',
          'm_flSkyIntensity',
          'float32',
          options.skyIntensity,
        )
      }
    }
  }

  // Scale the skybox exposure on env_sky.
  if (options.skyBrightness !== undefined) {
    for (const sky of findEntities('env_sky')) {
      writeField(
        sky,
        'CEnvSky',
        'm_flBrightnessScale',
        'float32',
        options.skyBrightness,
      )
    }
  }

  // Tune GPU froxel volumetric fog scattering, anisotropy, and draw distance.
  if (
    options.volumetricScattering !== undefined ||
    options.volumetricAnisotropy !== undefined ||
    options.volumetricDrawDistance !== undefined
  ) {
    for (const fog of findEntities('env_volumetric_fog_controller')) {
      if (options.volumetricScattering !== undefined) {
        writeField(
          fog,
          'CEnvVolumetricFogController',
          'm_flScattering',
          'float32',
          options.volumetricScattering,
        )
      }
      if (options.volumetricAnisotropy !== undefined) {
        writeField(
          fog,
          'CEnvVolumetricFogController',
          'm_flAnisotropy',
          'float32',
          options.volumetricAnisotropy,
        )
      }
      if (options.volumetricDrawDistance !== undefined) {
        writeField(
          fog,
          'CEnvVolumetricFogController',
          'm_flDrawDistance',
          'float32',
          options.volumetricDrawDistance,
        )
      }
    }
  }

  // Adjust atmospheric horizon haze color, distances, and opacity on env_gradient_fog.
  if (
    options.gradientFogColor !== undefined ||
    options.gradientFogStart !== undefined ||
    options.gradientFogEnd !== undefined ||
    options.gradientFogMaxOpacity !== undefined
  ) {
    for (const fog of findEntities('env_gradient_fog')) {
      if (options.gradientFogColor !== undefined) {
        const [r, g, b] = options.gradientFogColor
        writeField(
          fog,
          'CGradientFog',
          'm_fogColor',
          'color',
          packColor(r, g, b, 255),
        )
      }
      if (options.gradientFogStart !== undefined) {
        writeField(
          fog,
          'CGradientFog',
          'm_flFogStartDistance',
          'float32',
          options.gradientFogStart,
        )
      }
      if (options.gradientFogEnd !== undefined) {
        writeField(
          fog,
          'CGradientFog',
          'm_flFogEndDistance',
          'float32',
          options.gradientFogEnd,
        )
      }
      if (options.gradientFogMaxOpacity !== undefined) {
        writeField(
          fog,
          'CGradientFog',
          'm_flFogMaxOpacity',
          'float32',
          options.gradientFogMaxOpacity,
        )
      }
    }
  }
}
