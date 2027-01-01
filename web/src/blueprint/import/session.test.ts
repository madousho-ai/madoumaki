import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { computed } from 'vue'
import type { BlueprintList, BlueprintLlmUpstreamOptions, Bundle, Graph, ImportedBlueprintItem } from '../../api/gen/types.gen'
import { STATIC } from '../../mock/static'
import { connectionProblem, graphToFlow, knownEvents } from '../flow'
import { portLookup, portTable } from '../ports'
import { storageKey, useWorkspaceStore } from '../workspace'
import * as session from './session'
import type { ImportOptions, ImportResult, UpstreamRef } from './session'

// 导入只改工作区、不发任何请求：把生成的接口全换成桩，最后看一个都没被调
const api = vi.hoisted(() => ({}) as Record<string, ReturnType<typeof vi.fn>>)
vi.mock('../../api/gen/sdk.gen', async (orig) => {
  const real = await orig<Record<string, unknown>>()
  for (const k of Object.keys(real)) api[k] = vi.fn()
  return api
})

type Ws = ReturnType<typeof useWorkspaceStore>
const S = session

function imported(ws: Ws, bundle: Bundle, opts: ImportOptions): ImportResult {
  const r = S.importBundle(ws, bundle, opts)
  if ('error' in r) throw new Error(`refused: ${r.error}`)
  return r.result
}

// ---- 随机源：字符表 a–z0–9，取格子中点；每个字符连抽 length 次拼成一个键 / ID，抽完还被调用就抛错 ----
function charDraw(c: string): number {
  return ('abcdefghijklmnopqrstuvwxyz0123456789'.indexOf(c) + 0.5) / 36
}
function draws(chars: string[], length = 7): () => number {
  const queue = chars.flatMap((c) => Array.from({ length }, () => charDraw(c)))
  return () => {
    const r = queue.shift()
    if (r === undefined) throw new Error('random drawn more often than expected')
    return r
  }
}

const SCHEMA = STATIC.blueprint_options.schema_version
const ID = 'Q6RZ3WJ7KDN2XYMBTAHLVFPSGE'
const HEAD = storageKey(7, 12)

function g(nodes: unknown[], edges: Graph['edges'] = []): Graph {
  return { schema: SCHEMA, nodes: nodes as Graph['nodes'], edges }
}
const START = { id: 'start', kind: 'start', ref: '', pos: [0, 0], config: { event: 'message', inputs: [], enrich: {} } }

const UPSTREAMS: BlueprintLlmUpstreamOptions = {
  platform: [
    { id: 3, name: 'Jev', protocol: 'jev', allow_images: false, usable: true, reason: null, presets: [] },
    { id: 4, name: 'GPT', protocol: 'openai-compatible', allow_images: false, usable: true, reason: null, presets: [] },
  ],
  group: [{ id: 8, name: 'Own GPT', protocol: 'openai-compatible', allow_images: false, usable: true, reason: null }],
}
const P3: UpstreamRef = { kind: 'platform', id: 3 }
const P4: UpstreamRef = { kind: 'platform', id: 4 }
const G8: UpstreamRef = { kind: 'group', id: 8 }

// 本群的主蓝图：消息 → mmmmmm（决策 d1）→ m2（调用 call1）；进群事件的执行线空着
const MAIN = g(
  [
    { id: 'message', kind: 'event_source', pos: [0, 0], config: { enrich: {} } },
    { id: 'member_join', kind: 'event_source', pos: [0, 160], config: { enrich: {} } },
    { id: 'mmmmmm', kind: 'decision', ref: 'd1', pos: [240, 0], config: { questions: [], llm_upstream: P4 } },
    { id: 'm2', kind: 'call_blueprint', ref: 'call1', pos: [480, 0], config: { blueprint: 'k3f9a2' } },
  ],
  [
    { from: 'message', port: 'out', to: 'mmmmmm' },
    { from: 'mmmmmm', port: 'out', to: 'm2' },
  ],
)
const LOCAL_SUB = g([START])
const COMMITTED = {
  main: { name: '主蓝图', folder: null, graph: MAIN },
  k3f9a2: { name: '广告检测', folder: 'f1', graph: LOCAL_SUB },
  k77xq1: { name: '关键词回复', folder: null, graph: LOCAL_SUB },
}

// bundle 里的子蓝图：导出时去掉了决策节点的 LLM上游，只留协议；KV 键带导出时加的前缀
const G_AD = g([
  START,
  { id: 'd1x', kind: 'decision', ref: 'd1', pos: [240, 0], config: { questions: [], protocol: 'openai-compatible' } },
  { id: 'd2x', kind: 'decision', ref: 'd2', pos: [480, 0], config: { questions: [], protocol: 'anthropic-compatible' } },
  { id: 'kv1', kind: 'kv_write', ref: 'kvdb1', pos: [720, 0], config: { op: 'incr', key: 'antispam:ad:hits', amount: '1' } },
])
const G_WELCOME = g([START, { id: 'w1', kind: 'decision', ref: 'd1', pos: [240, 0], config: { questions: [] } }])
const G_PLAIN = g([START, { id: 'x1', kind: 'stop', ref: 's1', pos: [240, 0] }])

const SUBS: Bundle = {
  format: 'madoumaki.blueprints',
  version: 2,
  id: ID,
  kind: 'subs',
  kv_prefix: 'antispam:',
  blueprints: [
    { key: 'kb00001a', name: '广告检测', description: '拦广告', graph: G_AD },
    { key: 'kb00002b', name: 'Welcome', description: '欢迎新人', graph: G_WELCOME },
  ],
}

