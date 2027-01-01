import type { Bundle, BundleBlueprint, ExportBlueprintsInputBody, Graph } from '../api/gen/types.gen'
import * as fx from './fixtures'

type Node = NonNullable<Graph['nodes']>[number]
type Problem = { location: string; message: string; value?: { param: string } }
export type ExportResult = { bundle: Bundle } | { status: number; reason?: string; errors: Problem[] }

export const BUNDLE_FORMAT = 'madoumaki.blueprints'
export const BUNDLE_VERSION = 2
const KV_KINDS = new Set(['kv_read', 'kv_write'])
// groupkv.MaxKeyBytes；生成物里没有
const KV_KEY_BYTES = 256

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T
const invalid = (location: string, message: string): ExportResult => ({ status: 422, reason: 'invalid_input', errors: [{ location: `body.${location}`, message }] })

export interface ExportEnv {
  protocolOf: (ref: { kind: 'platform' | 'group'; id: number }) => string | undefined
  nodeEvents: (main: Graph) => Record<string, string>
  newId: () => string
}

// 照后端各节点的 ExportConfig：决策节点去掉LLM上游和模型、留协议；私信管理员的指定收件人清空；发消息去掉指名 @ 的人
function exportNode(n: Node, env: ExportEnv): Node {
  const out = clone(n)
  const cfg = (out.config ?? {}) as Record<string, unknown>
  if (out.kind === 'decision') {
    const up = cfg.llm_upstream as { kind: 'platform' | 'group'; id: number } | undefined
    const protocol = up ? env.protocolOf(up) : undefined
    delete cfg.llm_upstream
    delete cfg.model
    if (protocol) cfg.protocol = protocol
  }
  if (out.kind === 'dm_admins' && 'selected' in cfg) cfg.selected = []
  if (out.kind === 'send_message' && Array.isArray(cfg.mentions)) cfg.mentions = cfg.mentions.filter((m: unknown) => !(m && typeof m === 'object' && 'id' in m))
  return out
}

function keyProblem(key: string): string | null {
  if (new TextEncoder().encode(key).length > KV_KEY_BYTES) return 'kv_too_large'
  if (/[\s\p{Cc}]/u.test(key)) return 'kv_key_invalid'
  return null
}

class Exporter {
  kvErrors: Problem[] = []
  constructor(
    private env: ExportEnv,
    private prefix: string,
  ) {}

  graph(key: string, g: Graph): Graph {
    return {
      ...clone(g),
      nodes: (g.nodes ?? []).map((n) => {
        const out = exportNode(n, this.env)
        const cfg = out.config as { key?: unknown } | undefined
        const k = cfg?.key
        if (this.prefix && KV_KINDS.has(out.kind) && cfg && typeof k === 'string') {
          const key2 = this.prefix + k
          cfg.key = key2
          // 模板键只能查到 {{ 前面那段
          const code = keyProblem(key2.split('{{')[0] || 'x')
          if (code) this.kvErrors.push({ location: `blueprints/${key}/nodes/${n.id ?? ''}/config/key`, message: code })
        }
        return out
      }),
    }
  }
}

function refsIn(text: string): string[] {
  return [...text.matchAll(/(?<![\w.])([A-Za-z_]\w*)\./g)].map((m) => m[1])
}

// 后端按每种节点的表达式 / 文案字段逐个解析；这里只扫配置里顶层的文字字段，够演示「读了框外的蓝图变量」
function outsideVars(main: Graph, picked: Set<string>, frag: Node[]): Problem[] {
  const owner = new Map((main.nodes ?? []).filter((n) => n.ref).map((n) => [n.ref ?? '', n.id ?? '']))
  const out: Problem[] = []
  for (const n of frag) {
    for (const [field, v] of Object.entries((n.config ?? {}) as Record<string, unknown>)) {
      if (typeof v !== 'string') continue
      const seen = new Set<string>()
      for (const root of refsIn(v)) {
        const id = owner.get(root)
        if (id === undefined || picked.has(id) || seen.has(root)) continue
        seen.add(root)
        out.push({ location: `nodes/${n.id ?? ''}/config/${field}`, message: 'outside_var', value: { param: root } })
      }
    }
  }
  return out
}

