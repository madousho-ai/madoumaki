import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import type { BlueprintCommitRef, BlueprintEditor, Graph } from '../api/gen/types.gen'
import { i18n } from '../i18n'
import { placeholders } from '../testing/i18n'
import PresenceBar from './PresenceBar.vue'
import { usePresenceStore } from './presence'
import { useWorkspaceStore } from './workspace'

const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))
const sep = () => t('blueprintTerms.listSep')

const ME = 7
const GRAPH: Graph = { schema: 4, nodes: [], edges: [] }

function editor(id: number, name: string | null, tab: string, open: string | null, dirty: string[]): BlueprintEditor {
  return { user: { telegram_id: id, display_name: name }, tab, open, dirty, at: '2026-12-31T10:00:00Z' }
}

function commit(id: number, by: number, changed: string[] | null, name: string | null = 'Bob'): BlueprintCommitRef {
  return { id, changed, committed_by: { telegram_id: by, display_name: name }, created_at: '2026-12-31T10:00:00Z' }
}

// 载入时 head 是 41、基础 41；我改了 Ad check（k1）
function workspace() {
  const ws = useWorkspaceStore()
  ws.groupId = 12
  ws.userId = ME
  ws.status = 'ready'
  ws.head = commit(41, 2, ['main'])
  ws.base = 41
  ws.committed = {
    main: { name: '主蓝图', folder: null, graph: GRAPH },
    k1: { name: 'Ad check', folder: null, graph: GRAPH },
    k2: { name: 'Welcome', folder: null, graph: GRAPH },
  }
  ws.blueprints = { k1: { name: 'Ad check v2', folder: null, graph: GRAPH } }
  return ws
}

function presence(editors: BlueprintEditor[] = [], head?: BlueprintCommitRef) {
  const p = usePresenceStore()
  p.enter(12, ME)
  p.received(12, head ? { editors, head } : { editors }, 1000)
  return p
}

function mountBar() {
  return mount(PresenceBar, { global: { plugins: [i18n] } })
}

type Wrapper = ReturnType<typeof mountBar>
const has = (w: Wrapper, testid: string) => w.find(`[data-testid="${testid}"]`).exists()
const lineIds = (w: Wrapper) => w.findAll('[data-testid^="presence-editor-"]').map((e) => e.attributes('data-testid'))

enableAutoUnmount(afterEach)

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  i18n.global.locale.value = 'en'
  placeholders({
    'presence.editing': ['name', 'list'],
    'presence.editingSelf': ['list'],
    'presence.uncommitted': ['name'],
    'presence.newSub': [],
    'presence.committed': ['name', 'list'],
  })
})

describe('PresenceBar: who is editing', () => {
  it('shows one line per person, others first by name and my other tab last, naming each blueprint', async () => {
    workspace()
    presence([
      editor(2, 'Bob', 'tb1', 'main', ['main', 'k1']),
      editor(ME, 'Aaron', 'tme', 'k2', []),
      editor(1, 'Alice', 'ta1', 'kfresh1', ['kfresh1']),
      editor(3, 'Carol', 'tc1', 'k2', []),
      editor(2, 'Bob', 'tb2', 'k2', []),
    ])
    const w = mountBar()
    await flushPromises()
    expect(has(w, 'presence-bar')).toBe(true)
    expect(lineIds(w)).toEqual(['presence-editor-1', 'presence-editor-2', 'presence-editor-3', 'presence-editor-7'])
    const text = (id: number) => w.get(`[data-testid="presence-editor-${String(id)}"] .pb-text`).text()
    // 本地没有的键（别人新建、还没提交的子蓝图）叫「新的子蓝图」
    expect(text(1)).toBe(t('presence.editing', { name: 'Alice', list: t('presence.uncommitted', { name: t('presence.newSub') }) }))
    // 名字取我这边看到的（k1 我改过名）；同一个人的两个标签页并成一行
    expect(text(2)).toBe(
      t('presence.editing', {
        name: 'Bob',
        list: [t('presence.uncommitted', { name: t('blueprintEditor.mainName') }), t('presence.uncommitted', { name: 'Ad check v2' }), 'Welcome'].join(sep()),
      }),
    )
    expect(text(3)).toBe(t('presence.editing', { name: 'Carol', list: 'Welcome' }))
    expect(text(ME)).toBe(t('presence.editingSelf', { list: 'Welcome' }))
  })

  it('says it in Chinese', async () => {
    i18n.global.locale.value = 'zh-CN'
    workspace()
    presence([editor(2, '张三', 'tb1', 'k1', ['k1', 'main'])])
    const w = mountBar()
    await flushPromises()
    expect(w.get('[data-testid="presence-editor-2"] .pb-text').text()).toBe(
      t('presence.editing', { name: '张三', list: [t('presence.uncommitted', { name: 'Ad check v2' }), t('presence.uncommitted', { name: t('blueprintEditor.mainName') })].join(sep()) }),
    )
  })

  it('is not there when nobody else is editing', async () => {
    workspace()
    presence([editor(3, 'Carol', 'tc1', null, [])])
    const w = mountBar()
    await flushPromises()
    expect(has(w, 'presence-bar')).toBe(false)
  })

  it('goes away once the list is more than 60 s old', async () => {
    workspace()
    const p = presence([editor(2, 'Bob', 'tb1', 'k2', [])])
    const w = mountBar()
    await flushPromises()
    p.tick(61_000)
    await flushPromises()
    expect(lineIds(w)).toEqual(['presence-editor-2'])
    p.tick(61_001)
    await flushPromises()
    expect(has(w, 'presence-bar')).toBe(false)
  })
})

