import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import type {
  BlueprintCommitDetail,
  BlueprintCommitRef,
  BlueprintList,
  BlueprintPlainInput,
  CallBlueprintNode,
  EventSourceNode,
  Graph,
  StartNode,
} from '../api/gen/types.gen'
import { HttpError } from '../api/result'
import { STATIC } from '../mock/static'
import { callInputs, kindPorts, portNames, portTable, type CallPort } from './ports'
import { newBlueprintKey, newMainGraph, storageKey, useWorkspaceStore, type WorkspaceBlueprint } from './workspace'

const api = vi.hoisted(() => ({ listBlueprints: vi.fn(), getBlueprintCommit: vi.fn(), getBlueprintOptions: vi.fn() }))
vi.mock('../api/gen/sdk.gen', () => api)
// H15 的下载走 download.ts 的 saveJson；替掉它，只看交给它的内容
const download = vi.hoisted(() => ({ saveJson: vi.fn() }))
vi.mock('./download', async (orig) => ({ ...(await orig<typeof import('./download')>()), saveJson: download.saveJson }))

// 结构版本是唯一允许不手写的期望值（tasks.md 约定）
const SCHEMA = STATIC.blueprint_options.schema_version
const GROUP = 12
const USER = 7
const HEAD_KEY = 'rg.ws.7.12'

type Ws = ReturnType<typeof useWorkspaceStore>
type StartConfig = NonNullable<StartNode['config']>
// 同一份普通输入既放进开始节点，也放进列表接口的签名，两边生成的类型宽窄不同
type PlainInput = BlueprintPlainInput & NonNullable<StartConfig['inputs']>[number]
type NodeInputs = NonNullable<CallBlueprintNode['inputs']>
type GraphNode = NonNullable<Graph['nodes']>[number]

function graph(nodes: GraphNode[], edges: NonNullable<Graph['edges']> = []): Graph {
  return { schema: SCHEMA, nodes, edges }
}

const SOURCES: EventSourceNode[] = [
  { id: 'message', kind: 'event_source', pos: [0, 0], config: { enrich: {} } },
  { id: 'member_join', kind: 'event_source', pos: [0, 160], config: { enrich: {} } },
  { id: 'join_request', kind: 'event_source', pos: [0, 320], config: { enrich: {} } },
]

const TARGET: PlainInput = { id: 'i_target', name: '目标', type: 'message', required: true, help: '' }
const KW: PlainInput = { id: 'i_kw', name: '关键词', type: 'text', required: false, help: '', default: '' }
const NOTE: PlainInput = { id: 'i_note', name: '备注', type: 'text', required: false, help: '' }
const REPLY_KW: PlainInput = { id: 'i_kw', name: '关键词', type: 'text', required: true, help: '' }

function subGraph(inputs: PlainInput[], event: StartConfig['event'] = 'message'): Graph {
  return graph(
    [
      { id: 'start', kind: 'start', pos: [0, 0], config: { event, inputs, enrich: {} } },
      { id: 'a1', kind: 'delete_message', ref: 'a1', pos: [240, 0], inputs: { message: { ref: 'input.目标' } } },
    ],
    [{ from: 'start', port: 'out', to: 'a1' }],
  )
}

function mainGraph(adInputs: NodeInputs = { i_target: { ref: 'evt.message' }, i_kw: { const: '价格' } }, x = 240): Graph {
  return graph(
    [
      ...SOURCES,
      { id: 'c9d8e7', kind: 'call_blueprint', ref: 'call1', pos: [x, 0], config: { blueprint: 'k3f9a2' }, inputs: adInputs },
      { id: 'd4e5f6', kind: 'call_blueprint', ref: 'call2', pos: [480, 0], config: { blueprint: 'k77xq1' }, inputs: { i_kw: { const: '地址' } } },
    ],
    [
      { from: 'message', port: 'out', to: 'c9d8e7' },
      { from: 'c9d8e7', port: 'out', to: 'd4e5f6' },
    ],
  )
}

const AD_GRAPH = subGraph([TARGET, KW, NOTE])
const REPLY_GRAPH = subGraph([REPLY_KW])
const MAIN_GRAPH = mainGraph()

const COMMITTER = { telegram_id: 3, display_name: '张三' }
const REF40: BlueprintCommitRef = { id: 40, changed: ['main'], committed_by: COMMITTER, created_at: '2026-12-29T08:00:00Z' }
const REF41: BlueprintCommitRef = { id: 41, changed: ['main', 'k3f9a2', 'k77xq1'], committed_by: COMMITTER, created_at: '2026-12-30T08:00:00Z' }
const REF42: BlueprintCommitRef = { id: 42, changed: ['k3f9a2'], committed_by: { telegram_id: 4, display_name: '李四' }, created_at: '2026-12-31T08:00:00Z' }

const MAIN40 = graph(SOURCES)

const COMMITS: Record<number, BlueprintCommitDetail> = {
  40: {
    commit: REF40,
    folders: [],
    blueprints: [{ id: 1, key: 'main', is_main: true, name: '主蓝图', folder: null, version: 1, graph: MAIN40 }],
  },
  41: {
    commit: REF41,
    folders: [{ key: 'f1', name: '反垃圾' }],
    blueprints: [
      { id: 1, key: 'main', is_main: true, name: '主蓝图', folder: null, version: 2, graph: MAIN_GRAPH },
      { id: 2, key: 'k3f9a2', is_main: false, name: '广告检测', folder: 'f1', version: 1, graph: AD_GRAPH },
      { id: 3, key: 'k77xq1', is_main: false, name: '关键词回复', folder: null, version: 1, graph: REPLY_GRAPH },
    ],
  },
  42: {
    commit: REF42,
    folders: [
      { key: 'f1', name: '反垃圾' },
      { key: 'f2', name: '欢迎' },
    ],
    blueprints: [
      { id: 1, key: 'main', is_main: true, name: '主蓝图', folder: null, version: 2, graph: MAIN_GRAPH },
      { id: 2, key: 'k3f9a2', is_main: false, name: '广告检测2', folder: 'f2', version: 2, graph: AD_GRAPH },
    ],
  },
  // 键取 newBlueprintKey 的形状（k + 7 位），注入的随机源才能抽到它们
  43: {
    commit: { id: 43, changed: ['kaaaaaaa', 'kbbbbbbb'], committed_by: COMMITTER, created_at: '2026-12-31T09:00:00Z' },
    folders: [],
    blueprints: [
      { id: 1, key: 'main', is_main: true, name: '主蓝图', folder: null, version: 1, graph: MAIN40 },
      { id: 4, key: 'kaaaaaaa', is_main: false, name: '甲', folder: null, version: 1, graph: REPLY_GRAPH },
      { id: 5, key: 'kbbbbbbb', is_main: false, name: '乙', folder: null, version: 1, graph: REPLY_GRAPH },
    ],
  },
}

