const readerTurnMotions = ['slide', 'fade', 'fold'] as const
export type ReaderTurnMotion = typeof readerTurnMotions[number]
export type SystemReadingPalette = 'light' | 'dark'
export type ReadingPalette = SystemReadingPalette | 'paper' | 'soft'
type ReadingTheme = 'system' | ReadingPalette

export type ReaderPreferences = {
  mode: 'paged' | 'scroll'
  turnMotion: ReaderTurnMotion
  theme: ReadingTheme
  font: 'sans' | 'serif' | 'system'
  size: number
  spacing: number
  letterSpacing: number
  paragraphGap: number
  width: number
  margin: number
  indent: boolean
}

export const defaultReaderPreferences: ReaderPreferences = {
  mode: 'paged', turnMotion: 'slide', theme: 'system', font: 'sans', size: 19, spacing: 1.9,
  letterSpacing: 0, paragraphGap: .75, width: 740, margin: 22, indent: true,
}

export function resolveReadingPalette(theme: ReadingTheme, system: SystemReadingPalette): ReadingPalette {
  return theme === 'system' ? system : theme
}

export const readingThemeColors: Record<ReadingPalette, string> = {
  light: '#fcfbf7', paper: '#f5ead8', dark: '#191a1c', soft: '#e6ece2',
}

export const readingThemeInk: Record<ReadingPalette, string> = {
  light: '#242723', paper: '#44372a', dark: '#eaebed', soft: '#2b3c31',
}

export const readingFontFamilies: Record<ReaderPreferences['font'], string> = {
  sans: 'Inter, "Noto Sans SC Variable", "PingFang SC", "Microsoft YaHei", system-ui, sans-serif',
  serif: '"Iowan Old Style", "Songti SC", STSong, "Noto Serif CJK SC", "Source Han Serif SC", SimSun, Georgia, "Noto Serif SC Variable", "Noto Sans SC Variable", serif',
  system: 'system-ui, -apple-system, BlinkMacSystemFont, "PingFang SC", "Noto Sans SC Variable", sans-serif',
}

type PreferenceValue = {
  [K in keyof ReaderPreferences]: ReaderPreferences[K] extends number ? K : never
}[keyof ReaderPreferences]

export const readerPreferenceRanges: Record<PreferenceValue, { min: number; max: number; step: number }> = {
  size: { min: 14, max: 38, step: 1 },
  spacing: { min: 1.2, max: 2.6, step: .05 },
  letterSpacing: { min: -.03, max: .15, step: .01 },
  paragraphGap: { min: 0, max: 1.8, step: .05 },
  width: { min: 460, max: 1040, step: 20 },
  margin: { min: 12, max: 48, step: 2 },
}

const storageKey = 'lightbook.readerPrefs'
const modes = ['paged', 'scroll'] as const
const themes = ['system', 'light', 'paper', 'dark', 'soft'] as const
const fonts = ['sans', 'serif', 'system'] as const

function enumValue<T extends string>(value: unknown, allowed: readonly T[], fallback: T): T {
  return allowed.find(option => option === value) ?? fallback
}

export function loadReaderPreferences(defaultMode: ReaderPreferences['mode'] = 'paged'): ReaderPreferences {
  const prefs = { ...defaultReaderPreferences, mode: defaultMode }
  try {
    const value: unknown = JSON.parse(localStorage.getItem(storageKey) ?? 'null')
    if (!value || typeof value !== 'object') return prefs
    const saved = value as Record<string, unknown>
    prefs.mode = enumValue(saved.mode, modes, prefs.mode)
    prefs.turnMotion = enumValue(saved.turnMotion, readerTurnMotions, prefs.turnMotion)
    // Earlier readers automatically saved their light default on opening a book.
    // Treat that unmarked value as automatic. New explicit choices stay fixed.
    if (saved.theme !== 'light' || saved.themeVersion !== undefined) {
      prefs.theme = enumValue(saved.theme, themes, prefs.theme)
    }
    prefs.font = enumValue(saved.font, fonts, prefs.font)
    if (typeof saved.indent === 'boolean') prefs.indent = saved.indent
    for (const key of Object.keys(readerPreferenceRanges) as PreferenceValue[]) {
      const raw = saved[key]
      const { min, max } = readerPreferenceRanges[key]
      if (typeof raw === 'number' && Number.isFinite(raw) && raw >= min && raw <= max) prefs[key] = raw
    }
  } catch { /* Reading remains usable when device storage is unavailable. */ }
  return prefs
}

export function saveReaderPreferences(preferences: ReaderPreferences) {
  try { localStorage.setItem(storageKey, JSON.stringify({ ...preferences, themeVersion: 1 })) }
  catch { /* Settings still apply for this session when device storage is unavailable. */ }
}
