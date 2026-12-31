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
import { placeholders } from '../testing/i18n'
import { conflictPlaceholders } from '../testing/conflict'
import type { MergeConflictItem } from '../api/gen/types.gen'
import { usePresenceStore } from './presence'
import type { BlueprintEditor } from '../api/gen/types.gen'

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
    // 导出只要「看」（http-ui.md）：只读时留下的按钮只有展开收起和勾选导出，写操作的一个都没有
    expect(w.findAll('button').map((b) => b.attributes('data-testid')).sort()).toEqual(['tree-pick-export', 'tree-toggle'])
  })

  // T136 / T138：文件夹只有一层（http-ui.md §2 蓝图页、spec US7）。实现还没做，这里的 testid 是给实现者的约定：
  // 文件夹 tree-folder-<键>，里面是 tree-folder-<键>-name / -rename / -rename-input / -delete 和它的 tree-item-*；
  // 不在文件夹里的子蓝图在 tree-unfiled 里；新建文件夹 tree-new-folder。拖放：tree-item-<键> 可拖，放到文件夹或 tree-unfiled 的容器上
  describe('folders', () => {
    const FOLDER_RE = /^[A-Za-z0-9_-]{1,16}$/

    beforeEach(() => {
      placeholders({ 'blueprintTree.newFolderName': ['n'], 'blueprintTree.unfiled': [] })
    })

    // 基础提交：文件夹 fb「Anti spam」放着 Ad check、Spam words，fa「Greeting」是空的，Welcome 不在文件夹里；主蓝图只调用 Ad check
    function folders(over: Partial<BlueprintList> = {}) {
      const ws = useWorkspaceStore()
      ws.groupId = 12
      ws.options = STATIC.blueprint_options
      ws.list = list({ blueprint_count: 3, ...over })
      ws.committed = {
        main: { name: '主蓝图', folder: null, graph: main(call('c1', 'k1')) },
        k1: { name: 'Ad check', folder: 'fb', graph: sub() },
        k3: { name: 'Spam words', folder: 'fb', graph: sub() },
        k2: { name: 'Welcome', folder: null, graph: sub('member_join') },
      }
      ws.committedFolders = { fa: 'Greeting', fb: 'Anti spam' }
      ws.folders = { fa: 'Greeting', fb: 'Anti spam' }
      return ws
    }

    const SUFFIX = /-(name|rename|rename-input|delete)$/
    const folderIds = (w: Wrapper | ReturnType<Wrapper['get']>) =>
      w
        .findAll('[data-testid^="tree-folder-"]')
        .map((e) => e.attributes('data-testid')!)
        .filter((id) => !SUFFIX.test(id))
        .map((id) => id.slice('tree-folder-'.length))
    const keysIn = (w: Wrapper, testid: string) => subKeys(w.get(`[data-testid="${testid}"]`) as unknown as Wrapper)
    const folderOf = (k: string) => useWorkspaceStore().view[k]?.folder ?? null

    function transfer() {
      const data = new Map<string, string>()
      return {
        dropEffect: 'none',
        effectAllowed: 'all',
        files: [],
        items: [],
        get types() {
          return [...data.keys()]
        },
        setData: (type: string, value: string) => {
          data.set(type, value)
        },
        getData: (type: string) => data.get(type) ?? '',
        clearData: () => {
          data.clear()
        },
      }
    }

    async function drag(w: Wrapper, from: string, to: string) {
      const dataTransfer = transfer()
      const source = w.get(`[data-testid="${from}"]`)
      const target = w.get(`[data-testid="${to}"]`)
      await source.trigger('dragstart', { dataTransfer })
      await target.trigger('dragenter', { dataTransfer })
      await target.trigger('dragover', { dataTransfer })
      await target.trigger('drop', { dataTransfer })
      await source.trigger('dragend', { dataTransfer })
      await flushPromises()
    }

    describe('list', () => {
      it('keeps the main blueprint on top, then lists the folders by name with their sub blueprints by name', async () => {
        folders()
        const w = await mountTree()
        const order = w.findAll('[data-testid="tree-main"], [data-testid^="tree-folder-"], [data-testid="tree-unfiled"]').map((e) => e.attributes('data-testid')!).filter((id) => !SUFFIX.test(id))
        expect(order[0]).toBe('tree-main')
        expect(order.filter((id) => id !== 'tree-unfiled')).toEqual(['tree-main', 'tree-folder-fb', 'tree-folder-fa'])
        expect(folderIds(w)).toEqual(['fb', 'fa'])
        expect(w.get('[data-testid="tree-folder-fb-name"]').text()).toBe('Anti spam')
        expect(w.get('[data-testid="tree-folder-fa-name"]').text()).toBe('Greeting')
        expect(keysIn(w, 'tree-folder-fb')).toEqual(['k1', 'k3'])
        expect(keysIn(w, 'tree-folder-fa')).toEqual([])
        expect(keysIn(w, 'tree-unfiled')).toEqual(['k2'])
        expect(w.get('[data-testid="tree-unfiled"]').text()).toContain(t('blueprintTree.unfiled'))
        expect(w.get('[data-testid="tree-main"]').find('[data-testid^="tree-folder-"]').exists()).toBe(false)
      })

      it('has one level of folders only: none inside another, and none can be dragged', async () => {
        const ws = folders()
        const w = await mountTree()
        expect(folderIds(w)).toEqual(['fb', 'fa'])
        for (const f of folderIds(w)) {
          const box = w.get(`[data-testid="tree-folder-${f}"]`)
          expect(folderIds(box)).toEqual([])
          expect(box.attributes('draggable')).not.toBe('true')
        }
        expect(w.findAll('[data-testid="tree-new-folder"]')).toHaveLength(1)
        expect(w.get('.ft-head').find('[data-testid="tree-new-folder"]').exists()).toBe(true)

        await drag(w, 'tree-folder-fa', 'tree-folder-fb')
        expect(ws.folders).toEqual({ fa: 'Greeting', fb: 'Anti spam' })
        expect(ws.blueprints).toEqual({})
        expect(folderIds(w.get('[data-testid="tree-folder-fb"]'))).toEqual([])
      })

      it('lets sub blueprints be dragged but never the main blueprint', async () => {
        folders()
        const w = await mountTree()
        expect(w.get('[data-testid="tree-item-k1"]').attributes('draggable')).toBe('true')
        expect(w.get('[data-testid="tree-item-k2"]').attributes('draggable')).toBe('true')
        expect(w.get('[data-testid="tree-main"]').attributes('draggable')).not.toBe('true')
      })

      it('still marks a sub blueprint inside a folder that no call node calls', async () => {
        folders()
        const w = await mountTree()
        expect(w.findAll('[data-testid^="tree-mark-uncalled-"]').map((e) => e.attributes('data-testid')).sort()).toEqual(['tree-mark-uncalled-k2', 'tree-mark-uncalled-k3'])
        expect(w.get('[data-testid="tree-folder-fb"]').find('[data-testid="tree-mark-uncalled-k3"]').exists()).toBe(true)
        expect(has(w, 'tree-mark-uncalled-k1')).toBe(false)
      })
    })

    describe('moving sub blueprints', () => {
      it('drags a sub blueprint into a folder, marking it not committed', async () => {
        const ws = folders()
        const w = await mountTree()
        await drag(w, 'tree-item-k2', 'tree-folder-fa')
        expect(folderOf('k2')).toBe('fa')
        expect(keysIn(w, 'tree-folder-fa')).toEqual(['k2'])
        expect(keysIn(w, 'tree-unfiled')).toEqual([])
        expect(ws.changedKeys).toEqual(['k2'])
        expect(has(w, 'tree-mark-uncommitted-k2')).toBe(true)
        expect(ws.folders).toEqual({ fa: 'Greeting', fb: 'Anti spam' })
      })

      it('drags a sub blueprint from one folder to another and out of folders', async () => {
        const ws = folders()
        const w = await mountTree()
        await drag(w, 'tree-item-k1', 'tree-folder-fa')
        expect(folderOf('k1')).toBe('fa')
        expect(keysIn(w, 'tree-folder-fb')).toEqual(['k3'])
        expect(keysIn(w, 'tree-folder-fa')).toEqual(['k1'])

        await drag(w, 'tree-item-k3', 'tree-unfiled')
        expect(folderOf('k3')).toBeNull()
        expect(keysIn(w, 'tree-unfiled')).toEqual(['k3', 'k2'])
        expect(keysIn(w, 'tree-folder-fb')).toEqual([])
        expect(ws.changedKeys.sort()).toEqual(['k1', 'k3'])
      })

      it('is no change to drop a sub blueprint where it already is, and moving it back undoes the change', async () => {
        const ws = folders()
        const w = await mountTree()
        await drag(w, 'tree-item-k1', 'tree-folder-fb')
        await drag(w, 'tree-item-k2', 'tree-unfiled')
        expect(ws.blueprints).toEqual({})

        await drag(w, 'tree-item-k1', 'tree-unfiled')
        expect(ws.changedKeys).toEqual(['k1'])
        await drag(w, 'tree-item-k1', 'tree-folder-fb')
        expect(ws.changedKeys).toEqual([])
        expect(has(w, 'tree-mark-uncommitted-k1')).toBe(false)
      })

      it('moves nothing read-only', async () => {
        const ws = folders()
        const w = await mountTree({ readonly: true })
        expect(w.get('[data-testid="tree-item-k2"]').attributes('draggable')).not.toBe('true')
        await drag(w, 'tree-item-k2', 'tree-folder-fa')
        expect(folderOf('k2')).toBeNull()
        expect(ws.blueprints).toEqual({})
      })
    })

    describe('new folder', () => {
      it('adds a folder at the top level after the first free number, counted as an uncommitted change, and starts renaming it', async () => {
        const ws = folders()
        ws.folders = { ...ws.folders, fc: t('blueprintTree.newFolderName', { n: 1 }) }
        const w = await mountTree()
        await w.get('[data-testid="tree-new-folder"]').trigger('click')
        await flushPromises()
        const added = Object.keys(ws.folders).filter((k) => !['fa', 'fb', 'fc'].includes(k))
        expect(added).toHaveLength(1)
        const [key] = added
        expect(key).toMatch(FOLDER_RE)
        expect(ws.folders[key]).toBe(t('blueprintTree.newFolderName', { n: 2 }))
        expect(ws.foldersChanged).toBe(true)
        expect(ws.dirty).toBe(true)
        expect(folderIds(w)).toContain(key)
        expect(keysIn(w, `tree-folder-${key}`)).toEqual([])
        expect(document.activeElement).toBe(w.get(`[data-testid="tree-folder-${key}-rename-input"]`).element)
      })

      it('cannot add one once the folder limit is reached, and offers no button read-only', async () => {
        folders({ folder_limit: 2 })
        const w = await mountTree()
        expect(w.get('[data-testid="tree-new-folder"]').attributes('disabled')).toBeDefined()
        folders()
        expect((await mountTree()).get('[data-testid="tree-new-folder"]').attributes('disabled')).toBeUndefined()
        expect(has(await mountTree({ readonly: true }), 'tree-new-folder')).toBe(false)
      })
    })

    describe('rename folder', () => {
      async function renaming() {
        const ws = folders()
        const w = await mountTree()
        await w.get('[data-testid="tree-folder-fb-rename"]').trigger('click')
        await flushPromises()
        const input = w.get('[data-testid="tree-folder-fb-rename-input"]')
        expect((input.element as HTMLInputElement).value).toBe('Anti spam')
        return { ws, w, input }
      }

      it('saves the new name, trimmed, on Enter, as an uncommitted change of the folders only', async () => {
        const { ws, w, input } = await renaming()
        await input.setValue('  Spam  ')
        await input.trigger('keydown', { key: 'Enter' })
        await flushPromises()
        expect(ws.folders).toEqual({ fa: 'Greeting', fb: 'Spam' })
        expect(ws.foldersChanged).toBe(true)
        expect(ws.changedKeys).toEqual([])
        expect(w.get('[data-testid="tree-folder-fb-name"]').text()).toBe('Spam')
        expect(folderIds(w)).toEqual(['fa', 'fb'])
        expect(keysIn(w, 'tree-folder-fb')).toEqual(['k1', 'k3'])
      })

      it('keeps the old name on Esc, on an empty name and on a name another folder has', async () => {
        const { ws, w, input } = await renaming()
        await input.setValue('Other')
        await input.trigger('keydown', { key: 'Escape' })
        await flushPromises()
        expect(ws.folders.fb).toBe('Anti spam')

        for (const name of ['   ', 'Greeting']) {
          await w.get('[data-testid="tree-folder-fb-rename"]').trigger('click')
          await flushPromises()
          const again = w.get('[data-testid="tree-folder-fb-rename-input"]')
          await again.setValue(name)
          await again.trigger('keydown', { key: 'Enter' })
          await flushPromises()
          expect(ws.folders).toEqual({ fa: 'Greeting', fb: 'Anti spam' })
        }
        expect(ws.foldersChanged).toBe(false)
      })

      it('caps the name at the folder name limit', async () => {
        const { input } = await renaming()
        expect(input.attributes('maxlength')).toBe(String(STATIC.blueprint_options.limits.folder_name))
      })

      it('offers no rename or delete read-only', async () => {
        folders()
        const w = await mountTree({ readonly: true })
        expect(folderIds(w)).toEqual(['fb', 'fa'])
        expect(w.findAll('[data-testid$="-rename"], [data-testid$="-delete"]').filter((e) => e.attributes('data-testid')!.startsWith('tree-folder-'))).toEqual([])
      })
    })

    describe('delete folder', () => {
      it('deletes only the folder: its sub blueprints stay, outside any folder', async () => {
        const ws = folders()
        const w = await mountTree()
        await w.get('[data-testid="tree-folder-fb-delete"]').trigger('click')
        await flushPromises()
        expect(ws.folders).toEqual({ fa: 'Greeting' })
        expect(folderIds(w)).toEqual(['fa'])
        expect(folderOf('k1')).toBeNull()
        expect(folderOf('k3')).toBeNull()
        expect(keysIn(w, 'tree-unfiled')).toEqual(['k1', 'k3', 'k2'])
        expect(ws.deleted).toEqual([])
        expect(Object.keys(ws.view).sort()).toEqual(['k1', 'k2', 'k3', 'main'])
        expect(ws.changedKeys.sort()).toEqual(['k1', 'k3'])
        expect(ws.foldersChanged).toBe(true)
        expect(has(w, 'tree-mark-uncommitted-k1')).toBe(true)
      })

      it('deletes an empty folder without touching any sub blueprint', async () => {
        const ws = folders()
        const w = await mountTree()
        await w.get('[data-testid="tree-folder-fa-delete"]').trigger('click')
        await flushPromises()
        expect(ws.folders).toEqual({ fb: 'Anti spam' })
        expect(ws.blueprints).toEqual({})
        expect(keysIn(w, 'tree-folder-fb')).toEqual(['k1', 'k3'])
      })

      it('takes the folder of a sub blueprint not yet committed out too', async () => {
        const ws = folders()
        const key = ws.createSub('Fresh', 'fb')
        const w = await mountTree()
        expect(keysIn(w, 'tree-folder-fb')).toEqual(['k1', key, 'k3'])
        await w.get('[data-testid="tree-folder-fb-delete"]').trigger('click')
        await flushPromises()
        expect(folderOf(key)).toBeNull()
        expect(keysIn(w, 'tree-unfiled')).toEqual(['k1', key, 'k3', 'k2'])
      })
    })

    // ---- 追加（US7 测试补充）----
    const issues = (errors: { location: string; code: string }[]) => ({ main: { errors, warnings: [], node_events: {}, scope: {} } })

    describe('folder problems from the check', () => {
      it('marks the folder a problem at folders/<key> or below is about, with the problem as hover text', async () => {
        const ws = folders()
        const w = await mountTree()
        ws.applyCheck(issues([{ location: 'folders/fb/name', code: 'dup_name' }, { location: 'folders/fa', code: 'required' }, { location: 'nodes/c1', code: 'required' }]))
        await flushPromises()
        expect(w.findAll('[data-testid^="tree-mark-folder-errors-"]').map((e) => e.attributes('data-testid'))).toEqual(['tree-mark-folder-errors-fb', 'tree-mark-folder-errors-fa'])
        const fb = w.get('[data-testid="tree-mark-folder-errors-fb"]')
        expect([fb.text(), fb.attributes('title')]).toEqual([t('blueprintTree.errors'), t('graphError.dup_name')])
        expect(w.get('[data-testid="tree-mark-folder-errors-fa"]').attributes('title')).toBe(t('graphError.required'))
        expect(has(w, 'tree-folders-issue')).toBe(false)
      })

      it('does not take a folder key that only starts the same for this folder', async () => {
        const ws = folders()
        const w = await mountTree()
        ws.applyCheck(issues([{ location: 'folders/fbx/name', code: 'dup_name' }]))
        await flushPromises()
        expect(w.findAll('[data-testid^="tree-mark-folder-errors-"]')).toEqual([])
      })

      it('says a problem of the folder tree as a whole above the folders, marking no folder', async () => {
        const ws = folders()
        const w = await mountTree()
        ws.applyCheck(issues([{ location: 'folders', code: 'too_many' }]))
        await flushPromises()
        expect(w.get('[data-testid="tree-folders-issue"]').text()).toBe(t('graphError.too_many'))
        expect(w.findAll('[data-testid^="tree-mark-folder-errors-"]')).toEqual([])
      })

      it('shows no folder problem when the check found none', async () => {
        const ws = folders()
        const w = await mountTree()
        ws.applyCheck(issues([{ location: 'graph', code: 'too_many_nodes' }]))
        await flushPromises()
        expect(has(w, 'tree-folders-issue')).toBe(false)
        expect(w.findAll('[data-testid^="tree-mark-folder-errors-"]')).toEqual([])
      })
    })

    describe('a sub blueprint in a folder that is gone', () => {
      function lost() {
        const ws = folders()
        ws.committed = { ...ws.committed, k4: { name: 'Lost', folder: 'fgone', graph: sub() } }
        return ws
      }

      it('is listed with the ones in no folder', async () => {
        lost()
        const w = await mountTree()
        expect(keysIn(w, 'tree-unfiled')).toEqual(['k4', 'k2'])
        expect(subKeys(w).sort()).toEqual(['k1', 'k2', 'k3', 'k4'])
      })

      it('is no change when dropped where it is shown, and a change once dragged into a folder', async () => {
        const ws = lost()
        const w = await mountTree()
        await drag(w, 'tree-item-k4', 'tree-unfiled')
        expect(ws.blueprints).toEqual({})
        expect(folderOf('k4')).toBe('fgone')
        await drag(w, 'tree-item-k4', 'tree-folder-fa')
        expect(folderOf('k4')).toBe('fa')
        expect(ws.changedKeys).toEqual(['k4'])
        expect(keysIn(w, 'tree-folder-fa')).toEqual(['k4'])
      })
    })

    it('changes nothing when something not dragged from the tree is dropped on a folder', async () => {
      const ws = folders()
      const w = await mountTree()
      const dataTransfer = transfer()
      dataTransfer.setData('application/x-madoumaki-node', 'call_blueprint')
      const target = w.get('[data-testid="tree-folder-fa"]')
      await target.trigger('dragenter', { dataTransfer })
      await target.trigger('dragover', { dataTransfer })
      await target.trigger('drop', { dataTransfer })
      await flushPromises()
      expect(ws.blueprints).toEqual({})
      expect(ws.folders).toEqual({ fa: 'Greeting', fb: 'Anti spam' })
      expect(target.classes()).not.toContain('over')
    })

    it('starts renaming a folder on a double click of its name and saves on blur', async () => {
      const ws = folders()
      const w = await mountTree()
      await w.get('[data-testid="tree-folder-fa-name"]').trigger('dblclick')
      await flushPromises()
      const input = w.get('[data-testid="tree-folder-fa-rename-input"]')
      expect(document.activeElement).toBe(input.element)
      await input.setValue('Hello')
      await input.trigger('blur')
      await flushPromises()
      expect(ws.folders).toEqual({ fa: 'Hello', fb: 'Anti spam' })
      expect(w.get('[data-testid="tree-folder-fa-name"]').text()).toBe('Hello')
    })

    it('does not start renaming a folder on a double click read-only', async () => {
      folders()
      const w = await mountTree({ readonly: true })
      await w.get('[data-testid="tree-folder-fa-name"]').trigger('dblclick')
      await flushPromises()
      expect(has(w, 'tree-folder-fa-rename-input')).toBe(false)
    })

    it('asks where to drag in an empty folder, but not read-only', async () => {
      folders()
      const w = await mountTree()
      expect(w.get('[data-testid="tree-folder-fa"] .ft-folder-empty').text()).toBe(t('blueprintTree.folderEmpty'))
      expect(w.get('[data-testid="tree-folder-fb"]').find('.ft-folder-empty').exists()).toBe(false)
      const viewer = await mountTree({ readonly: true })
      expect(viewer.get('[data-testid="tree-folder-fa"]').find('.ft-folder-empty').exists()).toBe(false)
    })

    it('deletes a folder without asking and without deleting the sub blueprints in it', async () => {
      const ws = folders()
      const w = await mountTree()
      await w.get('[data-testid="tree-folder-fb-delete"]').trigger('click')
      await flushPromises()
      expect(dialog.warning).not.toHaveBeenCalled()
      expect(dialog.error).not.toHaveBeenCalled()
      expect(ws.deleted).toEqual([])
      expect(subKeys(w).sort()).toEqual(['k1', 'k2', 'k3'])
    })

    it('does not save a rename to the name the folder already has', async () => {
      const ws = folders()
      const setFolders = vi.spyOn(ws, 'setFolders')
      const w = await mountTree()
      await w.get('[data-testid="tree-folder-fb-rename"]').trigger('click')
      await flushPromises()
      const input = w.get('[data-testid="tree-folder-fb-rename-input"]')
      await input.setValue(' Anti spam ')
      await input.trigger('keydown', { key: 'Enter' })
      await flushPromises()
      expect(setFolders).not.toHaveBeenCalled()
      expect(ws.foldersChanged).toBe(false)
    })

    // trigger() 拿不到事件本身，要看 preventDefault 只能自己派发
    function fire(el: Element, type: string, dataTransfer: ReturnType<typeof transfer>): boolean {
      const ev = new Event(type, { bubbles: true, cancelable: true })
      Object.defineProperty(ev, 'dataTransfer', { value: dataTransfer })
      el.dispatchEvent(ev)
      return ev.defaultPrevented
    }

    it('refuses to start dragging a sub blueprint read-only, and starts it otherwise', async () => {
      folders()
      const viewer = await mountTree({ readonly: true })
      const refused = transfer()
      expect(fire(viewer.get('[data-testid="tree-item-k2"]').element, 'dragstart', refused)).toBe(true)
      expect(refused.getData('application/x-madoumaki-blueprint')).toBe('')
      viewer.unmount()
      const editor = await mountTree()
      const started = transfer()
      expect(fire(editor.get('[data-testid="tree-item-k2"]').element, 'dragstart', started)).toBe(false)
      expect(started.getData('application/x-madoumaki-blueprint')).toBe('k2')
    })

    it('does not offer a folder as a drop target for something dragged from the node palette', async () => {
      folders()
      const w = await mountTree()
      const fromPalette = transfer()
      fromPalette.setData('application/x-madoumaki-node', 'call_blueprint')
      const fa = w.get('[data-testid="tree-folder-fa"]').element
      expect([fire(fa, 'dragenter', fromPalette), fire(fa, 'dragover', fromPalette)]).toEqual([false, false])
      const fromTree = transfer()
      fire(w.get('[data-testid="tree-item-k2"]').element, 'dragstart', fromTree)
      expect(fire(fa, 'dragover', fromTree)).toBe(true)
    })

    it('moves nothing when the tree turns read-only while a sub blueprint is being dragged', async () => {
      const ws = folders()
      const w = await mountTree()
      const dataTransfer = transfer()
      await w.get('[data-testid="tree-item-k2"]').trigger('dragstart', { dataTransfer })
      await w.setProps({ readonly: true })
      await w.get('[data-testid="tree-folder-fa"]').trigger('drop', { dataTransfer })
      await flushPromises()
      expect(folderOf('k2')).toBeNull()
      expect(ws.blueprints).toEqual({})
    })

    it('caps a folder name at the folder name limit, not at the blueprint name limit', async () => {
      const ws = folders()
      const limits = STATIC.blueprint_options.limits
      ws.options = { ...STATIC.blueprint_options, limits: { ...limits, name: limits.folder_name + 8 } }
      const w = await mountTree()
      await w.get('[data-testid="tree-folder-fa-rename"]').trigger('click')
      await flushPromises()
      expect(w.get('[data-testid="tree-folder-fa-rename-input"]').attributes('maxlength')).toBe(String(STATIC.blueprint_options.limits.folder_name))
    })
  })
})

