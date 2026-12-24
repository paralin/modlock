// Language normalizes Steam/Source 2 language names (from $.Language()) and
// loose BCP-47 tags into canonical BCP-47 tags and formats the modlocklang
// console command that reports a player's language to the game server.

import { isLanguageTag } from './gen/names.js'
import { writeLanguage } from './gen/reports.js'

/** steamLanguageTags maps Steam language names to canonical BCP-47 tags. */
const steamLanguageTags: Record<string, string> = {
  arabic: 'ar',
  brazilian: 'pt-BR',
  bulgarian: 'bg',
  czech: 'cs',
  danish: 'da',
  dutch: 'nl',
  english: 'en',
  finnish: 'fi',
  french: 'fr',
  german: 'de',
  greek: 'el',
  hungarian: 'hu',
  indonesian: 'id',
  italian: 'it',
  japanese: 'ja',
  koreana: 'ko',
  korean: 'ko',
  latam: 'es-419',
  norwegian: 'no',
  polish: 'pl',
  portuguese: 'pt',
  romanian: 'ro',
  russian: 'ru',
  schinese: 'zh-Hans',
  spanish: 'es',
  swedish: 'sv',
  tchinese: 'zh-Hant',
  thai: 'th',
  turkish: 'tr',
  ukrainian: 'uk',
  vietnamese: 'vi',
}

/**
 * normalizeLanguage converts a Steam language name or loose BCP-47 tag into a
 * canonical BCP-47 tag, or returns '' when raw is invalid.
 */
export function normalizeLanguage(raw: string): string {
  // Try Steam's own names first.
  const name = raw.trim()
  const steam = steamLanguageTags[name.toLowerCase()]
  if (steam) return steam

  // Case each subtag by its length: lang, then Script or REGION.
  const cased = name
    .replace(/_/g, '-')
    .split('-')
    .map((part, at) => {
      if (at === 0) return part.toLowerCase()
      return part.length === 4
        ? part.charAt(0).toUpperCase() + part.slice(1).toLowerCase()
        : part.toUpperCase()
    })
  const tag = cased.join('-')
  return isLanguageTag(tag) ? tag : ''
}

/**
 * languageCommand is the console command that reports a player's normalized
 * language to the game server, or '' when raw is invalid.
 */
export function languageCommand(raw: string): string {
  const tag = normalizeLanguage(raw)
  return tag ? writeLanguage(tag) : ''
}
