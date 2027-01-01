import { shallowRef } from 'vue'
import type { BlueprintLlmUpstreamOptions, Bundle, Graph, ImportedBlueprintItem, PreviewBlueprintImportInputBody } from '../../api/gen/types.gen'
import { renameNodeRef, type CanvasNode, type GraphEdge, type GraphNode } from '../flow'
import { kindPorts, newRef, nodePorts, portTable } from '../ports'
import { MAIN_KEY, newBlueprintKey, type useWorkspaceStore } from '../workspace'
import { freeName } from './names'

// 导入只在前端做（research F26 / R24）：bundle 换上新的键、节点 ID 和撞了的引用名后写进工作区，照常检查、提交。
// 不调任何接口；导入预览（撞键、以前导入过哪几张）由界面先取好，经 opts.imported 交进来
type Ws = ReturnType<typeof useWorkspaceStore>

export interface UpstreamRef {
  kind: 'platform' | 'group'
  id: number
}

// 导出时去掉了决策节点的LLM上游、只留协议；不自动选，让用户在同协议的上游里挑一个
export interface UpstreamNeed {
  blueprint: string
  node: string
  protocol: string | null
  choices: UpstreamRef[]
}

export type FolderChoice = { kind: 'existing'; key: string } | { kind: 'new'; name: string } | { kind: 'none' }

export interface ImportOptions {
  folder: FolderChoice
  imported?: ImportedBlueprintItem[]
  again?: 'replace' | 'copy'
  confirmed?: boolean
  random?: () => number
}

export type ImportError = 'confirm_needed' | 'again_needed' | 'folder_gone' | 'folders_full' | 'base_gone'

export interface ImportResult {
  // bundle 里的键 → 工作区里的键
  keys: Record<string, string>
  folder: string | null
  replaced: string[]
  needsUpstream: UpstreamNeed[]
  // 有片段等着在主蓝图画布上放下
  placing: boolean
}

export interface ActiveImport {
  groupId: number
  bundle: string
  event: string | null
  graph: Graph
}

export interface PlacedFragment {
  nodes: string[]
  entries: string[]
  exits: { node: string; port: string }[]
  events: Record<string, string>
  needsUpstream: UpstreamNeed[]
}

// 只在内存里：刷新页面就算放弃（子蓝图已经在工作区，不受影响）。用 ref 是为了画布能跟着进出导入模式
const current = shallowRef<ActiveImport | null>(null)

const ID_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789'

function newNodeId(taken: Set<string>, random: () => number): string {
  for (;;) {
    let id = ''
    for (let i = 0; i < 6; i++) id += ID_CHARS[Math.floor(random() * ID_CHARS.length) % ID_CHARS.length]
    if (!taken.has(id)) return id
  }
}

// 生成类型里节点 ID 可选，图里实际总有
const idOf = (n: GraphNode) => n.id ?? ''

function clone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T
}

function protocolOf(n: GraphNode): string | null {
  const p = (n.config as { protocol?: unknown } | undefined)?.protocol
  return typeof p === 'string' && p !== '' ? p : null
}

export function upstreamChoices(upstreams: BlueprintLlmUpstreamOptions | undefined, protocol: string | null): UpstreamRef[] {
  const fits = (p: string) => protocol === null || p === protocol
  return [
    ...(upstreams?.platform ?? []).filter((u) => fits(u.protocol)).map((u) => ({ kind: 'platform' as const, id: u.id })),
    ...(upstreams?.group ?? []).filter((u) => fits(u.protocol)).map((u) => ({ kind: 'group' as const, id: u.id })),
  ]
}

function needs(ws: Ws, blueprint: string, graph: Graph, ids?: Map<string, string>): UpstreamNeed[] {
  return (graph.nodes ?? [])
    .filter((n) => n.kind === 'decision')
    .map((n) => {
      const protocol = protocolOf(n)
      return { blueprint, node: ids?.get(idOf(n)) ?? idOf(n), protocol, choices: upstreamChoices(ws.options?.llm_upstreams, protocol) }
    })
}

// 子蓝图引用跟着换了键的子蓝图改
function rekey(graph: Graph, keys: Record<string, string>): Graph {
  const g = clone(graph)
  for (const n of g.nodes ?? []) {
    if (n.kind !== 'call_blueprint' || !n.config) continue
    const to = keys[n.config.blueprint]
    if (to) n.config = { ...n.config, blueprint: to }
  }
  return g
}

