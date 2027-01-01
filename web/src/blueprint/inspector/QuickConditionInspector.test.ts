import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import type { BlueprintOptions } from '../../api/gen/types.gen'
import { i18n } from '../../i18n'
import { STATIC } from '../../mock/static'
import type { Issue } from '../issues'
import type { QuickConfig } from '../macro'
import QuickConditionInspector from './QuickConditionInspector.vue'

const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))

const OPTIONS: BlueprintOptions = STATIC.blueprint_options
const ITEMS = Object.fromEntries(OPTIONS.events!.map((e) => [e.event, e.quick_items ?? []]))

function mountInspector(config: QuickConfig, extra: Record<string, unknown> = {}) {
  return mount(QuickConditionInspector, { props: { config, options: OPTIONS, event: 'message', ...extra }, global: { plugins: [i18n] } })
}

type Wrapper = ReturnType<typeof mountInspector>

const last = (w: Wrapper) => w.emitted<[QuickConfig]>('update')!.at(-1)![0]
// 缺键和 false 都是「没勾」（后端只看 true），所以比的是去掉 false 之后的表
const ticked = (c: QuickConfig) => Object.fromEntries(Object.entries(c).filter(([, v]) => v))
const has = (w: Wrapper, testid: string) => w.find(`[data-testid="${testid}"]`).exists()
const check = (w: Wrapper, key: string) => w.get(`[data-testid="quick-item-${key}-check"]`)
const expr = (w: Wrapper) => w.get('[data-testid="quick-expr"]').text()

const ALL_MESSAGE = { not_admin: true, not_bot: true, not_auto_forward: true, not_edited: true }

enableAutoUnmount(afterEach)

