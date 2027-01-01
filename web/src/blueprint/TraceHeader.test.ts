import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { i18n } from '../i18n'
import type { Graph, Step, Trace } from '../api/gen/types.gen'
import TraceHeader from './TraceHeader.vue'
import TraceView from './TraceView.vue'
import { PATHS } from '../components/icons'
import { messageSnapshot, NESTED_ERROR, nestedTrace, recordedAt, sourceStep, step, SUB_BLUEPRINT, v4Trace, type TraceOver } from '../testing/trace.fixture'
import { placeholders } from '../testing/i18n'

function trace(over: TraceOver = {}): Trace {
  return v4Trace({ snapshot: messageSnapshot({ text: '排队的那条' }), ...over })
}

const expired = (over: TraceOver = {}) => trace({ outcome: 'expired', kept_for: 'expired', queued_ms: 72_000, duration_ms: 0, steps: [], ...over })

function mountHeader(t: Trace) {
  return mount(TraceHeader, { props: { trace: t, graph: null }, global: { plugins: [i18n] } })
}

enableAutoUnmount(afterEach)

describe('TraceHeader', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    i18n.global.locale.value = 'en'
  })

  it('shows how long the task queued beside the start and duration', () => {
    const w = mountHeader(trace({ queued_ms: 42 }))
    expect(w.get('[data-testid="trace-queued"]').text()).toBe('42 ms')
    expect(w.text()).toContain('Queued')
  })

  it('shows an older trace without the new fields as before', () => {
    const w = mountHeader(trace())
    expect(w.find('[data-testid="trace-queued"]').exists()).toBe(false)
    expect(w.find('[data-testid="trace-expired"]').exists()).toBe(false)
    expect(w.get('[data-testid="trace-outcome"]').text()).toContain(i18n.global.t('trace.outcome.ok'))
  })

  it('says an expired task was not executed because it queued too long, in a neutral tone', () => {
    const w = mountHeader(expired())
    const v = w.get('[data-testid="trace-outcome"]')
    expect(v.text()).toContain('Expired')
    expect(v.classes()).not.toContain('tone-red')
    expect(w.get('[data-testid="trace-expired"]').text()).toBe('Queued 1 m 12 s, over the limit; not executed')
    expect(w.get('[data-testid="trace-queued"]').text()).toBe('1 m 12 s')
  })

  it('marks an expired task with a neutral clock, not the success check', () => {
    const svg = (html: string) => {
      const el = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
      el.innerHTML = html
      return el.innerHTML
    }
    const icon = (t: Trace) => mountHeader(t).get('[data-testid="trace-outcome"] > svg.icon').element.innerHTML
    expect(icon(expired())).not.toBe(svg(PATHS.check))
    expect(icon(expired())).toBe(svg(PATHS.clock))
    expect(icon(trace())).toBe(svg(PATHS.check))
  })

  it('says it in Chinese', () => {
    i18n.global.locale.value = 'zh-CN'
    const w = mountHeader(expired())
    expect(w.get('[data-testid="trace-outcome"]').text()).toContain('过期放弃')
    expect(w.get('[data-testid="trace-expired"]').text()).toBe('排队 1 m 12 s，超过上限，没有执行')
    expect(w.text()).toContain('排队')
  })

  it.each([
    ['ok and recorded', { outcome: 'ok', recorded: recordedAt('r1') }, ['tone-good']],
    ['ok without a record', { outcome: 'ok' }, []],
    ['failed', { outcome: 'failed', recorded: recordedAt('r1') }, ['tone-red']],
    ['aborted', { outcome: 'aborted' }, ['tone-warning']],
    ['expired', { outcome: 'expired' }, []],
  ] as [string, TraceOver, string[]][])('colors the verdict of an execution that is %s', (_, over, tones) => {
    const classes = mountHeader(trace(over)).get('[data-testid="trace-outcome"]').classes()
    expect(classes.filter((c) => c.startsWith('tone-'))).toEqual(tones)
  })

  it('marks an aborted execution with the warning icon, like a failed one', () => {
    const svg = (html: string) => {
      const el = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
      el.innerHTML = html
      return el.innerHTML
    }
    const icon = (t: Trace) => mountHeader(t).get('[data-testid="trace-outcome"] > svg.icon').element.innerHTML
    expect(icon(trace({ outcome: 'aborted' }))).toBe(svg(PATHS.warn))
    expect(icon(trace({ outcome: 'failed' }))).toBe(svg(PATHS.warn))
    expect(icon(trace({ outcome: 'ok', recorded: recordedAt('r1') }))).toBe(svg(PATHS.record))
  })

  it('names the main blueprint and its version, and the record node from recorded', () => {
    const w = mountHeader(
      trace({
        recorded: recordedAt('r1'),
        blueprint: { name: '入口', version: 12 },
        steps: [sourceStep(), { node_id: 'r1', kind: 'record_sink', name: '记下来', started_at: '', duration_ms: 0, status: 'ok', port: 'out' }],
      }),
    )
    expect(w.get('[data-testid="trace-blueprint"]').text()).toBe('入口 v12')
    expect(w.get('[data-testid="trace-recorded"]').text()).toBe('Recorded · 记下来')
  })

  it('still shows the event snapshot of an expired task, with no steps', () => {
    const w = mount(TraceView, { props: { trace: expired(), graph: null, nodeKinds: null, events: null }, global: { plugins: [i18n], stubs: { BlueprintCanvas: true } } })
    expect(w.text()).toContain('排队的那条')
    expect(w.find('[data-testid="step-0"]').exists()).toBe(false)
  })
})