function graphs(bundle: Bundle): Graph[] {
  return [...(bundle.blueprints ?? []).map((b) => b.graph), ...(bundle.fragment ? [bundle.fragment.graph] : []), ...(bundle.main ? [bundle.main.graph] : [])]
}

// 导入预览要的 KV 键：bundle 里所有 KV 节点的键，字面键直接比，带 {{ 的模板由后端按前缀比
export function bundleKvKeys(bundle: Bundle): { kv_keys: string[]; kv_templates: string[] } {
  const keys = new Set<string>()
  const templates = new Set<string>()
  for (const g of graphs(bundle)) {
    for (const n of g.nodes ?? []) {
      if (n.kind !== 'kv_read' && n.kind !== 'kv_write') continue
      const key = (n.config as { key?: unknown } | undefined)?.key
      if (typeof key !== 'string' || key === '') continue
      if (key.includes('{{')) templates.add(key)
      else keys.add(key)
    }
  }
  return { kv_keys: [...keys], kv_templates: [...templates] }
}

export function previewBody(bundle: Bundle): PreviewBlueprintImportInputBody {
  return { bundle_id: bundle.id, keys: (bundle.blueprints ?? []).map((b) => b.key), ...bundleKvKeys(bundle) }
}

// 同一个 bundle 以前导入过、而且那张还在工作区里的
function againOf(ws: Ws, bundle: Bundle, imported: ImportedBlueprintItem[] | undefined): Map<string, string> {
  const keys = new Set((bundle.blueprints ?? []).map((b) => b.key))
  return new Map((imported ?? []).filter((i) => keys.has(i.bundle_key) && i.key in ws.view).map((i) => [i.bundle_key, i.key]))
}

export function importBundle(ws: Ws, bundle: Bundle, opts: ImportOptions): { result: ImportResult } | { error: ImportError } {
  if (ws.status === 'base_gone') return { error: 'base_gone' }
  const random = opts.random ?? Math.random
  const whole = bundle.kind === 'group'
  if (whole && opts.confirmed !== true) return { error: 'confirm_needed' }
  const before = whole ? new Map<string, string>() : againOf(ws, bundle, opts.imported)
  if (before.size && !opts.again) return { error: 'again_needed' }
  const replacing = opts.again === 'replace' ? before : new Map<string, string>()
  const list = bundle.blueprints ?? []
  const choice = whole ? ({ kind: 'none' } as const) : opts.folder
  if (choice.kind === 'existing' && !(choice.key in ws.folders)) return { error: 'folder_gone' }
  if (choice.kind === 'new' && Object.keys(ws.folders).length >= (ws.list?.folder_limit ?? 0)) return { error: 'folders_full' }

  const keys: Record<string, string> = {}
  const taken = [...Object.keys(ws.committed), ...Object.keys(ws.blueprints), ...ws.deleted, MAIN_KEY]
  for (const b of list) {
    const old = replacing.get(b.key)
    keys[b.key] = old ?? newBlueprintKey(taken, random)
    taken.push(keys[b.key])
  }

  current.value = null
  if (whole) {
    for (const k of Object.keys(ws.view)) if (k !== MAIN_KEY) ws.remove(k)
    ws.setFolders(Object.fromEntries((bundle.folders ?? []).map((f) => [f.key, f.name])))
    const main = bundle.main
    if (main) ws.setBlueprint(MAIN_KEY, { name: main.name, description: main.description, graph: rekey(main.graph, keys) })
  }
  let folder: string | null = null
  if (choice.kind === 'existing') folder = choice.key
  else if (choice.kind === 'new') folder = ws.createFolder(freeName(choice.name, Object.values(ws.folders)).name)

  const names = Object.values(ws.view).map((b) => b.name)
  const replaced: string[] = []
  const needsUpstream: UpstreamNeed[] = []
  for (const b of list) {
    const key = keys[b.key]
    const graph = rekey(b.graph, keys)
    if (replacing.has(b.key)) {
      // 带上 bundle 才让这次提交算导入；名字、文件夹、简介是用户的，不动
      ws.setBlueprint(key, { graph, bundle: { id: bundle.id, key: b.key } })
      replaced.push(key)
    } else {
      const name = freeName(b.name, names).name
      names.push(name)
      const into = whole ? (b.folder && b.folder in ws.folders ? b.folder : null) : folder
      ws.setBlueprint(key, { name, folder: into, description: b.description, bundle: { id: bundle.id, key: b.key }, graph })
    }
    needsUpstream.push(...needs(ws, key, graph))
  }
  if (whole && bundle.main) needsUpstream.push(...needs(ws, MAIN_KEY, ws.view[MAIN_KEY].graph))

  const placing = bundle.kind === 'fragment' && !!bundle.fragment && opts.again !== 'replace' && ws.groupId !== null
  if (placing && bundle.fragment && ws.groupId !== null) {
    current.value = { groupId: ws.groupId, bundle: bundle.id, event: bundle.fragment.event, graph: rekey(bundle.fragment.graph, keys) }
  }
  return { result: { keys, folder, replaced, needsUpstream, placing } }
}

