import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { i18n } from '../../i18n'
import type { Issue } from '../issues'
import StopInspector from './StopInspector.vue'

const t = (key: string) => i18n.global.t(key)

enableAutoUnmount(afterEach)

describe('StopInspector', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  it('says what a stop node does and shows no issue line without config issues', () => {
    const w = mount(StopInspector, { props: { issues: [] }, global: { plugins: [i18n] } })
    expect(w.get('[data-testid="stop-desc"]').text()).toBe(t('blueprintEditor.stop.desc'))
    expect(w.find('[role="alert"]').exists()).toBe(false)
  })

  it('shows only the issues on its config', () => {
    const issues: Issue[] = [
      { path: 'config', code: 'required' },
      { path: 'name', code: 'dup_name' },
      { path: '', code: 'kind_placement' },
      { path: 'config/x', code: 'unknown_value' },
    ]
    const w = mount(StopInspector, { props: { issues }, global: { plugins: [i18n] } })
    expect(w.get('[role="alert"]').text()).toBe(`${t('graphError.required')} · ${t('graphError.unknown_value')}`)
  })
})
