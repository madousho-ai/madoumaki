import type {
  ActionStep,
  BlueprintTraceSummary,
  ExecutionRecordDetail,
  ExecutionRecordItem,
  FailedSummary,
  Frame,
  FrameBlueprint,
  Step,
  StepError,
  StepInput,
  Trace,
} from '../api/gen/types.gen'
import * as fx from './fixtures'
import { GONE_COMMIT_ID } from './history'

// 群 12 的嵌套执行链：主蓝图 cl1 调用广告检测（kad0001）的各种结果。记录和临时执行日志用同一份执行链
const NOW = Date.UTC(2026, 11, 22, 10)
const ago = (m: number) => new Date(NOW - m * 60_000).toISOString()

export const AD_FRAME_BLUEPRINT: FrameBlueprint = { id: fx.AD_BLUEPRINT_ID, key: fx.AD_SUB_KEY, name: '广告检测', version: 3 }
const BLUEPRINT_IDS: Record<string, number> = { main: fx.BLUEPRINT_ID, [fx.AD_SUB_KEY]: fx.AD_BLUEPRINT_ID }

// 记录 990 指着早已清理的提交 11（取提交 404，页面说「已被清理」）；991 指着的提交取图固定 503（页面说「取图失败」）
export const PRUNED_COMMIT_ID = GONE_COMMIT_ID
export const GRAPH_UNAVAILABLE_COMMIT_ID = 900
export const PRUNED_RECORD_ID = 990
export const GRAPH_UNAVAILABLE_RECORD_ID = 991
// 37 和回到 37 的 40 里，调用节点的「失败」输出没接
const UNCAUGHT_COMMIT_ID = 40

const AD_TEXT = '加我领福利 速来'

function step(node: string, kind: string, name: string, over: Partial<Step> = {}): Step {
  return { node_id: node, kind, name, started_at: ago(30), duration_ms: 0, status: 'ok', port: 'out', ...over }
}

const refIn = (ref: string, snapshot: string, nil = false): StepInput => ({ ref, got: nil ? { snapshot, nil: true } : { snapshot } })
const constIn = (v: unknown): StepInput => ({ const: v, got: { value: v } })

function decision(prob: number): NonNullable<Step['decision']> {
  return {
    llm_upstream: { kind: 'platform', id: 3, name: 'DeepSeek' },
    model: 'deepseek-chat',
    key_type: 'platform',
    requests: 1,
    input_tokens: 380,
    output_tokens: 12,
    images: { reason: '', sent: [] },
    missing: null,
    material: { message: { text: AD_TEXT } },
    answers: { ad: { yes: prob >= 0.5, probability: prob } },
    response: { answers: { q0: { type: 'noul', noul: prob } } },
    response_truncated: false,
  }
}

function action(kind: ActionStep['action'], over: Partial<ActionStep> = {}): ActionStep {
  return {
    action: kind,
    result: 'ok',
    reason: '',
    raw: '',
    effective: '',
    target: { channel: false, id: 111, name: 'Alice' },
    message_id: 52,
    seconds: null,
    text: '',
    truncated: false,
    reads: [],
    error: null as never,
    mentions: [],
    reply_to: null,
    delete_after: null,
    recipients: null,
    ...over,
  }
}

function cond(id: string, name: string, expr: string, reads: NonNullable<Step['condition']>['reads'], result: boolean): Step {
  return step(id, 'condition', name, { port: result ? 'yes' : 'no', condition: { expr, result, reads } })
}

const SUB_START = step('start', 'start', '开始')
const subDecision = (prob: number) => step('k1', 'decision', '像广告吗', { duration_ms: 900, inputs: { material: refIn('input.i_msg', 'message') }, decision: decision(prob) })
const subCheck = (prob: number) =>
  cond(
    'c1',
    '够格了吗',
    'd1.ad.prob >= input.i_thr',
    [
      { path: 'd1.ad.prob', nil: false, value: prob },
      { path: 'input.i_thr', nil: false, value: 0.9 },
    ],
    prob >= 0.9,
  )
