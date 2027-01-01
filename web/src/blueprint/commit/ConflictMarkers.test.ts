import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import type { BlueprintIssues, Graph, MergeConflictItem, MergeHead, MergeRenamed } from '../../api/gen/types.gen'
import { i18n } from '../../i18n'
import { conflictPlaceholders } from '../../testing/conflict'
import { useWorkspaceStore, type WorkspaceBlueprint } from '../workspace'
import ConflictMarkers from './ConflictMarkers.vue'

const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))
const sep = () => t('blueprintTerms.listSep')
const main = () => t('blueprintEditor.mainName')
const norm = (s: string) => s.replace(/\s+/g, ' ').trim()

type GraphNode = NonNullable<Graph['nodes']>[number]

const LI = { id: 4, name: '李四' }
const HEAD44: MergeHead = { id: 44, by: LI, at: '2026-12-31T10:00:00Z' }

function mainGraph(over: { kw?: unknown; branches?: string[]; desc?: string; c1Out?: string | null; messageOut?: string } = {}): Graph {
  const order = over.branches ?? ['b2', 'b1', 'b3']
  const branch = (id: string) => ({ id, name: `分支${id}`, expr: id })
  const edges: NonNullable<Graph['edges']> = [{ from: 'message', port: 'out', to: over.messageOut ?? 'c1' }]
  const c1Out = over.c1Out === undefined ? 'r1' : over.c1Out
  if (c1Out !== null) edges.push({ from: 'c1', port: 'out', to: c1Out })
  return {
    schema: 4,
    nodes: [
      { id: 'message', kind: 'event_source', name: '消息源', pos: [0, 0], config: { enrich: {} } },
      { id: 'd1', kind: 'decision', name: '广告判断', ref: 'd1', pos: [240, 0], config: { blocks: ['message'], questions: [] } },
      { id: 'sw', kind: 'switch', name: '分流', ref: 'sw1', pos: [240, 160], config: { branches: order.map(branch) } },
      { id: 'c1', kind: 'call_blueprint', name: '调用', ref: 'call1', pos: [480, 0], config: { blueprint: 'k1' }, inputs: { i_kw: over.kw ?? { const: '折扣' } } },
      { id: 'c2', kind: 'call_blueprint', name: '调用欢迎', ref: 'call2', pos: [480, 160], config: { blueprint: 'k3' } },
      { id: 'r1', kind: 'record_sink', name: '记录', ref: 'r1', pos: [720, 0], description: over.desc ?? '我写的', config: { image_storage: 'metadata' } },
    ] as GraphNode[],
    edges,
  }
}

const SUB: Graph = {
  schema: 4,
  nodes: [{ id: 'start', kind: 'start', name: 'Start', pos: [0, 0], config: { event: 'message', inputs: [{ id: 'i_kw', name: '关键词', type: 'string', required: false }] } }] as unknown as GraphNode[],
  edges: [],
}

// 新基础 44（李四提交）：删了 k2，调用欢迎（k3）的子蓝图也被他删了；合到一半的工作区里 k2、k3 按我的留着
const COMMITTED: Record<string, WorkspaceBlueprint> = {
  main: { name: '主蓝图', folder: null, graph: mainGraph({ kw: { ref: 'd1.ad' } }) },
  k1: { name: '广告检测', folder: 'f1', graph: SUB },
}
const MINE: Record<string, WorkspaceBlueprint> = {
  main: { name: '主蓝图', folder: null, graph: mainGraph() },
  k2: { name: '关键词回复2', folder: null, graph: SUB },
  k3: { name: '欢迎', folder: null, graph: SUB },
}