function item(id: number, key: string, name: string, folder: string | null, version: number, event: string, inputs: PlainInput[]) {
  return { id, key, is_main: key === 'main', name, folder, description: '', debug_until: null, version, signature: { event, inputs } }
}

function list(head: BlueprintCommitRef | undefined): BlueprintList {
  return {
    blueprint_count: head ? 2 : 0,
    blueprint_limit: 20,
    blueprint_limit_custom: false,
    blueprints: head
      ? [item(1, 'main', '主蓝图', null, 2, '', []), item(2, 'k3f9a2', '广告检测', 'f1', 1, 'message', [TARGET, KW, NOTE]), item(3, 'k77xq1', '关键词回复', null, 1, 'message', [REPLY_KW])]
      : [item(0, 'main', '主蓝图', null, 0, '', [])],
    bypasses: [],
    folder_limit: 20,
    folders: head ? [{ key: 'f1', name: '反垃圾' }] : [],
    ...(head ? { head } : {}),
    main_disabled: false,
  }
}

function reply<T>(data: T) {
  return { data, response: new Response(null, { status: 200 }) }
}

function failure(status: number) {
  return { data: undefined, error: {}, response: new Response(null, { status }) }
}

// 每次给一份新拷贝：store 的状态是响应式的，就地改动会改到这里的常量，牵连后面的用例
function serveList(l: BlueprintList) {
  api.listBlueprints.mockImplementation(() => Promise.resolve(reply(structuredClone(l))))
}

async function loaded(l: BlueprintList = list(REF41)): Promise<Ws> {
  serveList(l)
  const ws = useWorkspaceStore()
  await ws.load(GROUP, USER)
  return ws
}

function stored(): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (let i = 0; i < localStorage.length; i++) {
    const k = localStorage.key(i)!
    out[k] = JSON.parse(localStorage.getItem(k)!) as unknown
  }
  return out
}

function store(entries: Record<string, unknown>) {
  for (const [k, v] of Object.entries(entries)) localStorage.setItem(k, JSON.stringify(v))
}