const SUB_RECORD = step('r1', 'record_sink', '记录被回复的那条', {
  inputs: { subject: refIn('evt.reply_message', 'reply_message', true) },
  record: { downgraded: false, image_storage: 'metadata', labels: [], subject_missing: true },
})
const subDelete = (over: Partial<Step> = {}) => step('a1', 'delete_message', '删掉', { duration_ms: 120, inputs: { message: refIn('input.i_msg', 'message') }, action: action('delete_message'), ...over })
const SUB_STOP = step('s1', 'stop', '到此为止', { port: null })

// 帧的 inputs 按普通输入名字，调用步骤的 inputs 按普通输入 ID
const FRAME_INPUTS: Frame['inputs'] = { 消息: { snapshot: 'message' }, 发送者: { snapshot: 'sender' }, 阈值: { value: 0.9 }, 备注: { nil: true } }
const CALL_INPUTS: Step['inputs'] = { i_msg: refIn('evt.message', 'message'), i_who: refIn('evt.sender', 'sender'), i_thr: constIn(0.9) }

const adFrame = (steps: Step[]): Frame => ({ blueprint: AD_FRAME_BLUEPRINT, inputs: FRAME_INPUTS, steps })

function callStep(call: NonNullable<Step['call']>, over: Partial<Step> = {}): Step {
  return step(fx.CALL_NODE_ID, 'call_blueprint', '先过一遍广告检测', { duration_ms: 1100, inputs: CALL_INPUTS, call, ...over })
}

const HEAD = [fx.SOURCE_STEP, fx.quickStep({}), fx.SWITCH_ELSE]

const MAIN_TAIL: Step[] = [
  step('k1', 'decision', '广告判断', { duration_ms: 950, inputs: { material: refIn('evt.message', 'message') }, decision: decision(0.85) }),
  cond('c0', '是广告吗', 'd1.ad.prob >= 0.8', [{ path: 'd1.ad.prob', nil: false, value: 0.85 }], true),
  step('a3', 'delete_message', '删除消息', { duration_ms: 110, inputs: { message: refIn('evt.message', 'message') }, action: action('delete_message') }),
  step('a6', 'ban', '封禁', { duration_ms: 140, inputs: { participant: refIn('evt.sender', 'sender') }, action: action('ban') }),
  step('r1', 'record_sink', '记录', { inputs: { subject: refIn('evt', 'message') }, record: { downgraded: false, image_storage: 'metadata', labels: ['疑似广告'] } }),
]

const RECORD_R4 = step('r4', 'record_sink', '记录检测失败', { inputs: { subject: refIn('evt', 'message') }, record: { downgraded: false, image_storage: 'metadata', labels: [] } })

const UPSTREAM_ERR: StepError = { category: 'upstream', reason: 'upstream_error' }
const GONE_ERR: StepError = { category: 'action', reason: 'gone' }
const ABORT_ERR: StepError = { category: 'timeout', reason: 'task_timeout' }

function must<T>(v: T | undefined): T {
  if (v === undefined) throw new Error('mock traces are inconsistent')
  return v
}

const nested = (task: string, steps: Step[], over: Partial<Trace> = {}): Trace => fx.trace(steps, { task, started_at: ago(30), labels: [], ...over })

const RETURNED_FRAME = adFrame([SUB_START, subDecision(0.85), subCheck(0.85)])
const CAUGHT_FRAME = adFrame([SUB_START, step('k1', 'decision', '像广告吗', { duration_ms: 30_000, status: 'failed', port: null, inputs: { material: refIn('input.i_msg', 'message') }, error: UPSTREAM_ERR })])

