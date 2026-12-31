import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import type { BlueprintCommitRef, BlueprintList, BlueprintOptions, Graph } from '../../api/gen/types.gen'
import { i18n } from '../../i18n'
import { STATIC } from '../../mock/static'
import type { CallConfig, StartInput } from '../sub'
import { useWorkspaceStore } from '../workspace'
import CallInspector from './CallInspector.vue'
import type { NodeInputValues } from './NodeInputs.vue'

const api = vi.hoisted(() => ({ setBlueprintBypass: vi.fn() }))
vi.mock('../../api/gen/sdk.gen', () => api)

const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))

const OPTIONS: BlueprintOptions = STATIC.blueprint_options
// 刚放下的子蓝图引用 config 是 {}，CallConfig 的类型却要求 blueprint
const UNCHOSEN = {} as CallConfig

const TARGET: StartInput = { id: 'i_target', name: '目标', type: 'message', required: true, help: '要检查的消息' }
const WHO: StartInput = { id: 'i_who', name: '谁', type: 'participant', required: false, help: '' }
const KW: StartInput = { id: 'i_kw', name: '关键词', type: 'text', required: false, help: '', default: '价格' }
const N: StartInput = { id: 'i_n', name: '次数', type: 'number', required: true, help: '' }
const FLAG: StartInput = { id: 'i_flag', name: '严格', type: 'bool', required: false, help: '', default: false }
const NOTE: StartInput = { id: 'i_note', name: '备注', type: 'text', required: false, help: '' }

function sub(inputs: StartInput[], event: 'message' | 'member_join' = 'message'): Graph {
  return { schema: 4, nodes: [{ id: 'start', kind: 'start', pos: [0, 0], config: { event, inputs } }], edges: [] }
}

const MAIN: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', pos: [0, 0], config: { enrich: {} } },
    { id: 'c1', kind: 'call_blueprint', ref: 'call1', pos: [240, 0], config: { blueprint: 'k3f9a2' } },
  ],
  edges: [{ from: 'message', port: 'out', to: 'c1' }],
}

const HEAD: BlueprintCommitRef = { id: 31, changed: ['main'], committed_by: { telegram_id: 1, display_name: 'Alice' }, created_at: '2026-12-30T10:00:00Z' }

function list(bypasses: string[] = []): BlueprintList {
  return { head: HEAD, blueprint_count: 2, blueprint_limit: 10, blueprint_limit_custom: false, folder_limit: 20, folders: [], bypasses, main_disabled: false, blueprints: [] }
}

function workspace(opts: { head?: boolean; bypasses?: string[] } = {}) {
  const ws = useWorkspaceStore()
  ws.groupId = 12
  ws.head = opts.head === false ? null : HEAD
  ws.list = list(opts.bypasses)
  ws.committed = {
    main: { name: '主蓝图', folder: null, graph: MAIN },
    k3f9a2: { name: 'Ad check', folder: null, graph: sub([TARGET, WHO, KW, N, FLAG, NOTE]) },
    k77xq1: { name: 'Welcome', folder: null, graph: sub([], 'member_join') },
  }
  return ws
}

function mountInspector(props: { nodeId?: string; config?: CallConfig; inputs?: NodeInputValues; readonly?: boolean } = {}) {
  return mount(CallInspector, {
    props: { nodeId: 'c1', config: { blueprint: 'k3f9a2' }, options: OPTIONS, event: 'message', ...props },
    global: { plugins: [i18n] },
  })
}

type Wrapper = ReturnType<typeof mountInspector>

const lastInputs = (w: Wrapper) => w.emitted('update-inputs')!.at(-1)![0]
const options = (parent: Element) => [...parent.children].map((o) => [o.getAttribute('value'), o.textContent.trim()])
const choices = (w: Wrapper) =>
  [...w.get('[data-testid="call-blueprint"]').element.children].map((e) =>
    e.tagName === 'OPTGROUP'
      ? ['optgroup', e.getAttribute('label'), options(e)]
      : (e as HTMLOptionElement).disabled
        ? ['option', e.textContent.trim(), true]
        : ['option', e.getAttribute('value'), e.textContent.trim()],
  )
