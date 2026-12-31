import { useI18n } from 'vue-i18n'
import type { Answer, ExprIssue, Frame, FrameBlueprint, Graph, InputGot, KvResult, Read, Step, StepInput, Trace } from '../api/gen/types.gen'
import { useIssueText } from './text'
import type { KVOp } from './config'
import { isKVOp, KV_OPS, type KVTextField } from './kvOps'
import { edgeId } from './flow'
import { kindPorts, nodePorts, type NodePorts, type PortSpec, type PortTable } from './ports'
import { branchLabel, switchBranches, SWITCH_ELSE } from './macro'

export function formatMs(ms: number): string {
  if (ms < 1000) return `${Math.max(0, Math.round(ms))} ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 2 : 1)} s`
  const s = Math.round(ms / 1000)
  return `${Math.floor(s / 60)} m ${s % 60} s`
}

export function percent(p: number): string {
  return `${Math.round(p * 100)}%`
}

export interface AnswerRow {
  key: string
  pct: number
  picked: boolean
}

// 是 / 否题只给 P(是)，否的那一行要用 100 减去取整后的是，两行加起来才是 100%
export function answerRows(a: Answer, declared: string[] = []): AnswerRow[] {
  if (a.probability !== undefined) {
    const yes = Math.round(a.probability * 100)
    return [
      { key: 'yes', pct: yes, picked: !a.uncertain && a.yes === true },
      { key: 'no', pct: 100 - yes, picked: !a.uncertain && a.yes === false },
    ]
  }
  const probs = a.probabilities
  if (!probs) return []
  const keys = Object.keys(probs)
  const byP = (x: string, y: string) => probs[y] - probs[x]
  const order = declared.length ? [...declared.filter((k) => keys.includes(k)), ...keys.filter((k) => !declared.includes(k)).sort(byP)] : [...keys].sort(byP)
  return order.map((k) => ({ key: k, pct: Math.round(probs[k] * 100), picked: !a.uncertain && k === a.choice }))
}

// 当时的图里可能有现在已经不存在的端口，所以端口表要把图里实际连过的线和走过的端口也算进去
// steps 是画布上这张图那一帧走过的步骤；不给就是主蓝图帧
export function tracePorts(base: PortTable, graph: Graph | null | undefined, trace: Trace, steps: Step[] = trace.main.steps ?? []): Map<string, NodePorts> {
  const kinds = new Map<string, NodePorts>()
  const entry = (kind: string) => {
    let e = kinds.get(kind)
    if (!e) {
      const b = kindPorts(base, kind)
      e = { inputs: [...b.inputs], outputs: [...b.outputs] }
      kinds.set(kind, e)
    }
    return e
  }
  const add = (list: PortSpec[], port: PortSpec) => {
    if (!list.some((p) => p.name === port.name)) list.push(port)
  }
  for (const k of base.kinds.keys()) entry(k)
  const nodes = graph?.nodes ?? []
  const kindOf = new Map(nodes.map((n) => [n.id ?? '', n.kind as string]))
  for (const e of graph?.edges ?? []) {
    const from = kindOf.get(e.from)
    const to = kindOf.get(e.to)
    if (from) add(entry(from).outputs, { name: e.port, kind: 'exec_out' })
    if (to && !entry(to).inputs.length) add(entry(to).inputs, { name: 'in', kind: 'exec_in' })
  }
  for (const s of steps) if (s.port && s.kind !== 'switch') add(entry(s.kind).outputs, { name: s.port, kind: 'exec_out' })
  const out = new Map<string, NodePorts>()
  for (const n of nodes) out.set(n.id ?? '', n.kind === 'switch' ? switchPorts(base, n, graph, steps) : entry(n.kind))
  return out
}

// 分流节点的端口每个节点不同，不能并进种类那一份
function switchPorts(base: PortTable, n: NonNullable<Graph['nodes']>[number], graph: Graph | null | undefined, steps: Step[]): NodePorts {
  const id = n.id ?? ''
  const p = nodePorts(base, { id, type: n.kind, data: { config: n.config } })
  const outputs = [...p.outputs]
  const add = (name: string) => {
    if (!outputs.some((x) => x.name === name)) outputs.push({ name, kind: 'exec_out' })
  }
  for (const e of graph?.edges ?? []) if (e.from === id) add(e.port)
  for (const s of steps) if (s.node_id === id && s.port) add(s.port)
  return { inputs: p.inputs, outputs }
}