// 片段：n1（快捷判断 c1）→ n2（决策 d1）→ n5（决策 d2）→ n3（调用 call1）→ n4（发消息 a1），n6（打标签 l1）→ n4
const FRAGMENT_GRAPH = g(
  [
    { id: 'n1', kind: 'condition', ref: 'c1', pos: [100, 40], config: { expr: 'd1.answer == "d1" && d2.answer == "yes" && d10 == 1' } },
    { id: 'n2', kind: 'decision', ref: 'd1', pos: [340, 40], config: { questions: [], protocol: 'openai-compatible' } },
    { id: 'n5', kind: 'decision', ref: 'd2', pos: [580, 40], config: { questions: [], protocol: 'jev' } },
    { id: 'n3', kind: 'call_blueprint', ref: 'call1', pos: [820, 40], config: { blueprint: 'kb00001a' } },
    { id: 'n4', kind: 'send_message', ref: 'a1', pos: [1060, 40], config: { text: '{{ d1.answer }} / {{d2.answer}}' } },
    { id: 'n6', kind: 'add_labels', ref: 'l1', pos: [820, 200], config: { labels: ['ad'] } },
  ],
  [
    { from: 'n1', port: 'yes', to: 'n2' },
    { from: 'n2', port: 'out', to: 'n5' },
    { from: 'n5', port: 'out', to: 'n3' },
    { from: 'n3', port: 'out', to: 'n4' },
    { from: 'n6', port: 'out', to: 'n4' },
  ],
)
const FRAGMENT: Bundle = {
  format: 'madoumaki.blueprints',
  version: 2,
  id: ID,
  kind: 'fragment',
  blueprints: [{ key: 'kb00001a', name: '广告检测', description: '拦广告', graph: G_AD }],
  fragment: { event: 'message', graph: FRAGMENT_GRAPH },
}

const GROUP_ID = 'H2MZ7QKDW3RNXA5YBTCLVFPSGE'
const GROUP_MAIN = g(
  [
    { id: 'message', kind: 'event_source', pos: [0, 0], config: { enrich: {} } },
    { id: 'gc1', kind: 'call_blueprint', ref: 'call1', pos: [240, 0], config: { blueprint: 'kb00001a' } },
  ],
  [{ from: 'message', port: 'out', to: 'gc1' }],
)
const GROUP: Bundle = {
  format: 'madoumaki.blueprints',
  version: 2,
  id: GROUP_ID,
  kind: 'group',
  main: { name: '备份主蓝图', description: '整群备份', graph: GROUP_MAIN },
  folders: [{ key: 'fx01', name: '反垃圾' }],
  blueprints: [
    { key: 'kb00001a', name: '广告检测', description: '拦广告', folder: 'fx01', graph: G_PLAIN },
    { key: 'kb00003c', name: '关键词回复', description: '回复关键词', graph: G_PLAIN },
  ],
}

function list(over: Partial<BlueprintList> = {}): BlueprintList {
  return {
    blueprint_count: 3,
    blueprint_limit: 20,
    blueprint_limit_custom: false,
    blueprints: [],
    bypasses: [],
    folder_limit: 20,
    folders: [{ key: 'f1', name: '反垃圾' }],
    main_disabled: false,
    ...over,
  }
}

// 基础提交 41：主蓝图、广告检测（在 f1）、关键词回复；文件夹 f1「反垃圾」
function workspace(over: Partial<BlueprintList> = {}): Ws {
  const ws = useWorkspaceStore()
  ws.groupId = 12
  ws.userId = 7
  ws.status = 'ready'
  ws.base = 41
  ws.options = { ...STATIC.blueprint_options, llm_upstreams: UPSTREAMS }
  ws.list = list(over)
  ws.committed = structuredClone(COMMITTED)
  ws.committedFolders = { f1: '反垃圾' }
  ws.folders = { f1: '反垃圾' }
  return ws
}

const NONE = { kind: 'none' } as const
const source = (key: string, id = ID) => ({ id, key })

function untouched(ws: Ws) {
  expect([ws.blueprints, ws.deleted, ws.folders]).toEqual([{}, [], { f1: '反垃圾' }])
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
})

afterEach(() => {
  S.abandonImport()
  vi.restoreAllMocks()
})