const by = LI
const CONFLICTS: MergeConflictItem[] = [
  { id: 'c1', kind: 'value', blueprint: 'main', node: 'c1', path: 'inputs.i_kw', base: { const: '价格' }, theirs: { ref: 'd1.ad' }, mine: { const: '折扣' }, by },
  { id: 'c2', kind: 'deleted', blueprint: 'k2', path: 'name', base: '关键词回复', theirs: null, mine: '关键词回复2', by },
  { id: 'c3', kind: 'value', folder: 'f1', path: 'name', base: '反垃圾', theirs: '反垃圾A', mine: '反垃圾B', by },
  { id: 'c4', kind: 'edge_target', blueprint: 'main', node: 'c1', port: 'out', base: null, theirs: null, mine: 'r1', by },
  { id: 'c5', kind: 'order', blueprint: 'main', node: 'sw', path: 'config.branches', base: ['b1', 'b2', 'b3'], theirs: ['b3', 'b1', 'b2'], mine: ['b2', 'b1', 'b3'], by },
  { id: 'c6', kind: 'callee', blueprint: 'main', node: 'c2', path: 'config.blueprint', base: 'k3', theirs: null, mine: 'k3', by },
  { id: 'c7', kind: 'value', blueprint: 'main', node: 'message', port: 'out', base: 'd1', theirs: 'sw', mine: 'c1', by },
  { id: 'c8', kind: 'value', blueprint: 'main', node: 'r1', path: 'description', base: null, theirs: '他写的', mine: '我写的', by },
]

function setup(opts: { conflicts?: MergeConflictItem[]; renamed?: MergeRenamed[]; checks?: Record<string, BlueprintIssues>; merge?: boolean } = {}) {
  const ws = useWorkspaceStore()
  ws.groupId = 12
  ws.userId = 7
  ws.base = 44
  ws.status = 'ready'
  ws.committed = structuredClone(COMMITTED)
  ws.committedFolders = { f1: '反垃圾A' }
  ws.blueprints = structuredClone(MINE)
  ws.folders = { f1: '反垃圾B' }
  ws.conflicts = (opts.conflicts ?? CONFLICTS).map((c) => ({ ...structuredClone(c), resolved: false }))
  ws.merge = opts.merge === false ? null : { head: HEAD44, renamed: opts.renamed ?? [] }
  ws.checks = opts.checks ?? {}
  return ws
}

function mountPanel(props: { blueprint?: string; node?: string; edge?: { from: string; port: string } } = {}) {
  return mount(ConflictMarkers, { props, global: { plugins: [i18n] } })
}

type Wrapper = ReturnType<typeof mountPanel>
const item = (w: Wrapper, id: string) => w.get(`[data-testid="conflict-item-${id}"]`)
const has = (w: Wrapper, testid: string) => w.find(`[data-testid="${testid}"]`).exists()
const value = (w: Wrapper, id: string, side: 'base' | 'theirs' | 'mine') => w.get(`[data-testid="conflict-item-${id}-${side}"] dd`).text()
const states = (w: Wrapper) => Object.fromEntries(w.findAll('[data-testid^="conflict-item-"][data-state]').map((e) => [e.attributes('data-testid')!.slice('conflict-item-'.length), e.attributes('data-state')]))
const place = (w: Wrapper, id: string) => norm(item(w, id).get('.cm-where > button, .cm-where > span').text())

function issues(errors: { code: string; location: string; param?: string }[]): BlueprintIssues {
  return { errors, warnings: [], node_events: {}, scope: {} }
}

enableAutoUnmount(afterEach)

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  i18n.global.locale.value = 'en'
  conflictPlaceholders()
})

