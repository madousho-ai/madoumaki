import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { defineComponent, h, type PropType } from 'vue'
import type { BlueprintOptions } from '../../api/gen/types.gen'
import { i18n } from '../../i18n'
import { STATIC } from '../../mock/static'
import { EVT_FIELDS, evtFields } from '../../testing/events.fixture'
import type { Scope } from '../expr/complete'
import type { Issue } from '../issues'
import type { SwitchBranch, SwitchConfig } from '../macro'
import SwitchInspector from './SwitchInspector.vue'

const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))

const OPTIONS: BlueprintOptions = STATIC.blueprint_options
const LIMIT = OPTIONS.limits.switch_branches

const ID_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789'

// 让 Math.random 依次落在给定字符上，新分支 ID 就是 b + 这几个字符
function drawing(...words: string[]) {
  const spy = vi.spyOn(Math, 'random')
  for (const c of words.join('')) spy.mockReturnValueOnce((ID_CHARS.indexOf(c) + 0.5) / ID_CHARS.length)
  return spy
}

const ExprStub = defineComponent({
  name: 'ExprInput',
  props: {
    modelValue: { type: String, required: true },
    errors: { type: Array as PropType<Issue[]>, default: () => [] },
    warnings: { type: Array as PropType<Issue[]>, default: () => [] },
    readonly: Boolean,
    invalid: Boolean,
    scope: { type: Object, default: undefined },
  },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () =>
      h('textarea', {
        value: props.modelValue,
        disabled: props.readonly,
        'aria-invalid': String(props.invalid),
        onInput: (e: Event) => {
          emit('update:modelValue', (e.target as HTMLTextAreaElement).value)
        },
      })
  },
})

const HELP: SwitchBranch = { id: 'b1x2y', name: '/help', expr: 'evt.message.text == "/help"' }
const START: SwitchBranch = { id: 'bk3f9', name: '', expr: 'evt.message.text == "/start"' }
const BLANK: SwitchBranch = { id: 'bq0q0', name: '', expr: '' }

function mountInspector(branches: SwitchBranch[], extra: Record<string, unknown> = {}) {
  return mount(SwitchInspector, {
    props: { config: { branches }, options: OPTIONS, event: 'message', ...extra },
    global: { plugins: [i18n], stubs: { ExprInput: ExprStub } },
  })
}

type Wrapper = ReturnType<typeof mountInspector>

const emitted = (w: Wrapper) => w.emitted<[SwitchConfig]>('update') ?? []
const last = (w: Wrapper) => emitted(w).at(-1)![0]
const has = (w: Wrapper, testid: string) => w.find(`[data-testid="${testid}"]`).exists()
const exprAt = (w: Wrapper, i: number) => w.findAllComponents(ExprStub)[i]

function many(n: number): SwitchBranch[] {
  return Array.from({ length: n }, (_, i) => ({ id: `b${String(i).padStart(4, '0')}`, name: '', expr: 'true' }))
}

enableAutoUnmount(afterEach)
afterEach(() => vi.restoreAllMocks())