describe('importing sub blueprints into the workspace', () => {
  it('adds them to the workspace only, under new keys, with their description and where they came from', () => {
    const ws = workspace()
    const r = imported(ws, SUBS, { folder: NONE, random: draws(['x', 'y']) })
    expect(r.keys).toEqual({ kb00001a: 'kxxxxxxx', kb00002b: 'kyyyyyyy' })
    expect(ws.blueprints).toEqual({
      kxxxxxxx: { name: '广告检测(2)', folder: null, description: '拦广告', bundle: source('kb00001a'), graph: G_AD },
      kyyyyyyy: { name: 'Welcome', folder: null, description: '欢迎新人', bundle: source('kb00002b'), graph: G_WELCOME },
    })
    expect(ws.committed).toEqual(COMMITTED)
    expect([ws.deleted, ws.folders, ws.changedKeys.sort()]).toEqual([[], { f1: '反垃圾' }, ['kxxxxxxx', 'kyyyyyyy']])
    expect(JSON.parse(localStorage.getItem(`${HEAD}.kxxxxxxx`) ?? 'null')).toEqual(ws.blueprints.kxxxxxxx)
    expect(Object.entries(api).filter(([, f]) => f.mock.calls.length > 0).map(([k]) => k)).toEqual([])
    expect(r.placing).toBe(false)
    expect(S.activeImport(12)).toBeNull()
  })

  it('keeps the KV keys as the bundle has them', () => {
    const ws = workspace()
    imported(ws, SUBS, { folder: NONE, random: draws(['x', 'y']) })
    expect((ws.view.kxxxxxxx.graph.nodes ?? []).find((n) => n.id === 'kv1')?.config).toEqual({ op: 'incr', key: 'antispam:ad:hits', amount: '1' })
  })

  it('draws a new key again while it is taken in the base commit, the workspace or by an earlier one of this import', () => {
    const ws = workspace()
    ws.committed = { ...ws.committed, kqqqqqqq: { name: '旧的', folder: null, graph: LOCAL_SUB } }
    ws.remove('kqqqqqqq')
    ws.setBlueprint('kxxxxxxx', { name: '本地新建', folder: null, graph: LOCAL_SUB })
    const r = imported(ws, SUBS, { folder: NONE, random: draws(['q', 'x', 'y', 'y', 'z']) })
    expect(r.keys).toEqual({ kb00001a: 'kyyyyyyy', kb00002b: 'kzzzzzzz' })
    expect(ws.deleted).toEqual(['kqqqqqqq'])
    expect(ws.view.kxxxxxxx.name).toBe('本地新建')
  })

  it('draws a new key again while it is taken by an untouched sub blueprint of the base commit', () => {
    const ws = workspace()
    ws.committed = { ...ws.committed, kqqqqqqq: { name: '旧的', folder: null, graph: LOCAL_SUB } }
    const r = imported(ws, { ...SUBS, blueprints: [SUBS.blueprints![1]] }, { folder: NONE, random: draws(['q', 'x']) })
    expect(r.keys).toEqual({ kb00002b: 'kxxxxxxx' })
    expect(ws.view.kqqqqqqq.name).toBe('旧的')
  })

  it('adds (2) to a name the group has, (3) once (2) is taken, cutting a long name to fit', () => {
    const ws = workspace()
    const long = '蓝'.repeat(32)
    ws.setBlueprint('kloc0001', { name: '广告检测(2)', folder: null, graph: LOCAL_SUB })
    ws.setBlueprint('kloc0002', { name: long, folder: null, graph: LOCAL_SUB })
    const bundle: Bundle = { ...SUBS, blueprints: [...SUBS.blueprints!, { key: 'kb00009z', name: long, description: '长', graph: G_PLAIN }] }
    imported(ws, bundle, { folder: NONE, random: draws(['x', 'y', 'z']) })
    expect(['kxxxxxxx', 'kyyyyyyy', 'kzzzzzzz'].map((k) => ws.view[k].name)).toEqual(['广告检测(3)', 'Welcome', `${'蓝'.repeat(29)}(2)`])
  })

  it('refuses once the base commit is gone, changing nothing', () => {
    const ws = workspace()
    ws.markBaseGone()
    expect(S.importBundle(ws, SUBS, { folder: NONE, random: draws([]) })).toEqual({ error: 'base_gone' })
    untouched(ws)
  })
})

describe('which folder the sub blueprints go into', () => {
  it('puts them into the folder picked', () => {
    const ws = workspace()
    const r = imported(ws, SUBS, { folder: { kind: 'existing', key: 'f1' }, random: draws(['x', 'y']) })
    expect([r.folder, ws.view.kxxxxxxx.folder, ws.view.kyyyyyyy.folder]).toEqual(['f1', 'f1', 'f1'])
    expect(ws.folders).toEqual({ f1: '反垃圾' })
  })

  it('makes a new folder for them, adding (2) to a folder name the group has', () => {
    const ws = workspace()
    // 新文件夹走工作区的 createFolder，它的键用 Math.random 抽
    vi.spyOn(Math, 'random').mockImplementation(draws(['w']))
    const r = imported(ws, SUBS, { folder: { kind: 'new', name: '反垃圾' }, random: draws(['x', 'y']) })
    expect(r.folder).toBe('fwwwwwww')
    expect(ws.folders).toEqual({ f1: '反垃圾', fwwwwwww: '反垃圾(2)' })
    expect([ws.view.kxxxxxxx.folder, ws.view.kyyyyyyy.folder]).toEqual(['fwwwwwww', 'fwwwwwww'])
  })

  it('puts them into no folder', () => {
    const ws = workspace()
    const r = imported(ws, SUBS, { folder: NONE, random: draws(['x', 'y']) })
    expect([r.folder, ws.view.kxxxxxxx.folder, ws.view.kyyyyyyy.folder]).toEqual([null, null, null])
  })

  it('refuses a new folder once the folders are full, changing nothing', () => {
    const ws = workspace({ folder_limit: 1 })
    expect(S.importBundle(ws, SUBS, { folder: { kind: 'new', name: '新的' }, random: draws(['x', 'y']) })).toEqual({ error: 'folders_full' })
    untouched(ws)
  })

  it('refuses a folder that is no longer there, changing nothing', () => {
    const ws = workspace()
    expect(S.importBundle(ws, SUBS, { folder: { kind: 'existing', key: 'fgone' }, random: draws(['x', 'y']) })).toEqual({ error: 'folder_gone' })
    untouched(ws)
  })
})