describe('PresenceBar: someone just committed', () => {
  it('says who committed which of the blueprints I am also changing, and offers the history', async () => {
    const ws = workspace()
    ws.deleted = ['k2']
    presence([], commit(42, 2, ['main', 'k1', 'k2']))
    const w = mountBar()
    await flushPromises()
    expect(has(w, 'presence-bar')).toBe(true)
    expect(w.get('[data-testid="presence-committed"]').text()).toBe(t('presence.committed', { name: 'Bob', list: ['Ad check v2', 'Welcome'].join(sep()) }) + t('workspaceBar.history'))
    await w.get('[data-testid="presence-committed-history"]').trigger('click')
    expect(w.emitted('history')).toEqual([[]])
  })

  it('names a committer without a name by id', async () => {
    workspace()
    presence([], commit(42, 2, ['k1'], null))
    const w = mountBar()
    await flushPromises()
    expect(w.get('[data-testid="presence-committed"] span').text()).toBe(t('presence.committed', { name: '2', list: 'Ad check v2' }))
  })

  it.each([
    ['the commit is the one loaded', () => commit(41, 2, ['k1']), {}],
    // 工作区建在更早的 39 上，载入时 head 已经是 41：41 不算「刚」提交
    ['the commit is the one loaded on an older base', () => commit(41, 2, ['k1']), { base: 39 }],
    ['the commit is older than the one loaded', () => commit(40, 2, ['k1']), {}],
    ['the commit is the base of my workspace', () => commit(42, 2, ['k1']), { base: 42 }],
    ['I made the commit', () => commit(42, ME, ['k1']), {}],
    ['it changed none of the blueprints I am changing', () => commit(42, 2, ['main', 'k2']), {}],
    ['it says nothing about what it changed', () => commit(42, 2, null), {}],
  ])('says nothing when %s', async (_, head, over: { base?: number }) => {
    const ws = workspace()
    if (over.base !== undefined) ws.base = over.base
    presence([], head())
    const w = mountBar()
    await flushPromises()
    expect(has(w, 'presence-committed')).toBe(false)
    expect(has(w, 'presence-bar')).toBe(false)
  })

  it('stays closed for the commit closed, also when an older one comes late, and comes back for a newer one', async () => {
    workspace()
    const p = presence([], commit(43, 2, ['k1']))
    const w = mountBar()
    await flushPromises()
    await w.get('[data-testid="presence-committed-close"]').trigger('click')
    expect(has(w, 'presence-committed')).toBe(false)
    p.seeHead(commit(43, 2, ['k1']))
    p.received(12, { editors: [], head: commit(43, 2, ['k1']) }, 2000)
    await flushPromises()
    expect(has(w, 'presence-committed')).toBe(false)
    p.seeHead(commit(42, 3, ['k1'], 'Carol'))
    await flushPromises()
    expect(has(w, 'presence-committed')).toBe(false)
    p.seeHead(commit(44, 3, ['k1'], 'Carol'))
    await flushPromises()
    expect(w.get('[data-testid="presence-committed"] span').text()).toBe(t('presence.committed', { name: 'Carol', list: 'Ad check v2' }))
  })

  it('takes the head from a check answer too', async () => {
    workspace()
    const p = presence()
    const w = mountBar()
    await flushPromises()
    expect(has(w, 'presence-committed')).toBe(false)
    p.seeHead(commit(42, 2, ['k1']))
    await flushPromises()
    expect(has(w, 'presence-committed')).toBe(true)
  })
})
