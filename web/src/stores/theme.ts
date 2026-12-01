import { ref, computed } from 'vue'
import { defineStore } from 'pinia'

export type ThemeMode = 'light' | 'dark' | 'system'

const STORAGE_KEY = 'theme_mode'

function readStoredMode(): ThemeMode {
  try {
    const stored = localStorage.getItem(STORAGE_KEY)
    if (stored === 'light' || stored === 'dark' || stored === 'system') return stored
    if (stored === 'auto') return 'system'
  } catch {
    // 隐私模式或禁用存储时回退跟随系统
  }
  return 'system'
}

function saveMode(mode: ThemeMode) {
  try {
    localStorage.setItem(STORAGE_KEY, mode)
  } catch {
    // 忽略存储异常
  }
}

export const useThemeStore = defineStore('theme', () => {
  const mediaQuery =
    typeof window !== 'undefined' && window.matchMedia
      ? window.matchMedia('(prefers-color-scheme: dark)')
      : null

  const mode = ref<ThemeMode>(readStoredMode())
  const systemPrefersDark = ref<boolean>(mediaQuery?.matches ?? false)

  const isDark = computed(() =>
    mode.value === 'system' ? systemPrefersDark.value : mode.value === 'dark'
  )

  const modeIcon = computed<'sun' | 'moon' | 'light-dark'>(() => {
    if (mode.value === 'light') return 'sun'
    if (mode.value === 'dark') return 'moon'
    return 'light-dark'
  })

  const modeTooltip = computed(() => {
    if (mode.value === 'light') return '主题：浅色'
    if (mode.value === 'dark') return '主题：深色'
    return `主题：跟随系统（当前${systemPrefersDark.value ? '深色' : '浅色'}）`
  })

  function applyTheme() {
    if (typeof document === 'undefined') return
    const html = document.documentElement
    // Cloudscape 官方暗色 token 定义在 .awsui-dark-mode 上。挂在 body 而不是页面容器上，
    // 才能覆盖 body 自身的亮色 token，并让 Teleport 到 body 的 Modal/下拉层继承暗色。
    const body = document.body
    if (isDark.value) {
      html.classList.add('dark')
      body?.classList.add('awsui-dark-mode')
    } else {
      html.classList.remove('dark')
      body?.classList.remove('awsui-dark-mode')
    }
  }

  function setMode(newMode: ThemeMode) {
    mode.value = newMode
    saveMode(newMode)
    applyTheme()
  }

  function toggle() {
    const order: ThemeMode[] = ['light', 'dark', 'system']
    const next = order[(order.indexOf(mode.value) + 1) % order.length]
    setMode(next)
  }

  // 监听系统深浅色变化：当处于「跟随系统」模式时实时切换
  mediaQuery?.addEventListener('change', (e) => {
    systemPrefersDark.value = e.matches
    if (mode.value === 'system') {
      applyTheme()
    }
  })

  // 初始化应用主题并同步规范值到 localStorage
  applyTheme()
  saveMode(mode.value)

  return {
    mode,
    isDark,
    modeIcon,
    modeTooltip,
    setMode,
    toggle,
  }
})
