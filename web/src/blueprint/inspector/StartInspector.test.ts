import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import type { BlueprintOptions } from '../../api/gen/types.gen'
import { i18n } from '../../i18n'
import { STATIC } from '../../mock/static'
import type { Issue } from '../issues'
import type { StartConfig, StartInput } from '../sub'
import { optionsWithoutPlainLimits } from '../../testing/options.fixture'
import StartInspector from './StartInspector.vue'

const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))

const OPTIONS: BlueprintOptions = STATIC.blueprint_options
const LIMITS = STATIC.blueprint_options.limits
// 数字故意和真实上限不同：证明组件读的是 options 里的数，不是写死的
const SMALL: BlueprintOptions = { ...OPTIONS, limits: { ...OPTIONS.limits, plain_inputs: 2, plain_input_name: 5, plain_input_help: 7, text_const: 9 } }

const TARGET: StartInput = { id: 'i_target', name: '目标', type: 'message', required: true, help: '要检查的消息' }
const KW: StartInput = { id: 'i_kw', name: '关键词', type: 'text', required: false, help: '', default: '价格' }
const N: StartInput = { id: 'i_n', name: '次数', type: 'number', required: false, help: '', default: 3 }

function config(inputs: StartInput[] = [TARGET, KW, N], over: Partial<StartConfig> = {}): StartConfig {
  return { event: 'message', inputs, enrich: { references: true, images: true }, ...over }
}

function mountInspector(c: StartConfig = config(), props: { options?: BlueprintOptions; readonly?: boolean; issues?: Issue[] } = {}) {
  return mount(StartInspector, { props: { config: c, options: OPTIONS, ...props }, global: { plugins: [i18n] } })
}

type Wrapper = ReturnType<typeof mountInspector>

function last(w: Wrapper): StartConfig {
  return w.emitted('update')!.at(-1)![0] as StartConfig
}

const inputsOf = (w: Wrapper) => last(w).inputs ?? []

enableAutoUnmount(afterEach)

