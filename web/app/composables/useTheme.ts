const THEME_STORAGE_KEY = 'theme'

function readStoredTheme(): string | null {
  try {
    return localStorage.getItem(THEME_STORAGE_KEY)
  } catch {
    return null
  }
}

function persistTheme(dark: boolean) {
  try {
    localStorage.setItem(THEME_STORAGE_KEY, dark ? 'dark' : 'light')
  } catch {
    // 隐私模式或存储被禁用时仅放弃持久化
  }
}

export function useTheme() {
  const isDark = useState('theme-dark', () => false)

  function apply(dark: boolean) {
    isDark.value = dark
    if (import.meta.client) {
      document.documentElement.classList.toggle('dark', dark)
      persistTheme(dark)
    }
  }

  function init() {
    if (import.meta.client) {
      const saved = readStoredTheme()
      const prefersDark = typeof window.matchMedia === 'function'
        ? window.matchMedia('(prefers-color-scheme: dark)').matches
        : false
      apply(
        saved === 'dark' || saved === 'light'
          ? saved === 'dark'
          : prefersDark,
      )
    }
  }

  function toggle() {
    apply(!isDark.value)
  }

  return { isDark, init, toggle }
}