describe('ConflictMarkers: the panel', () => {
  it('is there only while a merge is going on, and the workspace is ready', async () => {
    const ws = setup({ merge: false })
    const w = mountPanel()
    expect(has(w, 'conflict-panel')).toBe(false)
    ws.merge = { head: HEAD44, renamed: [] }
    await flushPromises()
    expect(has(w, 'conflict-panel')).toBe(true)
    expect(norm(w.get('.cm-title strong').text())).toBe(t('blueprintConflict.title', { id: 44 }))
    ws.status = 'base_gone'
    await flushPromises()
    expect(has(w, 'conflict-panel')).toBe(false)
  })

  it('lists every conflict, none handled yet', () => {
    setup()
    const w = mountPanel()
    expect(states(w)).toEqual({ c1: 'pending', c2: 'pending', c3: 'pending', c4: 'pending', c5: 'pending', c6: 'pending', c7: 'pending', c8: 'pending' })
    expect(w.findAll('[data-testid$="-resolve"]').length).toBe(8)
  })

  describe('three states', () => {
    it('turns a conflict handled when its button is pressed, and keeps it so', async () => {
      const ws = setup()
      const w = mountPanel()
      await w.get('[data-testid="conflict-item-c1-resolve"]').trigger('click')
      expect(item(w, 'c1').attributes('data-state')).toBe('resolved')
      expect(has(w, 'conflict-item-c1-resolve')).toBe(false)
      expect(norm(item(w, 'c1').get('.cm-state').text())).toBe(t('blueprintConflict.resolved'))
      expect(ws.conflicts.find((c) => c.id === 'c1')?.resolved).toBe(true)
      // 已处理之后再改值、改回来，都还是已处理
      ws.setGraph('main', mainGraph({ kw: { const: '满减' } }))
      await flushPromises()
      expect(item(w, 'c1').attributes('data-state')).toBe('resolved')
      ws.setGraph('main', mainGraph())
      await flushPromises()
      expect(item(w, 'c1').attributes('data-state')).toBe('resolved')
    })

    it('calls a conflict changed once its value differs from mine, and pending again once it is mine again', async () => {
      const ws = setup()
      const w = mountPanel()
      ws.setGraph('main', mainGraph({ desc: '再改一次' }))
      await flushPromises()
      expect(item(w, 'c8').attributes('data-state')).toBe('changed')
      expect(has(w, 'conflict-item-c8-resolve')).toBe(false)
      expect(norm(item(w, 'c8').get('.cm-state').text())).toBe(t('blueprintConflict.changed'))
      expect(item(w, 'c1').attributes('data-state')).toBe('pending')
      ws.setGraph('main', mainGraph())
      await flushPromises()
      expect(item(w, 'c8').attributes('data-state')).toBe('pending')
      expect(has(w, 'conflict-item-c8-resolve')).toBe(true)
    })

    it('sees an order changed by the order of the IDs', async () => {
      const ws = setup()
      const w = mountPanel()
      ws.setGraph('main', mainGraph({ branches: ['b3', 'b1', 'b2'] }))
      await flushPromises()
      expect(item(w, 'c5').attributes('data-state')).toBe('changed')
    })
  })

  describe('the three values', () => {
    it('labels them base, theirs with who committed, and mine', () => {
      setup()
      const w = mountPanel()
      const label = (side: string) => w.get(`[data-testid="conflict-item-c1-${side}"] dt`).text()
      expect([label('base'), label('theirs'), label('mine')]).toEqual([t('blueprintConflict.base'), t('blueprintConflict.theirs', { name: '李四' }), t('blueprintConflict.mine')])
    })

    it('unwraps a constant and a reference', () => {
      setup()
      const w = mountPanel()
      expect([value(w, 'c1', 'base'), value(w, 'c1', 'theirs'), value(w, 'c1', 'mine')]).toEqual(['价格', 'd1.ad', '折扣'])
    })

    it('names the node an edge goes to, and says when it goes nowhere', () => {
      setup()
      const w = mountPanel()
      expect([value(w, 'c7', 'base'), value(w, 'c7', 'theirs'), value(w, 'c7', 'mine')]).toEqual(['广告判断', '分流', '调用'])
      expect([value(w, 'c4', 'base'), value(w, 'c4', 'theirs'), value(w, 'c4', 'mine')]).toEqual([t('blueprintConflict.unlinked'), t('blueprintConflict.unlinked'), '记录'])
    })

    it('says deleted for what the head deleted, and empty for a value that was not there', () => {
      setup()
      const w = mountPanel()
      expect([value(w, 'c2', 'base'), value(w, 'c2', 'theirs'), value(w, 'c2', 'mine')]).toEqual(['关键词回复', t('blueprintConflict.deleted'), '关键词回复2'])
      expect([value(w, 'c6', 'base'), value(w, 'c6', 'theirs'), value(w, 'c6', 'mine')]).toEqual(['欢迎', t('blueprintConflict.deleted'), '欢迎'])
      expect([value(w, 'c8', 'base'), value(w, 'c8', 'theirs'), value(w, 'c8', 'mine')]).toEqual([t('blueprintConflict.empty'), '他写的', '我写的'])
    })

    it('lists an order as the IDs in order, and a folder name as it is', () => {
      setup()
      const w = mountPanel()
      expect(value(w, 'c5', 'mine')).toBe(['b2', 'b1', 'b3'].join(sep()))
      expect(value(w, 'c5', 'theirs')).toBe(['b3', 'b1', 'b2'].join(sep()))
      expect([value(w, 'c3', 'base'), value(w, 'c3', 'theirs'), value(w, 'c3', 'mine')]).toEqual(['反垃圾', '反垃圾A', '反垃圾B'])
    })
  })

  describe('where each conflict is', () => {
    it('names the blueprint and node of a value, with the input by its declared name', () => {
      setup()
      const w = mountPanel()
      expect(place(w, 'c1')).toBe(`${main()} · 调用`)
      expect(item(w, 'c1').get('.cm-field').text()).toBe('关键词')
      expect(item(w, 'c1').find('.cm-kind').exists()).toBe(false)
    })

    it('names a blueprint the head deleted by its name here, the field and the kind', () => {
      setup()
      const w = mountPanel()
      expect(place(w, 'c2')).toBe('关键词回复2')
      expect(item(w, 'c2').get('.cm-field').text()).toBe(t('blueprintHistory.diff.field.name'))
      expect(item(w, 'c2').get('.cm-kind').text()).toBe(t('blueprintConflict.kind.deleted'))
    })

    it('names a folder by its name here', () => {
      setup()
      const w = mountPanel()
      expect(place(w, 'c3')).toBe(t('blueprintConflict.whereFolder', { name: '反垃圾B' }))
    })

    it('names the edge of an edge target conflict by node and port', () => {
      setup()
      const w = mountPanel()
      expect(place(w, 'c4')).toBe(`${main()} · ${t('blueprintCommit.whereEdge', { name: '调用', port: t('blueprintNode.execOut') })}`)
      expect(item(w, 'c4').find('.cm-field').exists()).toBe(false)
      expect(item(w, 'c4').get('.cm-kind').text()).toBe(t('blueprintConflict.kind.edge_target'))
    })

    it('names the node of an order and a callee conflict, with their kinds', () => {
      setup()
      const w = mountPanel()
      expect(place(w, 'c5')).toBe(`${main()} · 分流`)
      expect(item(w, 'c5').get('.cm-kind').text()).toBe(t('blueprintConflict.kind.order'))
      expect(place(w, 'c6')).toBe(`${main()} · 调用欢迎`)
      expect(item(w, 'c6').get('.cm-kind').text()).toBe(t('blueprintConflict.kind.callee'))
    })
  })

  describe('jumping there', () => {
    async function opened(id: string) {
      setup()
      const w = mountPanel()
      await w.get(`[data-testid="conflict-item-${id}-open"]`).trigger('click')
      return w.emitted('open')
    }

    it('opens the node at the field, the dotted path turned into slashes', async () => {
      expect(await opened('c1')).toEqual([['main', 'nodes/c1/inputs/i_kw']])
      expect(await opened('c5')).toEqual([['main', 'nodes/sw/config/branches']])
    })

    it('opens the edge by its node and port', async () => {
      expect(await opened('c4')).toEqual([['main', 'edges/c1/out']])
    })

    it('opens only the blueprint for a blueprint field', async () => {
      expect(await opened('c2')).toEqual([['k2']])
    })

    it('offers no jump for a folder, nor for a blueprint that is no longer here', () => {
      setup({ conflicts: [...CONFLICTS, { id: 'c9', kind: 'deleted', blueprint: 'kgone1', path: 'name', base: '旧', theirs: '他改的', mine: null, by }] })
      const w = mountPanel()
      expect(has(w, 'conflict-item-c3-open')).toBe(false)
      expect(has(w, 'conflict-item-c9-open')).toBe(false)
      expect(has(w, 'conflict-item-c1-open')).toBe(true)
    })

    it('opens only the blueprint when the node is no longer there', async () => {
      setup({ conflicts: [{ id: 'c9', kind: 'value', blueprint: 'main', node: 'gone', path: 'name', base: 'a', theirs: 'b', mine: 'c', by }] })
      const w = mountPanel()
      await w.get('[data-testid="conflict-item-c9-open"]').trigger('click')
      expect(w.emitted('open')).toEqual([['main']])
    })
  })

  describe('the summary', () => {
    it('counts the conflicts left', async () => {
      const ws = setup()
      const w = mountPanel()
      expect(w.get('[data-testid="conflict-summary"]').text()).toBe(t('blueprintConflict.left', { n: 8 }))
      ws.resolveConflict('c1')
      ws.setGraph('main', mainGraph({ desc: '再改一次' }))
      await flushPromises()
      expect(w.get('[data-testid="conflict-summary"]').text()).toBe(t('blueprintConflict.left', { n: 6 }))
    })

    it('says the conflicts are done but the check still has errors', async () => {
      const ws = setup({ checks: { main: issues([{ code: 'ref_unknown', location: 'nodes/c1/inputs/i_kw', param: 'evt.x' }, { code: 'ref_unknown', location: 'nodes/c2', param: 'evt.y' }]) } })
      const w = mountPanel()
      for (const c of CONFLICTS) ws.resolveConflict(c.id)
      await flushPromises()
      expect(w.get('[data-testid="conflict-summary"]').text()).toBe(t('blueprintConflict.doneButErrors', { n: 2 }))
      expect(has(w, 'conflict-issues')).toBe(false)
    })

    it('says the merge only has errors, explains why and lists them by blueprint', async () => {
      setup({
        conflicts: [],
        checks: {
          main: issues([{ code: 'ref_unknown', location: 'nodes/c1/inputs/i_kw', param: 'evt.x' }]),
          k2: issues([]),
        },
      })
      const w = mountPanel()
      expect(w.get('[data-testid="conflict-summary"]').text()).toBe(t('blueprintConflict.onlyErrors', { n: 1 }))
      expect(w.get('[data-testid="conflict-issues"] p').text()).toBe(t('blueprintConflict.onlyErrorsWhy'))
      expect(w.findAll('[data-testid^="conflict-issues-"]').map((e) => e.attributes('data-testid'))).toEqual(['conflict-issues-main'])
      expect(norm(w.get('[data-testid="conflict-issues-main"]').text())).toBe(norm(`${main()}${t('blueprintCommit.whereSep')}${t('graphError.ref_unknown', { param: 'evt.x' })}`))
      await w.get('[data-testid="conflict-issues-main"] button').trigger('click')
      expect(w.emitted('open')).toEqual([['main']])
    })

    it('says it can be committed once nothing is left', async () => {
      const ws = setup()
      const w = mountPanel()
      for (const c of CONFLICTS) ws.resolveConflict(c.id)
      await flushPromises()
      expect(w.get('[data-testid="conflict-summary"]').text()).toBe(t('blueprintConflict.ready'))
    })
  })

  describe('what the merge renamed', () => {
    const RENAMED: MergeRenamed[] = [
      { blueprint: 'main', kind: 'ref', node: 'c2', from: 'call2', to: 'call3' },
      { blueprint: 'k3', kind: 'name', from: '欢迎', to: '欢迎(2)' },
      { blueprint: 'main', kind: 'id', node: 'r1', from: 'r0', to: 'r1' },
    ]

    it('lists each rename in its own words, and warns about texts using a renamed ref', () => {
      setup({ renamed: RENAMED })
      const w = mountPanel()
      expect(norm(w.get('[data-testid="conflict-renamed"] .cm-renamed-h').text())).toBe(t('blueprintConflict.renamed', { n: 3 }))
      expect(norm(w.get('[data-testid="conflict-renamed-0"]').text())).toBe(t('blueprintConflict.renamedRef', { from: 'call2', to: 'call3', blueprint: main(), node: '调用欢迎' }))
      expect(norm(w.get('[data-testid="conflict-renamed-1"]').text())).toBe(t('blueprintConflict.renamedName', { from: '欢迎', to: '欢迎(2)', blueprint: '欢迎', node: '' }))
      expect(norm(w.get('[data-testid="conflict-renamed-2"]').text())).toBe(t('blueprintConflict.renamedId', { from: 'r0', to: 'r1', blueprint: main(), node: '记录' }))
      expect(norm(w.get('.cm-renamed-note').text())).toBe(t('blueprintConflict.renamedNote'))
    })

    it('does not warn about refs when no ref was renamed', () => {
      setup({ renamed: RENAMED.slice(1) })
      const w = mountPanel()
      expect(w.findAll('[data-testid^="conflict-renamed-"]').length).toBe(2)
      expect(w.find('.cm-renamed-note').exists()).toBe(false)
    })

    it('has no rename list when nothing was renamed', () => {
      setup()
      expect(has(mountPanel(), 'conflict-renamed')).toBe(false)
    })
  })
})

