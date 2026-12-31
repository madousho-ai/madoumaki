import type { Edge as FlowEdge, Node as FlowNode } from '@xyflow/vue'
import type { BlueprintNodeKind, Graph } from '../api/gen/types.gen'
import { renameRef, renameTemplateRef } from './expr/rename'
import { switchBranches } from './macro'
import { isExec, REF_INPUT, execInput, type PortLookup, type PortSpec, type PortTable } from './ports'

export type GraphNode = NonNullable<Graph['nodes']>[number]
export type GraphEdge = NonNullable<Graph['edges']>[number]
export type NodeKind = GraphNode['kind']
export type NodeInputs = NonNullable<GraphNode['inputs']>

export type NodeData = { name: string; ref: string; description?: string; config: Record<string, unknown>; inputs?: NodeInputs }
export type CanvasNode = FlowNode<NodeData, NodeKind>
export type CanvasEdge = FlowEdge

export const DROP_TYPE = 'application/x-madoumaki-node'

export const NODE_WIDTH = 168
export const PORT_ROW = 20
export const NODE_DESCRIPTION = 33
const NODE_CHROME = 76

// 入口节点（消息源、开始节点）每张图里固定有，不能删
const ENTRY_KINDS: readonly string[] = ['event_source', 'start']

export function nodeHeight(p: { inputs: unknown[]; outputs: unknown[] }, description = ''): number {
  return NODE_CHROME + (description ? NODE_DESCRIPTION : 0) + PORT_ROW * Math.max(p.inputs.length, p.outputs.length)
}

function clone<T>(v: T): T {
  return v === undefined ? v : (JSON.parse(JSON.stringify(v)) as T)
}

// 连线的身份是（from, port）：一个执行输出至多一条，所以拿它当画布上的连线 ID，也和检查结果的定位 edges/<from>/<port> 对得上
export function edgeId(from: string, port: string): string {
  return `${from}/${port}`
}

export function graphToFlow(graph: Graph, table?: PortTable): { nodes: CanvasNode[]; edges: CanvasEdge[] } {
  const kindOf = new Map<string, string>()
  const nodes = (graph.nodes ?? []).map((n): CanvasNode => {
    const id = n.id ?? ''
    kindOf.set(id, n.kind)
    return {
      id,
      type: n.kind,
      position: { x: n.pos?.[0] ?? 0, y: n.pos?.[1] ?? 0 },
      data: {
        name: n.name ?? '',
        ref: n.ref ?? '',
        ...(n.description ? { description: n.description } : {}),
        config: clone((n.config ?? {}) as Record<string, unknown>),
        ...(n.inputs ? { inputs: clone(n.inputs) } : {}),
      },
      deletable: !ENTRY_KINDS.includes(n.kind),
    }
  })
  const edges = (graph.edges ?? []).map(
    (e): CanvasEdge => ({
      id: edgeId(e.from, e.port),
      source: e.from,
      sourceHandle: e.port,
      target: e.to,
      targetHandle: (table && execInput(table, kindOf.get(e.to))) ?? null,
    }),
  )
  return { nodes, edges }
}

export function flowToGraph(nodes: CanvasNode[], edges: CanvasEdge[], schema: number): Graph {
  return {
    schema,
    nodes: nodes.map(
      (n) =>
        ({
          id: n.id,
          kind: n.type,
          name: n.data.name,
          ref: n.data.ref,
          ...(n.data.description ? { description: n.data.description } : {}),
          pos: [n.position.x, n.position.y],
          config: clone(n.data.config),
          ...(n.data.inputs && Object.keys(n.data.inputs).length ? { inputs: clone(n.data.inputs) } : {}),
        }) as GraphNode,
    ),
    edges: edges.map((e) => ({ from: e.source, port: e.sourceHandle ?? '', to: e.target })),
  }
}