describe('SwitchInspector', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  describe('list', () => {
    it('lists the branches in order, titled by name, then condition, then number, with else last', () => {
      const w = mountInspector([HELP, START, BLANK])
      expect([0, 1, 2].map((i) => w.get(`[data-testid="switch-branch-${String(i)}-title"]`).text())).toEqual([
        '/help',
        'evt.message.text == "/start"',
        t('blueprintEditor.switch.untitled', { n: 3 }),
      ])
      expect(w.get('[data-testid="switch-count"]').text()).toBe(`3 / ${String(LIMIT)}`)
      expect(w.get('[data-testid="switch-else"]').text()).toBe(t('blueprintEditor.switch.else'))
      expect(w.get('[data-testid="switch-branch-1"]').text()).toContain(t('blueprintEditor.switch.id', { id: 'bk3f9' }))
      expect(has(w, 'switch-empty')).toBe(false)
    })

    it('says there is no branch, still showing else', () => {
      const w = mountInspector([])
      expect(w.get('[data-testid="switch-empty"]').text()).toBe(t('blueprintEditor.switch.noBranches'))
      expect(has(w, 'switch-else')).toBe(true)
      expect(w.get('[data-testid="switch-count"]').text()).toBe(`0 / ${String(LIMIT)}`)
    })

    it('reads a branch with missing fields as empty', () => {
      const w = mountInspector([{ id: 'b0001' } as SwitchBranch])
      expect((w.get('[data-testid="switch-branch-0-name"]').element as HTMLInputElement).value).toBe('')
      expect(exprAt(w, 0).props('modelValue')).toBe('')
    })
  })

  describe('editing', () => {
    it('adds an empty branch at the end with a new ID', async () => {
      drawing('m7n8')
      const w = mountInspector([HELP, START])
      await w.get('[data-testid="switch-add"]').trigger('click')
      expect(last(w)).toEqual({ branches: [HELP, START, { id: 'bm7n8', name: '', expr: '' }] })
    })

    it('does not reuse an ID already in the list', async () => {
      drawing('k3f9', 'z9z9')
      const w = mountInspector([START])
      await w.get('[data-testid="switch-add"]').trigger('click')
      expect(last(w).branches.map((b) => b.id)).toEqual(['bk3f9', 'bz9z9'])
    })

    it('removes a branch', async () => {
      const w = mountInspector([HELP, START, BLANK])
      await w.get('[data-testid="switch-branch-1-remove"]').trigger('click')
      expect(last(w)).toEqual({ branches: [HELP, BLANK] })
    })

    it('renames a branch without changing its ID', async () => {
      const w = mountInspector([HELP, START])
      await w.get('[data-testid="switch-branch-1-name"]').setValue('start')
      expect(last(w)).toEqual({ branches: [HELP, { ...START, name: 'start' }] })
    })

    it('edits the condition of a branch', () => {
      const w = mountInspector([HELP, START])
      exprAt(w, 0).vm.$emit('update:modelValue', 'evt.message.text == "/h"')
      expect(last(w)).toEqual({ branches: [{ ...HELP, expr: 'evt.message.text == "/h"' }, START] })
    })

    it('writes back only id, name and expr for every branch', async () => {
      const old = [{ ...HELP, note: 'x' }, { id: 'b0001' }] as unknown as SwitchBranch[]
      const w = mountInspector(old)
      await w.get('[data-testid="switch-branch-0-name"]').setValue('help')
      expect(last(w)).toEqual({ branches: [{ ...HELP, name: 'help' }, { id: 'b0001', name: '', expr: '' }] })
      expect(last(w).branches.map((b) => Object.keys(b).sort())).toEqual([
        ['expr', 'id', 'name'],
        ['expr', 'id', 'name'],
      ])
    })

    it('caps the name at the name limit', () => {
      const w = mountInspector([HELP])
      expect(w.get('[data-testid="switch-branch-0-name"]').attributes('maxlength')).toBe(String(OPTIONS.limits.name))
    })

    it('gives each condition evt with the properties of the line', () => {
      const scope: Scope = { d1: { kind: 'struct' } }
      const w = mountInspector([HELP], { scope, event: 'member_join' })
      const got = exprAt(w, 0).props('scope') as Scope
      expect(evtFields(got)).toEqual(EVT_FIELDS.member_join)
      expect(got.d1).toEqual({ kind: 'struct' })
    })
  })

  describe('order', () => {
    it('moves a branch up and down, with no way past either end', async () => {
      const w = mountInspector([HELP, START, BLANK])
      expect(w.get('[data-testid="switch-branch-0-up"]').attributes('disabled')).toBe('')
      expect(w.get('[data-testid="switch-branch-2-down"]').attributes('disabled')).toBe('')
      expect(w.get('[data-testid="switch-branch-1-up"]').attributes('disabled')).toBeUndefined()
      await w.get('[data-testid="switch-branch-1-up"]').trigger('click')
      expect(last(w)).toEqual({ branches: [START, HELP, BLANK] })
      await w.setProps({ config: last(w) })
      await w.get('[data-testid="switch-branch-1-down"]').trigger('click')
      expect(last(w)).toEqual({ branches: [START, BLANK, HELP] })
    })

    it('moves a dragged branch to where it is dropped', async () => {
      const w = mountInspector([HELP, START, BLANK])
      const setData = vi.fn()
      await w.get('[data-testid="switch-branch-0-grip"]').trigger('dragstart', { dataTransfer: { setData, effectAllowed: '' } })
      expect(setData).toHaveBeenCalledWith('text/plain', HELP.id)
      await w.get('[data-testid="switch-branch-2"]').trigger('dragover')
      await w.get('[data-testid="switch-branch-2"]').trigger('drop')
      expect(last(w)).toEqual({ branches: [START, BLANK, HELP] })
    })

    it('ignores a drop that did not start on a branch, or on the branch itself', async () => {
      const w = mountInspector([HELP, START])
      await w.get('[data-testid="switch-branch-1"]').trigger('drop')
      await w.get('[data-testid="switch-branch-0-grip"]').trigger('dragstart', { dataTransfer: { setData: vi.fn(), effectAllowed: '' } })
      await w.get('[data-testid="switch-branch-0"]').trigger('drop')
      expect(emitted(w)).toEqual([])
    })
  })

  describe('limit', () => {
    it('cannot add a branch once the backend limit is reached', () => {
      const w = mountInspector(many(LIMIT))
      expect(w.get('[data-testid="switch-count"]').text()).toBe(`${String(LIMIT)} / ${String(LIMIT)}`)
      expect(w.get('[data-testid="switch-add"]').attributes('disabled')).toBe('')
      const below = mountInspector(many(LIMIT - 1))
      expect(below.get('[data-testid="switch-add"]').attributes('disabled')).toBeUndefined()
    })

    // 数字故意和真实上限不同：证明组件读的是 options 里的数
    it('takes the limit from the options it is given, not from a fixed number', () => {
      const w = mountInspector(many(2), { options: { ...OPTIONS, limits: { ...OPTIONS.limits, switch_branches: 2 } } })
      expect(w.get('[data-testid="switch-count"]').text()).toBe('2 / 2')
      expect(w.get('[data-testid="switch-add"]').attributes('disabled')).toBe('')
    })

    it('shows no count and stops nothing without options', () => {
      const w = mountInspector(many(LIMIT), { options: null })
      expect(has(w, 'switch-count')).toBe(false)
      expect(w.get('[data-testid="switch-add"]').attributes('disabled')).toBeUndefined()
    })
  })

  describe('issues', () => {
    const ISSUES: Issue[] = [
      { path: 'config/branches', code: 'too_many' },
      { path: 'config/branches/1/id', code: 'duplicate' },
      { path: 'config/branches/0/expr', code: 'required' },
    ]

    it('puts each issue under the field its path names', () => {
      const w = mountInspector([BLANK, START, HELP], { issues: ISSUES })
      const alerts = (sel: string) => w.get(sel).findAll('[role="alert"]').map((a) => a.text())
      expect(w.get('[data-testid="switch-branches"]').find('[role="alert"]').text()).toBe(t('graphError.too_many'))
      expect(alerts('[data-testid="switch-branch-1"]')).toEqual([t('graphError.duplicate')])
      expect(alerts('[data-testid="switch-branch-0"]')).toEqual([t('graphError.required')])
      expect(alerts('[data-testid="switch-branch-2"]')).toEqual([])
      expect(exprAt(w, 0).props('errors')).toEqual([{ path: 'config/branches/0/expr', code: 'required' }])
      expect(exprAt(w, 0).props('invalid')).toBe(true)
      expect(exprAt(w, 1).props('errors')).toEqual([])
      expect([0, 1, 2].map((i) => w.get(`[data-testid="switch-branch-${String(i)}"]`).classes('flagged'))).toEqual([true, true, false])
    })

    it('shows the warnings of each branch condition on that branch only, with the part they point at', () => {
      const warnings: Issue[] = [{ path: 'config/branches/1/expr', code: 'maybe_nil', from: 0, to: 16 }]
      const w = mountInspector([HELP, START], { warnings })
      expect(has(w, 'switch-branch-0-warnings')).toBe(false)
      const items = w.get('[data-testid="switch-branch-1-warnings"]').findAll('li')
      expect(items.map((li) => [li.text(), li.get('code').text()])).toEqual([[`${t('graphWarning.maybe_nil')}evt.message.text`, 'evt.message.text']])
      expect(exprAt(w, 1).props('warnings')).toEqual(warnings)
      expect(exprAt(w, 0).props('warnings')).toEqual([])
    })
  })

  it('offers no tools read-only', () => {
    const w = mountInspector([HELP, START], { readonly: true })
    for (const id of ['switch-add', 'switch-branch-0-grip', 'switch-branch-0-up', 'switch-branch-0-down', 'switch-branch-0-remove', 'switch-branch-1-remove']) expect(has(w, id)).toBe(false)
    expect(w.get('[data-testid="switch-branch-0-name"]').attributes('disabled')).toBe('')
    expect(exprAt(w, 0).props('readonly')).toBe(true)
  })
})