export function activeImport(groupId: number): ActiveImport | null {
  return current.value?.groupId === groupId ? current.value : null
}

// 在主蓝图画布上点的位置放下片段：最左上的节点落在那里，其余保持相对位置；节点换新 ID，
// 和主蓝图撞了的引用名换成这一种类下一个空的编号，并改掉片段里对它的引用（expr/rename.ts）
export function placeFragment(ws: Ws, at: [number, number], random: () => number = Math.random): PlacedFragment | null {
  const a = current.value
  const main = ws.view[MAIN_KEY] as (typeof ws.view)[string] | undefined
  if (a?.groupId !== ws.groupId || !main || ws.status !== 'ready') return null
  const table = portTable(ws.options)
  const frag = a.graph.nodes ?? []
  const ids = new Map<string, string>()
  const takenIds = new Set((main.graph.nodes ?? []).map(idOf))
  for (const n of frag) {
    const id = newNodeId(takenIds, random)
    takenIds.add(id)
    ids.set(idOf(n), id)
  }
  const idFor = (old: string) => ids.get(old) ?? old

  const mainRefs = new Set((main.graph.nodes ?? []).map((n) => n.ref ?? '').filter(Boolean))
  const takenRefs = new Set([...mainRefs, ...frag.map((n) => n.ref ?? '').filter(Boolean)])
  let flow = frag.map((n) => ({ id: idOf(n), type: n.kind, position: { x: 0, y: 0 }, data: { name: '', ref: n.ref ?? '', config: clone(n.config ?? {}) } })) as unknown as CanvasNode[]
  for (const n of frag) {
    if (!n.ref || !mainRefs.has(n.ref)) continue
    const next = newRef(table, n.kind, takenRefs)
    if (!next) continue
    takenRefs.add(next)
    flow = renameNodeRef(flow, idOf(n), next)
  }

  const xs = frag.map((n) => n.pos?.[0] ?? 0)
  const ys = frag.map((n) => n.pos?.[1] ?? 0)
  const dx = at[0] - (xs.length ? Math.min(...xs) : 0)
  const dy = at[1] - (ys.length ? Math.min(...ys) : 0)
  const nodes = frag.map((n, i) => {
    const f = flow[i]
    const out = { ...clone(n), id: idFor(idOf(n)), pos: [(n.pos?.[0] ?? 0) + dx, (n.pos?.[1] ?? 0) + dy] } as GraphNode
    if (n.ref !== undefined) out.ref = f.data.ref
    if (n.config !== undefined) (out as { config?: unknown }).config = f.data.config
    return out
  })
  const edges: GraphEdge[] = (a.graph.edges ?? []).filter((e) => ids.has(e.from) && ids.has(e.to)).map((e) => ({ from: idFor(e.from), port: e.port, to: idFor(e.to) }))
  ws.setGraph(MAIN_KEY, { ...main.graph, nodes: [...(main.graph.nodes ?? []), ...nodes], edges: [...(main.graph.edges ?? []), ...edges] })
  current.value = null

  const into = new Set(edges.map((e) => e.to))
  const used = new Set(edges.map((e) => `${e.from}/${e.port}`))
  const placed = nodes.map(idOf)
  const entries = nodes.filter((n) => kindPorts(table, n.kind).inputs.length > 0 && !into.has(idOf(n))).map(idOf)
  const exits = nodes.flatMap((n) =>
    nodePorts(table, { id: idOf(n), type: n.kind, data: { config: n.config ?? {} } })
      .outputs.filter((p) => !used.has(`${idOf(n)}/${p.name}`))
      .map((p) => ({ node: idOf(n), port: p.name })),
  )
  const event = a.event
  return {
    nodes: placed,
    entries,
    exits,
    events: event ? Object.fromEntries(placed.map((id) => [id, event])) : {},
    needsUpstream: needs(ws, MAIN_KEY, { ...a.graph, nodes: frag }, ids),
  }
}

export function abandonImport(): void {
  current.value = null
}
