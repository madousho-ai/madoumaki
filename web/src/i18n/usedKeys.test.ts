import { describe, expect, it } from 'vitest'
import zhCN from './zh-CN'
import en from './en'
import { STATIC } from '../mock/static'

const sources = {
  ...import.meta.glob<string>(['../**/*.vue'], { query: '?raw', import: 'default', eager: true }),
  ...import.meta.glob<string>(['../**/*.ts', '!../**/*.test.ts', '!../api/gen/**', '!./**'], { query: '?raw', import: 'default', eager: true }),
}

// 键也会先当作值传出去，之后才交给 t()（如 notice 的 issues: 'blueprintCommit.errorsHere'）：凡是以消息顶层名开头的字符串都查。
// 群操作名（group.kv.view 等）和键长得一样，不算
const PASSED = /'([A-Za-z]\w*(?:\.\w+)+)'/g
const GROUP_ACTIONS = new Set<string>(STATIC.group_actions)

const LITERAL = /(?<![\w.])\$?t\(\s*'([A-Za-z]\w*(?:\.\w+)+)'/g

function lookup(messages: object, key: string): unknown {
  return key.split('.').reduce<unknown>((at, part) => (at && typeof at === 'object' ? (at as Record<string, unknown>)[part] : undefined), messages)
}

describe('i18n keys used in the code', () => {
  const used = new Map<string, string>()
  for (const [file, text] of Object.entries(sources)) {
    for (const m of text.matchAll(LITERAL)) if (!used.has(m[1])) used.set(m[1], file)
  }

  it('finds the keys written as literals', () => {
    expect(used.size).toBeGreaterThan(500)
    expect(used.get('serviceBot.pickHint')).toContain('ServiceBotPicker.vue')
    expect(used.get('serviceBot.mainBotNote')).toContain('MainBotStrip.vue')
  })

  it('has every literal key as text in both locales', () => {
    const missing = [...used].filter(([key]) => typeof lookup(zhCN, key) !== 'string' || typeof lookup(en, key) !== 'string').map(([key, file]) => `${key} (${file})`)
    expect(missing).toEqual([])
  })

  it('has every key passed around as a string, or the prefix it is built from', () => {
    const tops = new Set(Object.keys(zhCN))
    const passed = new Map<string, string>()
    for (const [file, text] of Object.entries(sources)) {
      for (const m of text.matchAll(PASSED)) if (tops.has(m[1].split('.')[0]) && !GROUP_ACTIONS.has(m[1]) && !passed.has(m[1])) passed.set(m[1], file)
    }
    expect(passed.get('blueprintCommit.errorsHere')).toContain('BlueprintEditorPage.vue')
    const found = (messages: object, key: string) => lookup(messages, key) !== undefined
    const missing = [...passed].filter(([key]) => !found(zhCN, key) || !found(en, key)).map(([key, file]) => `${key} (${file})`)
    expect(missing).toEqual([])
  })
})
