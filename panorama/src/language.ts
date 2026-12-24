// Language normalizes Steam/Source 2 language names (from $.Language()) and
// loose BCP-47 tags into canonical BCP-47 tags and formats the modlocklang
// console command that reports a player's language to the game server.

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

/** localeTagPattern matches canonical BCP-47 tags accepted by the host. */
const localeTagPattern = /^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$/

/**
 * normalizeLanguage converts a Steam language name or loose BCP-47 tag into a
 * canonical BCP-47 tag, or returns '' when raw is invalid.
 */
export function normalizeLanguage(raw: string): string {
  // Trim and check Steam's language names first.
  const trimmed = raw.trim()
  if (!trimmed || trimmed.length > 32) {
    return ''
  }
  const mapped = steamLanguageTags[trimmed.toLowerCase()]
  if (mapped) {
    return mapped
  }

  // Canonicalize BCP-47 subtag casing: lang (lower), Script (Title), REGION (UPPER).
  const parts = trimmed.replace(/_/g, '-').split('-')
  if (parts.length === 0 || parts.length > 3) {
    return ''
  }
  parts[0] = parts[0]!.toLowerCase()
  for (let i = 1; i < parts.length; i++) {
    const sub = parts[i]!
    if (sub.length === 4) {
      parts[i] = sub[0]!.toUpperCase() + sub.slice(1).toLowerCase()
    } else if (sub.length === 2) {
      parts[i] = sub.toUpperCase()
    } else if (sub.length !== 3) {
      return ''
    }
  }
  const tag = parts.join('-')
  return tag.length <= 16 && localeTagPattern.test(tag) ? tag : ''
}

/**
 * languageCommand formats the console command that reports a player's
 * normalized language to the game server, or '' when raw is invalid.
 */
export function languageCommand(raw: string): string {
  const tag = normalizeLanguage(raw)
  return tag ? `modlocklang ${tag}` : ''
}