describe('LLM upstreams of imported decision nodes', () => {
  it('lists every decision node for the user to pick, offering the upstreams of its exported protocol, none when the group has none', () => {
    const ws = workspace()
    const r = imported(ws, SUBS, { folder: NONE, random: draws(['x', 'y']) })
    expect(r.needsUpstream).toEqual([
      { blueprint: 'kxxxxxxx', node: 'd1x', protocol: 'openai-compatible', choices: [P4, G8] },
      { blueprint: 'kxxxxxxx', node: 'd2x', protocol: 'anthropic-compatible', choices: [] },
      { blueprint: 'kyyyyyyy', node: 'w1', protocol: null, choices: [P3, P4, G8] },
    ])
  })
})

describe('importing a whole group', () => {
  it('asks to be confirmed first, changing nothing until then', () => {
    const ws = workspace()
    expect(S.importBundle(ws, GROUP, { folder: NONE, random: draws(['x', 'y']) })).toEqual({ error: 'confirm_needed' })
    expect(S.importBundle(ws, GROUP, { folder: NONE, confirmed: false, random: draws(['x', 'y']) })).toEqual({ error: 'confirm_needed' })
    untouched(ws)
  })

  it('deletes every sub blueprint, committed or not, and puts in the main blueprint, folders and sub blueprints of the bundle', () => {
    const ws = workspace()
    ws.setBlueprint('kloc0001', { name: '本地新建', folder: null, graph: LOCAL_SUB })
    const r = imported(ws, GROUP, { folder: NONE, confirmed: true, random: draws(['x', 'y']) })
    expect(r.keys).toEqual({ kb00001a: 'kxxxxxxx', kb00003c: 'kyyyyyyy' })
    expect([...ws.deleted].sort()).toEqual(['k3f9a2', 'k77xq1'])
    expect(Object.keys(ws.view).sort()).toEqual(['kxxxxxxx', 'kyyyyyyy', 'main'])
    expect(ws.folders).toEqual({ fx01: '反垃圾' })
    // 调用节点跟着子蓝图的新键改
    expect(ws.view.main).toEqual({
      name: '备份主蓝图',
      folder: null,
      description: '整群备份',
      graph: { ...GROUP_MAIN, nodes: GROUP_MAIN.nodes!.map((n) => (n.id === 'gc1' ? { ...n, config: { blueprint: 'kxxxxxxx' } } : n)) },
    })
    // 原来的子蓝图都删了，同名的不必加「(2)」
    expect(ws.view.kxxxxxxx).toEqual({ name: '广告检测', folder: 'fx01', description: '拦广告', bundle: source('kb00001a', GROUP_ID), graph: G_PLAIN })
    expect(ws.view.kyyyyyyy).toEqual({ name: '关键词回复', folder: null, description: '回复关键词', bundle: source('kb00003c', GROUP_ID), graph: G_PLAIN })
    expect(ws.committed).toEqual(COMMITTED)
  })
})

describe('importing the same bundle again', () => {
  const BEFORE: ImportedBlueprintItem[] = [{ bundle_key: 'kb00001a', id: 2, key: 'k3f9a2', name: '广告检测' }]

  it('asks whether to replace or keep a copy, changing nothing until then', () => {
    const ws = workspace()
    expect(S.importBundle(ws, FRAGMENT, { folder: NONE, imported: BEFORE, random: draws(['x']) })).toEqual({ error: 'again_needed' })
    untouched(ws)
    expect(S.activeImport(12)).toBeNull()
  })

  it('replaces only the graph of the sub blueprint imported before, and leaves the fragment in the main blueprint alone', () => {
    const ws = workspace()
    const bundle: Bundle = { ...FRAGMENT, blueprints: [...FRAGMENT.blueprints!, { key: 'kb00002b', name: 'Welcome', description: '欢迎新人', graph: G_WELCOME }] }
    const r = imported(ws, bundle, { folder: NONE, imported: BEFORE, again: 'replace', random: draws(['x']) })
    expect(r.replaced).toEqual(['k3f9a2'])
    expect(r.keys).toEqual({ kb00001a: 'k3f9a2', kb00002b: 'kxxxxxxx' })
    // 名字、文件夹、简介不动；带上 bundle，这次提交才算导入
    expect(ws.view.k3f9a2).toEqual({ ...COMMITTED.k3f9a2, graph: G_AD, bundle: source('kb00001a') })
    expect(ws.toBody().blueprints.k3f9a2.bundle).toEqual(source('kb00001a'))
    expect(ws.view.kxxxxxxx).toEqual({ name: 'Welcome', folder: null, description: '欢迎新人', bundle: source('kb00002b'), graph: G_WELCOME })
    expect(ws.view.main).toEqual(COMMITTED.main)
    expect([r.placing, S.activeImport(12)]).toEqual([false, null])
  })

  it('keeps a copy: everything as new, under new keys and names, with the fragment to place', () => {
    const ws = workspace()
    const r = imported(ws, FRAGMENT, { folder: NONE, imported: BEFORE, again: 'copy', random: draws(['x']) })
    expect([r.replaced, r.keys]).toEqual([[], { kb00001a: 'kxxxxxxx' }])
    expect(ws.view.k3f9a2).toEqual(COMMITTED.k3f9a2)
    expect(ws.view.kxxxxxxx).toEqual({ name: '广告检测(2)', folder: null, description: '拦广告', bundle: source('kb00001a'), graph: G_AD })
    expect(r.placing).toBe(true)
  })
})

