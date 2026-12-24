import { describe, expect, test } from 'bun:test'

import { languageCommand, normalizeLanguage } from './language.js'

describe('normalizeLanguage', () => {
  test('maps Steam language names and loose BCP-47 tags', () => {
    // Steam names map to their tags.
    expect(normalizeLanguage('english')).toBe('en')
    expect(normalizeLanguage('Spanish')).toBe('es')
    expect(normalizeLanguage('latam')).toBe('es-419')
    expect(normalizeLanguage('japanese')).toBe('ja')
    expect(normalizeLanguage('schinese')).toBe('zh-Hans')
    expect(normalizeLanguage('brazilian')).toBe('pt-BR')

    // Tags in a loose form take their standard one.
    expect(normalizeLanguage('pt_br')).toBe('pt-BR')
    expect(normalizeLanguage('zh-hans')).toBe('zh-Hans')
  })

  test('rejects invalid tags', () => {
    expect(normalizeLanguage('')).toBe('')
    expect(normalizeLanguage('../en')).toBe('')
    expect(normalizeLanguage('not-a-valid-language-tag')).toBe('')
  })

  test('formats modlocklang command', () => {
    expect(languageCommand('japanese')).toBe('modlocklang ja')
    expect(languageCommand('es_419')).toBe('modlocklang es-419')
    expect(languageCommand('bad tag!')).toBe('')
  })
})
