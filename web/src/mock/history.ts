import type {
  BlueprintCommitDiff,
  BlueprintDiffItem,
  BlueprintEdgeDiff,
  BlueprintFieldChange,
  BlueprintFolderDiff,
  BlueprintHistoryEntry,
  BlueprintNodeDiff,
  CommittedBlueprint,
  Graph,
  RootRef,
} from '../api/gen/types.gen'
import * as fx from './fixtures'

type Node = NonNullable<Graph['nodes']>[number]
type Edge = NonNullable<Graph['edges']>[number]

const BOB: RootRef = { telegram_id: 222, display_name: 'Bob' }
const ALICE: RootRef = { telegram_id: 111, display_name: 'Alice' }

// 群 12 的历史：10 是第一次提交，11 早已清理（12 的父提交不在了），41 是现在的 head。
// 早于 GC_BEFORE 的提交在「清理」里算作可以删掉
export const FIRST_COMMIT_ID = 10
export const GONE_COMMIT_ID = 11
export const GC_BEFORE = 20
// 回到这一版会因为它调用的LLM上游已被删掉而 422，带上可以修的工作区
export const RESTORE_INVALID_COMMIT_ID = 15
export const RESTORED_FROM_ID = 37

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
const minutesAgo = (m: number) => new Date(Date.UTC(2026, 11, 22, 10) - m * 60_000).toISOString()

const MACRO_NODES = new Set(['q1', 'sw1', 'h1', 'rp1', fx.CALL_NODE_ID, 'r4'])

// 37（以及回到 37 的 40）的调用节点还没接「失败」输出：演示子蓝图里没接住的失败（traces.ts 的 task22）
function withoutCall(g: Graph, call: boolean): Graph {
  const drop = call ? MACRO_NODES : new Set(['q1', 'sw1', 'h1', 'rp1', 'r4'])
  const nodes = (g.nodes ?? []).filter((n) => !drop.has(n.id ?? ''))
  const edges = (g.edges ?? []).filter((e) => !drop.has(e.from) && !drop.has(e.to))
  edges.unshift({ from: 'message', port: 'out', to: call ? 'k1' : fx.CALL_NODE_ID })
  return clone({ ...g, nodes, edges })
}

function node(g: Graph, id: string): Node {
  const n = (g.nodes ?? []).find((x) => x.id === id)
  if (!n) throw new Error(`no node ${id}`)
  return n
}

type Edit = (bs: Map<string, CommittedBlueprint>, folders: fx.MockCommit['folders']) => void
interface Step {
  id: number
  by?: RootRef
  message?: string
  kind?: BlueprintHistoryEntry['kind']
  restoredFrom?: number
  mine?: boolean
  edit: Edit
}

function must<T>(v: T | undefined): T {
  if (v === undefined) throw new Error('mock history is inconsistent')
  return v
}

const main = (bs: Map<string, CommittedBlueprint>) => must(bs.get('main')).graph