describe('StartInspector', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  describe('event kind', () => {
    it('keeps only the enrichment fields the new event has, the ones that were on still on', async () => {
      const w = mountInspector(config([], { enrich: { references: true, public_pages: false, images: true, personal_channel: false } }))
      await w.get('[data-testid="start-event-member_join"]').trigger('click')
      expect(last(w)).toEqual({ event: 'member_join', inputs: [], enrich: { references: true, public_pages: false, personal_channel: false } })
    })

    it('turns the fields the old config lacked off when going back to message events', async () => {
      const w = mountInspector(config([], { event: 'join_request', enrich: { personal_channel: true } }))
      await w.get('[data-testid="start-event-message"]').trigger('click')
      expect(last(w)).toEqual({ event: 'message', inputs: [], enrich: { references: false, public_pages: false, images: false, personal_channel: true } })
    })

    it('offers every event of the options', () => {
      const w = mountInspector()
      expect(w.findAll('[data-testid^="start-event-"]').map((b) => b.attributes('data-testid'))).toEqual(['start-event-message', 'start-event-member_join', 'start-event-join_request'])
    })
  })

  describe('plain inputs', () => {
    it('says when there are none', () => {
      expect(mountInspector(config([])).get('[data-testid="start-inputs-empty"]').text()).toBe(t('blueprintEditor.start.noInputs'))
      expect(mountInspector().find('[data-testid="start-inputs-empty"]').exists()).toBe(false)
    })

    it('adds a text input with a fresh i_ ID and a numbered name', async () => {
      vi.spyOn(Math, 'random').mockReturnValue(0.5 / 36)
      const w = mountInspector(config([TARGET]))
      await w.get('[data-testid="start-add-input"]').trigger('click')
      expect(inputsOf(w)).toEqual([TARGET, { id: 'i_aaaaaa', name: t('blueprintEditor.start.newName', { n: 2 }), type: 'text', required: false, help: '' }])
    })

    it('does not reuse an ID already in the list', async () => {
      const taken: StartInput = { ...KW, id: 'i_aaaaaa' }
      const seq = [...Array<number>(6).fill(0.5 / 36), ...Array<number>(6).fill(1.5 / 36)]
      vi.spyOn(Math, 'random').mockImplementation(() => seq.shift() ?? 0)
      const w = mountInspector(config([taken]))
      await w.get('[data-testid="start-add-input"]').trigger('click')
      expect(inputsOf(w).map((x) => x.id)).toEqual(['i_aaaaaa', 'i_bbbbbb'])
    })

    it('renames an input without changing its ID', async () => {
      const w = mountInspector()
      await w.get('[data-testid="start-input-1-name"]').setValue('词')
      expect(inputsOf(w)).toEqual([TARGET, { ...KW, name: '词' }, N])
    })

    it('edits whether it is required and its help text', async () => {
      const w = mountInspector()
      await w.get('[data-testid="start-input-1-required"]').setValue(true)
      expect(inputsOf(w)[1]).toEqual({ ...KW, required: true })
      await w.get('[data-testid="start-input-0-help"]').setValue('被转发的消息')
      expect(inputsOf(w)[0]).toEqual({ ...TARGET, help: '被转发的消息' })
    })

    it('moves inputs up and down, but not past either end', async () => {
      const w = mountInspector()
      expect(w.get('[data-testid="start-input-0-up"]').attributes('disabled')).toBe('')
      expect(w.get('[data-testid="start-input-0-down"]').attributes('disabled')).toBeUndefined()
      expect(w.get('[data-testid="start-input-2-down"]').attributes('disabled')).toBe('')
      expect(w.get('[data-testid="start-input-2-up"]').attributes('disabled')).toBeUndefined()
      await w.get('[data-testid="start-input-0-down"]').trigger('click')
      expect(inputsOf(w).map((x) => x.id)).toEqual(['i_kw', 'i_target', 'i_n'])
      await w.get('[data-testid="start-input-2-up"]').trigger('click')
      expect(inputsOf(w).map((x) => x.id)).toEqual(['i_target', 'i_n', 'i_kw'])
    })

    it('removes an input', async () => {
      const w = mountInspector()
      await w.get('[data-testid="start-input-1-remove"]').trigger('click')
      expect(inputsOf(w)).toEqual([TARGET, N])
    })
  })

  describe('types and defaults', () => {
    it('offers the five blueprint types of a plain input', () => {
      const w = mountInspector()
      expect(w.get('[data-testid="start-input-0-type"]').findAll('option').map((o) => o.attributes('value'))).toEqual(['message', 'participant', 'text', 'number', 'bool'])
    })

    it('drops a default that does not fit the new type instead of converting it', async () => {
      const w = mountInspector()
      await w.get('[data-testid="start-input-1-type"]').setValue('number')
      expect(inputsOf(w)[1]).toEqual({ id: 'i_kw', name: '关键词', type: 'number', required: false, help: '' })
      await w.get('[data-testid="start-input-2-type"]').setValue('message')
      expect(inputsOf(w)[2]).toEqual({ id: 'i_n', name: '次数', type: 'message', required: false, help: '' })
    })

    it('keeps a default that still fits', async () => {
      const w = mountInspector(config([{ ...KW, type: 'bool', default: true }]))
      await w.get('[data-testid="start-input-0-type"]').setValue('bool')
      expect(inputsOf(w)[0]).toEqual({ ...KW, type: 'bool', default: true })
    })

    it('has no default box for messages and participants', () => {
      const w = mountInspector(config([TARGET, { ...TARGET, id: 'i_who', type: 'participant' }]))
      expect(w.find('[data-testid="start-input-0-default"]').exists()).toBe(false)
      expect(w.get('[data-testid="start-input-0-no-default"]').text()).toBe(t('blueprintEditor.start.refNoDefault'))
      expect(w.find('[data-testid="start-input-1-default"]').exists()).toBe(false)
      expect(w.find('[data-testid="start-input-1-no-default"]').exists()).toBe(true)
    })

    it('stores a number default as a number and drops an empty one', async () => {
      const w = mountInspector()
      await w.get('[data-testid="start-input-2-default"]').setValue('12.5')
      expect(inputsOf(w)[2]).toEqual({ ...N, default: 12.5 })
      await w.get('[data-testid="start-input-1-default"]').setValue('')
      expect(inputsOf(w)[1]).toEqual({ id: 'i_kw', name: '关键词', type: 'text', required: false, help: '' })
    })

    it('picks a true / false default from a list', async () => {
      const w = mountInspector(config([{ ...KW, type: 'bool', default: false }]))
      const box = w.get('[data-testid="start-input-0-default"]')
      expect(box.element.tagName).toBe('SELECT')
      expect(box.findAll('option').map((o) => [o.attributes('value'), o.text()])).toEqual([
        ['', t('blueprintEditor.start.noDefault')],
        ['true', t('blueprintEditor.call.true')],
        ['false', t('blueprintEditor.call.false')],
      ])
      expect((box.element as HTMLSelectElement).value).toBe('false')
      await box.setValue('true')
      expect(inputsOf(w)[0]).toEqual({ ...KW, type: 'bool', default: true })
    })
  })

  describe('read-only', () => {
    it('shows no buttons and no editable field', () => {
      const w = mountInspector(config(), { readonly: true })
      expect(w.findAll('button').filter((b) => b.attributes('disabled') === undefined)).toEqual([])
      expect(w.find('[data-testid="start-add-input"]').exists()).toBe(false)
      expect(w.find('[data-testid="start-input-0-remove"]').exists()).toBe(false)
      expect(w.find('[data-testid="start-input-0-up"]').exists()).toBe(false)
      expect(w.findAll('input, select, textarea').filter((e) => !(e.element as HTMLInputElement).disabled).map((e) => e.attributes('data-testid'))).toEqual([])
    })
  })

  describe('limits', () => {
    const many = (n: number) => Array.from({ length: n }, (_, i): StartInput => ({ ...KW, id: `i_${String(i)}` }))

    it('counts the inputs against the plain input limit and stops adding when full', () => {
      const w = mountInspector(config(many(LIMITS.plain_inputs - 1)))
      expect(w.get('[data-testid="start-inputs-count"]').text()).toBe(`${String(LIMITS.plain_inputs - 1)} / ${String(LIMITS.plain_inputs)}`)
      expect(w.find('[data-testid="start-add-input"]').exists()).toBe(true)
      const full = mountInspector(config(many(LIMITS.plain_inputs)))
      expect(full.get('[data-testid="start-inputs-count"]').text()).toBe(`${String(LIMITS.plain_inputs)} / ${String(LIMITS.plain_inputs)}`)
      expect(full.find('[data-testid="start-add-input"]').exists()).toBe(false)
    })

    it('caps the name, help and text default at the backend limits', () => {
      const w = mountInspector(config([KW]))
      expect(w.get('[data-testid="start-input-0-name"]').attributes('maxlength')).toBe(String(LIMITS.plain_input_name))
      expect(w.get('[data-testid="start-input-0-help"]').attributes('maxlength')).toBe(String(LIMITS.plain_input_help))
      expect(w.get('[data-testid="start-input-0-default"]').attributes('maxlength')).toBe(String(LIMITS.text_const))
    })

    it('takes the limits from the options it is given, not from fixed numbers', () => {
      const w = mountInspector(config([KW, N]), { options: SMALL })
      expect(w.get('[data-testid="start-inputs-count"]').text()).toBe('2 / 2')
      expect(w.find('[data-testid="start-add-input"]').exists()).toBe(false)
      expect(w.get('[data-testid="start-input-0-name"]').attributes('maxlength')).toBe('5')
      expect(w.get('[data-testid="start-input-0-help"]').attributes('maxlength')).toBe('7')
      expect(w.get('[data-testid="start-input-0-default"]').attributes('maxlength')).toBe('9')
      expect(w.get('[data-testid="start-input-1-default"]').attributes('maxlength')).toBeUndefined()
    })

    it('stops nothing when the options give no limits', () => {
      const w = mountInspector(config(many(25)), { options: optionsWithoutPlainLimits() })
      expect(w.find('[data-testid="start-inputs-count"]').exists()).toBe(false)
      expect(w.find('[data-testid="start-add-input"]').exists()).toBe(true)
      expect(w.get('[data-testid="start-input-0-name"]').attributes('maxlength')).toBeUndefined()
      expect(w.get('[data-testid="start-input-0-help"]').attributes('maxlength')).toBeUndefined()
      expect(w.get('[data-testid="start-input-0-default"]').attributes('maxlength')).toBeUndefined()
    })
  })

  it('puts an issue under the field its path names', () => {
    const w = mountInspector(config(), { issues: [{ path: 'config/inputs/1/name', code: 'dup_name' }] })
    expect(w.get('[data-testid="start-input-1-name"]').attributes('aria-invalid')).toBe('true')
    expect(w.get('[data-testid="start-input-0-name"]').attributes('aria-invalid')).toBe('false')
  })
})