// T121（US5）：树上每张标出谁在编辑。有人有没提交的改动 → data-state="dirty"，只是开着 → "open"；文字是第一个人，多的人数记成「+N」
describe('FolderTree: who is editing (T121)', () => {
  const ME = 7

  function editor(id: number, name: string, tab: string, open: string | null, dirty: string[]): BlueprintEditor {
    return { user: { telegram_id: id, display_name: name }, tab, open, dirty, at: '2026-12-31T10:00:00Z' }
  }

  function editing(editors: BlueprintEditor[]) {
    const p = usePresenceStore()
    p.enter(12, ME)
    p.received(12, { editors }, 1000)
    return p
  }

  const mark = (w: Wrapper, key: string) => w.get(`[data-testid="tree-mark-editing-${key}"]`)
  const marked = (w: Wrapper) => w.findAll('[data-testid^="tree-mark-editing-"]').map((e) => e.attributes('data-testid')!.slice('tree-mark-editing-'.length))
  const sep = () => t('blueprintTerms.listSep')

  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    i18n.global.locale.value = 'en'
    placeholders({ 'presence.treeDirty': ['names'], 'presence.treeOpen': ['names'], 'presence.treeMore': ['name', 'n'], 'presence.selfName': [] })
  })

  it('marks a blueprint someone only has open as open, with their name', async () => {
    workspace()
    editing([editor(2, 'Bob', 'tb1', 'k1', [])])
    const w = await mountTree()
    expect(marked(w)).toEqual(['k1'])
    expect(mark(w, 'k1').attributes('data-state')).toBe('open')
    expect(mark(w, 'k1').text()).toBe('Bob')
    expect(mark(w, 'k1').attributes('title')).toBe(t('presence.treeOpen', { names: 'Bob' }))
  })

  it('marks a blueprint someone has uncommitted as dirty, even when others only have it open', async () => {
    workspace()
    editing([editor(2, 'Bob', 'tb1', 'k2', []), editor(1, 'Alice', 'ta1', 'k1', ['k2'])])
    const w = await mountTree()
    expect(mark(w, 'k2').attributes('data-state')).toBe('dirty')
    expect(mark(w, 'k1').attributes('data-state')).toBe('open')
    expect(mark(w, 'k2').attributes('title')).toBe(`${t('presence.treeDirty', { names: 'Alice' })} ${t('presence.treeOpen', { names: 'Bob' })}`)
  })

  it('names the first one and counts the others, each person once', async () => {
    workspace()
    // Alice 两个标签页都开着、一个有改动；Bob、Carol 开着：一共 3 人
    editing([
      editor(1, 'Alice', 'ta1', 'k2', ['k2']),
      editor(1, 'Alice', 'ta2', 'k2', []),
      editor(2, 'Bob', 'tb1', 'k2', []),
      editor(3, 'Carol', 'tc1', 'k2', []),
      editor(4, 'Dan', 'td1', 'k1', []),
      editor(5, 'Eve', 'te1', 'k1', []),
    ])
    const w = await mountTree()
    expect(mark(w, 'k2').text()).toBe(t('presence.treeMore', { name: 'Alice', n: 2 }))
    expect(mark(w, 'k2').attributes('title')).toBe(`${t('presence.treeDirty', { names: 'Alice' })} ${t('presence.treeOpen', { names: ['Alice', 'Bob', 'Carol'].join(sep()) })}`)
    expect(mark(w, 'k1').text()).toBe(t('presence.treeMore', { name: 'Dan', n: 1 }))
  })

  it('says it is me in another tab', async () => {
    workspace()
    editing([editor(ME, 'Aaron', 'tme', 'k1', ['k1'])])
    const w = await mountTree()
    expect(marked(w)).toEqual(['k1'])
    expect(mark(w, 'k1').text()).toBe(t('presence.selfName'))
    expect(mark(w, 'k1').attributes('data-state')).toBe('dirty')
    expect(mark(w, 'k1').attributes('title')).toBe(`${t('presence.treeDirty', { names: t('presence.selfName') })} ${t('presence.treeOpen', { names: t('presence.selfName') })}`)
  })

  it('marks the main blueprint someone is editing while it is also uncommitted here', async () => {
    const ws = workspace()
    ws.setGraph('main', main(call('c1', 'k1')))
    editing([editor(2, 'Bob', 'tb1', 'main', ['main'])])
    const w = await mountTree()
    expect(marked(w)).toEqual(['main'])
    expect(mark(w, 'main').attributes('data-state')).toBe('dirty')
    expect(mark(w, 'main').text()).toBe('Bob')
  })

  // 疑似缺陷：主蓝图那一行的标记容器 .ft-marks 的 v-if 没算上 editing(MAIN_KEY)，这里没改、没错、没停用、没调试时标记不出来
  it('marks the main blueprint someone is editing when nothing else marks it here', async () => {
    workspace()
    editing([editor(2, 'Bob', 'tb1', 'main', [])])
    const w = await mountTree()
    expect(marked(w)).toEqual(['main'])
    expect(mark(w, 'main').attributes('data-state')).toBe('open')
    expect(mark(w, 'main').text()).toBe('Bob')
  })

  it('marks nothing when nobody is editing, and drops the marks once the list is more than 60 s old', async () => {
    workspace()
    const p = editing([])
    const w = await mountTree()
    expect(marked(w)).toEqual([])
    p.received(12, { editors: [editor(2, 'Bob', 'tb1', 'k1', [])] }, 2000)
    await flushPromises()
    expect(marked(w)).toEqual(['k1'])
    p.tick(62_000)
    await flushPromises()
    expect(marked(w)).toEqual(['k1'])
    p.tick(62_001)
    await flushPromises()
    expect(marked(w)).toEqual([])
  })

  it('says it in Chinese', async () => {
    i18n.global.locale.value = 'zh-CN'
    workspace()
    editing([editor(1, '张三', 'ta1', 'k1', ['k1']), editor(2, '李四', 'tb1', 'k1', []), editor(3, '王五', 'tc1', 'k1', [])])
    const w = await mountTree()
    expect(mark(w, 'k1').text()).toBe(t('presence.treeMore', { name: '张三', n: 2 }))
  })
})

