import type { Enrichment, Frame, FrameBlueprint, Graph, Message, Snapshot, Step, Trace } from '../api/gen/types.gen'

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
