import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { i18n } from '../../i18n'
import type {
  BlueprintCommitDetail,
  BlueprintCommitRef,
  BlueprintHistoryEntry,
  BlueprintIssues,
  BlueprintList,
  Graph,
  PageBlueprintHistoryEntry,
  WorkspaceBody,
} from '../../api/gen/types.gen'
import { STATIC } from '../../mock/static'
import { placeholders } from '../../testing/i18n'
import { useWorkspaceStore } from '../workspace'
import HistoryPanel from './HistoryPanel.vue'

const api = vi.hoisted(() => ({
  listBlueprintCommits: vi.fn(),
  previewBlueprintGc: vi.fn(),
  runBlueprintGc: vi.fn(),
  restoreBlueprintCommit: vi.fn(),
  listBlueprints: vi.fn(),
  getBlueprintCommit: vi.fn(),
  getBlueprintOptions: vi.fn(),
  diffBlueprintCommit: vi.fn(),
}))
vi.mock('../../api/gen/sdk.gen', () => api)

const toast = vi.hoisted(() => ({ success: vi.fn(), info: vi.fn(), error: vi.fn(), warning: vi.fn() }))
const dialog = vi.hoisted(() => ({ warning: vi.fn(), error: vi.fn() }))
vi.mock('naive-ui', async (orig) => ({ ...(await orig<typeof import('naive-ui')>()), useMessage: () => toast, useDialog: () => dialog }))

const t = (key: string, named: Record<string, unknown> = {}) => i18n.global.t(key, named)

placeholders({
  'blueprintHistory.title': [],
  'blueprintHistory.desc': [],
  'blueprintHistory.loadFailed': [],
  'blueprintHistory.kind.restoreFrom': ['id'],
  'blueprintHistory.kind.restore': [],
  'blueprintHistory.kind.merge': [],
  'blueprintHistory.kind.mine': [],
  'blueprintHistory.kind.import': [],
  'blueprintHistory.restoreDirty': [],
  'blueprintHistory.restoreNotReady': [],
  'blueprintHistory.restoreTitle': ['id'],
  'blueprintHistory.restoreConfirm': ['id'],
  'blueprintHistory.restore': [],
  'blueprintHistory.restoreSame': [],
  'blueprintHistory.restoredGrantOff': ['id'],
  'blueprintHistory.restored': ['id'],
  'blueprintHistory.headMoved': [],
  'blueprintHistory.restoreInvalid': ['id'],
  'blueprintHistory.restoreGone': ['id'],
  'blueprintHistory.restoreFailed': [],
  'blueprintHistory.staleBase': ['base', 'head'],
  'blueprintHistory.empty': [],
  'blueprintHistory.head': [],
  'blueprintHistory.base': [],
  'blueprintHistory.noMessage': [],
  'blueprintHistory.mine': [],
  'blueprintHistory.hideDiff': [],
  'blueprintHistory.showDiff': [],
  'blueprintHistory.more': [],
  'blueprintHistory.gc.title': [],
  'blueprintHistory.gc.confirm': ['commits', 'versions'],
  'blueprintHistory.gc.run': [],
  'blueprintHistory.gc.failed': [],
  'blueprintHistory.gc.done': ['commits', 'versions'],
  'blueprintHistory.gc.nothing': [],
  'blueprintHistory.gc.preview': ['commits', 'versions'],
})

const Show = defineComponent({
  props: { show: Boolean },
  setup(props, { slots }) {
    return () => (props.show ? h('div', slots.default?.()) : null)
  },
})
const Pass = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
// 差异本身在 CommitDiff.test.ts 里测；这里只看面板把哪次提交交给它
const DiffStub = defineComponent({
  name: 'CommitDiff',
  props: { groupId: { type: Number, required: true }, commitId: { type: Number, required: true } },
  setup(props) {
    return () => h('div', { 'data-testid': 'diff-stub', 'data-group': String(props.groupId), 'data-commit': String(props.commitId) })
  },
})