// 引用输入框里只有 evt / input 开头的路径，不会写到蓝图引用名，所以只改配置里的表达式和文案模板
export function renameNodeRef(nodes: CanvasNode[], id: string, next: string): CanvasNode[] {
  const old = nodes.find((n) => n.id === id)?.data.ref
  if (old === undefined || old === next) return nodes
  if (old === '') return nodes.map((n) => (n.id === id ? { ...n, data: { ...n.data, ref: next } } : n))
  return nodes.map((n) => {
    const ref = n.id === id ? next : n.data.ref
    const spec = n.type ? REF_INPUT[n.type] : undefined
    const cfg = n.data.config
    const patch: Record<string, unknown> = {}
    for (const f of spec?.fields ?? []) {
      const expr = cfg[f]
      if (typeof expr !== 'string') continue
      const renamed = (spec?.template ? renameTemplateRef : renameRef)(expr, old, next)
      if (renamed !== expr) patch[f] = renamed
    }
    // 分流节点的表达式在分支数组里，REF_INPUT 的按字段改法够不着
    if (n.type === 'switch') {
      const branches = switchBranches(cfg)
      const renamed = branches.map((b) => ({ ...b, expr: renameRef(b.expr, old, next) }))
      if (renamed.some((b, i) => b.expr !== branches[i].expr)) patch.branches = renamed
    }
    const changed = Object.keys(patch).length > 0
    if (ref === n.data.ref && !changed) return n
    return { ...n, data: { ...n.data, ref, config: changed ? { ...n.data.config, ...patch } : n.data.config } }
  })
}

export function unreachableNodes(problems: readonly { location: string; code: string }[] | null | undefined): Set<string> {
  const out = new Set<string>()
  for (const p of problems ?? []) {
    const [head, id, ...rest] = p.location.split('/')
    if (p.code === 'unreachable' && head === 'nodes' && id && rest.length === 0) out.add(id)
  }
  return out
}

function reaches(from: string, goal: string, edges: Pick<CanvasEdge, 'source' | 'target'>[]): boolean {
  const next = new Map<string, string[]>()
  for (const e of edges) next.set(e.source, [...(next.get(e.source) ?? []), e.target])
  const seen = new Set<string>()
  const stack = [from]
  while (stack.length) {
    const cur = stack.pop()
    if (cur === undefined) break
    if (cur === goal) return true
    if (seen.has(cur)) continue
    seen.add(cur)
    stack.push(...(next.get(cur) ?? []))
  }
  return false
}

type EdgeLike = Pick<CanvasEdge, 'id' | 'source' | 'sourceHandle' | 'target' | 'targetHandle'>

function portOf(list: PortSpec[] | undefined, name: string): PortSpec | undefined {
  return list?.find((p) => p.name === name)
}

export type ConnectionLike = Pick<CanvasEdge, 'source' | 'sourceHandle' | 'target' | 'targetHandle'>

export const CONNECTION_REASONS = ['self', 'port_unknown', 'output_taken', 'event_mixed', 'cycle'] as const

export type ConnectionReason = (typeof CONNECTION_REASONS)[number]

export interface ConnectionProblem {
  code: ConnectionReason
}

export function replacedEdge<E extends EdgeLike>(conn: ConnectionLike, edges: E[], ports: PortLookup): E | undefined {
  const out = portOf(ports(conn.source)?.outputs, conn.sourceHandle ?? '')
  if (!out || !isExec(out)) return undefined
  return edges.find((e) => e.source === conn.source && e.sourceHandle === (conn.sourceHandle ?? ''))
}

export type NodeEvents = Readonly<Record<string, string | undefined>>

// 检查结果里的事件种类要等下一次检查回来；消息源的事件种类就是它的节点 ID，不用等
export function knownEvents(nodes: readonly { id: string; type?: string }[], checked: NodeEvents | null | undefined): Record<string, string> {
  const out: Record<string, string> = {}
  for (const n of nodes) {
    const e = n.type === 'event_source' ? n.id : checked?.[n.id]
    if (e) out[n.id] = e
  }
  return out
}