function nodeInputs(ws: Ws, key: string, id: string): unknown {
  return ((ws.view[key]?.graph.nodes ?? []) as { id?: string; inputs?: unknown }[]).find((n) => n.id === id)?.inputs
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  download.saveJson.mockReset()
  api.listBlueprints.mockReset()
  api.getBlueprintCommit.mockReset()
  api.getBlueprintCommit.mockImplementation(({ path }: { path: { commit_id: number } }) =>
    Promise.resolve(path.commit_id in COMMITS ? reply(structuredClone(COMMITS[path.commit_id])) : failure(404)),
  )
  api.getBlueprintOptions.mockReset()
  api.getBlueprintOptions.mockImplementation(() => Promise.resolve(reply(structuredClone(STATIC.blueprint_options))))
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('workspace: loading', () => {
  it('starts from the head commit and is clean', async () => {
    const ws = await loaded()
    expect(api.getBlueprintCommit).toHaveBeenCalledTimes(1)
    expect(api.getBlueprintCommit).toHaveBeenCalledWith({ path: { group_id: 12, commit_id: 41 } })
    expect(ws.status).toBe('ready')
    expect(ws.base).toBe(41)
    expect(ws.head).toEqual(REF41)
    expect(ws.committed).toEqual({
      main: { name: '主蓝图', folder: null, graph: MAIN_GRAPH },
      k3f9a2: { name: '广告检测', folder: 'f1', graph: AD_GRAPH },
      k77xq1: { name: '关键词回复', folder: null, graph: REPLY_GRAPH },
    })
    expect(ws.committedFolders).toEqual({ f1: '反垃圾' })
    expect(ws.folders).toEqual({ f1: '反垃圾' })
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2', 'k77xq1'])
    expect(ws.blueprint('k3f9a2')).toEqual({ name: '广告检测', folder: 'f1', graph: AD_GRAPH })
    expect(ws.blueprint('nope')).toBeUndefined()
    expect(ws.changedKeys).toEqual([])
    expect(ws.dirty).toBe(false)
    expect(ws.toBody()).toEqual({ base: 41, blueprints: {}, deleted: [], folders: { f1: '反垃圾' } })
  })

  it('builds a main blueprint with the three message sources for a group that never committed', async () => {
    const ws = await loaded(list(undefined))
    expect(api.getBlueprintCommit).not.toHaveBeenCalled()
    expect(ws.base).toBeNull()
    expect(ws.head).toBeNull()
    expect(Object.keys(ws.view)).toEqual(['main'])
    const main = ws.view.main
    expect(main.name).toBe('主蓝图')
    expect(main.folder).toBeNull()
    expect(main.graph.schema).toBe(SCHEMA)
    expect(main.graph.edges).toEqual([])
    const nodes = (main.graph.nodes ?? []) as { id: string; kind: string; pos: number[]; config: { enrich: Record<string, boolean> } }[]
    expect(nodes.map((n) => [n.id, n.kind, n.pos])).toEqual([
      ['message', 'event_source', [0, 0]],
      ['member_join', 'event_source', [0, 160]],
      ['join_request', 'event_source', [0, 320]],
    ])
    expect([...new Set(nodes.flatMap((n) => Object.values(n.config.enrich)))]).toEqual([false])
    expect(ws.dirty).toBe(false)
    expect(ws.toBody()).toEqual({ base: null, blueprints: {}, deleted: [], folders: {} })
  })

  it('gives no message sources when options list no events', () => {
    expect(newMainGraph({ events: null, schema_version: 4 })).toEqual({ schema: 4, nodes: [], edges: [] })
  })

  it('resumes from the commit stored in the browser, not the newer head, with the stored changes', async () => {
    const edited = graph([...SOURCES, { id: 'c1', kind: 'condition', ref: 'c1', pos: [240, 0], config: { expr: 'true' } }])
    store({
      [HEAD_KEY]: { v: 1, base: 40, folders: { f9: '旧文件夹' }, deleted: [], conflicts: [{ node: 'c1' }] },
      [`${HEAD_KEY}.main`]: { name: '主蓝图', folder: null, graph: edited },
    })
    const ws = await loaded()
    expect(api.getBlueprintCommit).toHaveBeenCalledWith({ path: { group_id: 12, commit_id: 40 } })
    expect(ws.base).toBe(40)
    expect(ws.head).toEqual(REF41)
    expect(ws.committed).toEqual({ main: { name: '主蓝图', folder: null, graph: MAIN40 } })
    expect(ws.view).toEqual({ main: { name: '主蓝图', folder: null, graph: edited } })
    expect(ws.folders).toEqual({ f9: '旧文件夹' })
    expect(ws.conflicts).toEqual([{ node: 'c1' }])
    expect(ws.changedKeys).toEqual(['main'])
    expect(ws.dirty).toBe(true)
    expect(ws.toBody()).toEqual({ base: 40, blueprints: { main: { name: '主蓝图', folder: null, graph: edited } }, deleted: [], folders: { f9: '旧文件夹' } })
  })

  it('restores stored deletions and hides them from the view', async () => {
    store({ [HEAD_KEY]: { v: 1, base: 41, folders: null, deleted: ['k77xq1'], conflicts: [] } })
    const ws = await loaded()
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2'])
    expect(ws.changedKeys).toEqual(['k77xq1'])
    expect(ws.folders).toEqual({ f1: '反垃圾' })
    expect(ws.toBody()).toEqual({ base: 41, blueprints: {}, deleted: ['k77xq1'], folders: { f1: '反垃圾' } })
  })

  it('ignores a stored head of another storage version, blueprints without a name, and keys of group 123', async () => {
    store({
      [HEAD_KEY]: { v: 2, base: 40, folders: null, deleted: ['k77xq1'], conflicts: [] },
      [`${HEAD_KEY}.k3f9a2`]: { folder: null, graph: AD_GRAPH },
      'rg.ws.7.123.main': { name: '别的群', folder: null, graph: MAIN40 },
    })
    const ws = await loaded()
    expect(ws.base).toBe(41)
    expect(ws.deleted).toEqual([])
    expect(ws.blueprints).toEqual({})
    expect(ws.dirty).toBe(false)
  })

  it('fails with the HTTP error and says so when the list cannot be read', async () => {
    api.listBlueprints.mockResolvedValue(failure(500))
    const ws = useWorkspaceStore()
    const err: unknown = await ws.load(GROUP, USER).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(HttpError)
    expect((err as HttpError).status).toBe(500)
    expect(ws.status).toBe('error')
  })

  it('forgets the changes of the previous group on load', async () => {
    const ws = await loaded()
    ws.setBlueprint('k3f9a2', { name: '改了' })
    serveList(list(undefined))
    await ws.load(13, USER)
    expect(ws.groupId).toBe(13)
    expect(ws.blueprints).toEqual({})
    expect(Object.keys(ws.view)).toEqual(['main'])
  })
})

describe('workspace: changes', () => {
  it('counts a changed graph as a change of that blueprint only', async () => {
    const ws = await loaded()
    const next = mainGraph(undefined, 600)
    ws.setGraph('main', next)
    expect(ws.view.main).toEqual({ name: '主蓝图', folder: null, graph: mainGraph(undefined, 600) })
    expect(ws.committed.main.graph).toEqual(MAIN_GRAPH)
    expect(ws.changedKeys).toEqual(['main'])
    expect(ws.dirty).toBe(true)
  })

  it('copies the graph it is given, so later edits of the caller do not leak in', async () => {
    const ws = await loaded()
    const next = mainGraph(undefined, 600)
    ws.setGraph('main', next)
    next.edges = []
    expect(ws.view.main.graph.edges).toEqual([
      { from: 'message', port: 'out', to: 'c9d8e7' },
      { from: 'c9d8e7', port: 'out', to: 'd4e5f6' },
    ])
  })

  it('stops counting a blueprint once it equals the base commit again, whatever the key order', async () => {
    const ws = await loaded()
    ws.setGraph('main', mainGraph(undefined, 600))
    const back = { edges: MAIN_GRAPH.edges, nodes: (MAIN_GRAPH.nodes ?? []).map((n) => Object.fromEntries(Object.entries(n).reverse())), schema: SCHEMA }
    ws.setGraph('main', back as unknown as Graph)
    expect(ws.changedKeys).toEqual([])
    expect(ws.dirty).toBe(false)
    expect(ws.blueprints).toEqual({})
    expect(stored()).toEqual({})
  })

  it('renames and moves a committed sub blueprint, and renaming it back is no change', async () => {
    const ws = await loaded()
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2', folder: null })
    expect(ws.view.k3f9a2).toEqual({ name: '广告检测 v2', folder: null, graph: AD_GRAPH })
    expect(ws.changedKeys).toEqual(['k3f9a2'])
    ws.setBlueprint('k3f9a2', { name: '广告检测', folder: 'f1' })
    expect(ws.changedKeys).toEqual([])
  })

  it('sends only the changed blueprints, the whole folder table and the base', async () => {
    const ws = await loaded()
    ws.setBlueprint('k77xq1', { name: '关键词回复2', description: '回复常见问题' })
    ws.setFolders({ f1: '反垃圾', f2: '欢迎' })
    expect(ws.toBody()).toEqual({
      base: 41,
      blueprints: { k77xq1: { name: '关键词回复2', folder: null, graph: REPLY_GRAPH, description: '回复常见问题' } },
      deleted: [],
      folders: { f1: '反垃圾', f2: '欢迎' },
    })
  })

  it('counts a folder change as dirty without a changed blueprint, and setting it back as clean', async () => {
    const ws = await loaded()
    ws.setFolders({ f1: '反垃圾', f2: '欢迎' })
    expect(ws.foldersChanged).toBe(true)
    expect(ws.changedKeys).toEqual([])
    expect(ws.dirty).toBe(true)
    ws.setFolders({ f1: '反垃圾' })
    expect(ws.dirty).toBe(false)
  })

  it('refuses to make up a new blueprint before the options are loaded', () => {
    const ws = useWorkspaceStore()
    expect(() => {
      ws.setBlueprint('x', { name: 'x' })
    }).toThrow(new Error('blueprint options not loaded'))
  })

  it('does not count stopping the main blueprint as a change and writes nothing to the browser', async () => {
    const ws = await loaded()
    ws.setMainDisabled(true)
    expect(ws.list?.main_disabled).toBe(true)
    expect(ws.dirty).toBe(false)
    expect(ws.toBody()).toEqual({ base: 41, blueprints: {}, deleted: [], folders: { f1: '反垃圾' } })
    expect(stored()).toEqual({})
  })
})

describe('workspace: browser storage', () => {
  it('writes one head key and one key per changed blueprint', async () => {
    const ws = await loaded()
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    expect(stored()).toEqual({
      'rg.ws.7.12': { v: 1, base: 41, folders: null, deleted: [], conflicts: [] },
      'rg.ws.7.12.k3f9a2': { name: '广告检测 v2', folder: 'f1', graph: AD_GRAPH },
    })
    ws.setFolders({ f1: '反垃圾', f2: '欢迎' })
    expect(stored()['rg.ws.7.12']).toEqual({ v: 1, base: 41, folders: { f1: '反垃圾', f2: '欢迎' }, deleted: [], conflicts: [] })
  })

  it('names the keys by user, group and blueprint', () => {
    expect(storageKey(7, 12)).toBe('rg.ws.7.12')
    expect(storageKey(7, 12, 'k3f9a2')).toBe('rg.ws.7.12.k3f9a2')
  })

  it('comes back with the same changes after a reload', async () => {
    const first = await loaded()
    first.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    first.setFolders({ f1: '反垃圾', f2: '欢迎' })
    setActivePinia(createPinia())
    const ws = await loaded()
    expect(ws.base).toBe(41)
    expect(ws.changedKeys).toEqual(['k3f9a2'])
    expect(ws.view.k3f9a2).toEqual({ name: '广告检测 v2', folder: 'f1', graph: AD_GRAPH })
    expect(ws.folders).toEqual({ f1: '反垃圾', f2: '欢迎' })
  })

  it('removes all its keys when the workspace becomes clean, and leaves other groups alone', async () => {
    store({ 'rg.ws.7.123': { v: 1, base: 9, folders: null, deleted: [], conflicts: [] }, 'rg.ws.7.123.main': { name: '别的群', folder: null, graph: MAIN40 } })
    const ws = await loaded()
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    ws.setGraph('main', mainGraph(undefined, 600))
    ws.discard()
    expect(stored()).toEqual({
      'rg.ws.7.123': { v: 1, base: 9, folders: null, deleted: [], conflicts: [] },
      'rg.ws.7.123.main': { name: '别的群', folder: null, graph: MAIN40 },
    })
  })

  it('keeps the changes in memory and says so when the browser storage is full, until a write succeeds', async () => {
    const ws = await loaded()
    const spy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    expect(ws.persistFailed).toBe(true)
    expect(ws.view.k3f9a2.name).toBe('广告检测 v2')
    expect(ws.dirty).toBe(true)
    spy.mockRestore()
    ws.setBlueprint('k3f9a2', { name: '广告检测 v3' })
    expect(ws.persistFailed).toBe(false)
    expect(stored()['rg.ws.7.12.k3f9a2']).toEqual({ name: '广告检测 v3', folder: 'f1', graph: AD_GRAPH })
  })
})

describe('workspace: discard and adopt', () => {
  it('discards one blueprint and keeps the rest', async () => {
    const ws = await loaded()
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    ws.setGraph('main', mainGraph(undefined, 600))
    ws.discard('k3f9a2')
    expect(ws.changedKeys).toEqual(['main'])
    expect(ws.view.k3f9a2).toEqual({ name: '广告检测', folder: 'f1', graph: AD_GRAPH })
    expect(Object.keys(stored()).sort()).toEqual(['rg.ws.7.12', 'rg.ws.7.12.main'])
  })

  it('brings a deleted sub blueprint back when it is discarded', async () => {
    store({ [HEAD_KEY]: { v: 1, base: 41, folders: null, deleted: ['k77xq1'], conflicts: [] } })
    const ws = await loaded()
    ws.discard('k77xq1')
    expect(ws.deleted).toEqual([])
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2', 'k77xq1'])
    expect(ws.dirty).toBe(false)
    expect(stored()).toEqual({})
  })

  it('discards everything: blueprints, deletions, folders and conflicts', async () => {
    store({ [HEAD_KEY]: { v: 1, base: 41, folders: { f2: '欢迎' }, deleted: ['k77xq1'], conflicts: [{ node: 'c1' }] } })
    const ws = await loaded()
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    ws.discard()
    expect(ws.blueprints).toEqual({})
    expect(ws.deleted).toEqual([])
    expect(ws.folders).toEqual({ f1: '反垃圾' })
    expect(ws.conflicts).toEqual([])
    expect(ws.dirty).toBe(false)
  })

  it('moves the base to the given commit and drops the changes and check results', async () => {
    const ws = await loaded()
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    ws.applyCheck({ main: { errors: [], warnings: [], node_events: { c9d8e7: 'message' }, scope: {} } })
    api.listBlueprints.mockClear()
    await ws.adoptCommit(REF42)
    expect(api.listBlueprints).not.toHaveBeenCalled()
    expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 42 } })
    expect(ws.base).toBe(42)
    expect(ws.head).toEqual(REF42)
    expect(ws.blueprints).toEqual({})
    expect(ws.changedKeys).toEqual([])
    expect(ws.dirty).toBe(false)
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2'])
    expect(ws.view.k3f9a2).toEqual({ name: '广告检测2', folder: 'f2', graph: AD_GRAPH })
    expect(ws.folders).toEqual({ f1: '反垃圾', f2: '欢迎' })
    expect(ws.nodeEvents('main')).toEqual({})
    expect(stored()).toEqual({})
  })

  it('reads the server head again when no commit is given', async () => {
    const ws = await loaded()
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    serveList(list(REF42))
    await ws.adoptCommit()
    expect(api.listBlueprints).toHaveBeenCalledTimes(2)
    expect(ws.base).toBe(42)
    expect(ws.head).toEqual(REF42)
    expect(ws.dirty).toBe(false)
  })

  it('keeps the changes when the server still has no head', async () => {
    const ws = await loaded(list(undefined))
    ws.setBlueprint('main', { name: '主蓝图2' })
    await ws.adoptCommit(null)
    expect(ws.base).toBeNull()
    expect(ws.changedKeys).toEqual(['main'])
  })
})

