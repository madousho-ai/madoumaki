import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { i18n } from '../../i18n'
import type { BlueprintCommitDetail, BlueprintCommitRef, BlueprintList, Graph } from '../../api/gen/types.gen'
import { STATIC } from '../../mock/static'
import { placeholders } from '../../testing/i18n'
import { useWorkspaceStore } from '../workspace'
import WorkspaceBar from './WorkspaceBar.vue'

const api = vi.hoisted(() => ({ listBlueprints: vi.fn(), getBlueprintCommit: vi.fn(), getBlueprintOptions: vi.fn() }))
vi.mock('../../api/gen/sdk.gen', () => api)
const download = vi.hoisted(() => ({ saveJson: vi.fn() }))
vi.mock('../download', async (orig) => ({ ...(await orig<typeof import('../download')>()), saveJson: download.saveJson }))

const t = (key: string, named: Record<string, unknown> = {}) => i18n.global.t(key, named)

placeholders({
  'workspaceBar.uncommitted': ['n'],
  'workspaceBar.foldersOnly': [],
  'workspaceBar.staleBase': ['base', 'head'],
  'workspaceBar.clean': ['id', 'name'],
  'workspaceBar.never': [],
  'workspaceBar.discardConfirm': ['n'],
  'workspaceBar.discardTitle': [],
  'workspaceBar.discard': [],
  'workspaceBar.history': [],
  'workspaceBar.persistFailed': [],
  'workspaceBar.download': [],
  'workspaceBar.overwritten': ['names', 'n'],
})

// 用户 7 在群 12 的工作区（data-model §3 的键）
const HEAD_KEY = 'rg.ws.7.12'
const EMPTY: Graph = { schema: 4, nodes: [], edges: [] }
const SPAM: Graph = { schema: 4, nodes: [{ id: 'l1', kind: 'add_labels', name: '标记', ref: 'l1', pos: [0, 0], config: { labels: ['广告'] } }], edges: [] }
const SPAM_EDITED: Graph = { schema: 4, nodes: [{ id: 'l1', kind: 'add_labels', name: '标记', ref: 'l1', pos: [0, 0], config: { labels: ['广告', '引流'] } }], edges: [] }

function ref(id: number, name: string | null = 'Alice'): BlueprintCommitRef {
  return { id, changed: ['spam'], committed_by: { telegram_id: 1001, display_name: name }, created_at: '2026-12-30T10:00:00Z' }
}