describe('QuickConditionInspector', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  describe('items', () => {
    it('lists the items of the line event by name with their expressions, ticked as the config says', () => {
      const w = mountInspector({ not_admin: true, not_edited: true, not_bot: false })
      expect(w.findAll('[data-testid^="quick-item-"][data-testid$="-check"]').map((e) => e.attributes('data-testid'))).toEqual([
        'quick-item-not_admin-check',
        'quick-item-not_bot-check',
        'quick-item-not_auto_forward-check',
        'quick-item-not_edited-check',
      ])
      expect(w.get('legend').text()).toBe(t('blueprintEditor.quick.items', { event: t('blueprintTerms.event.message') }))
      expect(w.get('[data-testid="quick-item-not_admin"]').text()).toContain(t('blueprintTerms.quick.not_admin'))
      expect(w.get('[data-testid="quick-item-not_bot-expr"]').text()).toBe(ITEMS.message.find((i) => i.key === 'not_bot')!.expr)
      expect(['not_admin', 'not_bot', 'not_auto_forward', 'not_edited'].map((k) => (check(w, k).element as HTMLInputElement).checked)).toEqual([true, false, false, true])
    })

    it('lists the member join items on a member join line', () => {
      const w = mountInspector({}, { event: 'member_join' })
      expect(w.findAll('[data-testid^="quick-item-"][data-testid$="-check"]').map((e) => e.attributes('data-testid'))).toEqual([
        'quick-item-not_bot-check',
        'quick-item-not_added_by_admin-check',
      ])
      expect(w.get('[data-testid="quick-item-not_added_by_admin"]').text()).toContain(t('blueprintTerms.quick.not_added_by_admin'))
    })

    it('says a join request line has no items', () => {
      const w = mountInspector({}, { event: 'join_request' })
      expect(w.get('[data-testid="quick-no-items"]').text()).toBe(t('blueprintEditor.quick.noItems'))
      expect(w.findAll('[data-testid^="quick-item-"]')).toEqual([])
      expect(expr(w)).toBe('true')
    })

    it('says the node is on no line when there is no event, with no items', () => {
      const w = mountInspector(ALL_MESSAGE, { event: undefined })
      expect(w.get('[data-testid="quick-no-event"]').text()).toBe(t('blueprintEditor.quick.noEvent'))
      expect(w.findAll('[data-testid^="quick-"]').map((e) => e.attributes('data-testid'))).toEqual(['quick-no-event'])
    })
  })

  describe('ticking', () => {
    it('ticks an item', async () => {
      const w = mountInspector({ not_admin: true })
      await check(w, 'not_bot').setValue(true)
      expect(last(w)).toEqual({ not_admin: true, not_bot: true })
    })

    it('unticks an item, leaving the others and adding nothing', async () => {
      const w = mountInspector(ALL_MESSAGE)
      await check(w, 'not_bot').setValue(false)
      expect(ticked(last(w))).toEqual({ not_admin: true, not_auto_forward: true, not_edited: true })
    })

    it('cannot be changed read-only', () => {
      const w = mountInspector(ALL_MESSAGE, { readonly: true })
      expect(['not_admin', 'not_bot', 'not_auto_forward', 'not_edited'].map((k) => check(w, k).attributes('disabled'))).toEqual(['', '', '', ''])
    })
  })

  describe('equivalent expression', () => {
    it('joins the ticked items with && in item order, bracketing the ones with ||', () => {
      expect(expr(mountInspector(ALL_MESSAGE))).toBe(
        'evt.sender != nil && !evt.sender.is_admin && (evt.sender == nil || !evt.sender.is_bot) && !evt.message.is_automatic_forward && !evt.message.is_edited',
      )
      expect(expr(mountInspector({ not_edited: true, not_bot: true }))).toBe('(evt.sender == nil || !evt.sender.is_bot) && !evt.message.is_edited')
      expect(expr(mountInspector({ not_bot: true, not_added_by_admin: true }, { event: 'member_join' }))).toBe('!evt.member.is_bot && !evt.member_join.added_by_admin')
    })

    it('is true with nothing ticked', () => {
      expect(expr(mountInspector({}))).toBe('true')
      expect(expr(mountInspector({ not_admin: false, not_bot: false }))).toBe('true')
    })

    it('leaves out ticked items of another event', () => {
      expect(expr(mountInspector({ not_added_by_admin: true, not_edited: true }))).toBe('!evt.message.is_edited')
    })
  })

  describe('items of another event', () => {
    it('lists the ticked items the line event does not have, and unticks one', async () => {
      const w = mountInspector({ not_admin: true, not_added_by_admin: true, not_edited: false })
      expect(w.findAll('[data-testid^="quick-stray-"]:not([data-testid$="-remove"])').map((e) => e.attributes('data-testid'))).toEqual(['quick-stray-not_added_by_admin'])
      expect(w.get('[data-testid="quick-stray-not_added_by_admin"]').text()).toContain(t('blueprintTerms.quick.not_added_by_admin'))
      await w.get('[data-testid="quick-stray-not_added_by_admin-remove"]').trigger('click')
      expect(ticked(last(w))).toEqual({ not_admin: true })
    })

    // 后端只认识勾选项的键，别的键（比如已经去掉的项）哪怕是 false 也报 unknown_value，所以这里必须删键
    it('drops the key of an item the backend no longer has', async () => {
      const w = mountInspector({ not_admin: true, not_premium: true })
      expect(w.get('[data-testid="quick-stray-not_premium"]').text()).toContain('not_premium')
      await w.get('[data-testid="quick-stray-not_premium-remove"]').trigger('click')
      expect(last(w)).toEqual({ not_admin: true })
    })

    it('shows none when every ticked item belongs to the line', () => {
      expect(has(mountInspector(ALL_MESSAGE), 'quick-strays')).toBe(false)
    })

    it('offers no untick button read-only', () => {
      const w = mountInspector({ not_added_by_admin: true }, { readonly: true })
      expect(has(w, 'quick-stray-not_added_by_admin')).toBe(true)
      expect(has(w, 'quick-stray-not_added_by_admin-remove')).toBe(false)
    })
  })

  it('puts not_applicable on the item its path names', () => {
    const issues: Issue[] = [
      { path: 'config/not_added_by_admin', code: 'not_applicable' },
      { path: 'config/not_bot', code: 'unknown_value' },
    ]
    const w = mountInspector({ not_bot: true, not_added_by_admin: true }, { issues })
    expect(w.get('[data-testid="quick-stray-not_added_by_admin"]').get('[role="alert"]').text()).toBe(t('graphError.not_applicable'))
    expect(w.get('[data-testid="quick-item-not_bot"]').get('[role="alert"]').text()).toBe(t('graphError.unknown_value'))
    expect(w.get('[data-testid="quick-item-not_admin"]').find('[role="alert"]').exists()).toBe(false)
  })
})