// ---- T083：子蓝图的新建、改名、删除和端口 ----

function portRows(p: CallPort[]) {
  return p.map((x) => [x.name, x.type, !!x.required, !!x.mismatch])
}

function callNode(ws: Ws, id: string): CallBlueprintNode {
  return (ws.view.main.graph.nodes ?? []).find((n): n is CallBlueprintNode => n.kind === 'call_blueprint' && n.id === id)!
}

const KEY_FORMAT = /^[A-Za-z0-9_-]{1,16}$/

describe('workspace: new sub blueprints (T083)', () => {
  it('creates a sub blueprint under a new key with exactly one start node on message events', async () => {
    const ws = await loaded()
    const key = ws.createSub('欢迎词')
    expect(key).toMatch(KEY_FORMAT)
    expect(['main', 'k3f9a2', 'k77xq1'].includes(key)).toBe(false)
    const b = ws.view[key]
    expect(b.name).toBe('欢迎词')
    expect(b.folder).toBeNull()
    expect(b.graph.schema).toBe(SCHEMA)
    expect(b.graph.edges ?? []).toEqual([])
    const nodes = b.graph.nodes ?? []
    // 只有开始节点，没有快捷条件（FR-042）
    expect(nodes.map((n) => n.kind)).toEqual(['start'])
    const start = nodes[0] as StartNode
    // 后端要求开始节点的引用名为空
    expect(start.ref ?? '').toBe('')
    expect(start.config?.event).toBe('message')
    expect(start.config?.inputs).toEqual([])
    expect(ws.changedKeys).toEqual([key])
    expect(ws.deleted).toEqual([])
    expect(ws.dirty).toBe(true)
    expect(Object.keys(ws.toBody().blueprints)).toEqual([key])
    expect(ws.toBody().blueprints[key]).toEqual({ name: '欢迎词', folder: null, graph: b.graph })
    expect((stored()[storageKey(USER, GROUP, key)] as WorkspaceBlueprint).name).toBe('欢迎词')
  })

  it('puts a new sub blueprint in the given folder', async () => {
    const ws = await loaded()
    const key = ws.createSub('欢迎词', 'f1')
    expect(ws.view[key].folder).toBe('f1')
  })

  it('never hands out a key twice or one the base commit already has, deleted ones included', async () => {
    store({ [HEAD_KEY]: { v: 1, base: 41, folders: null, deleted: ['k77xq1'], conflicts: [] } })
    const ws = await loaded()
    const keys = Array.from({ length: 30 }, (_, i) => ws.createSub(`子蓝图${String(i)}`))
    expect(keys.filter((k) => !KEY_FORMAT.test(k))).toEqual([])
    expect(new Set(keys).size).toBe(30)
    expect(keys.filter((k) => ['main', 'k3f9a2', 'k77xq1'].includes(k))).toEqual([])
    expect(ws.deleted).toEqual(['k77xq1'])
  })

  it('renames a new sub blueprint and keeps it a change', async () => {
    const ws = await loaded()
    const key = ws.createSub('欢迎词')
    ws.setBlueprint(key, { name: '入群欢迎' })
    expect(ws.view[key].name).toBe('入群欢迎')
    expect(ws.changedKeys).toEqual([key])
    expect(ws.toBody().blueprints[key].name).toBe('入群欢迎')
  })

  it('skips keys of the base commit, deleted ones and ones created in the workspace', async () => {
    store({ [HEAD_KEY]: { v: 1, base: 43, folders: null, deleted: ['kbbbbbbb'], conflicts: [] } })
    const ws = await loaded()
    vi.spyOn(Math, 'random').mockImplementation(draws(['a', 'b', 'c', 'c', 'd']))
    expect(ws.createSub('丙')).toBe('kccccccc')
    expect(ws.createSub('丁')).toBe('kddddddd')
    expect(Object.keys(ws.view)).toEqual(['main', 'kaaaaaaa', 'kccccccc', 'kddddddd'])
  })

  it('skips a deleted key even when the base commit no longer has it', async () => {
    store({ [HEAD_KEY]: { v: 1, base: 41, folders: null, deleted: ['kbbbbbbb'], conflicts: [] } })
    const ws = await loaded()
    vi.spyOn(Math, 'random').mockImplementation(draws(['b', 'c']))
    expect(ws.createSub('丙')).toBe('kccccccc')
    expect(ws.toBody().deleted).toEqual(['kbbbbbbb'])
  })
})

