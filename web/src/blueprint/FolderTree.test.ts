import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import type { BlueprintItem, BlueprintList, Graph } from '../api/gen/types.gen'
import { i18n } from '../i18n'
import { STATIC } from '../mock/static'
import FolderTree from './FolderTree.vue'
import { newSubGraph, useWorkspaceStore } from './workspace'

const dialog = vi.hoisted(() => ({ warning: vi.fn(), error: vi.fn() }))
vi.mock('naive-ui', async (orig) => ({ ...(await orig<typeof import('naive-ui')>()), useDialog: () => dialog }))

const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))

const SOURCES: NonNullable<Graph['nodes']> = [{ id: 'message', kind: 'event_source', pos: [0, 0], config: { enrich: {} } }]

function call(id: string, blueprint: string): NonNullable<Graph['nodes']>[number] {
  return { id, kind: 'call_blueprint', ref: id, pos: [240, 0], config: { blueprint } }
}

function main(...calls: NonNullable<Graph['nodes']>): Graph {
  return { schema: 4, nodes: [...SOURCES, ...calls], edges: [] }
}

function sub(event: 'message' | 'member_join' = 'message'): Graph {
  return { schema: 4, nodes: [{ id: 'start', kind: 'start', pos: [0, 0], config: { event, inputs: [] } }], edges: [] }
}

function list(over: Partial<BlueprintList> = {}): BlueprintList {
  return { blueprint_count: 2, blueprint_limit: 10, blueprint_limit_custom: false, folder_limit: 20, folders: [], bypasses: [], main_disabled: false, blueprints: [], ...over }
}

// 基础提交：主蓝图调用 Ad check 两次，Welcome 没被调用
function workspace(over: Partial<BlueprintList> = {}) {
  const ws = useWorkspaceStore()
  ws.groupId = 12
  ws.options = STATIC.blueprint_options
  ws.list = list(over)
  ws.committed = {
    main: { name: '主蓝图', folder: null, graph: main(call('c1', 'k1'), call('c2', 'k1')) },
    k2: { name: 'Welcome', folder: null, graph: sub('member_join') },
    k1: { name: 'Ad check', folder: null, graph: sub() },
  }
  return ws
}

let router: Router

async function mountTree(props: { current?: string; readonly?: boolean } = {}) {
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/groups/:groupId/blueprints', component: defineComponent({ render: () => h('div') }) },
      { path: '/groups/:groupId/blueprints/:blueprintId', component: defineComponent({ render: () => h('div') }) },
    ],
  })
  const current = props.current ?? 'main'
  await router.push(current === 'main' ? '/groups/12/blueprints' : `/groups/12/blueprints/${current}`)
  const w = mount(FolderTree, { props: { groupId: 12, current, readonly: props.readonly }, global: { plugins: [i18n, router] }, attachTo: document.body })
  await flushPromises()
  return w
}

type Wrapper = Awaited<ReturnType<typeof mountTree>>

const subKeys = (w: Wrapper) => w.findAll('[data-testid^="tree-item-"]').map((e) => e.attributes('data-testid')!.slice('tree-item-'.length))
const has = (w: Wrapper, testid: string) => w.find(`[data-testid="${testid}"]`).exists()
const path = () => router.currentRoute.value.fullPath

enableAutoUnmount(afterEach)