export interface ExprPart {
  text: string
  mark: boolean
}

export function exprParts(expr: string, issue: Pick<ExprIssue, 'from' | 'to'> | null | undefined): ExprPart[] {
  if (!issue) return [{ text: expr, mark: false }]
  const from = Math.max(0, Math.min(issue.from, expr.length))
  const to = Math.max(from, Math.min(issue.to, expr.length))
  return [
    { text: expr.slice(0, from), mark: false },
    { text: expr.slice(from, to), mark: true },
    { text: expr.slice(to), mark: false },
  ].filter((p) => p.text !== '')
}

export interface ReadShown {
  kind: 'nil' | 'nilAt' | 'present' | 'value'
  text: string
}

export function readShown(r: Read): ReadShown {
  if (r.nil) return r.nil_at ? { kind: 'nilAt', text: r.nil_at } : { kind: 'nil', text: '' }
  if (r.value === undefined) return { kind: 'present', text: '' }
  return { kind: 'value', text: JSON.stringify(r.value) }
}

export function walkedEdges(graph: Graph | null | undefined, steps: Step[]): Set<string> {
  const ids = new Set<string>()
  for (let i = 0; i + 1 < steps.length; i++) {
    const a = steps[i]
    const b = steps[i + 1]
    const e = (graph?.edges ?? []).find((x) => x.from === a.node_id && x.port === a.port && x.to === b.node_id)
    if (e) ids.add(edgeId(e.from, e.port))
  }
  return ids
}

export function planned(s: Step): boolean {
  return s.status !== 'failed' && (s.action?.result === 'dry_run' || !!s.record?.would_record || s.stop === 'would_stop' || !!s.kv?.dry_run)
}