// 字符表 a–z0–9：第 i 个字符要 floor(r * 36) = i，取格子中点免得浮点落到边上
function charDraw(c: string): number {
  return ('abcdefghijklmnopqrstuvwxyz0123456789'.indexOf(c) + 0.5) / 36
}

// 每个字符连抽 7 次拼成「k + 7 位」；抽完还被调用说明在不该重抽的地方重抽了
function draws(chars: string[]): () => number {
  const queue = chars.flatMap((c) => Array.from({ length: 7 }, () => charDraw(c)))
  return () => {
    const r = queue.shift()
    if (r === undefined) throw new Error('random drawn more often than expected')
    return r
  }
}

describe('newBlueprintKey', () => {
  it('draws k and seven characters from the injected random source', () => {
    expect(newBlueprintKey([], draws(['a']))).toBe('kaaaaaaa')
    expect(newBlueprintKey([], draws(['9']))).toBe('k9999999')
    expect(newBlueprintKey([], () => 0.999999)).toBe('k9999999')
  })

  it('draws again when the key is taken, from a set or an array', () => {
    expect(newBlueprintKey(new Set(['kaaaaaaa']), draws(['a', 'b']))).toBe('kbbbbbbb')
    expect(newBlueprintKey(['kaaaaaaa', 'kbbbbbbb'], draws(['a', 'b', '0']))).toBe('k0000000')
  })

  it('keeps to the key format the backend accepts', () => {
    expect(newBlueprintKey(['main'])).toMatch(/^k[a-z0-9]{7}$/)
  })
})

describe('workspace: the base commit stays untouched', () => {
  it('does not change the commit the API returned when the workspace graphs change', async () => {
    const detail = structuredClone(COMMITS[41])
    const before = structuredClone(detail)
    api.getBlueprintCommit.mockResolvedValue(reply(detail))
    const ws = await loaded()
    ws.setGraph('k3f9a2', subGraph([TARGET, NOTE]))
    ws.setBlueprint('k77xq1', { name: '改名' })
    ;(ws.view.k3f9a2.graph.nodes ?? []).push({ id: 'x1', kind: 'stop', pos: [480, 0] })
    ;(ws.committed.main.graph.nodes ?? []).push({ id: 'x2', kind: 'stop', pos: [480, 0] })
    expect(detail).toEqual(before)
  })

  it('counts the main blueprint as clean again when it is set back to the base commit after a value was cleared', async () => {
    const ws = await loaded()
    ws.setGraph('k3f9a2', subGraph([TARGET, NOTE]))
    expect([...ws.changedKeys].sort()).toEqual(['k3f9a2', 'main'])
    ws.setGraph('main', MAIN_GRAPH)
    expect(ws.changedKeys).toEqual(['k3f9a2'])
    expect(ws.committed.main.graph).toEqual(MAIN_GRAPH)
  })
})