export function exportBundle(commit: fx.MockCommit, body: ExportBlueprintsInputBody, env: ExportEnv): ExportResult {
  const prefix = body.kv_prefix ?? ''
  if (prefix.includes('{{')) return invalid('kv_prefix', 'invalid_chars')
  const byKey = new Map(commit.blueprints.map((b) => [b.key, b]))
  const main = commit.blueprints.find((b) => b.is_main)
  if (!main) return { status: 404, errors: [] }
  const e = new Exporter(env, prefix)
  const out: Bundle = { format: BUNDLE_FORMAT, version: BUNDLE_VERSION, id: env.newId(), kind: body.kind, blueprints: [], ...(prefix ? { kv_prefix: prefix } : {}) }
  let subs: string[]
  if (body.kind === 'subs') {
    const keys = body.blueprints ?? []
    if (!keys.length) return invalid('blueprints', 'required')
    const bad = keys.findIndex((k) => !byKey.has(k) || k === 'main')
    if (bad >= 0) return invalid(`blueprints/${String(bad)}`, 'unknown_value')
    subs = [...new Set(keys)].sort()
  } else if (body.kind === 'fragment') {
    const ids = body.nodes ?? []
    if (!ids.length) return invalid('nodes', 'required')
    const nodes = new Map((main.graph.nodes ?? []).map((n) => [n.id ?? '', n]))
    for (const [i, id] of ids.entries()) {
      const n = nodes.get(id)
      if (!n) return invalid(`nodes/${String(i)}`, 'unknown_value')
      if (n.kind === 'event_source') return invalid(`nodes/${String(i)}`, 'not_applicable')
    }
    const picked = new Set(ids)
    const frag = (main.graph.nodes ?? []).filter((n) => picked.has(n.id ?? ''))
    const events = env.nodeEvents(main.graph)
    let event: string | null = null
    const mixed: Problem[] = []
    for (const n of frag) {
      const ev = events[n.id ?? ''] as string | undefined
      if (ev === undefined) continue
      if (event === null) event = ev
      else if (ev !== event) mixed.push({ location: `nodes/${n.id ?? ''}`, message: 'event_mixed', value: { param: ev } })
    }
    if (mixed.length) return { status: 422, reason: 'fragment_events', errors: mixed }
    const outside = outsideVars(main.graph, picked, frag)
    if (outside.length) return { status: 422, reason: 'fragment_outside_vars', errors: outside }
    const g: Graph = { schema: main.graph.schema, nodes: frag, edges: (main.graph.edges ?? []).filter((x) => picked.has(x.from) && picked.has(x.to)) }
    out.fragment = { event, graph: e.graph('main', g) }
    const called = frag.filter((n) => n.kind === 'call_blueprint').map((n) => (n.config as { blueprint?: string } | undefined)?.blueprint ?? '')
    subs = [...new Set(called.filter((k) => k !== 'main' && byKey.has(k)))].sort()
  } else {
    out.main = { name: main.name, description: fx.MAIN_DESCRIPTION, graph: e.graph('main', main.graph) }
    subs = commit.blueprints.filter((b) => !b.is_main).map((b) => b.key).sort()
    out.folders = [...commit.folders].sort((a, b) => (a.key < b.key ? -1 : 1)).map((f) => ({ key: f.key, name: f.name }))
  }
  out.blueprints = subs.flatMap((k): BundleBlueprint[] => {
    const b = byKey.get(k)
    if (!b) return []
    return [ { key: k, name: b.name, description: '', graph: e.graph(k, b.graph), ...(body.kind === 'group' && b.folder ? { folder: b.folder } : {}) }]
  })
  if (e.kvErrors.length) return { status: 422, reason: 'kv_prefix_invalid', errors: e.kvErrors }
  return { bundle: out }
}