describe('placing a main blueprint fragment', () => {
  function started(bundle: Bundle = FRAGMENT): Ws {
    const ws = workspace()
    imported(ws, bundle, { folder: NONE, random: draws(['x']) })
    return ws
  }
  // 抽 mmmmmm 撞主蓝图，第二次 pppppp 撞这次刚给 n1 的
  const IDS = ['m', 'p', 'p', 'q', 'r', 's', 't', 'u']

  it('waits to be placed, holding the fragment with its calls on the new keys, the main blueprint untouched', () => {
    const ws = started()
    expect(ws.view.main).toEqual(COMMITTED.main)
    expect(S.activeImport(12)).toEqual({
      groupId: 12,
      bundle: ID,
      event: 'message',
      graph: { ...FRAGMENT_GRAPH, nodes: FRAGMENT_GRAPH.nodes!.map((n) => (n.id === 'n3' ? { ...n, config: { blueprint: 'kxxxxxxx' } } : n)) },
    })
    expect(S.activeImport(13)).toBeNull()
  })

  it('puts the nodes where the user clicked under new IDs, with the edges between them, renaming refs the main blueprint has', () => {
    const ws = started()
    S.placeFragment(ws, [600, 300], draws(IDS, 6))
    expect(ws.view.main.graph).toEqual({
      schema: SCHEMA,
      nodes: [
        ...MAIN.nodes!,
        { id: 'pppppp', kind: 'condition', ref: 'c1', pos: [600, 300], config: { expr: 'd3.answer == "d1" && d2.answer == "yes" && d10 == 1' } },
        { id: 'qqqqqq', kind: 'decision', ref: 'd3', pos: [840, 300], config: { questions: [], protocol: 'openai-compatible' } },
        { id: 'rrrrrr', kind: 'decision', ref: 'd2', pos: [1080, 300], config: { questions: [], protocol: 'jev' } },
        { id: 'ssssss', kind: 'call_blueprint', ref: 'call2', pos: [1320, 300], config: { blueprint: 'kxxxxxxx' } },
        { id: 'tttttt', kind: 'send_message', ref: 'a1', pos: [1560, 300], config: { text: '{{ d3.answer }} / {{d2.answer}}' } },
        { id: 'uuuuuu', kind: 'add_labels', ref: 'l1', pos: [1320, 460], config: { labels: ['ad'] } },
      ],
      edges: [
        ...MAIN.edges!,
        { from: 'pppppp', port: 'yes', to: 'qqqqqq' },
        { from: 'qqqqqq', port: 'out', to: 'rrrrrr' },
        { from: 'rrrrrr', port: 'out', to: 'ssssss' },
        { from: 'ssssss', port: 'out', to: 'tttttt' },
        { from: 'uuuuuu', port: 'out', to: 'tttttt' },
      ],
    })
    expect(ws.changedKeys.sort()).toEqual(['kxxxxxxx', 'main'])
  })

  it('says the entries are the nodes with nothing on their execution input, the exits the empty execution outputs', () => {
    const placed = S.placeFragment(started(), [600, 300], draws(IDS, 6))
    expect(placed).toEqual({
      nodes: ['pppppp', 'qqqqqq', 'rrrrrr', 'ssssss', 'tttttt', 'uuuuuu'],
      entries: ['pppppp', 'uuuuuu'],
      exits: [
        { node: 'pppppp', port: 'no' },
        { node: 'ssssss', port: 'failed' },
        { node: 'tttttt', port: 'out' },
      ],
      events: { pppppp: 'message', qqqqqq: 'message', rrrrrr: 'message', ssssss: 'message', tttttt: 'message', uuuuuu: 'message' },
      needsUpstream: [
        { blueprint: 'main', node: 'qqqqqq', protocol: 'openai-compatible', choices: [P4, G8] },
        { blueprint: 'main', node: 'rrrrrr', protocol: 'jev', choices: [P3] },
      ],
    })
  })

  it('lets the fragment be wired only to an execution line of its event', () => {
    const ws = started()
    const placed = S.placeFragment(ws, [600, 300], draws(IDS, 6))!
    const table = portTable(ws.options)
    const flow = graphToFlow(ws.view.main.graph, table)
    const ports = portLookup(flow.nodes, table)
    const events = { ...knownEvents(flow.nodes, { mmmmmm: 'message', m2: 'message' }), ...placed.events }
    const wire = (source: string) => connectionProblem({ source, sourceHandle: 'out', target: 'pppppp', targetHandle: 'in' }, flow.edges, ports, { events })
    expect([wire('m2'), wire('member_join')]).toEqual([null, { code: 'event_mixed' }])
  })

  it('ties a fragment no event source reached to no event', () => {
    const ws = started({ ...FRAGMENT, fragment: { event: null, graph: FRAGMENT_GRAPH } })
    expect(S.placeFragment(ws, [0, 0], draws(['p', 'q', 'r', 's', 't', 'u'], 6))?.events).toEqual({})
  })

  it('places a fragment once, and none of another group', () => {
    const ws = started()
    expect(S.placeFragment(ws, [600, 300], draws(IDS, 6))?.nodes).toEqual(['pppppp', 'qqqqqq', 'rrrrrr', 'ssssss', 'tttttt', 'uuuuuu'])
    expect(S.activeImport(12)).toBeNull()
    expect(S.placeFragment(ws, [600, 300], draws([], 6))).toBeNull()
    const other = workspace()
    other.groupId = 13
    expect(S.placeFragment(other, [0, 0], draws([], 6))).toBeNull()
  })

  it('forgets the fragment when the import is given up, the sub blueprints staying in the workspace', () => {
    const ws = started()
    S.abandonImport()
    expect(S.activeImport(12)).toBeNull()
    expect(ws.view.kxxxxxxx.name).toBe('广告检测(2)')
    expect(ws.view.main).toEqual(COMMITTED.main)
  })

  it('keeps the fragment only in memory: a fresh module has none', async () => {
    started()
    vi.resetModules()
    const fresh = await import('./session')
    expect(fresh.activeImport(12)).toBeNull()
  })
})