// 检查要防抖再等请求，刚接上的线等不起：没在检查结果里的节点先沿画布上的执行线从消息源往下推。
// 规则和后端一致：按事件顺序逐个入口走，先到的事件种类保留；检查结果里有的以检查结果为准
export function deriveEvents(
  nodes: readonly { id: string; type?: string }[],
  edges: readonly Pick<CanvasEdge, 'source' | 'target'>[],
  order: readonly string[],
  checked: NodeEvents | null | undefined,
): Record<string, string> {
  const next = new Map<string, string[]>()
  for (const e of edges) next.set(e.source, [...(next.get(e.source) ?? []), e.target])
  const local: Record<string, string> = {}
  const sources = new Set(nodes.filter((n) => n.type === 'event_source').map((n) => n.id))
  for (const event of order) {
    if (!sources.has(event) || local[event]) continue
    const stack = [event]
    while (stack.length) {
      const cur = stack.pop()
      if (cur === undefined || local[cur]) continue
      local[cur] = event
      stack.push(...(next.get(cur) ?? []))
    }
  }
  const out: Record<string, string> = {}
  for (const n of nodes) {
    const e = n.type === 'event_source' ? n.id : (checked?.[n.id] ?? local[n.id])
    if (e) out[n.id] = e
  }
  return out
}

export function edgeEvent(edge: Pick<CanvasEdge, 'source'>, events: NodeEvents | null | undefined): string | undefined {
  return events?.[edge.source]
}

export function connectionProblem(
  conn: ConnectionLike,
  all: EdgeLike[],
  ports: PortLookup,
  opts: { replace?: boolean; events?: NodeEvents | null } = {},
): ConnectionProblem | null {
  const old = opts.replace ? replacedEdge(conn, all, ports) : undefined
  const edges = old ? all.filter((e) => e !== old) : all
  const { source, target } = conn
  const sourceHandle = conn.sourceHandle ?? ''
  if (source === target) return { code: 'self' }
  const out = portOf(ports(source)?.outputs, sourceHandle)
  const inp = portOf(ports(target)?.inputs, conn.targetHandle ?? '')
  if (!out || !inp || out.stray || inp.stray || !isExec(out) || !isExec(inp)) return { code: 'port_unknown' }
  if (edges.some((e) => e.source === source && e.sourceHandle === sourceHandle)) return { code: 'output_taken' }
  const from = opts.events?.[source]
  const to = opts.events?.[target]
  if (from && to && from !== to) return { code: 'event_mixed' }
  return reaches(target, source, edges) ? { code: 'cycle' } : null
}

export function isValidConnection(conn: ConnectionLike, edges: EdgeLike[], ports: PortLookup): boolean {
  return connectionProblem(conn, edges, ports) === null
}

const ID_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789'

export function newId(taken: Iterable<string>, prefix = ''): string {
  const used = new Set(taken)
  for (;;) {
    let id = prefix
    for (let i = 0; i < 6; i++) id += ID_CHARS[Math.floor(Math.random() * ID_CHARS.length)]
    if (!used.has(id)) return id
  }
}

export function uniqueName(base: string, taken: Iterable<string>): string {
  const used = new Set(taken)
  if (!used.has(base)) return base
  for (let i = 2; ; i++) {
    const name = `${base} ${i}`
    if (!used.has(name)) return name
  }
}

export type PrefillKinds = readonly Pick<BlueprintNodeKind, 'kind' | 'prefill'>[] | null | undefined

export function prefillOf(kinds: PrefillKinds, kind: string | undefined, event: string | undefined): NodeInputs {
  const table = event ? kinds?.find((k) => k.kind === kind)?.prefill?.[event] : undefined
  return Object.fromEntries(Object.entries(table ?? {}).map(([name, ref]) => [name, { ref }]))
}

// 只补还没有键的输入：填过的不覆盖。用户清空过的输入也是「没有键」，分不出来，所以页面只在放下时和第一次接上执行线时调它
export function withPrefill(node: CanvasNode, kinds: PrefillKinds, event: string | undefined): CanvasNode {
  const add = Object.entries(prefillOf(kinds, node.type, event)).filter(([name]) => !(name in (node.data.inputs ?? {})))
  if (!add.length) return node
  return { ...node, data: { ...node.data, inputs: { ...node.data.inputs, ...Object.fromEntries(add) } } }
}
