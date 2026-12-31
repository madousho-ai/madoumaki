import { computed, ref, watch } from 'vue'
import { defineStore } from 'pinia'
import { useOsTheme } from 'naive-ui'
import { detectLocale, setLocale, type Locale } from '../i18n'

export type ThemePref = 'light' | 'dark' | 'system'

const LOCALE_KEY = 'rg.locale'
const THEME_KEY = 'rg.theme'
const SIDE_KEY = 'rg.sideCollapsed'

function readThemePref(): ThemePref {
  const v = localStorage.getItem(THEME_KEY)
  return v === 'light' || v === 'dark' ? v : 'system'
}

export const usePrefsStore = defineStore('prefs', () => {
  const locale = ref<Locale>(detectLocale())
  const themePref = ref<ThemePref>(readThemePref())
  const sideCollapsed = ref(localStorage.getItem(SIDE_KEY) === '1')
  const osTheme = useOsTheme()

  const effectiveTheme = computed<'light' | 'dark'>(() => {
    if (themePref.value !== 'system') return themePref.value
    return osTheme.value === 'dark' ? 'dark' : 'light'
  })

  setLocale(locale.value)
  watch(locale, (l) => { setLocale(l); })

  function setLocalePref(l: Locale) {
    locale.value = l
    localStorage.setItem(LOCALE_KEY, l)
  }

  function setThemePref(p: ThemePref) {
    themePref.value = p
    localStorage.setItem(THEME_KEY, p)
  }

  function setSideCollapsed(v: boolean) {
    sideCollapsed.value = v
    localStorage.setItem(SIDE_KEY, v ? '1' : '0')
  }

  return { locale, themePref, effectiveTheme, sideCollapsed, setLocale: setLocalePref, setThemePref, setSideCollapsed }
})