describe('TraceHeader commit and failures in sub blueprints', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
    placeholders({ 'trace.workspaceOn': ['id'], 'trace.inBlueprint': ['blueprint', 'node'] })
  })

  const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))
  const header = (tr: Trace) => mount(TraceHeader, { props: { trace: tr, graph: null, jumpFailed: true }, global: { plugins: [i18n] } })
  const failure = `${t('failure.category.upstream')} · ${t('failure.reason.invalid_key')}`

  it('shows the commit the execution ran', () => {
    const w = header(trace({ commit: 42 }))
    expect(w.get('[data-testid="trace-commit"]').text()).toBe('#42')
    expect(w.find('[data-testid="trace-workspace"]').exists()).toBe(false)
    expect(header(trace({ commit: null })).get('[data-testid="trace-commit"]').text()).toBe(t('trace.noCommit'))
  })

  it('says a dry run ran the graphs of the workspace, on top of which commit', () => {
    const w = header(trace({ commit: 41, workspace: true, dry_run: true, trigger: 'dry_run' }))
    expect(w.get('[data-testid="trace-workspace"]').text()).toBe(t('trace.workspace'))
    expect(w.get('[data-testid="trace-commit"] span').text()).toBe(t('trace.workspaceOn', { id: 41 }))
    const fresh = header(trace({ commit: null, workspace: true, dry_run: true, trigger: 'dry_run' }))
    expect(fresh.get('[data-testid="trace-commit"] span').text()).toBe(t('trace.workspaceNoBase'))
    expect(fresh.get('[data-testid="trace-workspace"]').text()).toBe(t('trace.workspace'))
  })

  it('names the sub blueprint and the node a failure inside it happened at, and jumps into that frame', async () => {
    const [src, c1, , c3] = nestedTrace().main.steps!
    const w = header(nestedTrace({ outcome: 'failed', steps: [src, c1, c3] }))
    expect(w.get('[data-testid="trace-failed-at"]').text()).toBe(`${t('trace.inBlueprint', { blueprint: SUB_BLUEPRINT.name, node: '放过' })} · ${failure}`)
    await w.get('[data-testid="trace-show-failed"]').trigger('click')
    expect(w.emitted('showFailed')).toEqual([['skip', 'main/2']])
  })

  it('names a failed node of the main blueprint without a blueprint, in the main frame', async () => {
    const w = header(trace({ outcome: 'failed', steps: [sourceStep(), step('k1', 'decision', { name: '金钱', status: 'failed', port: null, error: NESTED_ERROR })] }))
    expect(w.get('[data-testid="trace-failed-at"]').text()).toBe(`金钱 · ${failure}`)
    await w.get('[data-testid="trace-show-failed"]').trigger('click')
    expect(w.emitted('showFailed')).toEqual([['k1', 'main']])
  })

  it('names no failed node when the failed output of the call caught the failure', () => {
    const w = header(nestedTrace())
    expect(w.find('[data-testid="trace-failed-at"]').exists()).toBe(false)
    expect(w.find('[data-testid="trace-show-failed"]').exists()).toBe(false)
  })
})

