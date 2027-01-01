import type { Call, Enrichment, Frame, FrameBlueprint, Graph, Message, Snapshot, Step, StepError, Trace } from '../api/gen/types.gen'

// 执行链 v4（contracts/execution.md §3）的测试数据：步骤在 main.steps，蓝图信息在 main.blueprint
export const MAIN_BLUEPRINT: FrameBlueprint = { id: 7, key: 'main', name: '主蓝图', version: 3 }

export function message(over: Partial<Message> = {}): Message {
  return {
    id: 42,
    date: 0,
    edit_date: 0,
    text: '看看 这个',
    caption: '',
    entities: null,
    caption_entities: null,
    buttons: null,
    media: null,
    forward_origin: null as never,
    from: { id: 111, name: 'Alice', username: 'alice', is_bot: false, is_premium: false },
    is_automatic_forward: false,
    quote: null,
    reply: null as never,
    sender_chat: null as never,
    via_bot: null as never,
    ...over,
  }
}

export function messageSnapshot(over: Partial<Message> = {}): Snapshot {
  return { v: 1, event: 'message', chat: { id: -100123, type: 'supergroup' }, message: message(over) }
}

// 主蓝图消息源的节点 ID 就是事件名
export function sourceStep(over: Partial<Step> = {}): Step {
  return { node_id: 'message', kind: 'event_source', name: '消息源', started_at: '', duration_ms: 0, status: 'ok', port: 'out', ...over }
}

export type TraceOver = Partial<Omit<Trace, 'main'>> & {
  steps?: Step[]
  blueprint?: Partial<FrameBlueprint>
  enrich?: Enrichment
  main?: Partial<Frame>
}

export function v4Trace(over: TraceOver = {}): Trace {
  const { steps, blueprint, enrich, main, ...rest } = over
  return {
    v: 4,
    task: 'task1',
    commit: 42,
    group_id: 12,
    event: 'message',
    trigger: 'auto',
    edited: false,
    edit_date: null,
    started_at: '2026-12-19T10:00:00.120Z',
    duration_ms: 1830,
    outcome: 'ok',
    recorded: null,
    labels: [],
    snapshot: messageSnapshot(),
    profiles: [],
    dry_run: false,
    workspace: false,
    ...rest,
    main: {
      blueprint: { ...MAIN_BLUEPRINT, ...blueprint },
      ...(enrich ? { enrich } : {}),
      steps: steps ?? [sourceStep()],
      ...main,
    },
  }
}

export function stepsOf(t: Trace): Step[] {
  return t.main.steps ?? []
}

export function recordedAt(node: string, blueprint = 'main'): Trace['recorded'] {
  return [{ blueprint, node }]
}

export function emptyGraph(): Graph {
  return { schema: 4, nodes: [], edges: [] }
}

// 嵌套执行链（execution.md §3）：调用步骤的 call.frame 是子蓝图那一帧
export const SUB_BLUEPRINT: FrameBlueprint = { id: 9, key: 'k3f9a2', name: '广告检测', version: 5 }

export function step(node_id: string, kind: string, over: Partial<Step> = {}): Step {
  return { node_id, kind, name: '', started_at: '', duration_ms: 0, status: 'ok', port: 'out', ...over }
}

export function startStep(over: Partial<Step> = {}): Step {
  return step('start', 'start', { name: '开始', ...over })
}

export function subFrame(steps: Step[], over: Partial<Frame> = {}): Frame {
  return { blueprint: { ...SUB_BLUEPRINT }, steps, ...over }
}

export function callStep(node_id: string, call: Call, over: Partial<Step> = {}): Step {
  return step(node_id, 'call_blueprint', { call, ...over })
}

// 子蓝图 k3f9a2：开始 → 有链接 → 是：记下 / 否：放过
export const SUB_GRAPH: Graph = {
  schema: 4,
  nodes: [
    {
      id: 'start',
      kind: 'start',
      name: '开始',
      pos: [0, 0],
      config: {
        event: 'message',
        inputs: [
          { id: 'i_target', name: 'target', type: 'message', required: true },
          { id: 'i_limit', name: 'limit', type: 'number', required: false },
        ],
      },
    },
    { id: 'cnd', kind: 'condition', name: '有链接', ref: 'c1', pos: [240, 0], config: { expr: 'true' } },
    { id: 'r1s', kind: 'record_sink', name: '记下', ref: 'r1', pos: [480, 0], config: { image_storage: 'metadata' } },
    { id: 'skip', kind: 'add_labels', name: '放过', ref: 'l1', pos: [480, 160], config: { labels: ['ok'] } },
  ],
  edges: [
    { from: 'start', port: 'out', to: 'cnd' },
    { from: 'cnd', port: 'yes', to: 'r1s' },
    { from: 'cnd', port: 'no', to: 'skip' },
  ],
}

export const NESTED_ERROR: StepError = { category: 'upstream', reason: 'invalid_key' }

// 主蓝图：消息源 → c1 调用 k3f9a2（走到头）→ c2 调用（直通）→ c3 调用（里面失败、被「失败」输出接住）→ a1
export function nestedTrace(over: TraceOver = {}): Trace {
  return v4Trace({
    steps: [
      sourceStep(),
      callStep(
        'c1',
        {
          end: 'returned',
          frame: subFrame(
            [startStep(), step('cnd', 'condition', { name: '有链接', port: 'yes' }), step('r1s', 'record_sink', { name: '记下', record: { subject_missing: true } })],
            { inputs: { target: { snapshot: 'reply_message' }, limit: { value: 3 } } },
          ),
        },
        { name: '查广告', inputs: { i_target: { ref: 'evt.reply_message', got: { snapshot: 'reply_message' } }, i_limit: { const: 3, got: { value: 3 } } } },
      ),
      callStep('c2', { end: 'bypassed' }, { name: '再查' }),
      callStep(
        'c3',
        {
          end: 'failed',
          frame: subFrame(
            [startStep(), step('cnd', 'condition', { name: '有链接', port: 'no' }), step('skip', 'add_labels', { name: '放过', status: 'failed', port: null, error: NESTED_ERROR })],
            { inputs: { target: { snapshot: 'message' } } },
          ),
        },
        { name: '兜底查', port: 'failed', inputs: { i_target: { ref: 'evt.message', got: { snapshot: 'message' } } } },
      ),
      step('a1', 'add_labels', { name: '标记' }),
    ],
    ...over,
  })
}