function list(head: BlueprintCommitRef | null): BlueprintList {
  return {
    ...(head ? { head } : {}),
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

function ok(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

let pinia: Pinia

function stored(): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (let i = 0; i < localStorage.length; i++) {
    const k = localStorage.key(i)!
    out[k] = JSON.parse(localStorage.getItem(k)!) as unknown
  }
  return out
}

// 浏览器里存着：从提交 42 开始，改了 spam、删了 hello、主蓝图改了名字——三张未提交
async function workspace(opts: { changes?: boolean; head?: BlueprintCommitRef | null } = {}) {
  api.listBlueprints.mockResolvedValue(ok(list(opts.head === undefined ? ref(42) : opts.head)))
  if (opts.changes !== false) {
    localStorage.setItem(HEAD_KEY, JSON.stringify({ v: 1, base: 42, folders: null, deleted: ['hello'], conflicts: [] }))
    localStorage.setItem(`${HEAD_KEY}.spam`, JSON.stringify({ name: 'ad-check', folder: 'f1', graph: SPAM_EDITED }))
  }
  const ws = useWorkspaceStore()
  await ws.load(12, 7)
  if (opts.changes !== false) ws.setBlueprint('main', { name: '主' })
  return ws
}

function mountBar(canManage = true) {
  return mount(WorkspaceBar, { props: { canManage }, global: { plugins: [i18n, pinia] } })
}

type Wrapper = ReturnType<typeof mountBar>

const discardButton = (w: Wrapper) => w.get('[data-testid="workspace-discard"]')

enableAutoUnmount(afterEach)

describe('WorkspaceBar', () => {
  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    localStorage.clear()
    i18n.global.locale.value = 'en'
    for (const fn of [...Object.values(api), download.saveJson]) fn.mockReset()
    api.getBlueprintOptions.mockResolvedValue(ok(STATIC.blueprint_options))
    api.getBlueprintCommit.mockImplementation(({ path }: { path: { commit_id: number } }) => Promise.resolve(ok(detail(path.commit_id))))
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  describe('what it says', () => {
    it('counts the uncommitted blueprints, deleted ones included', async () => {
      await workspace()
      const w = mountBar()
      expect(w.get('[data-testid="workspace-pending"] strong').text()).toBe(t('workspaceBar.uncommitted', { n: 3 }))
      expect(w.find('[data-testid="workspace-stale"]').exists()).toBe(false)
      expect(w.find('[data-testid="workspace-clean"]').exists()).toBe(false)
      expect(w.find('[data-testid="workspace-never"]').exists()).toBe(false)
    })

    it('follows the count as blueprints are changed back', async () => {
      const ws = await workspace()
      const w = mountBar()
      ws.discard('hello')
      await flushPromises()
      expect(w.get('[data-testid="workspace-pending"] strong').text()).toBe(t('workspaceBar.uncommitted', { n: 2 }))
    })

    it('says only the folder tree changed when no blueprint did', async () => {
      const ws = await workspace({ changes: false })
      ws.setFolders({ f1: '过滤', f2: '欢迎' })
      const w = mountBar()
      expect(w.get('[data-testid="workspace-pending"] strong').text()).toBe(t('workspaceBar.foldersOnly'))
    })

    it('says the changes started from an older commit than the head', async () => {
      await workspace({ head: ref(50) })
      const w = mountBar()
      expect(w.get('[data-testid="workspace-stale"]').text()).toBe(t('workspaceBar.staleBase', { base: 42, head: 50 }))
    })

    it('names the head commit and who made it when nothing is uncommitted', async () => {
      await workspace({ changes: false })
      const w = mountBar()
      const clean = w.get('[data-testid="workspace-clean"]')
      expect(clean.text().startsWith(t('workspaceBar.clean', { id: 42, name: 'Alice' }))).toBe(true)
      expect(clean.get('time').attributes('datetime')).toBe('2026-12-30T10:00:00Z')
      expect(w.find('[data-testid="workspace-pending"]').exists()).toBe(false)
      expect(w.find('[data-testid="workspace-discard"]').exists()).toBe(false)
    })

    it('names the committer by Telegram ID when there is no display name', async () => {
      await workspace({ changes: false, head: ref(42, '') })
      const w = mountBar()
      expect(w.get('[data-testid="workspace-clean"]').text().startsWith(t('workspaceBar.clean', { id: 42, name: '1001' }))).toBe(true)
    })

    it('says the group never committed', async () => {
      await workspace({ changes: false, head: null })
      const w = mountBar()
      expect(w.get('[data-testid="workspace-never"]').text()).toBe(t('workspaceBar.never'))
      expect(w.find('[data-testid="workspace-clean"]').exists()).toBe(false)
    })

    it('is not there while the workspace loads or failed to load', async () => {
      const ws = useWorkspaceStore()
      const w = mountBar()
      expect(w.find('[data-testid="workspace-bar"]').exists()).toBe(false)
      ws.status = 'error'
      await flushPromises()
      expect(w.find('[data-testid="workspace-bar"]').exists()).toBe(false)
    })

    it('stays up without the uncommitted count or the discard once the base commit is gone', async () => {
      const ws = await workspace()
      ws.markBaseGone()
      const w = mountBar()
      expect(w.find('[data-testid="workspace-bar"]').exists()).toBe(true)
      expect(w.find('[data-testid="workspace-pending"]').exists()).toBe(false)
      expect(w.find('[data-testid="workspace-discard"]').exists()).toBe(false)
      expect(w.find('[data-testid="open-history"]').exists()).toBe(true)
    })
  })

  describe('discard all', () => {
    it('only arms on the first click and leaves the changes and the browser alone', async () => {
      const ws = await workspace()
      const before = stored()
      const w = mountBar()
      expect(discardButton(w).text()).toBe(t('workspaceBar.discard'))
      await discardButton(w).trigger('click')
      expect(discardButton(w).text()).toBe(t('workspaceBar.discardTitle'))
      expect(discardButton(w).classes()).toContain('rg-danger')
      expect(ws.changedKeys).toEqual(['spam', 'main', 'hello'])
      expect(stored()).toEqual(before)
    })

    it('drops every change and clears the browser on the second click', async () => {
      const ws = await workspace()
      expect(Object.keys(stored()).sort()).toEqual([HEAD_KEY, `${HEAD_KEY}.main`, `${HEAD_KEY}.spam`])
      const w = mountBar()
      await discardButton(w).trigger('click')
      await discardButton(w).trigger('click')
      expect(ws.dirty).toBe(false)
      expect(ws.changedKeys).toEqual([])
      expect(ws.view.spam.graph).toEqual(SPAM)
      expect(Object.keys(ws.view).sort()).toEqual(['hello', 'main', 'spam'])
      expect(stored()).toEqual({})
      expect(w.find('[data-testid="workspace-pending"]').exists()).toBe(false)
      expect(w.find('[data-testid="workspace-discard"]').exists()).toBe(false)
      expect(w.find('[data-testid="workspace-clean"]').exists()).toBe(true)
    })

    it('goes back to the first step after 4 seconds without a second click', async () => {
      const ws = await workspace()
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
      const w = mountBar()
      await discardButton(w).trigger('click')
      await vi.advanceTimersByTimeAsync(3999)
      expect(discardButton(w).text()).toBe(t('workspaceBar.discardTitle'))
      await vi.advanceTimersByTimeAsync(1)
      expect(discardButton(w).text()).toBe(t('workspaceBar.discard'))
      await discardButton(w).trigger('click')
      expect(ws.changedKeys).toEqual(['spam', 'main', 'hello'])
      expect(discardButton(w).text()).toBe(t('workspaceBar.discardTitle'))
    })

    it('goes back to the first step when the button loses focus', async () => {
      const ws = await workspace()
      const w = mountBar()
      await discardButton(w).trigger('click')
      await discardButton(w).trigger('blur')
      expect(discardButton(w).text()).toBe(t('workspaceBar.discard'))
      await discardButton(w).trigger('click')
      expect(ws.changedKeys).toEqual(['spam', 'main', 'hello'])
    })

    it('is not offered to a user who cannot manage blueprints', async () => {
      await workspace()
      const w = mountBar(false)
      expect(w.find('[data-testid="workspace-pending"]').exists()).toBe(true)
      expect(w.find('[data-testid="workspace-discard"]').exists()).toBe(false)
    })
  })

  describe('when the browser cannot keep the changes', () => {
    function storageFull() {
      vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
        throw new DOMException('full', 'QuotaExceededError')
      })
    }

    it('says so and hands the whole workspace to the download', async () => {
      const ws = await workspace({ changes: false })
      storageFull()
      ws.setBlueprint('spam', { graph: SPAM_EDITED })
      ws.remove('hello')
      const w = mountBar()
      expect(w.get('[data-testid="workspace-persist-failed"]').text()).toContain(t('workspaceBar.persistFailed'))
      await w.get('[data-testid="workspace-download"]').trigger('click')
      expect(download.saveJson).toHaveBeenCalledTimes(1)
      expect(download.saveJson.mock.calls[0][1]).toEqual({ base: 42, blueprints: { spam: { name: 'ad-check', folder: 'f1', graph: SPAM_EDITED } }, deleted: ['hello'], folders: { f1: '过滤' } })
    })

    it('does not warn once nothing is left uncommitted', async () => {
      const ws = await workspace({ changes: false })
      storageFull()
      ws.setBlueprint('spam', { graph: SPAM_EDITED })
      const w = mountBar()
      expect(w.find('[data-testid="workspace-persist-failed"]').exists()).toBe(true)
      ws.discard('spam')
      await flushPromises()
      expect(w.find('[data-testid="workspace-persist-failed"]').exists()).toBe(false)
    })

    it('does not warn while the browser keeps the changes', async () => {
      await workspace()
      const w = mountBar()
      expect(w.find('[data-testid="workspace-persist-failed"]').exists()).toBe(false)
    })
  })

  describe('overwritten by another tab', () => {
    it('names the blueprints another tab overwrote and goes away when closed', async () => {
      const ws = await workspace({ changes: false })
      ws.overwritten = ['spam', 'main', 'kgone01']
      const w = mountBar()
      expect(w.get('[data-testid="workspace-overwritten"]').text()).toBe(
        t('workspaceBar.overwritten', { names: ['ad-check', t('blueprintEditor.mainName'), 'kgone01'].join(t('blueprintTerms.listSep')), n: 3 }),
      )
      await w.get('[data-testid="workspace-overwritten-close"]').trigger('click')
      expect(ws.overwritten).toEqual([])
      expect(w.find('[data-testid="workspace-overwritten"]').exists()).toBe(false)
    })

    it('says nothing when no change was overwritten', async () => {
      await workspace()
      const w = mountBar()
      expect(w.find('[data-testid="workspace-overwritten"]').exists()).toBe(false)
    })
  })

  it('asks for the history', async () => {
    await workspace({ changes: false })
    const w = mountBar(false)
    await w.get('[data-testid="open-history"]').trigger('click')
    expect(w.emitted('history')).toEqual([[]])
  })
  // 刚提交完的 head 是「现在」：栏里的时钟最多一分钟才走一次，服务器时钟也可能比本机快几秒，都不该显示成「…后」
  describe('how long ago the head was committed', () => {
    const at = (iso: string) => ({ ...ref(43), created_at: iso })
    const time = (w: Wrapper) => w.get('[data-testid="workspace-clean"] time').text()

    it('says a commit two minutes ago is two minutes ago', async () => {
      vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-12-30T10:02:00Z') })
      await workspace({ changes: false })
      const w = mountBar()
      expect(time(w)).toBe('2 minutes ago')
      i18n.global.locale.value = 'zh-CN'
      await flushPromises()
      expect(time(w)).toBe('2分钟前')
    })

    it.each([
      ['en', /\bin\b/],
      ['zh-CN', /后/],
    ] as const)('does not put a commit made after the bar opened in the future (%s)', async (locale, future) => {
      i18n.global.locale.value = locale
      vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-12-30T10:00:00Z') })
      const ws = await workspace({ changes: false })
      const w = mountBar()
      vi.setSystemTime(Date.parse('2026-12-30T10:00:04Z'))
      ws.head = at('2026-12-30T10:00:04Z')
      ws.list = { ...ws.list!, head: ws.head }
      ws.base = 43
      await flushPromises()
      expect(time(w)).not.toMatch(future)
    })

    it.each([
      ['en', /\bin\b/],
      ['zh-CN', /后/],
    ] as const)('does not put a commit a few seconds ahead by the server clock in the future (%s)', async (locale, future) => {
      i18n.global.locale.value = locale
      vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-12-30T09:59:55Z') })
      await workspace({ changes: false })
      const w = mountBar()
      expect(time(w)).not.toMatch(future)
    })
  })
})