// 试跑子蓝图时必填输入读到空：没有走到任何节点，原因只在整次执行的 error 上
describe('TraceHeader failure without a failed step', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  const SUB_GRAPH = {
    schema: 4,
    nodes: [{ id: 'start', kind: 'start', ref: '', pos: [0, 0], config: { event: 'message', inputs: [{ id: 'i_msg', name: '消息', type: 'message', required: true }], enrich: {} } }],
    edges: [],
  } as unknown as Graph
  const dryRun = (error: Trace['error'], steps: Step[] = []) =>
    trace({ outcome: 'failed', dry_run: true, workspace: true, trigger: 'dry_run', blueprint: SUB_BLUEPRINT, steps, error })
  const header = (tr: Trace, graph: Graph | null = SUB_GRAPH) => mount(TraceHeader, { props: { trace: tr, graph }, global: { plugins: [i18n] } })

  it('names the sub blueprint input that read nil, by the name its start node gives it', () => {
    const w = header(dryRun({ category: 'nil_input', reason: 'i_msg' }))
    expect(w.get('[data-testid="trace-failure"]').text()).toBe('Data input is nil · 消息')
  })

  it('names the sub blueprint input of the graphs map before the single graph', () => {
    const w = mount(TraceHeader, { props: { trace: dryRun({ category: 'nil_input', reason: 'i_msg' }), graph: null, graphs: { [SUB_BLUEPRINT.key]: SUB_GRAPH } }, global: { plugins: [i18n] } })
    expect(w.get('[data-testid="trace-failure"]').text()).toBe('Data input is nil · 消息')
  })

  it('falls back to the input ID when the graph has no such input or is not loaded', () => {
    expect(header(dryRun({ category: 'nil_input', reason: 'i_gone' })).get('[data-testid="trace-failure"]').text()).toBe('Data input is nil · i_gone')
    expect(header(dryRun({ category: 'nil_input', reason: 'i_msg' }), null).get('[data-testid="trace-failure"]').text()).toBe('Data input is nil · i_msg')
  })

  it('says any other failure with the usual failure text', () => {
    expect(header(dryRun({ category: 'upstream', reason: 'invalid_key' })).get('[data-testid="trace-failure"]').text()).toBe('LLM upstream error · Invalid key')
  })

  it('says it in Chinese', () => {
    i18n.global.locale.value = 'zh-CN'
    expect(header(dryRun({ category: 'nil_input', reason: 'i_msg' })).get('[data-testid="trace-failure"]').text()).toBe('数据输入为空 · 消息')
  })

  it('shows only the failed step when there is one', () => {
    const w = header(dryRun({ category: 'upstream', reason: 'invalid_key' }, [sourceStep(), step('k1', 'decision', { name: '金钱', status: 'failed', port: null, error: NESTED_ERROR })]))
    expect(w.get('[data-testid="trace-failed-at"]').text()).toBe('金钱 · LLM upstream error · Invalid key')
    expect(w.find('[data-testid="trace-failure"]').exists()).toBe(false)
  })

  it('leaves a failed record write to its own notice', () => {
    const w = header(trace({ outcome: 'ok', error: { category: 'internal', reason: 'record_write' } }))
    expect(w.find('[data-testid="trace-record-write"]').exists()).toBe(true)
    expect(w.find('[data-testid="trace-failure"]').exists()).toBe(false)
  })

  it('shows nothing when the execution has no error', () => {
    expect(header(dryRun(undefined)).find('[data-testid="trace-failure"]').exists()).toBe(false)
  })
})