describe('FolderTree', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    i18n.global.locale.value = 'en'
    dialog.warning.mockReset().mockReturnValue({})
    dialog.error.mockReset().mockReturnValue({})
  })

  describe('list', () => {
    it('puts the main blueprint first and the sub blueprints by name, linking each to its canvas', async () => {
      workspace()
      const w = await mountTree()
      expect(w.get('[data-testid="tree-main"]').text()).toContain(t('blueprintEditor.mainName'))
      expect(subKeys(w)).toEqual(['k1', 'k2'])
      expect(w.get('[data-testid="tree-link-main"]').attributes('href')).toBe('/groups/12/blueprints')
      expect(w.get('[data-testid="tree-link-k2"]').attributes('href')).toBe('/groups/12/blueprints/k2')
      expect(w.get('[data-testid="tree-item-k2"]').text()).toContain(t('blueprintTerms.event.member_join'))
      expect(has(w, 'tree-empty')).toBe(false)
    })

    it('marks the current canvas', async () => {
      workspace()
      const onMain = await mountTree()
      expect(onMain.get('[data-testid="tree-link-main"]').attributes('aria-current')).toBe('page')
      expect(onMain.get('[data-testid="tree-link-k1"]').attributes('aria-current')).toBeUndefined()
      const onSub = await mountTree({ current: 'k2' })
      expect(onSub.get('[data-testid="tree-link-k2"]').attributes('aria-current')).toBe('page')
      expect(onSub.get('[data-testid="tree-link-main"]').attributes('aria-current')).toBeUndefined()
      expect(onSub.get('[data-testid="tree-toggle"]').text()).toBe('Welcome')
    })

    it('says when there is no sub blueprint', async () => {
      const ws = workspace()
      ws.committed = { main: ws.committed.main }
      const w = await mountTree()
      expect(w.get('[data-testid="tree-empty"]').text()).toBe(t('blueprintTree.noSubsHint'))
      expect((await mountTree({ readonly: true })).get('[data-testid="tree-empty"]').text()).toBe(t('blueprintTree.noSubs'))
    })
  })

  describe('marks', () => {
    it('marks changed blueprints as not committed', async () => {
      const ws = workspace()
      const w = await mountTree()
      expect(w.findAll('[data-testid^="tree-mark-uncommitted-"]')).toEqual([])
      ws.setBlueprint('k2', { name: 'Welcome v2' })
      ws.setGraph('main', main(call('c1', 'k1'), call('c2', 'k1'), call('c3', 'k1')))
      await flushPromises()
      expect(w.findAll('[data-testid^="tree-mark-uncommitted-"]').map((e) => e.attributes('data-testid'))).toEqual(['tree-mark-uncommitted-main', 'tree-mark-uncommitted-k2'])
      expect(w.get('[data-testid="tree-mark-uncommitted-k2"]').text()).toBe(t('blueprintTree.uncommitted'))
    })

    it('marks blueprints the check found errors in', async () => {
      const ws = workspace()
      const w = await mountTree()
      ws.applyCheck({
        main: { errors: [{ location: 'graph', code: 'too_many_nodes' }], warnings: [], node_events: {}, scope: {} },
        k1: { errors: [], warnings: [{ location: 'graph', code: 'uncalled' }], node_events: {}, scope: {} },
        k2: { errors: [{ location: 'nodes/start', code: 'required' }], warnings: [], node_events: {}, scope: {} },
      })
      await flushPromises()
      expect(w.findAll('[data-testid^="tree-mark-errors-"]').map((e) => e.attributes('data-testid'))).toEqual(['tree-mark-errors-main', 'tree-mark-errors-k2'])
    })

    it('marks a sub blueprint no call node of the main blueprint calls, as the main blueprint changes', async () => {
      const ws = workspace()
      const w = await mountTree()
      expect(w.findAll('[data-testid^="tree-mark-uncalled-"]').map((e) => e.attributes('data-testid'))).toEqual(['tree-mark-uncalled-k2'])
      ws.setGraph('main', main(call('c3', 'k2')))
      await flushPromises()
      expect(w.findAll('[data-testid^="tree-mark-uncalled-"]').map((e) => e.attributes('data-testid'))).toEqual(['tree-mark-uncalled-k1'])
    })

    it('ignores what the check says about being called', async () => {
      const ws = workspace()
      const w = await mountTree()
      ws.applyCheck({ k1: { errors: [], warnings: [{ location: 'graph', code: 'uncalled' }], node_events: {}, scope: {} } })
      await flushPromises()
      expect(has(w, 'tree-mark-uncalled-k1')).toBe(false)
    })

    describe('debug mode', () => {
      const NOW = Date.parse('2026-12-31T10:00:00Z')
      const item = (id: number, key: string, name: string, debug_until: string | null): BlueprintItem => ({
        id,
        key,
        name,
        is_main: key === 'main',
        folder: null,
        description: '',
        debug_until,
        signature: { event: key === 'main' ? '' : 'message', inputs: [] },
        version: 1,
      })

      beforeEach(() => {
        vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
        vi.setSystemTime(NOW)
      })
      afterEach(() => {
        vi.useRealTimers()
      })

      it('marks the blueprints whose debug mode has not run out yet, and drops the mark once it does', async () => {
        workspace({
          blueprints: [
            item(7, 'main', '主蓝图', '2026-12-31T10:01:30Z'),
            item(9, 'k1', 'Ad check', '2026-12-31T10:03:00Z'),
            item(11, 'k2', 'Welcome', '2026-12-31T09:59:59Z'),
          ],
        })
        const w = await mountTree()
        expect(w.get('[data-testid="tree-mark-debug-main"]').text()).toBe(t('blueprintTree.debugging'))
        expect(w.get('[data-testid="tree-mark-debug-k1"]').text()).toBe(t('blueprintTree.debugging'))
        expect(has(w, 'tree-mark-debug-k2')).toBe(false)

        vi.advanceTimersByTime(60_000)
        await flushPromises()
        expect(has(w, 'tree-mark-debug-main')).toBe(true)

        vi.advanceTimersByTime(60_000)
        await flushPromises()
        expect(has(w, 'tree-mark-debug-main')).toBe(false)
        expect(has(w, 'tree-mark-debug-k1')).toBe(true)

        vi.advanceTimersByTime(60_000)
        await flushPromises()
        expect(has(w, 'tree-mark-debug-k1')).toBe(false)
      })

      it('marks nothing without a debug time or with one exactly now', async () => {
        workspace({ blueprints: [item(7, 'main', '主蓝图', null), item(9, 'k1', 'Ad check', '2026-12-31T10:00:00Z')] })
        const w = await mountTree()
        expect(has(w, 'tree-mark-debug-main')).toBe(false)
        expect(has(w, 'tree-mark-debug-k1')).toBe(false)
      })
    })

    it('marks the main blueprint while it is stopped', async () => {
      workspace({ main_disabled: true })
      const w = await mountTree()
      expect(w.get('[data-testid="tree-mark-disabled"]').text()).toBe(t('blueprintTree.disabled'))
      workspace()
      expect(has(await mountTree(), 'tree-mark-disabled')).toBe(false)
    })
  })

  describe('new sub blueprint', () => {
    it('names it after the first free number, opens it and starts renaming it', async () => {
      const ws = workspace()
      ws.setBlueprint('k2', { name: t('blueprintTree.newName', { n: 1 }) })
      const w = await mountTree()
      expect(w.get('[data-testid="tree-count"]').text()).toBe('2 / 10')
      await w.get('[data-testid="tree-new"]').trigger('click')
      await flushPromises()
      const key = Object.keys(ws.blueprints).find((k) => k !== 'k2')!
      expect(ws.view[key].name).toBe(t('blueprintTree.newName', { n: 2 }))
      expect(path()).toBe(`/groups/12/blueprints/${key}`)
      const input = w.get(`[data-testid="tree-rename-input-${key}"]`)
      expect((input.element as HTMLInputElement).value).toBe(t('blueprintTree.newName', { n: 2 }))
      expect(document.activeElement).toBe(input.element)
      expect(w.get('[data-testid="tree-count"]').text()).toBe('3 / 10')
    })

    it('cannot make one once the sub blueprint limit is reached', async () => {
      const ws = workspace({ blueprint_limit: 2 })
      const w = await mountTree()
      expect(w.get('[data-testid="tree-count"]').text()).toBe('2 / 2')
      expect(w.get('[data-testid="tree-new"]').attributes('disabled')).toBe('')
      await w.get('[data-testid="tree-new"]').trigger('click')
      expect(Object.keys(ws.view)).toEqual(['main', 'k2', 'k1'])
    })

    it('counts down again when one is deleted', async () => {
      const ws = workspace({ blueprint_limit: 2 })
      const w = await mountTree()
      await w.get('[data-testid="tree-delete-k2"]').trigger('click')
      await flushPromises()
      expect(ws.deleted).toEqual(['k2'])
      expect(w.get('[data-testid="tree-count"]').text()).toBe('1 / 2')
      expect(w.get('[data-testid="tree-new"]').attributes('disabled')).toBeUndefined()
    })
  })

  describe('rename', () => {
    async function renaming(w: Wrapper, key: string) {
      await w.get(`[data-testid="tree-rename-${key}"]`).trigger('click')
      await flushPromises()
      return w.get(`[data-testid="tree-rename-input-${key}"]`)
    }

    it('saves the new name on Enter', async () => {
      const ws = workspace()
      const w = await mountTree()
      const input = await renaming(w, 'k1')
      expect((input.element as HTMLInputElement).value).toBe('Ad check')
      await input.setValue('  广告检测  ')
      await input.trigger('keydown', { key: 'Enter' })
      await flushPromises()
      expect(ws.view.k1.name).toBe('广告检测')
      expect(has(w, 'tree-rename-input-k1')).toBe(false)
    })

    it('keeps the old name on Esc', async () => {
      const ws = workspace()
      const w = await mountTree()
      const input = await renaming(w, 'k1')
      await input.setValue('广告检测')
      await input.trigger('keydown', { key: 'Escape' })
      await flushPromises()
      expect(ws.view.k1.name).toBe('Ad check')
      expect(ws.changedKeys).toEqual([])
      expect(has(w, 'tree-rename-input-k1')).toBe(false)
    })

    it('ignores an empty name', async () => {
      const ws = workspace()
      const w = await mountTree()
      const input = await renaming(w, 'k1')
      await input.setValue('   ')
      await input.trigger('keydown', { key: 'Enter' })
      await flushPromises()
      expect(ws.view.k1.name).toBe('Ad check')
      expect(ws.changedKeys).toEqual([])
    })

    it('caps the name at the blueprint name limit', async () => {
      workspace()
      const w = await mountTree()
      expect((await renaming(w, 'k1')).attributes('maxlength')).toBe(String(STATIC.blueprint_options.limits.name))
    })
  })

  describe('delete', () => {
    it('asks first when the main blueprint calls it, saying how many call nodes do', async () => {
      const ws = workspace()
      const w = await mountTree()
      await w.get('[data-testid="tree-delete-k1"]').trigger('click')
      await flushPromises()
      expect(dialog.warning).toHaveBeenCalledTimes(1)
      const ask = dialog.warning.mock.calls[0][0]
      expect(ask.title).toBe(t('blueprintTree.deleteTitle', { name: 'Ad check' }))
      expect(ask.content).toBe(`${t('blueprintTree.deleteCalled', { n: 2 })} ${t('blueprintTree.deleteUndo')}`)
      expect(ws.deleted).toEqual([])
      await ask.onPositiveClick()
      await flushPromises()
      expect(ws.deleted).toEqual(['k1'])
      expect(subKeys(w)).toEqual(['k2'])
    })

    it('deletes a committed sub blueprint nobody calls at once, and can undo it', async () => {
      const ws = workspace()
      const w = await mountTree()
      await w.get('[data-testid="tree-delete-k2"]').trigger('click')
      await flushPromises()
      expect(dialog.warning).not.toHaveBeenCalled()
      expect(dialog.error).not.toHaveBeenCalled()
      expect(ws.deleted).toEqual(['k2'])
      expect(subKeys(w)).toEqual(['k1'])
      expect(w.get('[data-testid="tree-deleted-k2"]').text()).toContain('Welcome')
      await w.get('[data-testid="tree-restore-k2"]').trigger('click')
      await flushPromises()
      expect(ws.deleted).toEqual([])
      expect(subKeys(w)).toEqual(['k1', 'k2'])
      expect(has(w, 'tree-deleted-k2')).toBe(false)
    })

    it('warns that a never committed sub blueprint with content cannot come back', async () => {
      const ws = workspace()
      const key = ws.createSub('草稿')
      ws.setGraph(key, { ...sub(), nodes: [...(sub().nodes ?? []), { id: 'x1', kind: 'stop', pos: [240, 0] }] })
      const w = await mountTree()
      await w.get(`[data-testid="tree-delete-${key}"]`).trigger('click')
      await flushPromises()
      expect(dialog.warning).not.toHaveBeenCalled()
      const ask = dialog.error.mock.calls[0][0]
      expect(ask.content).toBe(t('blueprintTree.deleteLost'))
      await ask.onPositiveClick()
      await flushPromises()
      expect(key in ws.view).toBe(false)
      expect(ws.deleted).toEqual([])
      expect(has(w, `tree-deleted-${key}`)).toBe(false)
    })

    it('drops a never committed sub blueprint with only its start node without asking', async () => {
      const ws = workspace()
      const key = ws.createSub('草稿')
      expect(ws.view[key].graph).toEqual(newSubGraph(STATIC.blueprint_options))
      const w = await mountTree()
      await w.get(`[data-testid="tree-delete-${key}"]`).trigger('click')
      await flushPromises()
      expect([dialog.warning.mock.calls.length, dialog.error.mock.calls.length]).toEqual([0, 0])
      expect(key in ws.view).toBe(false)
    })

    it('goes back to the main blueprint when the open one is deleted', async () => {
      workspace()
      const w = await mountTree({ current: 'k2' })
      await w.get('[data-testid="tree-delete-k2"]').trigger('click')
      await flushPromises()
      expect(path()).toBe('/groups/12/blueprints')
    })

    it('stays on the canvas when another one is deleted', async () => {
      workspace()
      const w = await mountTree({ current: 'k1' })
      await w.get('[data-testid="tree-delete-k2"]').trigger('click')
      await flushPromises()
      expect(path()).toBe('/groups/12/blueprints/k1')
    })
  })

  it('offers no new, rename, delete or undo button read-only', async () => {
    const ws = workspace()
    ws.remove('k2')
    const w = await mountTree({ readonly: true })
    expect(has(w, 'tree-deleted-k2')).toBe(true)
    expect(w.findAll('[data-testid^="tree-new"], [data-testid^="tree-rename-"], [data-testid^="tree-delete-"], [data-testid^="tree-restore-"]')).toEqual([])
    expect(w.findAll('button').map((b) => b.attributes('data-testid'))).toEqual(['tree-toggle'])
  })
})