export function kvArg(a: string): string {
  return a === '' || /[\s"\\]/.test(a) ? `"${a.replace(/[\\"]/g, '\\$&')}"` : a
}

export interface KVStepLike {
  op?: unknown
  command?: unknown
  args?: unknown
}

export function kvOp(kv: KVStepLike): KVOp | null {
  return isKVOp(kv.op) ? kv.op : null
}

export function kvLine(kv: KVStepLike): string {
  if (Array.isArray(kv.args)) return [typeof kv.command === 'string' ? kv.command : '', ...kv.args.map((a) => kvArg(String(a)))].join(' ').trim()
  const args = (kv.args && typeof kv.args === 'object' ? kv.args : {}) as Record<string, unknown>
  const op = kvOp(kv)
  const fields: KVTextField[] = op ? [...KV_OPS[op].fields, ...(op === 'set' ? (['expires_in'] as const) : [])] : []
  return fields
    .map((f) => args[f])
    .filter((v): v is string => typeof v === 'string')
    .map(kvArg)
    .join(' ')
}

export function kvErrorField(error: ExprIssue | null | undefined): string {
   
  return error?.field || 'key'
}

export interface KVField {
  name: string
  text: string
}

const KV_FIELDS = ['value', 'exists', 'number', 'bool', 'ok'] as const

export function kvFields(r: KvResult | null | undefined): KVField[] {
  if (!r) return []
  return KV_FIELDS.filter((f) => r[f] !== undefined).map((f) => ({ name: f, text: JSON.stringify(r[f]) }))
}

// 帧的 ID：主蓝图帧是 main，调用步骤进去的帧是「上一层帧 ID/调用步骤的序号」；同一张子蓝图调用两次是两个帧
export const MAIN_FRAME = 'main'

export function childFrame(parent: string, index: number): string {
  return `${parent}/${index}`
}

export interface FrameView {
  id: string
  frame: Frame
  // 进这个帧的那一步；主蓝图帧没有
  call: { frame: string; index: number; step: Step } | null
  depth: number
}

// 和 records.Walk 同一个顺序：一步一步走，遇到调用先走完它的帧再接着走
export function walkTrace(trace: Trace, fn: (frame: FrameView, step: Step, index: number) => void): void {
  const visit = (view: FrameView) => {
    ;(view.frame.steps ?? []).forEach((s, i) => {
      fn(view, s, i)
      if (s.call?.frame) visit({ id: childFrame(view.id, i), frame: s.call.frame, call: { frame: view.id, index: i, step: s }, depth: view.depth + 1 })
    })
  }
  visit({ id: MAIN_FRAME, frame: trace.main, call: null, depth: 0 })
}

export function traceFrames(trace: Trace): FrameView[] {
  const out: FrameView[] = [{ id: MAIN_FRAME, frame: trace.main, call: null, depth: 0 }]
  walkTrace(trace, (view, s, i) => {
    if (s.call?.frame) out.push({ id: childFrame(view.id, i), frame: s.call.frame, call: { frame: view.id, index: i, step: s }, depth: view.depth + 1 })
  })
  return out
}

export function findFrame(trace: Trace, id: string): FrameView | null {
  return traceFrames(trace).find((f) => f.id === id) ?? null
}

// 被「失败」输出接住的调用：调用步骤走了 failed，而且这一帧在它后面还有步骤
export function caughtCall(steps: Step[], i: number): boolean {
  return steps[i]?.call !== undefined && steps[i].port === PORT_FAILED && i < steps.length - 1
}

export const PORT_FAILED = 'failed'

export interface FailedAt {
  frame: string
  blueprint: FrameBlueprint
  step: Step
}

// 照 records.FailedStep：最里面真正让执行失败的一步；被接住的不算；同一帧里取最后一个
export function failedAt(trace: Trace): FailedAt | null {
  const inFrame = (id: string, f: Frame): FailedAt | null => {
    let out: FailedAt | null = null
    const steps = f.steps ?? []
    steps.forEach((s, i) => {
      if (s.call?.frame && !caughtCall(steps, i)) {
        const inner = inFrame(childFrame(id, i), s.call.frame)
        if (inner) {
          out = inner
          return
        }
      }
      if (s.status === 'failed' && s.error) out = { frame: id, blueprint: f.blueprint, step: s }
    })
    return out
  }
  return inFrame(MAIN_FRAME, trace.main)
}

export function failedStep(trace: Trace): Step | undefined {
  return failedAt(trace)?.step
}

export interface GotShown {
  kind: 'nil' | 'nilAt' | 'snapshot' | 'value' | 'none'
  text: string
}

// 取到的是消息 / 参与者时执行链只记「快照里的哪一个」，不记内容
export function gotShown(g: InputGot | null | undefined): GotShown {
  if (!g) return { kind: 'none', text: '' }
  if (g.nil) return g.snapshot ? { kind: 'nilAt', text: g.snapshot } : { kind: 'nil', text: '' }
  if (g.snapshot) return { kind: 'snapshot', text: g.snapshot }
  if (g.value !== undefined) return { kind: 'value', text: JSON.stringify(g.value) }
  return { kind: 'none', text: '' }
}

export function filledShown(i: Pick<StepInput, 'ref' | 'const'>): { kind: 'ref' | 'const' | 'none'; text: string } {
  if (i.ref) return { kind: 'ref', text: i.ref }
  if (i.const !== undefined) return { kind: 'const', text: JSON.stringify(i.const) }
  return { kind: 'none', text: '' }
}

export const CALL_END_TONE: Record<string, string> = {
  returned: 'tone-good',
  stopped: '',
  failed: 'tone-red',
  bypassed: 'tone-warning',
  aborted: 'tone-warning',
}

export function useTraceText() {
  const i18n = useI18n()
  const { t } = i18n
  const te = (key: string) => i18n.te(key)
  const pick = (base: string, key: string | null | undefined, fallback?: string) =>
    key && te(`${base}.${key}`) ? t(`${base}.${key}`) : (fallback ?? key ?? t('common.unknown'))
  const category = (c: string) => pick('failure.category', c, t('failure.category.internal'))
  const reasonOf = (e: { category: string; reason: string }) => (e.category === 'expression' ? pick('graphError', e.reason, e.reason) : pick('failure.reason', e.reason, e.reason))
  const issueText = useIssueText()
  const exprIssue = (e: Pick<ExprIssue, 'code' | 'param' | 'detail'>) => (te(`graphError.${e.code}`) ? issueText.error(e) : e.detail || e.code)

  return {
    category,
    reason: reasonOf,
    failure: (e: { category: string; reason: string } | null | undefined) => (e ? `${category(e.category)} · ${reasonOf(e)}` : ''),
    stepFailure: (s: Step) => {
      if (!s.error) return ''
      const cond = s.error.category === 'expression' ? s.condition?.error : undefined
      return `${category(s.error.category)} · ${cond ? exprIssue(cond) : reasonOf(s.error)}`
    },
    exprIssue,
    attemptOutcome: (outcome: string, category: string) => (outcome === 'ok' ? t('trace.attempt.ok') : reasonOf({ category, reason: outcome })),
    attemptStop: (stop: string) => pick('trace.attempt.stop', stop),
    outcome: (o: string) => pick('trace.outcome', o),
    keptFor: (k: string) => pick('trace.keptFor', k),
    callEnd: (k: string) => pick('trace.call.end', k),
    trigger: (k: string) => pick('trace.trigger', k),
    keyType: (k: string) => pick('trace.keyType', k),
    profileKind: (k: string) => pick('trace.profileKind', k),
    profileSource: (k: string) => pick('trace.profileSource', k),
    profileStatus: (status: string, kind?: string) =>
      status === 'not_found' && kind && te(`trace.profileNotFound.${kind}`) ? t(`trace.profileNotFound.${kind}`) : pick('trace.profileStatus', status),
    event: (e: string) => pick('blueprintTerms.event', e),
    kind: (k: string) => pick('blueprintTerms.kind', k),
    answer: (a: Answer) => {
      if (a.uncertain) return t('trace.answer.uncertain')
      if (a.yes !== undefined) return a.yes ? t('trace.answer.yes') : t('trace.answer.no')
      if (a.choice !== undefined) return a.choice
      return t('common.unknown')
    },
  }
}

export const RECORDED_TONE = 'tone-good'

export const LABELS_PER_RECORD = 10

export const PROFILE_TONE: Record<string, string> = {
  ok: 'tone-good',
  failed: 'tone-warning',
  over_budget: 'tone-warning',
  not_permitted: 'tone-warning',
}

export const KEPT_TONE: Record<string, string> = {
  failed: 'tone-red',
  debug: 'tone-warning',
  expired: '',
}

export const OUTCOME_TONE: Record<string, string> = {
  ok: '',
  failed: 'tone-red',
  expired: '',
  aborted: 'tone-warning',
}

export interface SwitchEvalView {
  branch: string
  label: string
  expr: string
  value: boolean | null
  reads: Read[] | null
  error?: ExprIssue
}

export interface SwitchView {
  taken: string
  // 走「否则」时为空
  takenLabel: string
  evals: SwitchEvalView[]
}

// 分支名和条件从当时的图里取：执行链只记分支 ID
export function switchView(s: Step, graph: Graph | null | undefined): SwitchView | null {
  if (s.kind !== 'switch') return null
  const node = graph?.nodes?.find((n) => n.id === s.node_id)
  const branches = new Map(switchBranches(node?.config).map((b) => [b.id, b]))
  const labelOf = (id: string) => branchLabel(branches.get(id)) || id
  const taken = s.branch ?? ''
  return {
    taken,
    takenLabel: taken && taken !== SWITCH_ELSE ? labelOf(taken) : '',
    evals: (s.evals ?? []).map((e) => ({
      branch: e.branch,
      label: labelOf(e.branch),
      expr: branches.get(e.branch)?.expr ?? '',
      value: e.value,
      reads: e.reads,
      ...(e.error ? { error: e.error } : {}),
    })),
  }
}

// 执行输出那一行：分流节点的端口是分支 ID，换成分支名
export function portLabel(s: Step, graph: Graph | null | undefined): string {
  if (!s.port || s.kind !== 'switch' || s.port === SWITCH_ELSE) return s.port ?? ''
  return switchView(s, graph)?.takenLabel || s.port
}