describe('workspace: deleting sub blueprints (T083)', () => {
  it('deletes a committed sub blueprint into deleted and drops its edits', async () => {
    const ws = await loaded()
    ws.setBlueprint('k77xq1', { name: '改了再删' })
    ws.remove('k77xq1')
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2'])
    expect(ws.deleted).toEqual(['k77xq1'])
    expect(ws.changedKeys).toEqual(['k77xq1'])
    expect(ws.toBody()).toEqual({ base: 41, blueprints: {}, deleted: ['k77xq1'], folders: { f1: '反垃圾' } })
    expect(stored()).toEqual({ 'rg.ws.7.12': { v: 1, base: 41, folders: null, deleted: ['k77xq1'], conflicts: [] } })
  })

  it('lets a deletion be undone with discard', async () => {
    const ws = await loaded()
    ws.remove('k77xq1')
    ws.discard('k77xq1')
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2', 'k77xq1'])
    expect(ws.dirty).toBe(false)
  })

  it('drops a sub blueprint that was never committed without listing it as deleted', async () => {
    const ws = await loaded()
    const key = ws.createSub('欢迎词')
    ws.remove(key)
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2', 'k77xq1'])
    expect(ws.deleted).toEqual([])
    expect(ws.changedKeys).toEqual([])
    expect(ws.dirty).toBe(false)
    expect(stored()).toEqual({})
  })

  it('does not delete the main blueprint', async () => {
    const ws = await loaded()
    ws.remove('main')
    expect(ws.deleted).toEqual([])
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2', 'k77xq1'])
    expect(ws.dirty).toBe(false)
  })
})

describe('H16: call node inputs follow the start node in the workspace (T083)', () => {
  it('grows the call node inputs from the start node, in order, by input ID', async () => {
    const ws = await loaded()
    expect(portRows(callInputs(ws.view, callNode(ws, 'c9d8e7')))).toEqual([
      ['i_target', 'message', true, false],
      ['i_kw', 'text', false, false],
      ['i_note', 'text', false, false],
    ])
    expect(portRows(callInputs(ws.view, callNode(ws, 'd4e5f6')))).toEqual([['i_kw', 'text', true, false]])
    expect(callInputs(ws.view, { config: { blueprint: 'nope' } })).toEqual([])
  })

  it('changes the ports at once when a start node input is added or renamed, without touching the main blueprint', async () => {
    const ws = await loaded()
    // 服务器列表里的签名还是 head 的；端口必须跟着工作区走，不能读它
    ws.setGraph('k3f9a2', subGraph([TARGET, { ...KW, name: '词' }, NOTE, { id: 'i_n', name: '次数', type: 'number', required: true, help: '' }]))
    expect(portRows(callInputs(ws.view, callNode(ws, 'c9d8e7')))).toEqual([
      ['i_target', 'message', true, false],
      ['i_kw', 'text', false, false],
      ['i_note', 'text', false, false],
      ['i_n', 'number', true, false],
    ])
    expect(nodeInputs(ws, 'main', 'c9d8e7')).toEqual({ i_target: { ref: 'evt.message' }, i_kw: { const: '价格' } })
    expect(ws.changedKeys).toEqual(['k3f9a2'])
  })

  it('clears a removed input on the callers of that sub blueprint only, which changes the main blueprint', async () => {
    const ws = await loaded()
    ws.setGraph('k3f9a2', subGraph([TARGET, NOTE]))
    expect(nodeInputs(ws, 'main', 'c9d8e7')).toEqual({ i_target: { ref: 'evt.message' } })
    expect(nodeInputs(ws, 'main', 'd4e5f6')).toEqual({ i_kw: { const: '地址' } })
    expect([...ws.changedKeys].sort()).toEqual(['k3f9a2', 'main'])
    expect(ws.toBody().blueprints.main).toEqual({ name: '主蓝图', folder: null, graph: mainGraph({ i_target: { ref: 'evt.message' } }) })
    expect(stored()['rg.ws.7.12.main']).toEqual({ name: '主蓝图', folder: null, graph: mainGraph({ i_target: { ref: 'evt.message' } }) })
    expect(portRows(callInputs(ws.view, callNode(ws, 'c9d8e7')))).toEqual([
      ['i_target', 'message', true, false],
      ['i_note', 'text', false, false],
    ])
  })

  it('keeps the cleared value cleared after the sub blueprint is changed back', async () => {
    const ws = await loaded()
    ws.setGraph('k3f9a2', subGraph([TARGET, NOTE]))
    ws.setGraph('k3f9a2', AD_GRAPH)
    expect(ws.changedKeys).toEqual(['main'])
    expect(nodeInputs(ws, 'main', 'c9d8e7')).toEqual({ i_target: { ref: 'evt.message' } })
  })

  it('leaves the main blueprint unchanged when the removed input was not filled', async () => {
    const ws = await loaded()
    ws.setGraph('k3f9a2', subGraph([TARGET, KW]))
    expect(ws.changedKeys).toEqual(['k3f9a2'])
    expect(nodeInputs(ws, 'main', 'c9d8e7')).toEqual({ i_target: { ref: 'evt.message' }, i_kw: { const: '价格' } })
  })

  it('keeps a filled value whose input changed type, unconverted, and marks it', async () => {
    const ws = await loaded()
    ws.setGraph('k3f9a2', subGraph([{ ...TARGET, type: 'text' }, { ...KW, type: 'number', default: 0 }, NOTE]))
    expect(portRows(callInputs(ws.view, callNode(ws, 'c9d8e7')))).toEqual([
      ['i_target', 'text', true, true],
      ['i_kw', 'number', false, true],
      ['i_note', 'text', false, false],
    ])
    expect(nodeInputs(ws, 'main', 'c9d8e7')).toEqual({ i_target: { ref: 'evt.message' }, i_kw: { const: '价格' } })
    expect(ws.changedKeys).toEqual(['k3f9a2'])
  })

  it('stops marking an input once its value fits the new type', async () => {
    const ws = await loaded()
    ws.setGraph('k3f9a2', subGraph([TARGET, { ...KW, type: 'number', default: 0 }, NOTE]))
    ws.setGraph('main', mainGraph({ i_target: { ref: 'evt.message' }, i_kw: { const: 3 } }))
    expect(portRows(callInputs(ws.view, callNode(ws, 'c9d8e7')))).toEqual([
      ['i_target', 'message', true, false],
      ['i_kw', 'number', false, false],
      ['i_note', 'text', false, false],
    ])
  })

  it('marks a constant filled into an input that became a message', async () => {
    const ws = await loaded()
    ws.setGraph('k77xq1', subGraph([{ ...REPLY_KW, type: 'message' }]))
    expect(portRows(callInputs(ws.view, callNode(ws, 'd4e5f6')))).toEqual([['i_kw', 'message', true, true]])
    expect(nodeInputs(ws, 'main', 'd4e5f6')).toEqual({ i_kw: { const: '地址' } })
  })

  it('grows inputs for a sub blueprint that was never committed', async () => {
    const ws = await loaded()
    const key = ws.createSub('欢迎词')
    ws.setGraph(key, subGraph([{ id: 'i_who', name: '谁', type: 'participant', required: true, help: '' }]))
    expect(portRows(callInputs(ws.view, { config: { blueprint: key } }))).toEqual([['i_who', 'participant', true, false]])
  })

  it('gives the start node and the call node their fixed execution ports from the kind table', () => {
    const table = portTable(STATIC.blueprint_options)
    expect(portNames(kindPorts(table, 'start'))).toEqual({ inputs: [], outputs: ['out'] })
    expect(portNames(kindPorts(table, 'call_blueprint'))).toEqual({ inputs: ['in'], outputs: ['out', 'failed'] })
  })
})