// 用户 7 在群 12 的工作区（data-model §3 的键）
const HEAD_KEY = 'rg.ws.7.12'
const EMPTY: Graph = { schema: 4, nodes: [], edges: [] }
const SPAM: Graph = { schema: 4, nodes: [{ id: 'l1', kind: 'add_labels', name: '标记', ref: 'l1', pos: [0, 0], config: { labels: ['广告'] } }], edges: [] }
const SPAM_OLD: Graph = { schema: 4, nodes: [{ id: 'l1', kind: 'add_labels', name: '标记', ref: 'l1', pos: [0, 0], config: { labels: ['旧'] } }], edges: [] }

const ALICE = { telegram_id: 1001, display_name: 'Alice' }
const BOB = { telegram_id: 1002, display_name: '' }

function ref(id: number): BlueprintCommitRef {
  return { id, changed: ['spam'], committed_by: ALICE, created_at: '2026-12-30T10:00:00Z' }
}

function list(head: number): BlueprintList {
  return {
    head: ref(head),
    blueprint_count: 2,
    blueprint_limit: 20,
    blueprint_limit_custom: false,
    folder_limit: 20,
    folders: [{ key: 'f1', name: '过滤' }],
    bypasses: [],
    main_disabled: false,
    blueprints: [],
  }
}

function detail(id: number): BlueprintCommitDetail {
  return {
    commit: ref(id),
    folders: [{ key: 'f1', name: '过滤' }],
    blueprints: [
      { id: 1, key: 'main', name: '', folder: null, is_main: true, version: 1, graph: EMPTY },
      { id: 2, key: 'spam', name: 'ad-check', folder: 'f1', is_main: false, version: 1, graph: SPAM },
      { id: 3, key: 'hello', name: 'welcome', folder: null, is_main: false, version: 1, graph: EMPTY },
    ],
  }
}

function entry(id: number, over: Partial<BlueprintHistoryEntry> = {}): BlueprintHistoryEntry {
  return { id, kind: 'normal', message: `提交 ${String(id)}`, changed: ['spam'], committed_by: ALICE, created_at: '2026-12-30T10:00:00Z', restored_from: null, ...over }
}

const PAGE1: PageBlueprintHistoryEntry = {
  items: [
    entry(45),
    entry(44, { kind: 'merge', message: '合并', mine: entry(43, { kind: 'mine', message: '我的那次', committed_by: BOB, changed: ['main', 'hello'] }) }),
    entry(42, { kind: 'restore', restored_from: 40, message: '' }),
    entry(41, { kind: 'import', changed: ['main', 'spam', 'kgone01'] }),
  ],
  next_cursor: 'c41',
}
const PAGE2: PageBlueprintHistoryEntry = { items: [entry(40, { kind: 'restore' }), entry(39)], next_cursor: null }

