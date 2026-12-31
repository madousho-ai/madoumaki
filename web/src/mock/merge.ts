import type { CommittedBlueprint, Graph, MergeConflictError, MergeConflictItem, MergeRenamed, WorkspaceBlueprintBody, WorkspaceBody } from '../api/gen/types.gen'
import * as fx from './fixtures'
import { STATIC } from './static'

// 「演示冲突」「演示合并超限」：mock 不做三方合并，只在 head 上替 Bob 写一个提交，再交回一份写死的「合到一半」。
// 工作区里每条冲突的路径上放的是 mine 的值（前端靠「现在的值还等于 mine」判断没处理），所以 mine 有一部分是替用户编的
export const MERGE_DEMO_NAMES = { conflict: '演示冲突', tooMany: '演示合并超限' } as const
export type MergeDemo = keyof typeof MERGE_DEMO_NAMES

const BOB = { telegram_id: 222, display_name: 'Bob' }
const BY = { id: BOB.telegram_id, name: BOB.display_name }

type Node = NonNullable<Graph['nodes']>[number]

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T

export function mergeDemoOf(body: WorkspaceBody & { message?: string }): MergeDemo | null {
  const names = Object.values(body.blueprints).map((b) => b.name)
  // 提交说明里含触发词就算；蓝图名要完全相同，免得改名时误触
  for (const [k, n] of Object.entries(MERGE_DEMO_NAMES)) if ((body.message ?? '').includes(n) || names.includes(n)) return k as MergeDemo
  return null
}

// head 里这张子蓝图故意坏着（演示检查结果）；合并里我保留下来的那份是修好的，处理完冲突就能提交
function repaired(g: Graph): Graph {
  const out = clone(g)
  out.nodes = (out.nodes ?? []).map((n) => (n.kind === 'delete_message' && !n.inputs?.message ? { ...n, inputs: { ...n.inputs, message: { ref: 'evt.message' } } } : n))
  return out
}

function node(g: Graph, id: string): Node | undefined {
  return (g.nodes ?? []).find((n) => n.id === id)
}

function setConfig(g: Graph, id: string, config: object) {
  g.nodes = (g.nodes ?? []).map((n) => (n.id === id ? ({ ...n, config } as Node) : n))
}

function cfg(n: Node | undefined): Record<string, unknown> {
  return n?.config ?? {}
}

const SUB_GRAPH: Graph = { schema: STATIC.blueprint_options.schema_version, nodes: [{ id: 'start', kind: 'start', ref: '', pos: [0, 0], config: { event: 'message', inputs: [], enrich: {} } }], edges: [] }

function condition(id: string, ref: string, pos: [number, number]): Node {
  return { id, kind: 'condition', name: '临时条件', ref, pos, config: { expr: 'true' } }
}

const asBody = (b: CommittedBlueprint): WorkspaceBlueprintBody => ({ name: b.name, folder: b.folder, graph: clone(b.graph) })

function commitOf(id: number, head: fx.MockCommit, blueprints: CommittedBlueprint[], folders: fx.MockCommit['folders'], message: string): fx.MockCommit {
  const before = new Map(head.blueprints.map((b) => [b.key, b]))
  const out = blueprints.map((b) => {
    const o = before.get(b.key)
    return { ...b, version: o && JSON.stringify(o.graph) === JSON.stringify(b.graph) ? o.version : (o?.version ?? 0) + 1 }
  })
  const changed = [...out.filter((b) => { const o = before.get(b.key); return o ? o.version !== b.version || o.name !== b.name || o.folder !== b.folder : true }).map((b) => b.key), ...[...before.keys()].filter((k) => !out.some((b) => b.key === k))]
  const at = new Date().toISOString()
  return { ref: { id, changed, committed_by: BOB, created_at: at }, blueprints: out, folders, parent: head.ref.id, kind: 'normal', message, restored_from: null }
}

function response(commit: fx.MockCommit, conflicts: MergeConflictItem[], renamed: MergeRenamed[], issues: MergeConflictError['issues'], workspace: WorkspaceBody): MergeConflictError {
  return { title: 'Conflict', status: 409, head: { id: commit.ref.id, by: BY, at: commit.ref.created_at }, conflicts, renamed, issues, workspace }
}