function steps(): Step[] {
  const out: Step[] = []
  for (let id = 12; id <= 33; id++) {
    const i = id - 12
    if (i % 3 === 0) out.push({ id, message: '调一下广告阈值', edit: (bs) => (node(main(bs), 'c0').config = { expr: `d1.ad.prob >= 0.${String(6 + (i % 4))}` }) })
    else if (i % 3 === 1) out.push({ id, by: BOB, message: '', edit: (bs) => (node(main(bs), 'w1').pos = [260 + i * 4, 420]) })
    else out.push({ id, message: '改欢迎词', edit: (bs) => (((node(main(bs), 'w1').config as { text: string }).text = `欢迎新朋友（第 ${String(i)} 版）`)) })
  }
  out.push({ id: 34, message: '新人多一个标签', edit: (bs) => (node(main(bs), 'l1').config = { labels: ['新人', '欢迎'] }) })
  out.push({ id: 35, by: BOB, message: '标签换个顺序', edit: (bs) => (node(main(bs), 'l1').config = { labels: ['欢迎', '新人'] }) })
  out.push({
    id: 36,
    kind: 'import',
    message: '导入「入群与举报」',
    edit: (bs) => {
      bs.set(fx.UNCALLED_SUB_KEY, { id: 7, key: fx.UNCALLED_SUB_KEY, is_main: false, name: '入群欢迎词', folder: null, version: 0, graph: clone(fx.UNCALLED_SUB_GRAPH) })
      bs.set(fx.BROKEN_SUB_KEY, { id: 8, key: fx.BROKEN_SUB_KEY, is_main: false, name: '旧的举报处理', folder: null, version: 0, graph: clone(fx.BROKEN_SUB_GRAPH) })
    },
  })
  out.push({
    id: 37,
    message: '加广告检测子蓝图',
    edit: (bs, folders) => {
      folders.push(fx.SUB_FOLDER)
      bs.set(fx.AD_SUB_KEY, { id: fx.AD_BLUEPRINT_ID, key: fx.AD_SUB_KEY, is_main: false, name: '广告检测', folder: fx.SUB_FOLDER.key, version: 0, graph: clone(fx.AD_SUB_GRAPH) })
      const m = must(bs.get('main'))
      m.graph = withoutCall(fx.MAIN_GRAPH, false)
      node(m.graph, 'l1').config = { labels: ['新人'] }
    },
  })
  out.push({ id: 38, kind: 'merge', mine: true, by: BOB, message: '合并 Bob 的改动', edit: (bs) => (must(bs.get(fx.AD_SUB_KEY)).name = '广告检测（试）') })
  out.push({
    id: 39,
    message: '先停掉广告检测',
    edit: (bs) => {
      must(bs.get(fx.AD_SUB_KEY)).name = '广告检测'
      const m = must(bs.get('main'))
      m.graph = withoutCall(m.graph, true)
    },
  })
  out.push({ id: 40, kind: 'restore', restoredFrom: RESTORED_FROM_ID, message: '', edit: () => undefined })
  out.push({
    id: fx.HEAD_COMMIT_ID,
    message: '加快捷条件和分流，入群欢迎词放进「欢迎」',
    edit: (bs, folders) => {
      must(bs.get('main')).graph = clone(fx.MAIN_GRAPH)
      folders.push(fx.WELCOME_FOLDER)
      must(bs.get(fx.UNCALLED_SUB_KEY)).folder = fx.WELCOME_FOLDER.key
    },
  })
  return out
}

function commitOf(prev: fx.MockCommit | null, bs: Map<string, CommittedBlueprint>, folders: fx.MockCommit['folders'], s: Omit<Step, 'edit'>, at: string): fx.MockCommit {
  const before = new Map((prev?.blueprints ?? []).map((b) => [b.key, b]))
  const changed: string[] = []
  for (const [k, b] of bs) {
    const o = before.get(k)
    // 名字、文件夹不进版本，但算进 changed
    b.version = o && same(o.graph, b.graph) ? o.version : (o?.version ?? 0) + 1
    if (o?.name !== b.name || o.folder !== b.folder || o.version !== b.version) changed.push(k)
  }
  for (const k of before.keys()) if (!bs.has(k)) changed.push(k)
  const by = s.by ?? ALICE
  return {
    ref: { id: s.id, changed, committed_by: by, created_at: at },
    blueprints: [...bs.values()],
    folders,
    parent: prev?.ref.id ?? null,
    kind: s.kind ?? 'normal',
    message: s.message ?? '',
    restored_from: s.restoredFrom ?? null,
    ...(s.mine ? { mine: { id: s.id, kind: 'mine', changed, committed_by: fx.ME_REF, created_at: at, message: '我这边改了子蓝图名字', restored_from: null } } : {}),
  }
}

export function demoHistory(): fx.MockCommit[] {
  const first = new Map<string, CommittedBlueprint>([
    ['main', { id: fx.BLUEPRINT_ID, key: 'main', is_main: true, name: fx.MAIN_KEY_NAME, folder: null, version: 0, graph: withoutCall(fx.MAIN_GRAPH, true) }],
  ])
  const out: fx.MockCommit[] = [commitOf(null, first, [], { id: FIRST_COMMIT_ID, message: '第一版：判广告、删封' }, minutesAgo(60 * 24 * 40))]
  const all = steps()
  all.forEach((s, i) => {
    const prev = out[out.length - 1]
    const src = s.restoredFrom !== undefined ? must(out.find((c) => c.ref.id === s.restoredFrom)) : prev
    const bs = new Map(clone(src.blueprints).map((b) => [b.key, b]))
    const folders = clone(src.folders)
    s.edit(bs, folders)
    const c = commitOf(prev, bs, folders, s, minutesAgo((all.length - i) * 60 * 20))
    // 12 的父提交 11 已被清理
    if (s.id === 12) c.parent = GONE_COMMIT_ID
    out.push(c)
  })
  return out
}

export function entryOf(c: fx.MockCommit): BlueprintHistoryEntry {
  return { ...c.ref, kind: c.kind ?? 'normal', message: c.message ?? '', restored_from: c.restored_from ?? null, ...(c.mine ? { mine: c.mine } : {}) }
}