function ok(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

function fail(status: number, reason: string | null, body: unknown = { status }) {
  const headers: Record<string, string> = reason ? { 'X-Madoumaki-Reason': reason } : {}
  return { data: undefined, error: body, response: new Response(null, { status, headers }) }
}

function noIssues(): BlueprintIssues {
  return { errors: [], warnings: [], node_events: {}, scope: {} }
}

let pinia: Pinia

// 服务器 head 是 45；浏览器里存着的基础是 44（没有改动），所以基础比 head 旧
async function workspace(opts: { base?: number } = {}) {
  api.listBlueprints.mockResolvedValue(ok(list(45)))
  localStorage.setItem(HEAD_KEY, JSON.stringify({ v: 1, base: opts.base ?? 44, folders: null, deleted: [], conflicts: [] }))
  const ws = useWorkspaceStore()
  await ws.load(12, 7)
  return ws
}

function globals() {
  return { plugins: [i18n, pinia], stubs: { NDrawer: Show, Drawer: Show, NDrawerContent: Pass, DrawerContent: Pass, CommitDiff: DiffStub } }
}

async function mountPanel(canManage = true) {
  const w = mount(HistoryPanel, {
    props: { groupId: 12, canManage, show: false, 'onUpdate:show': (v: boolean) => w.setProps({ show: v }) },
    global: globals(),
  })
  await w.setProps({ show: true })
  await flushPromises()
  return w
}

type Wrapper = Awaited<ReturnType<typeof mountPanel>>

const ids = (w: Wrapper) => w.findAll('.hp-item').map((li) => li.attributes('data-testid'))

async function restore(w: Wrapper, id: number) {
  await w.get(`[data-testid="history-${String(id)}-restore"]`).trigger('click')
  await flushPromises()
  const opts = dialog.warning.mock.calls.at(-1)![0] as { onPositiveClick: () => Promise<unknown> }
  await opts.onPositiveClick()
  await flushPromises()
}

enableAutoUnmount(afterEach)

describe('HistoryPanel', () => {
  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    localStorage.clear()
    i18n.global.locale.value = 'en'
    for (const fn of [...Object.values(api), ...Object.values(toast), dialog.warning, dialog.error]) fn.mockReset()
    dialog.warning.mockReturnValue({})
    dialog.error.mockReturnValue({})
    api.getBlueprintOptions.mockResolvedValue(ok(STATIC.blueprint_options))
    api.getBlueprintCommit.mockImplementation(({ path }: { path: { commit_id: number } }) => Promise.resolve(ok(detail(path.commit_id))))
    api.listBlueprintCommits.mockImplementation(({ query }: { query: { cursor?: string } }) => Promise.resolve(ok(query.cursor === 'c41' ? PAGE2 : PAGE1)))
    api.previewBlueprintGc.mockResolvedValue(ok({ commits: 3, versions: 5 }))
  })

  describe('the list', () => {
    it('loads the first page when opened, and nothing before', async () => {
      await workspace()
      const w = mount(HistoryPanel, {
        props: { groupId: 12, canManage: true, show: false },
        global: globals(),
      })
      await flushPromises()
      expect(api.listBlueprintCommits).not.toHaveBeenCalled()
      await w.setProps({ show: true })
      await flushPromises()
      expect(api.listBlueprintCommits).toHaveBeenCalledTimes(1)
      const first = api.listBlueprintCommits.mock.calls[0][0] as { path: unknown; query: Record<string, unknown> }
      expect(first.path).toEqual({ group_id: 12 })
      expect('cursor' in first.query).toBe(false)
      expect(ids(w)).toEqual(['history-45', 'history-44', 'history-42', 'history-41'])
    })

    // 页面第一次打开抽屉时才挂上面板，挂上时 show 已经是 true：上面那条先挂载再打开，抓不到这种
    it('loads the first page when mounted already open', async () => {
      await workspace()
      const w = mount(HistoryPanel, {
        props: { groupId: 12, canManage: true, show: true },
        global: globals(),
      })
      await flushPromises()
      expect(api.listBlueprintCommits.mock.calls).toEqual([[{ path: { group_id: 12 }, query: { limit: 20 } }]])
      expect(api.previewBlueprintGc).toHaveBeenCalledTimes(1)
      expect(ids(w)).toEqual(['history-45', 'history-44', 'history-42', 'history-41'])
      expect(w.find('[data-testid="history-empty"]').exists()).toBe(false)
    })

    // 服务器时钟比本机快几秒时，刚提交的那条不该显示成「…后」；早些的照常是「…前」
    it.each([
      ['en', /\bin\b/, '2 minutes ago'],
      ['zh-CN', /后/, '2分钟前'],
    ] as const)('puts no commit in the future when the server clock is a few seconds ahead (%s)', async (locale, future, earlier) => {
      i18n.global.locale.value = locale
      vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-12-30T09:59:55Z') })
      api.listBlueprintCommits.mockResolvedValue(ok({ items: [entry(45), entry(44, { created_at: '2026-12-30T09:57:55Z' })], next_cursor: null }))
      await workspace()
      const w = await mountPanel()
      const times = w.findAll('.hp-item time').map((e) => e.text())
      vi.useRealTimers()
      expect(times[0]).not.toMatch(future)
      expect(times[1]).toBe(earlier)
    })

    it('asks for the next page with the cursor of the last one and appends it, then offers no more', async () => {
      await workspace()
      const w = await mountPanel()
      await w.get('[data-testid="history-more"]').trigger('click')
      await flushPromises()
      expect(api.listBlueprintCommits).toHaveBeenCalledTimes(2)
      expect((api.listBlueprintCommits.mock.calls[1][0] as { query: { cursor?: string } }).query.cursor).toBe('c41')
      expect(ids(w)).toEqual(['history-45', 'history-44', 'history-42', 'history-41', 'history-40', 'history-39'])
      expect(w.find('[data-testid="history-more"]').exists()).toBe(false)
    })

    it('marks the head, and the base it is working on when that is older', async () => {
      await workspace()
      const w = await mountPanel()
      expect(w.get('[data-testid="history-45-head"]').text()).toBe(t('blueprintHistory.head'))
      expect(w.findAll('.hp-item [data-testid$="-head"]').map((b) => b.attributes('data-testid'))).toEqual(['history-45-head'])
      expect(w.get('[data-testid="history-44-base"]').text()).toBe(t('blueprintHistory.base'))
      expect(w.findAll('.hp-item [data-testid$="-base"]').map((b) => b.attributes('data-testid'))).toEqual(['history-44-base'])
      expect(w.get('[data-testid="history-stale-base"]').text()).toBe(t('blueprintHistory.staleBase', { base: 44, head: 45 }))
    })

    it('does not mark a base that is the head', async () => {
      await workspace({ base: 45 })
      const w = await mountPanel()
      expect(w.findAll('.hp-item [data-testid$="-base"]')).toEqual([])
      expect(w.find('[data-testid="history-stale-base"]').exists()).toBe(false)
    })

    it('says what kind each commit is, except a normal one', async () => {
      await workspace()
      const w = await mountPanel()
      await w.get('[data-testid="history-more"]').trigger('click')
      await flushPromises()
      expect(w.find('[data-testid="history-45-kind"]').exists()).toBe(false)
      expect(w.find('[data-testid="history-39-kind"]').exists()).toBe(false)
      expect(w.get('[data-testid="history-44-kind"]').text()).toBe(t('blueprintHistory.kind.merge'))
      expect(w.get('[data-testid="history-42-kind"]').text()).toBe(t('blueprintHistory.kind.restoreFrom', { id: 40 }))
      expect(w.get('[data-testid="history-41-kind"]').text()).toBe(t('blueprintHistory.kind.import'))
      expect(w.get('[data-testid="history-40-kind"]').text()).toBe(t('blueprintHistory.kind.restore'))
    })

    it('shows the message, or says there is none', async () => {
      await workspace()
      const w = await mountPanel()
      expect(w.get('[data-testid="history-45-message"]').text()).toBe('提交 45')
      expect(w.get('[data-testid="history-42-message"]').text()).toBe(t('blueprintHistory.noMessage'))
    })

    it('names the blueprints each commit changed, by the name in the workspace or by key', async () => {
      await workspace()
      const w = await mountPanel()
      expect(w.findAll('[data-testid="history-41-changed"] .hp-chip').map((c) => c.text())).toEqual([t('blueprintEditor.mainName'), 'ad-check', 'kgone01'])
    })

    it('says so when there is no commit yet', async () => {
      await workspace()
      api.listBlueprintCommits.mockResolvedValue(ok({ items: [], next_cursor: null }))
      const w = await mountPanel()
      expect(w.get('[data-testid="history-empty"]').text()).toBe(t('blueprintHistory.empty'))
      expect(w.find('[data-testid="history-more"]').exists()).toBe(false)
    })

    it.each([
      [500, 'blueprintHistory.loadFailed'],
      [503, 'common.unavailable'],
    ])('says loading failed on %i, without claiming the history is empty', async (status, key) => {
      await workspace()
      api.listBlueprintCommits.mockResolvedValue(fail(status, null))
      const w = await mountPanel()
      expect(w.get('[data-testid="history-error"]').text()).toBe(t(key))
      expect(w.find('[data-testid="history-empty"]').exists()).toBe(false)
    })
  })

  describe('a merge commit', () => {
    it('folds away the commit of mine it merged, and unfolds it on request', async () => {
      await workspace()
      const w = await mountPanel()
      const toggle = w.get('[data-testid="history-44-mine-toggle"]')
      expect(toggle.attributes('aria-expanded')).toBe('false')
      expect(w.find('[data-testid="history-44-mine"]').exists()).toBe(false)
      await toggle.trigger('click')
      expect(w.get('[data-testid="history-44-mine-toggle"]').attributes('aria-expanded')).toBe('true')
      const mine = w.get('[data-testid="history-44-mine"]')
      expect(mine.get('.hp-message').text()).toBe('#43 我的那次')
      expect(mine.get('.hp-who').text()).toBe('1002')
      expect(mine.findAll('.hp-chip').map((c) => c.text())).toEqual([t('blueprintEditor.mainName'), 'welcome'])
      await w.get('[data-testid="history-44-mine-toggle"]').trigger('click')
      expect(w.find('[data-testid="history-44-mine"]').exists()).toBe(false)
    })

    it('has nothing to unfold on a commit that merged nothing', async () => {
      await workspace()
      const w = await mountPanel()
      expect(w.findAll('[data-testid$="-mine-toggle"]').map((b) => b.attributes('data-testid'))).toEqual(['history-44-mine-toggle'])
    })
  })

  describe('the diff', () => {
    it('shows the diff of one commit at a time', async () => {
      await workspace()
      const w = await mountPanel()
      expect(w.findAll('[data-testid="diff-stub"]')).toEqual([])
      await w.get('[data-testid="history-41-diff-toggle"]').trigger('click')
      expect(w.findAll('[data-testid="diff-stub"]').map((d) => [d.attributes('data-group'), d.attributes('data-commit')])).toEqual([['12', '41']])
      expect(w.get('[data-testid="history-41"]').findAll('[data-testid="diff-stub"]')).toHaveLength(1)
      expect(w.get('[data-testid="history-41-diff-toggle"]').text()).toBe(t('blueprintHistory.hideDiff'))
      await w.get('[data-testid="history-44-diff-toggle"]').trigger('click')
      expect(w.findAll('[data-testid="diff-stub"]').map((d) => d.attributes('data-commit'))).toEqual(['44'])
      expect(w.get('[data-testid="history-41-diff-toggle"]').text()).toBe(t('blueprintHistory.showDiff'))
      await w.get('[data-testid="history-44-diff-toggle"]').trigger('click')
      expect(w.findAll('[data-testid="diff-stub"]')).toEqual([])
    })
  })

  describe('going back to a commit', () => {
    it('is offered on every commit but the head, only to managers', async () => {
      await workspace()
      const w = await mountPanel()
      expect(w.findAll('[data-testid$="-restore"]').map((b) => b.attributes('data-testid'))).toEqual(['history-44-restore', 'history-42-restore', 'history-41-restore'])
      w.unmount()
      const viewer = await mountPanel(false)
      expect(viewer.findAll('[data-testid$="-restore"]')).toEqual([])
    })

    it('asks first and sends the head the user saw, not the base the workspace started from', async () => {
      const ws = await workspace()
      expect([ws.base, ws.head?.id]).toEqual([44, 45])
      api.restoreBlueprintCommit.mockResolvedValue(ok({ commit: ref(46), issues: {}, turned_off: {} }, 201))
      const w = await mountPanel()
      await w.get('[data-testid="history-42-restore"]').trigger('click')
      await flushPromises()
      expect(dialog.warning).toHaveBeenCalledTimes(1)
      expect(api.restoreBlueprintCommit).not.toHaveBeenCalled()
      const opts = dialog.warning.mock.calls[0][0] as { title: string; content: string; onPositiveClick: () => Promise<unknown> }
      expect(opts.title).toBe(t('blueprintHistory.restoreTitle', { id: 42 }))
      expect(opts.content).toBe(t('blueprintHistory.restoreConfirm', { id: 42 }))
      await opts.onPositiveClick()
      await flushPromises()
      expect(api.restoreBlueprintCommit.mock.calls).toEqual([[{ path: { group_id: 12, commit_id: 42 }, body: { seen_head: 45 } }]])
    })

    it('moves the workspace onto the new commit on 201 and reloads the list', async () => {
      const ws = await workspace()
      api.restoreBlueprintCommit.mockResolvedValue(ok({ commit: ref(46), issues: {}, turned_off: {} }, 201))
      const w = await mountPanel()
      await restore(w, 42)
      expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 46 } })
      expect(ws.base).toBe(46)
      expect(ws.head?.id).toBe(46)
      expect(ws.dirty).toBe(false)
      expect(toast.success.mock.calls).toEqual([[t('blueprintHistory.restored', { id: 42 })]])
      expect(api.listBlueprintCommits).toHaveBeenCalledTimes(2)
      expect(w.find('[data-testid="history-error"]').exists()).toBe(false)
      expect(w.emitted('update:show')).toBeUndefined()
    })

    it('warns when going back turned off an enrichment the group is no longer granted', async () => {
      await workspace()
      const issues = { main: { ...noIssues(), warnings: [{ code: 'grant_off', location: 'nodes/message/config/enrich/images' }] } }
      api.restoreBlueprintCommit.mockResolvedValue(ok({ commit: ref(46), issues, turned_off: {} }, 201))
      const w = await mountPanel()
      await restore(w, 42)
      expect(toast.warning.mock.calls).toEqual([[t('blueprintHistory.restoredGrantOff', { id: 42 })]])
      expect(toast.success).not.toHaveBeenCalled()
    })

    it('says nothing changed on 200 and aligns the workspace to the server head', async () => {
      const ws = await workspace()
      api.restoreBlueprintCommit.mockResolvedValue(ok({ issues: {}, turned_off: {} }, 200))
      api.listBlueprints.mockResolvedValue(ok(list(45)))
      const w = await mountPanel()
      await restore(w, 41)
      expect(ws.base).toBe(45)
      expect(toast.info.mock.calls).toEqual([[t('blueprintHistory.restoreSame')]])
      expect(toast.success).not.toHaveBeenCalled()
      expect(api.listBlueprintCommits).toHaveBeenCalledTimes(2)
    })

    it('catches up with the new head on 409 head_moved and reloads the list, without claiming success', async () => {
      const ws = await workspace()
      api.restoreBlueprintCommit.mockResolvedValue(fail(409, 'head_moved'))
      api.listBlueprints.mockResolvedValue(ok(list(47)))
      const w = await mountPanel()
      await restore(w, 42)
      expect(ws.base).toBe(47)
      expect(ws.head?.id).toBe(47)
      expect(toast.success).not.toHaveBeenCalled()
      expect(toast.info).not.toHaveBeenCalled()
      expect(api.listBlueprintCommits).toHaveBeenCalledTimes(2)
      expect(w.emitted('update:show')).toBeUndefined()
    })

    // 疑似缺陷：restore() 先设好提示，再 await load()；load() 一开头把 error 清空，提示没等用户看到就没了（404 同样）
    it('says someone committed meanwhile on 409 head_moved', async () => {
      await workspace()
      api.restoreBlueprintCommit.mockResolvedValue(fail(409, 'head_moved'))
      api.listBlueprints.mockResolvedValue(ok(list(47)))
      const w = await mountPanel()
      await restore(w, 42)
      expect(w.get('[data-testid="history-error"]').text()).toBe(t('blueprintHistory.headMoved'))
    })

    it('puts the old state into the workspace on 422 graph_invalid, closes and hands the issues on', async () => {
      const ws = await workspace()
      const issues = { spam: { ...noIssues(), errors: [{ code: 'ref_unknown', location: 'nodes/l1/inputs/x', param: 'evt.x' }] } }
      const old: WorkspaceBody = { base: 45, blueprints: { spam: { name: 'ad-check', folder: 'f1', graph: SPAM_OLD } }, deleted: ['hello'], folders: { f1: '过滤' } }
      api.restoreBlueprintCommit.mockResolvedValue(fail(422, 'graph_invalid', { status: 422, issues, workspace: old }))
      const w = await mountPanel()
      await restore(w, 41)
      expect(ws.base).toBe(45)
      expect(ws.blueprints).toEqual({ spam: { name: 'ad-check', folder: 'f1', graph: SPAM_OLD } })
      expect(ws.deleted).toEqual(['hello'])
      expect(ws.changedKeys).toEqual(['spam', 'hello'])
      expect(JSON.parse(localStorage.getItem(`${HEAD_KEY}.spam`)!)).toEqual({ name: 'ad-check', folder: 'f1', graph: SPAM_OLD })
      expect(w.emitted('invalid')).toEqual([[issues]])
      expect(w.emitted('update:show')).toEqual([[false]])
      expect(toast.warning.mock.calls).toEqual([[t('blueprintHistory.restoreInvalid', { id: 41 })]])
      expect(toast.success).not.toHaveBeenCalled()
    })

    it('reloads the list on 404 and leaves the workspace alone', async () => {
      const ws = await workspace()
      api.restoreBlueprintCommit.mockResolvedValue(fail(404, null))
      const w = await mountPanel()
      await restore(w, 41)
      expect(api.listBlueprintCommits).toHaveBeenCalledTimes(2)
      expect([ws.base, ws.dirty]).toEqual([44, false])
      expect(toast.success).not.toHaveBeenCalled()
    })

    it('says the commit is gone on 404', async () => {
      await workspace()
      api.restoreBlueprintCommit.mockResolvedValue(fail(404, null))
      const w = await mountPanel()
      await restore(w, 41)
      expect(w.get('[data-testid="history-error"]').text()).toBe(t('blueprintHistory.restoreGone', { id: 41 }))
    })

    it.each([
      ['409 conflict', () => fail(409, 'conflict'), 'blueprintHistory.restoreFailed'],
      ['422 without the old state', () => fail(422, 'graph_invalid', { status: 422, issues: {} }), 'blueprintHistory.restoreFailed'],
      ['503', () => fail(503, null), 'common.unavailable'],
      ['500', () => fail(500, null), 'blueprintHistory.restoreFailed'],
    ])('says it failed on %s and leaves the workspace alone', async (_, answer, key) => {
      const ws = await workspace()
      api.restoreBlueprintCommit.mockResolvedValue(answer())
      const w = await mountPanel()
      await restore(w, 41)
      expect(w.get('[data-testid="history-error"]').text()).toBe(t(key))
      expect([ws.base, ws.dirty]).toEqual([44, false])
      expect(w.emitted('invalid')).toBeUndefined()
      expect(toast.success).not.toHaveBeenCalled()
    })

    it('says it failed when the request itself throws, and can be tried again', async () => {
      await workspace()
      api.restoreBlueprintCommit.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce(ok({ commit: ref(46), issues: {}, turned_off: {} }, 201))
      const w = await mountPanel()
      await restore(w, 41)
      expect(w.get('[data-testid="history-error"]').text()).toBe(t('blueprintHistory.restoreFailed'))
      expect(w.get('[data-testid="history-41-restore"]').attributes('disabled')).toBeUndefined()
      await restore(w, 41)
      expect(api.restoreBlueprintCommit).toHaveBeenCalledTimes(2)
      expect(w.find('[data-testid="history-error"]').exists()).toBe(false)
    })

    it('cannot be used while there are uncommitted changes', async () => {
      const ws = await workspace()
      const w = await mountPanel()
      ws.setBlueprint('spam', { name: '改了' })
      await flushPromises()
      const button = w.get('[data-testid="history-42-restore"]')
      expect(button.attributes('disabled')).toBeDefined()
      expect(button.attributes('title')).toBe(t('blueprintHistory.restoreDirty'))
      await button.trigger('click')
      await flushPromises()
      expect(dialog.warning).not.toHaveBeenCalled()
      expect(api.restoreBlueprintCommit).not.toHaveBeenCalled()
    })

    it('cannot be used while the workspace is not ready', async () => {
      const ws = await workspace()
      ws.markBaseGone()
      const w = await mountPanel()
      const button = w.get('[data-testid="history-42-restore"]')
      expect(button.attributes('disabled')).toBeDefined()
      expect(button.attributes('title')).toBe(t('blueprintHistory.restoreNotReady'))
      await button.trigger('click')
      expect(dialog.warning).not.toHaveBeenCalled()
    })
  })

  describe('cleaning up old commits', () => {
    it('previews how many commits and versions would go', async () => {
      await workspace()
      const w = await mountPanel()
      expect(api.previewBlueprintGc).toHaveBeenCalledWith({ path: { group_id: 12 } })
      expect(w.get('[data-testid="history-gc"] p').text()).toBe(t('blueprintHistory.gc.preview', { commits: 3, versions: 5 }))
      expect(w.get('[data-testid="history-gc-run"]').attributes('disabled')).toBeUndefined()
    })

    it.each([
      ['commits only', { commits: 2, versions: 0 }],
      ['versions only', { commits: 0, versions: 4 }],
    ])('can clean up when there are %s', async (_, preview) => {
      await workspace()
      api.previewBlueprintGc.mockResolvedValue(ok(preview))
      const w = await mountPanel()
      expect(w.get('[data-testid="history-gc-run"]').attributes('disabled')).toBeUndefined()
    })

    it('says there is nothing to clean up and offers no run', async () => {
      await workspace()
      api.previewBlueprintGc.mockResolvedValue(ok({ commits: 0, versions: 0 }))
      const w = await mountPanel()
      expect(w.get('[data-testid="history-gc"] p').text()).toBe(t('blueprintHistory.gc.nothing'))
      expect(w.get('[data-testid="history-gc-run"]').attributes('disabled')).toBeDefined()
      await w.get('[data-testid="history-gc-run"]').trigger('click')
      expect(dialog.error).not.toHaveBeenCalled()
    })

    it('runs after a confirmation, says how much went and refreshes the list and the preview', async () => {
      await workspace()
      api.runBlueprintGc.mockResolvedValue(ok({ commits: 3, versions: 4 }))
      const w = await mountPanel()
      await w.get('[data-testid="history-gc-run"]').trigger('click')
      expect(api.runBlueprintGc).not.toHaveBeenCalled()
      const opts = dialog.error.mock.calls[0][0] as { content: string; onPositiveClick: () => Promise<unknown> }
      expect(opts.content).toBe(t('blueprintHistory.gc.confirm', { commits: 3, versions: 5 }))
      api.previewBlueprintGc.mockResolvedValue(ok({ commits: 0, versions: 0 }))
      await opts.onPositiveClick()
      await flushPromises()
      expect(api.runBlueprintGc).toHaveBeenCalledWith({ path: { group_id: 12 } })
      expect(toast.success.mock.calls).toEqual([[t('blueprintHistory.gc.done', { commits: 3, versions: 4 })]])
      expect(api.listBlueprintCommits).toHaveBeenCalledTimes(2)
      expect(api.previewBlueprintGc).toHaveBeenCalledTimes(2)
      expect(w.get('[data-testid="history-gc"] p').text()).toBe(t('blueprintHistory.gc.nothing'))
    })

    it('is not there for a user who cannot manage blueprints, and is not even previewed', async () => {
      await workspace()
      const w = await mountPanel(false)
      expect(w.find('[data-testid="history-gc"]').exists()).toBe(false)
      expect(w.find('[data-testid="history-gc-run"]').exists()).toBe(false)
      expect(api.previewBlueprintGc).not.toHaveBeenCalled()
    })
  })
})