// 两边都要用到的节点、子蓝图不在 head 里（例如回到了更早的提交）时返回 null，交给普通的 409
export function mergeDemo(kind: MergeDemo, head: fx.MockCommit, body: WorkspaceBody, newId: () => number): { commit: fx.MockCommit; body: MergeConflictError } | null {
  const main = head.blueprints.find((b) => b.is_main)
  if (!main) return null
  return kind === 'conflict' ? conflictDemo(head, main, body, newId) : tooManyDemo(head, main, body, newId)
}

function conflictDemo(head: fx.MockCommit, main: CommittedBlueprint, body: WorkspaceBody, newId: () => number) {
  const g = main.graph
  const c0 = node(g, 'c0')
  const sw1 = node(g, fx.SWITCH_NODE_ID)
  const h1 = node(g, 'h1')
  const welcome = head.blueprints.find((b) => b.key === fx.UNCALLED_SUB_KEY)
  const broken = head.blueprints.find((b) => b.key === fx.BROKEN_SUB_KEY)
  const f1 = head.folders.find((f) => f.key === fx.SUB_FOLDER.key)
  if (!c0 || !sw1 || !h1 || !welcome || !broken || !f1) return null
  const baseExpr = cfg(c0).expr
  const branches = (cfg(sw1).branches ?? []) as { id: string }[]
  const ids = branches.map((b) => b.id)
  const by = (order: string[]) => order.map((id) => branches.find((b) => b.id === id)).filter((b) => b !== undefined)
  const theirsOrder = [ids[1], ids[0], ...ids.slice(2)]
  const mineOrder = [ids[0], ...ids.slice(2), ids[1]]
  const helpEdge = (g.edges ?? []).find((e) => e.from === fx.SWITCH_NODE_ID && e.to === 'h1')

  // Bob：阈值改成 0.7、分流换顺序、删掉「回帮助」、删掉两张没人调用 / 坏了的子蓝图、加一张子蓝图和一个节点、文件夹改名
  const theirs = clone(g)
  setConfig(theirs, 'c0', { expr: 'd1.ad.prob >= 0.7' })
  setConfig(theirs, fx.SWITCH_NODE_ID, { branches: by(theirsOrder) })
  theirs.nodes = (theirs.nodes ?? []).filter((n) => n.id !== 'h1')
  theirs.edges = (theirs.edges ?? []).filter((e) => e.from !== 'h1' && e.to !== 'h1')
  theirs.nodes.push(condition('n7', 'c9', [1300, -900]))
  const bobSub: CommittedBlueprint = { id: Math.max(...head.blueprints.map((b) => b.id)) + 1, key: 'kbob001', is_main: false, name: '复读检测', folder: null, version: 0, graph: SUB_GRAPH }
  const blueprints = [...head.blueprints.filter((b) => b.key !== fx.UNCALLED_SUB_KEY && b.key !== fx.BROKEN_SUB_KEY).map((b) => (b.is_main ? { ...b, graph: theirs } : b)), bobSub]
  const folders = head.folders.map((f) => (f.key === f1.key ? { ...f, name: '广告与刷屏' } : f))
  const commit = commitOf(newId(), head, blueprints, folders, '调阈值、整理命令')

  // 合到一半的工作区：在 Bob 的上面放我的值
  const mine = clone(theirs)
  setConfig(mine, 'c0', { expr: 'd1.ad.prob >= 0.9' })
  setConfig(mine, fx.SWITCH_NODE_ID, { branches: by(mineOrder) })
  mine.nodes = [...(mine.nodes ?? []), clone(h1), { ...condition('n7b', 'c10', [1300, -760]) }, { id: 'cb1', kind: 'call_blueprint', name: '旧的举报处理', ref: 'call2', pos: [1040, -900], inputs: {}, config: { blueprint: fx.BROKEN_SUB_KEY } }]
  if (helpEdge) mine.edges = [...(mine.edges ?? []), clone(helpEdge)]
  const workspace: WorkspaceBody = {
    base: commit.ref.id,
    blueprints: {
      // Bob 没动过的蓝图（比如广告检测），我这边改的照样留着；Bob 新建的 kbob001 不让我同名的键盖掉
      ...Object.fromEntries(Object.entries(body.blueprints).filter(([k]) => k !== 'main' && k !== bobSub.key)),
      main: { name: main.name, folder: main.folder, graph: mine },
      [fx.UNCALLED_SUB_KEY]: { ...asBody(welcome), name: '新人欢迎词', description: '' },
      [fx.BROKEN_SUB_KEY]: { ...asBody(broken), description: '', graph: repaired(broken.graph) },
      kmine01: { name: '复读检测(2)', folder: null, graph: clone(SUB_GRAPH), description: '复读的另一种查法', bundle: { id: 'demo-bundle-repeat', key: 'krpt001' } },
    },
    deleted: [],
    folders: Object.fromEntries(folders.map((f) => [f.key, f.key === f1.key ? '反广告' : f.name])),
  }
  // 后端：请求里带了 bundle 的蓝图，只要还在返回的工作区里，原样带回；没带的不加
  for (const [k, b] of Object.entries(workspace.blueprints)) {
    const sent = body.blueprints[k] as WorkspaceBlueprintBody | undefined
    if (sent?.bundle) b.bundle = clone(sent.bundle)
  }
  let n = 0
  const id = () => `c${String(++n)}`
  const conflicts: MergeConflictItem[] = [
    { id: id(), kind: 'value', by: BY, blueprint: 'main', node: 'c0', path: 'config.expr', base: baseExpr, theirs: 'd1.ad.prob >= 0.7', mine: 'd1.ad.prob >= 0.9' },
    { id: id(), kind: 'deleted', by: BY, blueprint: fx.UNCALLED_SUB_KEY, path: 'name', base: welcome.name, theirs: null, mine: '新人欢迎词' },
    { id: id(), kind: 'value', by: BY, blueprint: '', folder: f1.key, path: 'name', base: f1.name, theirs: '广告与刷屏', mine: '反广告' },
    { id: id(), kind: 'edge_target', by: BY, blueprint: 'main', node: fx.SWITCH_NODE_ID, port: helpEdge?.port ?? ids[0], base: 'h1', theirs: null, mine: 'h1' },
    { id: id(), kind: 'order', by: BY, blueprint: 'main', node: fx.SWITCH_NODE_ID, path: 'config.branches', base: ids, theirs: theirsOrder, mine: mineOrder },
    { id: id(), kind: 'callee', by: BY, blueprint: 'main', node: 'cb1', path: 'config.blueprint', base: null, theirs: null, mine: fx.BROKEN_SUB_KEY },
  ]
  const renamed: MergeRenamed[] = [
    { kind: 'id', blueprint: 'main', node: 'n7b', from: 'n7', to: 'n7b' },
    { kind: 'ref', blueprint: 'main', node: 'n7b', from: 'c9', to: 'c10' },
    { kind: 'name', blueprint: 'kmine01', from: '复读检测', to: '复读检测(2)' },
  ]
  return { commit, body: response(commit, conflicts, renamed, {}, workspace) }
}