describe('what the import preview is asked', () => {
  const kv = (id: string, kind: string, key: unknown) => ({ id, kind, ref: `kvdb${id}`, pos: [0, 0], config: { op: 'get', key } })

  it('lists the KV keys of every graph once, the ones with {{ as templates, skipping empty keys and other kinds', () => {
    const bundle: Bundle = {
      ...FRAGMENT,
      blueprints: [
        { key: 'kb00001a', name: 'a', description: '', graph: g([START, kv('1', 'kv_read', 'ad:hits'), kv('2', 'kv_write', 'user:{{ evt.user.id }}'), kv('3', 'kv_read', '')]) },
        { key: 'kb00002b', name: 'b', description: '', graph: g([kv('4', 'kv_write', 'ad:hits'), kv('5', 'kv_read', 7), { id: '6', kind: 'send_message', ref: 'a1', pos: [0, 0], config: { key: 'not:kv' } }]) },
      ],
      fragment: { event: 'message', graph: g([kv('7', 'kv_read', 'frag:count'), kv('8', 'kv_write', 'user:{{ evt.user.id }}')]) },
    }
    expect(S.bundleKvKeys(bundle)).toEqual({ kv_keys: ['ad:hits', 'frag:count'], kv_templates: ['user:{{ evt.user.id }}'] })
  })

  it('reads the main blueprint of a group bundle too', () => {
    const bundle: Bundle = { ...GROUP, main: { ...GROUP.main!, graph: g([kv('1', 'kv_read', 'main:key')]) } }
    expect(S.bundleKvKeys(bundle)).toEqual({ kv_keys: ['main:key'], kv_templates: [] })
  })

  it('asks about the bundle ID, every sub blueprint key in it and its KV keys', () => {
    expect(S.previewBody(SUBS)).toEqual({ bundle_id: ID, keys: ['kb00001a', 'kb00002b'], kv_keys: ['antispam:ad:hits'], kv_templates: [] })
    expect(S.previewBody({ ...FRAGMENT, blueprints: [] })).toEqual({ bundle_id: ID, keys: [], kv_keys: [], kv_templates: [] })
  })
})

describe('upstreamChoices', () => {
  it('offers the platform upstreams of the protocol first, then the group ones', () => {
    const upstreams: BlueprintLlmUpstreamOptions = {
      platform: [{ id: 9, name: 'GPT', protocol: 'openai-compatible', allow_images: false, usable: true, reason: null, presets: [] }],
      group: [{ id: 1, name: 'Own GPT', protocol: 'openai-compatible', allow_images: false, usable: true, reason: null }],
    }
    expect(S.upstreamChoices(upstreams, 'openai-compatible')).toEqual([{ kind: 'platform', id: 9 }, { kind: 'group', id: 1 }])
    expect(S.upstreamChoices(UPSTREAMS, 'jev')).toEqual([P3])
  })

  it('offers every upstream without a protocol, none of another protocol, none when there are no upstreams', () => {
    expect(S.upstreamChoices(UPSTREAMS, null)).toEqual([P3, P4, G8])
    expect(S.upstreamChoices(UPSTREAMS, 'anthropic-compatible')).toEqual([])
    expect(S.upstreamChoices(undefined, 'jev')).toEqual([])
  })
})

describe('the pending fragment is reactive', () => {
  it('lets a computed follow it into and out of the import mode', () => {
    const ws = workspace()
    const pending = computed(() => S.activeImport(12))
    expect(pending.value).toBeNull()
    imported(ws, FRAGMENT, { folder: NONE, random: draws(['x']) })
    expect([pending.value?.groupId, pending.value?.bundle, pending.value?.event]).toEqual([12, ID, 'message'])
    S.abandonImport()
    expect(pending.value).toBeNull()
  })
})

describe('which earlier imports count', () => {
  const both: ImportedBlueprintItem[] = [
    { bundle_key: 'kb00001a', id: 2, key: 'k3f9a2', name: '广告检测' },
    { bundle_key: 'kb00002b', id: 3, key: 'k77xq1', name: '关键词回复' },
  ]

  it('does not ask about a sub blueprint that is not in this bundle', () => {
    const ws = workspace()
    const r = imported(ws, { ...SUBS, blueprints: [SUBS.blueprints![1]] }, { folder: NONE, imported: [both[0]], random: draws(['x']) })
    expect(r.keys).toEqual({ kb00002b: 'kxxxxxxx' })
    expect(S.importBundle(workspace(), { ...SUBS, blueprints: [SUBS.blueprints![1]] }, { folder: NONE, imported: both, random: draws(['y']) })).toEqual({ error: 'again_needed' })
  })

  it('does not ask once the sub blueprint imported before has been deleted from the workspace', () => {
    const ws = workspace()
    ws.remove('k3f9a2')
    const r = imported(ws, SUBS, { folder: NONE, imported: [both[0]], random: draws(['x', 'y']) })
    expect([r.keys, r.replaced]).toEqual([{ kb00001a: 'kxxxxxxx', kb00002b: 'kyyyyyyy' }, []])
    expect(ws.view.kxxxxxxx.name).toBe('广告检测')
  })

  it('makes the deleted one anew while replacing the one still there', () => {
    const ws = workspace()
    ws.remove('k77xq1')
    const r = imported(ws, SUBS, { folder: NONE, imported: both, again: 'replace', random: draws(['x']) })
    expect([r.keys, r.replaced]).toEqual([{ kb00001a: 'k3f9a2', kb00002b: 'kxxxxxxx' }, ['k3f9a2']])
    expect(ws.view.kxxxxxxx).toEqual({ name: 'Welcome', folder: null, description: '欢迎新人', bundle: source('kb00002b'), graph: G_WELCOME })
    expect(ws.deleted).toEqual(['k77xq1'])
  })

  it('never asks about a group bundle, which replaces everything anyway', () => {
    const ws = workspace()
    const r = imported(ws, GROUP, { folder: NONE, confirmed: true, imported: both, random: draws(['x', 'y']) })
    expect([r.keys, r.replaced]).toEqual([{ kb00001a: 'kxxxxxxx', kb00003c: 'kyyyyyyy' }, []])
  })
})

