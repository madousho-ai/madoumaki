import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { i18n } from '../i18n'
import type { Trace } from '../api/gen/types.gen'
import TraceHeader from './TraceHeader.vue'
import TraceView from './TraceView.vue'
import { PATHS } from '../components/icons'
import { messageSnapshot, recordedAt, sourceStep, v4Trace, type TraceOver } from '../testing/trace.fixture'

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