// Bob 把主蓝图加到正好上限，我的工作区再多一个节点：合得上，但合并结果过不了检查
function tooManyDemo(head: fx.MockCommit, main: CommittedBlueprint, body: WorkspaceBody, newId: () => number) {
  const limit = STATIC.blueprint_options.limits.nodes
  const theirs = clone(main.graph)
  const have = (theirs.nodes ?? []).length
  if (have >= limit) return null
  theirs.nodes = [...(theirs.nodes ?? []), ...Array.from({ length: limit - have }, (_, i) => condition(`nb${String(i)}`, `cb${String(i)}`, [2400, i * 120]))]
  const commit = commitOf(newId(), head, head.blueprints.map((b) => (b.is_main ? { ...b, graph: theirs } : b)), head.folders, '补一批检查节点')
  const mine = clone(theirs)
  mine.nodes = [...(mine.nodes ?? []), condition('nm1', 'cm1', [2660, 0])]
  const workspace: WorkspaceBody = {
    base: commit.ref.id,
    blueprints: { ...Object.fromEntries(Object.entries(body.blueprints).filter(([k]) => k !== 'main')), main: { name: main.name, folder: main.folder, graph: mine } },
    deleted: [],
    folders: Object.fromEntries(head.folders.map((f) => [f.key, f.name])),
  }
  const issues = { main: { errors: [{ location: 'graph', code: 'too_many_nodes' }], warnings: [], node_events: {}, scope: {} } }
  return { commit, body: response(commit, [], [], issues, workspace) }
}