const bypassBox = (w: Wrapper) => w.get('[data-testid="call-bypass"]').element as HTMLInputElement

function reply(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

function fail(status: number) {
  return { data: undefined, error: {}, response: new Response(null, { status }) }
}

function deferred<T>() {
  let resolve!: (v: T) => void
  const promise = new Promise<T>((r) => {
    resolve = r
  })
  return { promise, resolve }
}

async function toggle(w: Wrapper, on: boolean) {
  await w.get('[data-testid="call-bypass"]').setValue(on)
  await flushPromises()
}

enableAutoUnmount(afterEach)

describe('CallInspector', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    i18n.global.locale.value = 'en'
    api.setBlueprintBypass.mockReset()
  })

  describe('sub blueprint', () => {
    it('lists the sub blueprints by name and emits the one chosen', async () => {
      workspace()
      const w = mountInspector()
      const select = w.get('[data-testid="call-blueprint"]')
      expect(select.findAll('option').map((o) => [o.attributes('value'), o.text()])).toEqual([
        ['k3f9a2', 'Ad check'],
        ['k77xq1', 'Welcome'],
      ])
      await select.setValue('k77xq1')
      expect(w.emitted('update')).toEqual([[{ blueprint: 'k77xq1' }]])
    })

    it('names the event the sub blueprint takes', () => {
      workspace()
      expect(mountInspector().get('[data-testid="call-event"]').text()).toBe(t('blueprintEditor.call.event', { event: t('blueprintTerms.event.message') }))
    })

    it('shows a missing sub blueprint by key and cannot open it', () => {
      workspace()
      const w = mountInspector({ config: { blueprint: 'gone' } })
      expect(w.get('[data-testid="call-blueprint"] option[disabled]').text()).toBe(t('blueprintNode.call.missing', { key: 'gone' }))
      expect(w.get('[data-testid="call-open"]').attributes('disabled')).toBe('')
      expect(w.get('[data-testid="call-inputs-empty"]').text()).toBe(t('blueprintEditor.call.noTarget'))
    })

    it('opens the sub blueprint it calls', async () => {
      workspace()
      const w = mountInspector()
      await w.get('[data-testid="call-open"]').trigger('click')
      expect(w.emitted('open')).toEqual([['k3f9a2']])
    })

    it('says a sub blueprint without plain inputs takes none', () => {
      workspace()
      expect(mountInspector({ config: { blueprint: 'k77xq1' } }).get('[data-testid="call-inputs-empty"]').text()).toBe(t('blueprintEditor.call.noInputs'))
    })

    it('offers a disabled placeholder before the sub blueprints when nothing is chosen yet', () => {
      workspace()
      const w = mountInspector({ config: UNCHOSEN })
      expect(choices(w)).toEqual([
        ['option', t('blueprintNode.call.none'), true],
        ['option', 'k3f9a2', 'Ad check'],
        ['option', 'k77xq1', 'Welcome'],
      ])
      expect(w.get('[data-testid="call-open"]').attributes('disabled')).toBe('')
      expect(w.get('[data-testid="call-inputs-empty"]').text()).toBe(t('blueprintEditor.call.noTarget'))
    })

    it('shows the placeholder as the current choice when nothing is chosen yet', () => {
      workspace()
      const select = mountInspector({ config: UNCHOSEN }).get('[data-testid="call-blueprint"]').element as HTMLSelectElement
      expect(select.selectedOptions[0]?.text.trim()).toBe(t('blueprintNode.call.none'))
    })

    describe('grouped by folder', () => {
      // fb「Anti spam」：Spam words、Ad check；fa「Greeting」：Hello；fe「Empty」没有子蓝图；Welcome 不在文件夹里，Lost 指向不存在的文件夹
      function foldered() {
        const ws = workspace()
        const at = (name: string, folder: string | null) => ({ name, folder, graph: sub([]) })
        ws.committed = {
          main: { name: '主蓝图', folder: null, graph: MAIN },
          k1: at('Spam words', 'fb'),
          k2: at('Ad check', 'fb'),
          k3: at('Welcome', null),
          k4: at('Lost', 'fgone'),
          k5: at('Hello', 'fa'),
        }
        ws.folders = { fa: 'Greeting', fe: 'Empty', fb: 'Anti spam' }
        return ws
      }

      it('groups the sub blueprints under their folders in the order of the tree, the ones in no folder last, skipping empty folders', () => {
        foldered()
        expect(choices(mountInspector({ config: { blueprint: 'k1' } }))).toEqual([
          ['optgroup', 'Anti spam', [['k2', 'Ad check'], ['k1', 'Spam words']]],
          ['optgroup', 'Greeting', [['k5', 'Hello']]],
          ['optgroup', t('blueprintTree.unfiled'), [['k4', 'Lost'], ['k3', 'Welcome']]],
        ])
      })

      it('keeps the placeholder outside the groups and emits the sub blueprint picked from a group', async () => {
        foldered()
        const w = mountInspector({ config: UNCHOSEN })
        expect(choices(w)[0]).toEqual(['option', t('blueprintNode.call.none'), true])
        await w.get('[data-testid="call-blueprint"]').setValue('k5')
        expect(w.emitted('update')).toEqual([[{ blueprint: 'k5' }]])
      })

      it('lists only the folders when every sub blueprint is in one', () => {
        const ws = foldered()
        ws.setBlueprint('k3', { folder: 'fa' })
        ws.setBlueprint('k4', { folder: 'fb' })
        expect(choices(mountInspector({ config: { blueprint: 'k1' } }))).toEqual([
          ['optgroup', 'Anti spam', [['k2', 'Ad check'], ['k4', 'Lost'], ['k1', 'Spam words']]],
          ['optgroup', 'Greeting', [['k5', 'Hello'], ['k3', 'Welcome']]],
        ])
      })

      it('follows a sub blueprint moved into another folder and a renamed folder in the workspace', async () => {
        const ws = foldered()
        const w = mountInspector({ config: { blueprint: 'k1' } })
        ws.setBlueprint('k3', { folder: 'fa' })
        ws.setFolders({ fa: 'Greeting', fe: 'Empty', fb: 'Zero spam' })
        await flushPromises()
        expect(choices(w)).toEqual([
          ['optgroup', 'Greeting', [['k5', 'Hello'], ['k3', 'Welcome']]],
          ['optgroup', 'Zero spam', [['k2', 'Ad check'], ['k1', 'Spam words']]],
          ['optgroup', t('blueprintTree.unfiled'), [['k4', 'Lost']]],
        ])
      })

      it('lists plain options by name without groups when there are no folders', () => {
        const ws = foldered()
        ws.folders = {}
        expect(choices(mountInspector({ config: { blueprint: 'k1' } }))).toEqual([
          ['option', 'k2', 'Ad check'],
          ['option', 'k5', 'Hello'],
          ['option', 'k4', 'Lost'],
          ['option', 'k1', 'Spam words'],
          ['option', 'k3', 'Welcome'],
        ])
      })
    })
  })

  describe('plain inputs', () => {
    it('fills messages and participants by reference and the rest by constant, in the start node order', () => {
      workspace()
      const w = mountInspector()
      expect(w.findAll('[data-testid^="call-input-"]').map((e) => e.attributes('data-testid'))).toEqual([
        'call-input-i_target',
        'call-input-i_who',
        'call-input-i_kw',
        'call-input-i_n',
        'call-input-i_flag',
        'call-input-i_note',
      ])
      const kinds = ['i_target', 'i_who', 'i_kw', 'i_n', 'i_flag', 'i_note'].map((id) => [
        w.find(`[data-testid="call-ref-${id}"]`).exists(),
        w.find(`[data-testid="call-const-${id}"]`).exists() ? w.get(`[data-testid="call-const-${id}"]`).element.tagName : null,
      ])
      expect(kinds).toEqual([
        [true, null],
        [true, null],
        [false, 'INPUT'],
        [false, 'INPUT'],
        [false, 'SELECT'],
        [false, 'INPUT'],
      ])
      expect(w.get('[data-testid="call-input-i_target"] .label').text()).toContain('目标')
    })

    it('shows the default of an optional input as the placeholder', () => {
      workspace()
      const w = mountInspector()
      expect(w.get('[data-testid="call-const-i_kw"]').attributes('placeholder')).toBe(t('blueprintEditor.call.defaultIs', { value: '价格' }))
      expect(w.get('[data-testid="call-const-i_note"]').attributes('placeholder')).toBe(t('blueprintEditor.call.emptyWhenUnset'))
      expect(w.get('[data-testid="call-const-i_n"]').attributes('placeholder')).toBe('')
      expect(w.get('[data-testid="call-const-i_flag"] option[value=""]').text()).toBe(t('blueprintEditor.call.defaultIs', { value: t('blueprintEditor.call.false') }))
    })

    it('stores numbers as numbers, true / false as booleans and text as it is', async () => {
      workspace()
      const w = mountInspector({ inputs: { i_target: { ref: 'evt.message' } } })
      await w.get('[data-testid="call-const-i_n"]').setValue('3')
      expect(lastInputs(w)).toEqual({ i_target: { ref: 'evt.message' }, i_n: { const: 3 } })
      await w.get('[data-testid="call-const-i_flag"]').setValue('true')
      expect(lastInputs(w)).toEqual({ i_target: { ref: 'evt.message' }, i_flag: { const: true } })
      await w.get('[data-testid="call-const-i_kw"]').setValue('地址')
      expect(lastInputs(w)).toEqual({ i_target: { ref: 'evt.message' }, i_kw: { const: '地址' } })
    })

    it('removes the key when a value is cleared', async () => {
      workspace()
      const w = mountInspector({ inputs: { i_target: { ref: 'evt.message' }, i_kw: { const: '价格' } } })
      await w.get('[data-testid="call-const-i_kw"]').setValue('')
      expect(lastInputs(w)).toEqual({ i_target: { ref: 'evt.message' } })
    })

    it('marks a number that does not parse and keeps it as typed', async () => {
      workspace()
      const w = mountInspector({ inputs: { i_n: { const: 'abc' } } })
      expect(w.get('[data-testid="call-mismatch-i_n"]').text()).toBe(t('blueprintEditor.call.mismatch', { type: t('blueprintTerms.type.number') }))
      expect(w.get('[data-testid="call-const-i_n"]').attributes('aria-invalid')).toBe('true')
      expect(w.find('[data-testid="call-mismatch-i_kw"]').exists()).toBe(false)
      await w.setProps({ inputs: { i_n: { const: 4 } } })
      expect(w.find('[data-testid="call-mismatch-i_n"]').exists()).toBe(false)
    })

    it('caps a text constant at the backend limit', () => {
      workspace()
      const w = mountInspector()
      expect(w.get('[data-testid="call-const-i_kw"]').attributes('maxlength')).toBe(String(STATIC.blueprint_options.limits.text_const))
      expect(w.get('[data-testid="call-const-i_n"]').attributes('maxlength')).toBeUndefined()
    })

    it('has no editable field when read-only', () => {
      workspace()
      const w = mountInspector({ readonly: true })
      expect(w.findAll('input, select').filter((e) => !(e.element as HTMLInputElement).disabled).map((e) => e.attributes('data-testid'))).toEqual([])
    })
  })

  describe('bypass', () => {
    it('turns bypass on for this node and shows it in the list', async () => {
      const ws = workspace({ bypasses: ['c9'] })
      api.setBlueprintBypass.mockResolvedValue(reply({ bypass: true }))
      const w = mountInspector()
      expect(bypassBox(w).checked).toBe(false)
      expect(w.get('[data-testid="call-bypass-hint"]').text()).toBe(t('blueprintEditor.call.bypassHint'))
      await toggle(w, true)
      expect(api.setBlueprintBypass).toHaveBeenCalledWith({ path: { group_id: 12, node_id: 'c1' }, body: { bypass: true } })
      expect(ws.list?.bypasses).toEqual(['c9', 'c1'])
      expect(bypassBox(w).checked).toBe(true)
      expect(w.find('[data-testid="call-bypass-error"]').exists()).toBe(false)
    })

    it('turns bypass off', async () => {
      const ws = workspace({ bypasses: ['c1', 'c9'] })
      api.setBlueprintBypass.mockResolvedValue(reply({ bypass: false }))
      const w = mountInspector()
      expect(bypassBox(w).checked).toBe(true)
      await toggle(w, false)
      expect(api.setBlueprintBypass).toHaveBeenCalledWith({ path: { group_id: 12, node_id: 'c1' }, body: { bypass: false } })
      expect(ws.list?.bypasses).toEqual(['c9'])
      expect(bypassBox(w).checked).toBe(false)
    })

    it('cannot be switched before the group has a commit', () => {
      workspace({ head: false })
      const w = mountInspector()
      expect(bypassBox(w).disabled).toBe(true)
      expect(w.get('[data-testid="call-bypass-hint"]').text()).toBe(t('blueprintEditor.needsCommit'))
    })

    it('cannot be switched on a node that is not in the committed main blueprint', () => {
      const ws = workspace()
      ws.setGraph('main', { ...MAIN, nodes: [...(MAIN.nodes ?? []), { id: 'c2', kind: 'call_blueprint', ref: 'call2', pos: [480, 0], config: { blueprint: 'k3f9a2' } }] })
      const w = mountInspector({ nodeId: 'c2' })
      expect(bypassBox(w).disabled).toBe(true)
      expect(w.get('[data-testid="call-bypass-hint"]').text()).toBe(t('blueprintEditor.needsCommit'))
      expect(bypassBox(mountInspector({ nodeId: 'message' })).disabled).toBe(true)
    })

    it('cannot be switched read-only', () => {
      workspace()
      expect(bypassBox(mountInspector({ readonly: true })).disabled).toBe(true)
    })

    it('is locked while the request is in flight', async () => {
      workspace()
      const pending = deferred<unknown>()
      api.setBlueprintBypass.mockReturnValue(pending.promise)
      const w = mountInspector()
      await w.get('[data-testid="call-bypass"]').setValue(true)
      expect(bypassBox(w).disabled).toBe(true)
      expect(w.get('[data-testid="call-bypass"]').attributes('aria-busy')).toBe('true')
      pending.resolve(reply({ bypass: true }))
      await flushPromises()
      expect(bypassBox(w).disabled).toBe(false)
      expect(api.setBlueprintBypass).toHaveBeenCalledTimes(1)
    })

    it.each([
      [404, 'blueprintEditor.call.bypassGone'],
      [503, 'common.unavailable'],
      [500, 'blueprintEditor.call.bypassFailed'],
    ] as const)('goes back to the saved state and says why on %i', async (status, key) => {
      const ws = workspace({ bypasses: ['c9'] })
      api.setBlueprintBypass.mockResolvedValue(fail(status))
      const w = mountInspector()
      await toggle(w, true)
      expect(bypassBox(w).checked).toBe(false)
      expect(ws.list?.bypasses).toEqual(['c9'])
      expect(w.get('[data-testid="call-bypass-error"]').text()).toBe(t(key))
      expect(bypassBox(w).disabled).toBe(false)
    })

    it('says the request failed when it throws, and clears the error on the next try', async () => {
      workspace()
      api.setBlueprintBypass.mockRejectedValueOnce(new TypeError('Failed to fetch'))
      const w = mountInspector()
      await toggle(w, true)
      expect(w.get('[data-testid="call-bypass-error"]').text()).toBe(t('blueprintEditor.call.bypassFailed'))
      api.setBlueprintBypass.mockResolvedValueOnce(reply({ bypass: true }))
      await toggle(w, true)
      expect(w.find('[data-testid="call-bypass-error"]').exists()).toBe(false)
      expect(bypassBox(w).checked).toBe(true)
    })
  })
})