// 入口 → 中间 → 末端 → 又调回入口；入口还调用一张 bundle 里没有的；无关 谁也不调
const call = (id: string, to: string) => ({ id, kind: 'call_blueprint', ref: `call${id}`, pos: [240, 0], config: { blueprint: to } })
const CHAIN: Bundle = {
  format: 'madoumaki.blueprints',
  version: 2,
  id: ID,
  kind: 'subs',
  blueprints: [
    { key: 'kb00001a', name: '入口', description: '', graph: g([START, call('c1', 'kb00002b'), call('c2', 'kmissing')]) },
    { key: 'kb00002b', name: '中间', description: '', graph: g([START, call('c3', 'kb00003c')]) },
    { key: 'kb00003c', name: '末端', description: '', graph: g([START, call('c4', 'kb00001a')]) },
    { key: 'kb00004d', name: '无关', description: '', graph: G_PLAIN },
  ],
}
const callsOf = (graph: Graph) => (graph.nodes ?? []).filter((n) => n.kind === 'call_blueprint').map((n) => (n.config as { blueprint: string }).blueprint)

describe('pulledIn: the sub blueprints a pick calls without picking them', () => {
  it('follows the calls through every sub blueprint pulled in, naming the one that calls it', () => {
    expect([...S.pulledIn(CHAIN, { keys: ['kb00001a'], fragment: false })]).toEqual([
      ['kb00002b', 'kb00001a'],
      ['kb00003c', 'kb00002b'],
    ])
  })

  it('goes round a loop of calls once, back to the sub blueprint it started from', () => {
    expect([...S.pulledIn(CHAIN, { keys: ['kb00002b'], fragment: false })]).toEqual([
      ['kb00003c', 'kb00002b'],
      ['kb00001a', 'kb00003c'],
    ])
  })

  it('leaves out what is picked anyway, and calls to sub blueprints the bundle does not have', () => {
    expect([...S.pulledIn(CHAIN, { keys: ['kb00001a', 'kb00003c'], fragment: false })]).toEqual([['kb00002b', 'kb00001a']])
  })

  it('pulls in nothing for a sub blueprint that calls none, or for a key the bundle does not have', () => {
    expect([...S.pulledIn(CHAIN, { keys: ['kb00004d'], fragment: false })]).toEqual([])
    expect([...S.pulledIn(CHAIN, { keys: ['knope'], fragment: false })]).toEqual([])
    expect([...S.pulledIn(CHAIN, { keys: [], fragment: false })]).toEqual([])
  })

  it('pulls in what the fragment calls only when the fragment is picked, with no sub blueprint as the caller', () => {
    expect([...S.pulledIn(FRAGMENT, { keys: [], fragment: true })]).toEqual([['kb00001a', null]])
    expect([...S.pulledIn(FRAGMENT, { keys: [], fragment: false })]).toEqual([])
  })

  it('names the fragment as the caller before a sub blueprint calling the same one', () => {
    const bundle: Bundle = { ...FRAGMENT, blueprints: [...FRAGMENT.blueprints!, { key: 'kb00002b', name: '也调广告检测', description: '', graph: g([START, call('c1', 'kb00001a')]) }] }
    expect([...S.pulledIn(bundle, { keys: ['kb00002b'], fragment: true })]).toEqual([['kb00001a', null]])
    expect([...S.pulledIn(bundle, { keys: ['kb00002b'], fragment: false })]).toEqual([['kb00001a', 'kb00002b']])
  })

  it('does not count the main blueprint of a group bundle as a caller', () => {
    expect([...S.pulledIn(GROUP, { keys: [], fragment: true })]).toEqual([])
  })
})

describe('narrow: the part of a bundle that is imported', () => {
  it('keeps a group bundle’s picked sub blueprints only, as a bundle of sub blueprints without their folders', () => {
    expect(S.narrow(GROUP, { keys: ['kb00001a'], fragment: false })).toStrictEqual({
      format: 'madoumaki.blueprints',
      version: 2,
      id: GROUP_ID,
      kind: 'subs',
      blueprints: [{ key: 'kb00001a', name: '广告检测', description: '拦广告', graph: G_PLAIN }],
    })
  })

  it('adds what is pulled in, in the order of the bundle', () => {
    expect(S.narrow(CHAIN, { keys: ['kb00003c', 'kb00004d'], fragment: false }).blueprints?.map((b) => b.key)).toEqual(['kb00001a', 'kb00002b', 'kb00003c', 'kb00004d'])
  })

  it('keeps the fragment when it is picked, and the KV prefix', () => {
    const bundle: Bundle = { ...FRAGMENT, kv_prefix: 'antispam:' }
    expect(S.narrow(bundle, { keys: [], fragment: true })).toStrictEqual({
      format: 'madoumaki.blueprints',
      version: 2,
      id: ID,
      kind: 'fragment',
      blueprints: [{ key: 'kb00001a', name: '广告检测', description: '拦广告', graph: G_AD }],
      fragment: { event: 'message', graph: FRAGMENT_GRAPH },
      kv_prefix: 'antispam:',
    })
  })

  it('makes a fragment bundle without its fragment a bundle of sub blueprints', () => {
    expect(S.narrow(FRAGMENT, { keys: ['kb00001a'], fragment: false })).toStrictEqual({
      format: 'madoumaki.blueprints',
      version: 2,
      id: ID,
      kind: 'subs',
      blueprints: [{ key: 'kb00001a', name: '广告检测', description: '拦广告', graph: G_AD }],
    })
  })

  it('never makes a fragment of a bundle of sub blueprints or a group', () => {
    expect([S.narrow(SUBS, { keys: ['kb00002b'], fragment: true }).kind, S.narrow(GROUP, { keys: ['kb00003c'], fragment: true }).kind]).toEqual(['subs', 'subs'])
  })
})

