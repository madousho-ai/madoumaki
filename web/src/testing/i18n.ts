import { i18n } from '../i18n'

// 文案键可能比组件晚加进 i18n。缺的键 t() 只会原样返回键名、不管参数，断言里的 t(键, 参数) 就比不出参数传错。
// 缺的键先填一条把参数原样露出来的占位文案；键已经有了就用真文案，不覆盖
export function placeholders(entries: Record<string, readonly string[]>) {
  for (const locale of ['en', 'zh-CN'] as const) {
    for (const [key, params] of Object.entries(entries)) {
      if (i18n.global.te(key, locale)) continue
      const text = `${key}(${params.map((p) => `${p}={${p}}`).join(', ')})`
      const message = key
        .split('.')
        .reverse()
        .reduce<unknown>((inner, part) => ({ [part]: inner }), text)
      i18n.global.mergeLocaleMessage(locale, message as never)
    }
  }
}