export const TRACES = {
  // 走到头：回到主蓝图从 out 接着走，主蓝图的记录节点记下
  returned: nested('task20', [...HEAD, callStep({ end: 'returned', frame: RETURNED_FRAME }), ...MAIN_TAIL], { labels: ['疑似广告'], recorded: [{ blueprint: 'main', node: 'r1' }], subject: 'event' }),
  // 停止：子蓝图里记录（主体是被回复的消息，这次没有）、删消息、停止；调用节点后面不执行
  stopped: nested('task21', [...HEAD, callStep({ end: 'stopped', frame: adFrame([SUB_START, subDecision(0.97), subCheck(0.97), SUB_RECORD, subDelete(), SUB_STOP]) }, { port: null })], {
    recorded: [{ blueprint: fx.AD_SUB_KEY, node: 'r1' }],
  }),
  // 被「失败」输出接住：调用步骤走 failed，主蓝图接着记录；摘要不算失败
  caught: nested('task22', [...HEAD, callStep({ end: 'failed', frame: CAUGHT_FRAME }, { port: 'failed' }), RECORD_R4], { recorded: [{ blueprint: 'main', node: 'r4' }], subject: 'event' }),
  // 没接住（提交 40 的「失败」输出没接）：子蓝图先记录再删消息失败，整次执行失败
  uncaught: nested(
    'task23',
    [fx.SOURCE_STEP, callStep({ end: 'failed', frame: adFrame([SUB_START, subDecision(0.97), subCheck(0.97), SUB_RECORD, subDelete({ status: 'failed', port: null, action: action('delete_message', { result: 'failed', reason: 'gone' }), error: GONE_ERR })]) }, { status: 'failed', port: null, error: GONE_ERR })],
    { commit: UNCAUGHT_COMMIT_ID, outcome: 'failed', recorded: [{ blueprint: fx.AD_SUB_KEY, node: 'r1' }] },
  ),
  // 中止：总时限到了，调用步骤失败、没有端口，「失败」输出不走
  aborted: nested('task24', [...HEAD, callStep({ end: 'aborted', frame: adFrame([SUB_START, step('k1', 'decision', '像广告吗', { duration_ms: 118_000, status: 'failed', port: null, inputs: { material: refIn('input.i_msg', 'message') }, error: ABORT_ERR })]) }, { status: 'failed', port: null, error: ABORT_ERR })], {
    outcome: 'aborted',
    recorded: [],
    duration_ms: 120_000,
  }),
  // 必填输入读到空（频道身份发言，evt.sender 是空）：没有帧，走 failed
  nilInput: nested('task25', [...HEAD, callStep({ end: 'failed' }, { duration_ms: 0, port: 'failed', inputs: { ...CALL_INPUTS, i_who: refIn('evt.sender', 'sender', true) } }), RECORD_R4], { recorded: [{ blueprint: 'main', node: 'r4' }], subject: 'event' }),
} satisfies Record<string, Trace>

// 主蓝图试跑在直通关着时进子蓝图的那一步
export const CALL_RETURNED = must(TRACES.returned.main.steps?.find((st) => st.call))

// 子蓝图自己的临时执行日志只含它的步骤：被接住的失败，和调试模式下被调用的那次
const subLog = (from: Trace, frame: Frame): Trace => ({ ...from, main: frame, recorded: [], labels: [], profiles: [], images: null })

export const SUB_TRACES: Record<string, Trace> = {
  [`task22-${String(fx.AD_BLUEPRINT_ID)}`]: { ...subLog(TRACES.caught, CAUGHT_FRAME), kept_for: 'failed' },
  [`task20-${String(fx.AD_BLUEPRINT_ID)}`]: { ...subLog(TRACES.returned, RETURNED_FRAME), kept_for: 'debug' },
}

export const MAIN_TRACES: Record<string, Trace> = {
  [`task23-${String(fx.BLUEPRINT_ID)}`]: { ...TRACES.uncaught, kept_for: 'failed' },
  [`task24-${String(fx.BLUEPRINT_ID)}`]: { ...TRACES.aborted, kept_for: 'failed' },
}

function* walk(f: Frame): Generator<{ blueprint: FrameBlueprint; step: Step; caught: boolean }> {
  const steps = f.steps ?? []
  for (const [i, s] of steps.entries()) {
    const caught = s.call !== undefined && s.port === 'failed' && i < steps.length - 1
    yield { blueprint: f.blueprint, step: s, caught }
    if (s.call?.frame && !caught) yield* walk(s.call.frame)
  }
}

