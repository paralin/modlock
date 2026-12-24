// Code writes a style property in camel case and a style sheet in kebab case.
// Panorama takes either.

/** camel returns a style property's name as code writes it. */
export function camel(name: string): string {
  return name.replace(/-([a-z])/g, (_, letter: string) => letter.toUpperCase())
}

/** kebab returns a style property's name as a style sheet writes it. */
export function kebab(name: string): string {
  return name.replace(/[A-Z]/g, (letter) => `-${letter.toLowerCase()}`)
}