// ---- T102（US4）：持久化、标签页同步、基础已清理、按蓝图分开的撤销记录 ----

// 另一个标签页写同一份 localStorage，再把浏览器会发给本页的 storage 事件交给 store
async function otherTab(ws: Ws, key: string, value: unknown) {
  const oldValue = localStorage.getItem(key)
  if (value === null) localStorage.removeItem(key)
  else localStorage.setItem(key, JSON.stringify(value))
  await ws.onStorage({ key, oldValue, newValue: localStorage.getItem(key) })
}

const AD_V2 = { name: '广告检测 v2', folder: 'f1', graph: AD_GRAPH }
const HEAD41 = { v: 1, base: 41, folders: null, deleted: [], conflicts: [] }

describe('H15: the browser storage is full (T102)', () => {
  it('keeps the changes in memory, says so, and still hands the whole workspace to the download', async () => {
    const ws = await loaded()
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    ws.remove('k77xq1')
    expect(ws.persistFailed).toBe(true)
    expect(ws.changedKeys).toEqual(['k3f9a2', 'k77xq1'])
    ws.downloadChanges()
    expect(download.saveJson).toHaveBeenCalledTimes(1)
    expect(download.saveJson.mock.calls[0][1]).toEqual({ base: 41, blueprints: { 'k3f9a2': AD_V2 }, deleted: ['k77xq1'], folders: { f1: '反垃圾' } })
  })

  it('stays marked while every write keeps failing', async () => {
    const ws = await loaded()
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    ws.setBlueprint('k3f9a2', { name: '广告检测 v3' })
    ws.setFolders({ f1: '反垃圾', f2: '欢迎' })
    expect(ws.persistFailed).toBe(true)
    expect(ws.view.k3f9a2.name).toBe('广告检测 v3')
  })
})

describe('SC-009: changes come back after a reload (T102)', () => {
  it('brings back a never committed sub blueprint, a deletion, a description and a bundle source', async () => {
    const first = await loaded()
    const key = first.createSub('欢迎词', 'f1')
    first.setBlueprint(key, { description: '新人进群时打招呼', bundle: { id: 'bdl1', key: 'kwel001' } })
    first.remove('k77xq1')
    const want = first.view[key]
    setActivePinia(createPinia())
    const ws = await loaded()
    expect(ws.base).toBe(41)
    expect(ws.view[key]).toEqual(want)
    expect(ws.view[key]).toEqual({ ...want, name: '欢迎词', folder: 'f1', description: '新人进群时打招呼', bundle: { id: 'bdl1', key: 'kwel001' } })
    expect(ws.deleted).toEqual(['k77xq1'])
    expect(Object.keys(ws.view).sort()).toEqual([key, 'k3f9a2', 'main'].sort())
    expect(ws.changedKeys.sort()).toEqual([key, 'k77xq1'].sort())
  })

  it('brings back changes of a group that never committed', async () => {
    const first = await loaded(list(undefined))
    first.setBlueprint('main', { name: '主蓝图2' })
    setActivePinia(createPinia())
    const ws = await loaded(list(undefined))
    expect(ws.base).toBeNull()
    expect(ws.view.main.name).toBe('主蓝图2')
    expect(ws.changedKeys).toEqual(['main'])
  })
})