describe('ConflictMarkers: in the inspector', () => {
  it('lists only the conflicts of the node, not of its edges or of other nodes, without the base', () => {
    setup()
    const w = mountPanel({ blueprint: 'main', node: 'c1' })
    expect(has(w, 'conflict-panel')).toBe(false)
    expect(has(w, 'conflicts-node-c1')).toBe(true)
    expect(w.findAll('[data-testid^="conflict-here-"][data-state]').map((e) => e.attributes('data-testid'))).toEqual(['conflict-here-c1'])
    expect(w.findAll('[data-testid="conflict-here-c1"] dd').map((e) => e.text())).toEqual(['d1.ad', '折扣'])
    expect(norm(w.get('[data-testid="conflict-here-c1"] .cm-field').text())).toBe('关键词')
  })

  it('marks the conflict handled from there', async () => {
    const ws = setup()
    const w = mountPanel({ blueprint: 'main', node: 'c1' })
    await w.get('[data-testid="conflict-here-c1-resolve"]').trigger('click')
    expect(w.get('[data-testid="conflict-here-c1"]').attributes('data-state')).toBe('resolved')
    expect(ws.pendingConflicts.map((c) => c.id)).toEqual(['c2', 'c3', 'c4', 'c5', 'c6', 'c7', 'c8'])
  })

  it('lists only the conflict of the edge', () => {
    setup()
    const w = mountPanel({ blueprint: 'main', edge: { from: 'c1', port: 'out' } })
    expect(has(w, 'conflicts-edge-c1-out')).toBe(true)
    expect(w.findAll('[data-testid^="conflict-here-"][data-state]').map((e) => e.attributes('data-testid'))).toEqual(['conflict-here-c4'])
    expect(w.findAll('[data-testid="conflict-here-c4"] dd').map((e) => e.text())).toEqual([t('blueprintConflict.unlinked'), '记录'])
  })

  it('shows nothing for a node without conflicts, one of another blueprint, or outside a merge', async () => {
    const ws = setup()
    expect(mountPanel({ blueprint: 'main', node: 'd1' }).html()).toBe('<!--v-if-->')
    expect(mountPanel({ blueprint: 'k1', node: 'c1' }).html()).toBe('<!--v-if-->')
    const w = mountPanel({ blueprint: 'main', node: 'c1' })
    ws.merge = null
    await flushPromises()
    expect(has(w, 'conflicts-node-c1')).toBe(false)
  })
})