// 和后端一样：取最里面真正出事的那一步；被「失败」输出接住的不算
export function failedOf(t: Trace): { blueprint: string; step: Step } | null {
  let out: { blueprint: string; step: Step } | null = null
  for (const w of walk(t.main)) if (w.step.status === 'failed' && w.step.error) out = { blueprint: w.blueprint.key, step: w.step }
  return out
}

function summaryFailed(t: Trace): FailedSummary | undefined {
  const f = failedOf(t)
  return f?.step.error ? { blueprint: f.blueprint, node: f.step.name, category: f.step.error.category, reason: f.step.error.reason } : undefined
}

export function traceSummary(id: string, t: Trace): BlueprintTraceSummary {
  const f = failedOf(t)
  return {
    id,
    task: t.task,
    event: t.event as BlueprintTraceSummary['event'],
    edited: false,
    started_at: t.started_at,
    outcome: t.outcome as BlueprintTraceSummary['outcome'],
    kept_for: (t.kept_for ?? (f ? 'failed' : 'debug')) as BlueprintTraceSummary['kept_for'],
    failed_blueprint: f?.blueprint ?? null,
    failed_node: f?.step.node_id ?? null,
    recorded: (t.recorded ?? []).length > 0,
    error: f?.step.error,
    queued_ms: 30,
  }
}

export function blueprintsOf(t: Trace): { through: Set<number>; recorded: Set<number> } {
  const through = new Set<number>()
  for (const w of walk(t.main)) if (w.step.call?.frame) through.add(w.step.call.frame.blueprint.id)
  const recorded = new Set((t.recorded ?? []).map((r) => BLUEPRINT_IDS[r.blueprint]).filter((x) => x !== undefined))
  return { through, recorded }
}

function detail(id: number, minutes: number, t: Trace, over: Partial<ExecutionRecordItem> = {}): ExecutionRecordDetail {
  const base = fx.recordItem(id, id % 4)
  const failed = summaryFailed(t)
  return {
    ...base,
    created_at: ago(minutes),
    commit_id: t.commit ?? fx.HEAD_COMMIT_ID,
    labels: t.labels,
    ...over,
    summary: { ...base.summary, excerpt: AD_TEXT, answers: [], ...(failed ? { failed } : {}), ...over.summary },
    trace: { ...t, started_at: ago(minutes) },
  }
}

const NESTED_RECORDS: ExecutionRecordDetail[] = [
  detail(1004, 3, TRACES.stopped),
  detail(1005, 4, TRACES.caught),
  detail(1006, 5, TRACES.nilInput, { summary: { excerpt: '频道身份发的消息', subject: { name: '某频道', username: null }, answers: [], link: 'https://t.me/c/1234567890/53' } }),
  detail(1007, 6, TRACES.uncaught),
]

// 生成的那批记录都走「走到头」那条执行链；990、991 改指演示取图失败的两个提交
function generic(item: ExecutionRecordItem): ExecutionRecordDetail {
  const commit = item.id === PRUNED_RECORD_ID ? PRUNED_COMMIT_ID : item.id === GRAPH_UNAVAILABLE_RECORD_ID ? GRAPH_UNAVAILABLE_COMMIT_ID : item.commit_id
  return { ...item, commit_id: commit, trace: { ...TRACES.returned, commit, started_at: item.created_at } }
}

const GENERIC = Array.from({ length: 12 }, (_, i) => generic(fx.recordItem(fx.RECORD_ID - i, i)))

export const RECORD_DETAILS: ExecutionRecordDetail[] = [fx.JOIN_RECORD, fx.KV_RECORD, ...NESTED_RECORDS, ...GENERIC]

export const RECORDS: ExecutionRecordItem[] = RECORD_DETAILS.map((r) => Object.fromEntries(Object.entries(r).filter(([k]) => k !== 'trace')) as ExecutionRecordItem)

export function recordDetail(id: number): ExecutionRecordDetail | undefined {
  return RECORD_DETAILS.find((r) => r.id === id)
}

export function recordBlueprints(id: number) {
  const r = recordDetail(id)
  return r ? blueprintsOf(r.trace) : { through: new Set<number>(), recorded: new Set<number>() }
}
