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
  setLight(options)
  setSky(options)
  setVolumetricFog(options)
  setGradientFog(options)
}

/** setLight sets the sun's tint and brightness and the ambient sky light. */
function setLight(options: AtmosphereOptions): void {
  // Look for the light only when an option sets it.
  const { sunColor, sunBrightness, skyIntensity } = options
  if (
    sunColor === undefined &&
    sunBrightness === undefined &&
    skyIntensity === undefined
  ) {
    return
  }

  // Set each option given on every light of the map.
  for (const light of findEntities('light_environment')) {
    setColor(light, 'SetColor', sunColor)
    setFloat(light, 'CBarnLight', 'm_flBrightness', sunBrightness)
    setFloat(light, 'CEnvironmentLight', 'm_flSkyIntensity', skyIntensity)
  }
}

/** setSky scales the skybox's exposure. */
function setSky(options: AtmosphereOptions): void {
  if (options.skyBrightness === undefined) return
  for (const sky of findEntities('env_sky')) {
    setFloat(sky, 'CEnvSky', 'm_flBrightnessScale', options.skyBrightness)
  }
}

/** setVolumetricFog sets the volumetric fog's scattering, anisotropy and reach. */
function setVolumetricFog(options: AtmosphereOptions): void {
  // Look for the fog only when an option sets it.
  const { volumetricScattering, volumetricAnisotropy, volumetricDrawDistance } =
    options
  if (
    volumetricScattering === undefined &&
    volumetricAnisotropy === undefined &&
    volumetricDrawDistance === undefined
  ) {
    return
  }

  // Set each option given on every controller of the map.
  const owner = 'CEnvVolumetricFogController'
  for (const fog of findEntities('env_volumetric_fog_controller')) {
    setFloat(fog, owner, 'm_flScattering', volumetricScattering)
    setFloat(fog, owner, 'm_flAnisotropy', volumetricAnisotropy)
    setFloat(fog, owner, 'm_flDrawDistance', volumetricDrawDistance)
  }
}

/** setGradientFog sets the horizon haze's color, distances and opacity. */
function setGradientFog(options: AtmosphereOptions): void {
  // Look for the fog only when an option sets it.
  const {
    gradientFogColor,
    gradientFogStart,
    gradientFogEnd,
    gradientFogMaxOpacity,
  } = options
  if (
    gradientFogColor === undefined &&
    gradientFogStart === undefined &&
    gradientFogEnd === undefined &&
    gradientFogMaxOpacity === undefined
  ) {
    return
  }

  // Set each option given on every gradient fog of the map.
  for (const fog of findEntities('env_gradient_fog')) {
    setColor(fog, 'SetFogColor', gradientFogColor)
    setFloat(fog, 'CGradientFog', 'm_flFogStartDistance', gradientFogStart)
    setFloat(fog, 'CGradientFog', 'm_flFogEndDistance', gradientFogEnd)
    setFloat(fog, 'CGradientFog', 'm_flFogMaxOpacity', gradientFogMaxOpacity)
  }
}

/** setColor sends an entity's color input rgb, where it is given. */
function setColor(
  handle: number,
  input: string,
  rgb: readonly [number, number, number] | undefined,
): void {
  if (rgb === undefined) return
  const [r, g, b] = rgb
  fireInput(handle, input, { color: packColor(r, g, b, 255) })
}

/**
 * setFloat writes value to a float field that class owner declares, where it is
 * given.
 */
function setFloat(
  handle: number,
  owner: string,
  field: string,
  value: number | undefined,
): void {
  if (value === undefined) return
  writeField(handle, owner, field, 'float32', value)
}