describe('importing part of a bundle', () => {
  it('takes picked sub blueprints of a group without confirming, leaving the main blueprint, folders and the other sub blueprints alone', () => {
    const ws = workspace()
    const r = imported(ws, GROUP, { folder: { kind: 'existing', key: 'f1' }, pick: { keys: ['kb00001a'], fragment: false }, random: draws(['x']) })
    expect([r.keys, r.folder, r.replaced, r.placing]).toEqual([{ kb00001a: 'kxxxxxxx' }, 'f1', [], false])
    expect(ws.blueprints).toEqual({ kxxxxxxx: { name: '广告检测(2)', folder: 'f1', description: '拦广告', bundle: source('kb00001a', GROUP_ID), graph: G_PLAIN } })
    expect([ws.view.main, ws.view.k3f9a2, ws.view.k77xq1]).toEqual([COMMITTED.main, COMMITTED.k3f9a2, COMMITTED.k77xq1])
    expect([ws.deleted, ws.folders]).toEqual([[], { f1: '反垃圾' }])
  })

  it('brings along every sub blueprint the picked one calls, its calls on the new keys', () => {
    const ws = workspace()
    const r = imported(ws, CHAIN, { folder: NONE, pick: { keys: ['kb00001a'], fragment: false }, random: draws(['x', 'y', 'z']) })
    expect(r.keys).toEqual({ kb00001a: 'kxxxxxxx', kb00002b: 'kyyyyyyy', kb00003c: 'kzzzzzzz' })
    expect(Object.keys(ws.blueprints).sort()).toEqual(['kxxxxxxx', 'kyyyyyyy', 'kzzzzzzz'])
    expect(['kxxxxxxx', 'kyyyyyyy', 'kzzzzzzz'].map((k) => callsOf(ws.view[k].graph))).toEqual([['kyyyyyyy', 'kmissing'], ['kzzzzzzz'], ['kxxxxxxx']])
  })

  it('leaves the fragment out when it is not picked, with nothing to place', () => {
    const ws = workspace()
    const r = imported(ws, FRAGMENT, { folder: NONE, pick: { keys: ['kb00001a'], fragment: false }, random: draws(['x']) })
    expect([r.keys, r.placing, S.activeImport(12)]).toEqual([{ kb00001a: 'kxxxxxxx' }, false, null])
    expect(ws.view.main).toEqual(COMMITTED.main)
  })

  it('brings along what a picked fragment calls, with the fragment to place', () => {
    const ws = workspace()
    const r = imported(ws, FRAGMENT, { folder: NONE, pick: { keys: [], fragment: true }, random: draws(['x']) })
    expect([r.keys, r.placing]).toEqual([{ kb00001a: 'kxxxxxxx' }, true])
    expect(callsOf(S.activeImport(12)!.graph)).toEqual(['kxxxxxxx'])
  })

  describe('imported before', () => {
    const BEFORE: ImportedBlueprintItem[] = [{ bundle_key: 'kb00001a', id: 2, key: 'k3f9a2', name: '广告检测' }]

    it('does not ask about a sub blueprint imported before that is not picked', () => {
      const ws = workspace()
      const r = imported(ws, SUBS, { folder: NONE, imported: BEFORE, pick: { keys: ['kb00002b'], fragment: false }, random: draws(['x']) })
      expect([r.keys, r.replaced]).toEqual([{ kb00002b: 'kxxxxxxx' }, []])
      expect(ws.view.k3f9a2).toEqual(COMMITTED.k3f9a2)
    })

    it('asks about a picked one, and replaces it when told to', () => {
      expect(S.importBundle(workspace(), SUBS, { folder: NONE, imported: BEFORE, pick: { keys: ['kb00001a'], fragment: false }, random: draws([]) })).toEqual({ error: 'again_needed' })
      const ws = workspace()
      const r = imported(ws, SUBS, { folder: NONE, imported: BEFORE, again: 'replace', pick: { keys: ['kb00001a'], fragment: false }, random: draws([]) })
      expect([r.keys, r.replaced]).toEqual([{ kb00001a: 'k3f9a2' }, ['k3f9a2']])
    })

    it('asks about a picked sub blueprint of a group bundle, which no longer replaces everything', () => {
      const ws = workspace()
      expect(S.importBundle(ws, GROUP, { folder: NONE, imported: BEFORE, pick: { keys: ['kb00001a'], fragment: false }, random: draws([]) })).toEqual({ error: 'again_needed' })
      untouched(ws)
    })
  })
})
