import type { Graph, Shape } from '../api/gen/types.gen'
import { isDecisionProtocol, type Protocol } from '../llmUpstreams'
import { STATIC } from './static'

type Config = Record<string, unknown>
type Question = { name: string; type: string; options?: { name: string }[] | null }
type UpstreamRef = { kind: 'platform' | 'group'; id: number }

const { decision, kv_ops: kvOps, run } = STATIC.shapes

// 参考数据里选项题的答案形状是拿示例选项写出来的，这里换成节点自己的选项
const SAMPLE_OPTIONS = Object.keys(decision.find((d) => d.decision_protocol && d.question_type === 'choice')?.shape.fields?.probs?.fields ?? {})

function withOptions(shape: Shape, options: string[]): Shape {
  const swap = (vs: string[]) => [...options, ...vs.filter((v) => !SAMPLE_OPTIONS.includes(v))]
  const out: Shape = { ...shape, values: shape.values ? swap(shape.values) : shape.values }
  if (!shape.fields) return out
  out.fields = Object.fromEntries(
    Object.entries(shape.fields).map(([k, f]) =>
      k === 'probs' ? [k, { ...f, fields: Object.fromEntries(options.map((o) => [o, f.fields?.[SAMPLE_OPTIONS[0]] ?? { kind: 'number' }])) }] : [k, withOptions(f, options)],
    ),
  )
  return out
}

function decisionShape(cfg: Config, protocolOf: (ref: UpstreamRef) => Protocol | undefined): Shape {
  const protocol = cfg.llm_upstream ? protocolOf(cfg.llm_upstream as UpstreamRef) : undefined
  if (!protocol) return { kind: 'any' }
  const jev = isDecisionProtocol(protocol)
  const fields: Record<string, Shape> = {}
  for (const q of (cfg.questions as Question[] | undefined) ?? []) {
    const t = decision.find((d) => d.decision_protocol === jev && d.question_type === q.type)
    if (t) fields[q.name] = q.type === 'choice' ? withOptions(t.shape, (q.options ?? []).map((o) => o.name)) : t.shape
  }
  return { kind: 'struct', fields }
}

// 和服务端检查给每张蓝图的 scope 同形：run 和每个蓝图引用名一项；evt 不在里面，前端按节点的事件种类补
export function graphScope(graph: Graph, protocolOf: (ref: UpstreamRef) => Protocol | undefined): Record<string, Shape> {
  const scope: Record<string, Shape> = { [run.root]: run.shape }
  for (const n of graph.nodes ?? []) {
    const cfg: Config = n.config ?? {}
    let s: Shape | undefined
    if (n.kind === 'decision') s = decisionShape(cfg, protocolOf)
    else if (n.kind === 'kv_read' || n.kind === 'kv_write') s = kvOps.find((o) => o.op === cfg.op)?.result
    if (s && n.ref) scope[n.ref] = s
  }
  return scope
}