describe('storage events from another tab (T102)', () => {
  it('takes in a change of a blueprint this tab has not changed, without a notice', async () => {
    const ws = await loaded()
    await otherTab(ws, HEAD_KEY, HEAD41)
    await otherTab(ws, `${HEAD_KEY}.k3f9a2`, AD_V2)
    expect(ws.view.k3f9a2).toEqual(AD_V2)
    expect(ws.changedKeys).toEqual(['k3f9a2'])
    expect(ws.overwritten).toEqual([])
  })

  it('lets the later write win when both tabs changed the same blueprint, and says which one', async () => {
    const ws = await loaded()
    ws.setBlueprint('k3f9a2', { name: '这一页改的' })
    await otherTab(ws, `${HEAD_KEY}.k3f9a2`, { ...AD_V2, name: '另一页改的' })
    expect(ws.view.k3f9a2.name).toBe('另一页改的')
    expect(ws.overwritten).toEqual(['k3f9a2'])
    // 不能把本页的旧值写回去，否则另一页又被盖掉
    expect((stored()[`${HEAD_KEY}.k3f9a2`] as WorkspaceBlueprint).name).toBe('另一页改的')
  })

  it('keeps a sub blueprint another tab created when this tab saves next', async () => {
    const ws = await loaded()
    const made = { name: '另一页新建的', folder: null, graph: REPLY_GRAPH }
    await otherTab(ws, HEAD_KEY, HEAD41)
    await otherTab(ws, `${HEAD_KEY}.kzzzzzzz`, made)
    expect(ws.view.kzzzzzzz).toEqual(made)
    ws.setBlueprint('main', { name: '主蓝图2' })
    expect(stored()[`${HEAD_KEY}.kzzzzzzz`]).toEqual(made)
    expect(Object.keys(stored()).sort()).toEqual([HEAD_KEY, `${HEAD_KEY}.kzzzzzzz`, `${HEAD_KEY}.main`])
  })

  it('takes in a deletion and a folder change made in another tab', async () => {
    const ws = await loaded()
    await otherTab(ws, HEAD_KEY, { v: 1, base: 41, folders: { f1: '反垃圾', f2: '欢迎' }, deleted: ['k77xq1'], conflicts: [] })
    expect(ws.deleted).toEqual(['k77xq1'])
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2'])
    expect(ws.folders).toEqual({ f1: '反垃圾', f2: '欢迎' })
  })

  it('drops the change another tab discarded and says this tab lost it', async () => {
    store({ [HEAD_KEY]: HEAD41, [`${HEAD_KEY}.k3f9a2`]: AD_V2 })
    const ws = await loaded()
    await otherTab(ws, `${HEAD_KEY}.k3f9a2`, null)
    await otherTab(ws, HEAD_KEY, null)
    expect(ws.view.k3f9a2).toEqual({ name: '广告检测', folder: 'f1', graph: AD_GRAPH })
    expect(ws.dirty).toBe(false)
    expect(ws.overwritten).toEqual(['k3f9a2'])
  })

  it('loads the new base again when another tab moved the workspace to another commit', async () => {
    const ws = await loaded()
    const changed = { name: '广告检测3', folder: 'f2', graph: AD_GRAPH }
    localStorage.setItem(`${HEAD_KEY}.k3f9a2`, JSON.stringify(changed))
    await otherTab(ws, HEAD_KEY, { v: 1, base: 42, folders: null, deleted: [], conflicts: [] })
    expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 42 } })
    expect(ws.base).toBe(42)
    expect(ws.committed.k3f9a2).toEqual({ name: '广告检测2', folder: 'f2', graph: AD_GRAPH })
    expect(Object.keys(ws.view)).toEqual(['main', 'k3f9a2'])
    expect(ws.view.k3f9a2).toEqual(changed)
    expect(ws.status).toBe('ready')
  })

  it('reloads from the server when another tab cleared the workspace, so a commit made there shows up', async () => {
    store({ [HEAD_KEY]: HEAD41, [`${HEAD_KEY}.k3f9a2`]: AD_V2 })
    const ws = await loaded()
    serveList(list(REF42))
    localStorage.removeItem(`${HEAD_KEY}.k3f9a2`)
    await otherTab(ws, HEAD_KEY, null)
    expect(ws.base).toBe(42)
    expect(ws.head).toEqual(REF42)
    expect(ws.dirty).toBe(false)
    expect(ws.view.k3f9a2).toEqual({ name: '广告检测2', folder: 'f2', graph: AD_GRAPH })
  })

  it('ignores keys of other users, other groups and other settings', async () => {
    const ws = await loaded()
    api.listBlueprints.mockClear()
    api.getBlueprintCommit.mockClear()
    await otherTab(ws, 'rg.ws.8.12.k3f9a2', AD_V2)
    await otherTab(ws, 'rg.ws.7.123', { v: 1, base: 9, folders: null, deleted: ['k3f9a2'], conflicts: [] })
    await otherTab(ws, 'rg.ws.7.123.k3f9a2', AD_V2)
    await otherTab(ws, 'rg.locale', 'en')
    expect(ws.dirty).toBe(false)
    expect(ws.view.k3f9a2.name).toBe('广告检测')
    expect(ws.overwritten).toEqual([])
    expect(api.listBlueprints).not.toHaveBeenCalled()
    expect(api.getBlueprintCommit).not.toHaveBeenCalled()
  })
})

describe('410 base_gone: the base commit was cleaned up (T102)', () => {
  const STORED = {
    [HEAD_KEY]: { v: 1, base: 39, folders: null, deleted: ['k77xq1'], conflicts: [] },
    [`${HEAD_KEY}.k3f9a2`]: AD_V2,
  }

  it.each([404, 410])('keeps the stored changes for download when the stored base answers %i', async (status) => {
    store(STORED)
    api.getBlueprintCommit.mockImplementation(({ path }: { path: { commit_id: number } }) =>
      Promise.resolve(path.commit_id === 39 ? failure(status) : reply(structuredClone(COMMITS[path.commit_id]))),
    )
    const ws = await loaded()
    expect(ws.status).toBe('base_gone')
    expect(ws.base).toBe(39)
    expect(ws.blueprints).toEqual({ k3f9a2: AD_V2 })
    expect(ws.deleted).toEqual(['k77xq1'])
    expect(stored()).toEqual(STORED)
    ws.downloadChanges()
    expect(download.saveJson.mock.calls.at(-1)![1]).toEqual({ base: 39, blueprints: { k3f9a2: AD_V2 }, deleted: ['k77xq1'], folders: {} })
  })

  it('can only be left by dropping the changes onto the server head', async () => {
    store(STORED)
    const ws = await loaded()
    expect(ws.status).toBe('base_gone')
    await ws.adoptCommit()
    expect(ws.status).toBe('ready')
    expect(ws.base).toBe(41)
    expect(ws.dirty).toBe(false)
    expect(stored()).toEqual({})
  })
})

describe('undo history by blueprint (T102)', () => {
  it('keeps a separate history per blueprint, the same one each time it is asked for', async () => {
    const ws = await loaded()
    ws.history('main').reset('m0')
    ws.history('main').record('m1', null)
    ws.history('k3f9a2').reset('a0')
    expect(ws.history('main')).toBe(ws.history('main'))
    expect(ws.history('k3f9a2').canUndo).toBe(false)
    expect(ws.history('main').canUndo).toBe(true)
    expect(ws.history('main').undo()).toBe('m0')
  })

  it('clears every history when the base moves', async () => {
    const ws = await loaded()
    ws.history('main').reset('m0')
    ws.history('main').record('m1', null)
    ws.history('k3f9a2').reset('a0')
    ws.history('k3f9a2').record('a1', null)
    await ws.adoptCommit(REF42)
    expect([ws.history('main').canUndo, ws.history('k3f9a2').canUndo]).toEqual([false, false])
    expect([ws.history('main').present, ws.history('k3f9a2').present]).toEqual(['', ''])
  })

  it('keeps the histories through changes that leave the base alone', async () => {
    const ws = await loaded()
    ws.history('main').reset('m0')
    ws.history('main').record('m1', null)
    ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
    ws.discard('k3f9a2')
    expect(ws.history('main').undo()).toBe('m0')
  })

  it('starts empty for another group', async () => {
    const ws = await loaded()
    ws.history('main').reset('m0')
    ws.history('main').record('m1', null)
    serveList(list(undefined))
    await ws.load(13, USER)
    expect(ws.history('main').canUndo).toBe(false)
  })
})