// T120（US5）：合到一半时，树上标出每张蓝图、每个文件夹还没处理的冲突数（改过或点了「已处理」的不算）
describe('FolderTree: conflicts of a merge (T120)', () => {
  const LI = { id: 4, name: '李四' }
  const c = (id: string, over: Partial<MergeConflictItem>, resolved = false) => ({ id, kind: 'value' as const, base: null, theirs: null, mine: null, by: LI, ...over, resolved })

  function merging(conflicts: ReturnType<typeof c>[]) {
    const ws = workspace()
    ws.status = 'ready'
    ws.committedFolders = { fa: 'Greeting' }
    ws.folders = { fa: 'Greeting' }
    ws.conflicts = conflicts
    ws.merge = { head: { id: 44, by: LI, at: '2026-12-31T10:00:00Z' }, renamed: [] }
    return ws
  }

  const badge = (w: Wrapper, testid: string) => w.get(`[data-testid="${testid}"]`)
  const marked = (w: Wrapper) => w.findAll('[data-testid^="tree-mark-conflict-"], [data-testid^="tree-mark-folder-conflict-"]').map((e) => e.attributes('data-testid'))

  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    i18n.global.locale.value = 'en'
    conflictPlaceholders()
  })

  it('marks the main blueprint when a conflict is its only mark', async () => {
    merging([c('m1', { blueprint: 'main', node: 'message', path: 'config.enrich', mine: {} })])
    const w = await mountTree()
    expect(marked(w)).toEqual(['tree-mark-conflict-main'])
    expect(w.findAll('[data-testid^="tree-mark-uncommitted-"]')).toEqual([])
    expect(badge(w, 'tree-mark-conflict-main').text()).toBe(t('blueprintConflict.treeBadge', { n: 1 }))
    expect(badge(w, 'tree-mark-conflict-main').attributes('title')).toBe(t('blueprintConflict.treeMark', { n: 1 }))
  })

  it('counts only the conflicts left: not the handled ones, nor the changed ones', async () => {
    const ws = merging([
      c('a1', { blueprint: 'k1', path: 'name', mine: 'Ad check' }),
      c('a2', { blueprint: 'k1', path: 'folder', mine: null }),
      c('a3', { blueprint: 'k1', path: 'name', mine: 'Ad check' }, true),
      c('a4', { blueprint: 'k1', path: 'name', mine: 'Ad check 2' }),
      c('w1', { blueprint: 'k2', path: 'name', mine: 'Welcome' }, true),
    ])
    const w = await mountTree()
    expect(marked(w)).toEqual(['tree-mark-conflict-k1'])
    expect(badge(w, 'tree-mark-conflict-k1').text()).toBe(t('blueprintConflict.treeBadge', { n: 2 }))
    ws.resolveConflict('a1')
    await flushPromises()
    expect(badge(w, 'tree-mark-conflict-k1').text()).toBe(t('blueprintConflict.treeBadge', { n: 1 }))
    ws.resolveConflict('a2')
    await flushPromises()
    expect(marked(w)).toEqual([])
  })

  it('marks a folder with the conflicts of its name, apart from the blueprints', async () => {
    const ws = merging([c('f1', { folder: 'fa', path: 'name', mine: 'Greeting' }), c('f2', { folder: 'fa', path: 'name', mine: 'Greeting' })])
    const w = await mountTree()
    expect(marked(w)).toEqual(['tree-mark-folder-conflict-fa'])
    expect(badge(w, 'tree-mark-folder-conflict-fa').text()).toBe(t('blueprintConflict.treeBadge', { n: 2 }))
    expect(badge(w, 'tree-mark-folder-conflict-fa').attributes('title')).toBe(t('blueprintConflict.treeMark', { n: 2 }))
    ws.setFolders({ fa: 'Greetings' })
    await flushPromises()
    expect(marked(w)).toEqual([])
  })
  // 勾选导出：导出的是已提交的状态，没提交过的勾不了；导出要「看」，只读也能用
  describe('picking sub blueprints to export', () => {
    placeholders({ 'blueprintTree.pickExport': [], 'blueprintTree.picked': ['n'], 'blueprintTree.pickGo': [], 'blueprintTree.pickOne': ['name'], 'blueprintTree.pickUncommitted': [] })

    function picking() {
      const ws = workspace()
      ws.base = 41
      ws.setBlueprint('k9', { name: 'Draft', folder: null, graph: sub() })
      return ws
    }
    const pickButton = (w: Wrapper) => w.get('[data-testid="tree-pick-export"]')
    const box = (w: Wrapper, key: string) => w.get(`[data-testid="tree-pick-${key}"]`)

    it('can start only once something was committed and there is a sub blueprint', async () => {
      const ws = picking()
      expect(pickButton(await mountTree()).attributes('disabled')).toBeUndefined()
      ws.base = null
      expect(pickButton(await mountTree()).attributes('disabled')).toBe('')
      ws.base = 41
      ws.committed = { main: ws.committed.main }
      ws.remove('k9')
      expect(pickButton(await mountTree()).attributes('disabled')).toBe('')
    })

    it('offers a box on every sub blueprint, the never committed one disabled', async () => {
      picking()
      const w = await mountTree()
      expect([has(w, 'tree-pick-bar'), has(w, 'tree-pick-k1')]).toEqual([false, false])
      await pickButton(w).trigger('click')
      expect(w.findAll('[data-testid^="tree-pick-k"]').map((b) => [b.attributes('data-testid'), b.attributes('disabled') ?? null])).toEqual([
        ['tree-pick-k1', null],
        ['tree-pick-k9', ''],
        ['tree-pick-k2', null],
      ])
      expect(box(w, 'k9').attributes('title')).toBe(t('blueprintTree.pickUncommitted'))
      expect(box(w, 'k1').attributes('aria-label')).toBe(t('blueprintTree.pickOne', { name: 'Ad check' }))
    })

    it('hands over the ticked keys in the order ticked and leaves the picking', async () => {
      picking()
      const w = await mountTree()
      await pickButton(w).trigger('click')
      expect(w.get('[data-testid="tree-pick-go"]').attributes('disabled')).toBe('')
      await box(w, 'k2').setValue(true)
      await box(w, 'k1').setValue(true)
      expect(w.get('[data-testid="tree-pick-bar"] span').text()).toBe(t('blueprintTree.picked', { n: 2 }))
      await w.get('[data-testid="tree-pick-go"]').trigger('click')
      expect(w.emitted('export')).toEqual([[['k2', 'k1']]])
      expect([has(w, 'tree-pick-bar'), has(w, 'tree-pick-k1')]).toEqual([false, false])
    })

    it('unticks a box ticked twice', async () => {
      picking()
      const w = await mountTree()
      await pickButton(w).trigger('click')
      await box(w, 'k2').setValue(true)
      await box(w, 'k1').setValue(true)
      await box(w, 'k2').setValue(false)
      await w.get('[data-testid="tree-pick-go"]').trigger('click')
      expect(w.emitted('export')).toEqual([[['k1']]])
    })

    it('does not take the never committed one even when its box fires', async () => {
      picking()
      const w = await mountTree()
      await pickButton(w).trigger('click')
      box(w, 'k9').element.dispatchEvent(new Event('change'))
      await box(w, 'k1').setValue(true)
      await w.get('[data-testid="tree-pick-go"]').trigger('click')
      expect(w.emitted('export')).toEqual([[['k1']]])
    })

    it('leaves the picking on cancel, handing over nothing and forgetting the ticks', async () => {
      picking()
      const w = await mountTree()
      await pickButton(w).trigger('click')
      await box(w, 'k1').setValue(true)
      await w.get('[data-testid="tree-pick-cancel"]').trigger('click')
      expect([has(w, 'tree-pick-bar'), w.emitted('export')]).toEqual([false, undefined])
      await pickButton(w).trigger('click')
      expect([(box(w, 'k1').element as HTMLInputElement).checked, w.get('[data-testid="tree-pick-go"]').attributes('disabled')]).toEqual([false, ''])
    })

    it('works read-only too', async () => {
      picking()
      const w = await mountTree({ readonly: true })
      await pickButton(w).trigger('click')
      await box(w, 'k2').setValue(true)
      await w.get('[data-testid="tree-pick-go"]').trigger('click')
      expect(w.emitted('export')).toEqual([[['k2']]])
    })
  })
})