function fields(a: Record<string, unknown>, b: Record<string, unknown>, keys: string[]): BlueprintFieldChange[] {
  const out: BlueprintFieldChange[] = []
  for (const k of keys) {
    const x = a[k]
    const y = b[k]
    if (same(x, y)) continue
    const f: BlueprintFieldChange = { field: k, before: x, after: y }
    if (k === 'pos') f.position = true
    if (Array.isArray(x) && Array.isArray(y) && x.length === y.length && same([...x].map(String).sort(), [...y].map(String).sort())) f.order = true
    out.push(f)
  }
  return out
}

function flat(n: Node): Record<string, unknown> {
  const out: Record<string, unknown> = { name: n.name, description: n.description, ref: n.ref, pos: n.pos }
  for (const [k, v] of Object.entries((n.config ?? {}) as Record<string, unknown>)) out[`config.${k}`] = v
  for (const [k, v] of Object.entries(n.inputs ?? {})) out[`inputs.${k}`] = v
  return out
}

function graphDiff(a: Graph | undefined, b: Graph | undefined): { nodes: BlueprintNodeDiff[]; edges: BlueprintEdgeDiff[] } {
  const an = new Map((a?.nodes ?? []).map((n) => [n.id ?? '', n]))
  const bn = new Map((b?.nodes ?? []).map((n) => [n.id ?? '', n]))
  const nodes: BlueprintNodeDiff[] = []
  for (const [id, n] of bn) {
    const o = an.get(id)
    if (!o) nodes.push({ id, kind: n.kind, change: 'added', fields: [] })
    else {
      const fa = flat(o)
      const fb = flat(n)
      const f = fields(fa, fb, [...new Set([...Object.keys(fa), ...Object.keys(fb)])])
      if (f.length) nodes.push({ id, kind: n.kind, change: 'changed', fields: f })
    }
  }
  for (const [id, n] of an) if (!bn.has(id)) nodes.push({ id, kind: n.kind, change: 'removed', fields: [] })
  const key = (e: Edge) => `${e.from}\u0000${e.port}`
  const ae = new Map((a?.edges ?? []).map((e) => [key(e), e]))
  const be = new Map((b?.edges ?? []).map((e) => [key(e), e]))
  const edges: BlueprintEdgeDiff[] = []
  for (const [k, e] of be) {
    const o = ae.get(k)
    if (!o) edges.push({ from: e.from, port: e.port, change: 'added', before: null, after: e.to })
    else if (o.to !== e.to) edges.push({ from: e.from, port: e.port, change: 'changed', before: o.to, after: e.to })
  }
  for (const [k, e] of ae) if (!be.has(k)) edges.push({ from: e.from, port: e.port, change: 'removed', before: e.to, after: null })
  return { nodes, edges }
}

// 节点、连线、字段、只挪位置、列表顺序、文件夹、蓝图增删改名都从两次提交的内容现算
export function diffOf(commits: fx.MockCommit[], c: fx.MockCommit): BlueprintCommitDiff {
  const parent = c.parent ?? null
  const p = parent === null ? null : (commits.find((x) => x.ref.id === parent) ?? null)
  const before = new Map((p?.blueprints ?? []).map((b) => [b.key, b]))
  const after = new Map(c.blueprints.map((b) => [b.key, b]))
  const blueprints: BlueprintDiffItem[] = []
  for (const [k, b] of after) {
    const o = before.get(k)
    const g = graphDiff(o?.graph, b.graph)
    if (!o) blueprints.push({ key: k, change: 'added', fields: [], ...g })
    else {
      const f = fields({ name: o.name, folder: o.folder }, { name: b.name, folder: b.folder }, ['name', 'folder'])
      if (f.length || g.nodes.length || g.edges.length) blueprints.push({ key: k, change: 'changed', fields: f, ...g })
    }
  }
  for (const [k, o] of before) if (!after.has(k)) blueprints.push({ key: k, change: 'removed', fields: [], ...graphDiff(o.graph, undefined) })
  const af = new Map((p?.folders ?? []).map((f) => [f.key, f.name]))
  const bf = new Map(c.folders.map((f) => [f.key, f.name]))
  const folders: BlueprintFolderDiff[] = []
  for (const [k, n] of bf) {
    const o = af.get(k)
    if (o === undefined) folders.push({ key: k, change: 'added', before: null, after: n })
    else if (o !== n) folders.push({ key: k, change: 'changed', before: o, after: n })
  }
  for (const [k, o] of af) if (!bf.has(k)) folders.push({ key: k, change: 'removed', before: o, after: null })
  return { commit: c.ref, parent, parent_gone: parent !== null && !p, blueprints, folders }
}
