import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { i18n } from '../i18n'
import type { ActionRecipient, ActionStep, Attempt, Graph, Step, Trace } from '../api/gen/types.gen'
import { callStep, nestedTrace, sourceStep, startStep, step, SUB_BLUEPRINT, SUB_GRAPH, subFrame, v4Trace } from '../testing/trace.fixture'
import { placeholders } from '../testing/i18n'
import TraceAttempts from './TraceAttempts.vue'
import TraceSteps from './TraceSteps.vue'
import { dateTime } from '../format'

function decisionStep(attempts: Attempt[] | null): Step {
  return {
    node_id: 'k1',
    kind: 'decision',
    name: '金钱',
    started_at: '2026-12-19T10:00:00.200Z',
    duration_ms: 4200,
    status: 'ok',
    port: 'out',
    decision: {
      llm_upstream: { kind: 'platform', id: 3, name: 'Jev' },
      images: null as unknown as NonNullable<Step['decision']>['images'],
      model: 'jev-1',
      key_type: 'platform',
      requests: 3,
      input_tokens: 321,
      output_tokens: 12,
      material: {},
      answers: {},
      missing: null,
      response: null,
      response_truncated: false,
      attempts,
    },
  }
}

function trace(attempts: Attempt[] | null): Trace {
  return v4Trace({ duration_ms: 4300, snapshot: null as unknown as Trace['snapshot'], steps: [sourceStep(), decisionStep(attempts)] })
}

const at = (over: Partial<Attempt>): Attempt => ({ started_at: '2026-12-19T10:00:00.200Z', duration_ms: 820, outcome: 'ok', requests: 1, ...over })

const THREE: Attempt[] = [
  at({ outcome: 'rate_limited', retry_after_ms: 2000 }),
  at({ started_at: '2026-12-19T10:00:03.020Z', duration_ms: 1310, outcome: 'upstream_error' }),
  at({ started_at: '2026-12-19T10:00:05.400Z', duration_ms: 640, outcome: 'upstream_error', stop: 'retries_exhausted' }),
]

function mountSteps(t: Trace) {
  return mount(TraceSteps, { props: { trace: t, graph: null, selected: null }, global: { plugins: [i18n] } })
}

enableAutoUnmount(afterEach)

describe('TraceSteps attempts', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  it('marks only expandable step titles with aria-expanded', async () => {
    const w = mountSteps(trace(null))
    const titles = w.findAll('.tv-step-title')
    expect(titles[0].attributes('aria-expanded')).toBeUndefined()
    expect(titles[1].attributes('aria-expanded')).toBe('true')
    await titles[0].trigger('click')
    expect(w.emitted('select')?.at(-1)).toEqual(['message', true])
  })

  it('lists every attempt of a decision step in a small table', () => {
    const w = mountSteps(trace(THREE))
    const box = w.get('[data-testid="attempts-1"]')
    const rows = box.findAll('tbody tr')
    expect(rows).toHaveLength(3)
    expect(rows[0].text()).toContain('1')
    expect(rows[0].text()).toContain('820 ms')
    expect(rows[0].text()).toContain('Rate limited or overloaded')
    expect(rows[0].text()).toContain('2.00 s')
    expect(rows[1].text()).toContain('1.31 s')
    expect(rows[1].text()).toContain('Upstream error')
    expect(box.findAll('thead th').map((th) => th.text())).toEqual(['#', 'Started', 'Took', 'Result', 'Requests', 'retry-after'])
  })

  it('says why it did not try again when the last attempt stopped', () => {
    const w = mountSteps(trace(THREE))
    expect(w.get('[data-testid="attempts-1"] [data-testid="attempts-stop"]').text()).toBe('Not tried again: no retries left')
  })

  it('says when the wait was longer than the task had left', () => {
    const w = mountSteps(trace([at({ outcome: 'rate_limited', retry_after_ms: 60_000, stop: 'wait_exceeds_deadline' })]))
    const box = w.get('[data-testid="attempts-1"]')
    expect(box.find('table').exists()).toBe(true)
    expect(box.get('[data-testid="attempts-stop"]').text()).toBe('Not tried again: the wait is longer than the task has left')
  })

  it('folds a single successful attempt into one line that opens to the table', async () => {
    const w = mountSteps(trace([at({ requests: 2 })]))
    const box = w.get('[data-testid="attempts-1"]')
    expect(box.find('table').exists()).toBe(false)
    const toggle = box.get('[data-testid="attempts-toggle"]')
    expect(toggle.text()).toBe('1 attempt')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    const rows = box.findAll('tbody tr')
    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('Succeeded')
    expect(rows[0].text()).toContain('2')
    expect(box.find('[data-testid="attempts-stop"]').exists()).toBe(false)
  })

  it('writes on the folded line how long a single attempt waited for the rate limit', () => {
    const w = mountSteps(trace([at({ waited_ms: 1500 })]))
    expect(w.get('[data-testid="attempts-1"] [data-testid="attempts-toggle"]').text()).toBe('1 attempt · waited 1.50 s for the rate limit')
  })

  it('has the rate limit column only when an attempt waited', () => {
    const plain = mountSteps(trace(THREE))
    expect(plain.get('[data-testid="attempts-1"]').findAll('thead th').map((th) => th.text())).not.toContain('Rate limit wait')

    const waited = mountSteps(trace([at({ outcome: 'rate_limited', waited_ms: 300 }), at({ outcome: 'ok' })]))
    const box = waited.get('[data-testid="attempts-1"]')
    expect(box.findAll('thead th').map((th) => th.text())).toContain('Rate limit wait')
    const rows = box.findAll('tbody tr')
    expect(rows[0].text()).toContain('300 ms')
    expect(rows[1].findAll('td')[3].text()).toBe('—')
  })

  it('shows nothing for a decision step without attempts', () => {
    expect(mountSteps(trace(null)).find('[data-testid="attempts-1"]').exists()).toBe(false)
    expect(mountSteps(trace([])).find('[data-testid="attempts-1"]').exists()).toBe(false)
  })

  it('shows the code itself for an outcome it has no text for', () => {
    const w = mountSteps(trace([at({ outcome: 'brand_new_code', stop: 'retries_exhausted' })]))
    expect(w.get('[data-testid="attempts-1"] tbody tr').text()).toContain('brand_new_code')
  })

  it('shows Chinese text', () => {
    i18n.global.locale.value = 'zh-CN'
    const w = mountSteps(trace(THREE))
    expect(w.get('[data-testid="attempts-1"] [data-testid="attempts-stop"]').text()).toBe('没有再试：重试次数用完')
  })
})

function actionStep(action: ActionStep): Step {
  return { node_id: 'a1', kind: action.action, name: '', started_at: '2026-12-19T10:00:05.000Z', duration_ms: 1200, status: 'ok', port: 'out', action }
}

function action(over: Partial<ActionStep>): ActionStep {
  return {
    action: 'ban',
    delete_after: null,
    effective: '',
    error: null as unknown as ActionStep['error'],
    mentions: null,
    message_id: null,
    raw: '',
    reads: null,
    reason: '',
    recipients: null,
    reply_to: null,
    result: 'ok',
    seconds: null,
    target: null as unknown as ActionStep['target'],
    text: '',
    truncated: false,
    ...over,
  }
}

function actionTrace(a: ActionStep): Trace {
  const base = trace(null)
  return { ...base, main: { ...base.main, steps: [base.main.steps![0], actionStep(a)] } }
}

const recipient = (id: number, attempts: Attempt[] | null): ActionRecipient => ({ id, name: `admin ${id}`, merged: 0, reason: '', result: 'ok', attempts })

describe('TraceSteps waiting for the rate limit', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  function limitWaitTrace(attempts: Attempt[] | null): Trace {
    const t = trace(attempts)
    t.outcome = 'failed'
    t.main.steps![1] = { ...t.main.steps![1], status: 'failed', port: null, error: { category: 'timeout', reason: 'limit_wait' } }
    return t
  }

  it('says the step timed out waiting for the rate limit and has no attempts', () => {
    const w = mountSteps(limitWaitTrace(null))
    const err = w.get('[data-testid="step-1"] [data-testid="step-error"]').text()
    expect(err).toContain('Timed out · Timed out waiting for the rate limit')
    expect(err).toContain('limit_wait')
    expect(w.find('[data-testid="attempts-1"]').exists()).toBe(false)
  })

  it('names an attempt that stopped at the rate limit', () => {
    const w = mountSteps(limitWaitTrace([at({ outcome: 'limit_wait', requests: 1, waited_ms: 2500 })]))
    const box = w.get('[data-testid="attempts-1"]')
    expect(box.findAll('thead th').map((th) => th.text())).toContain('Rate limit wait')
    const row = box.get('tbody tr')
    expect(row.text()).toContain('Timed out waiting for the rate limit')
    expect(row.text()).toContain('2.50 s')
  })

  it('shows Chinese text', () => {
    i18n.global.locale.value = 'zh-CN'
    const w = mountSteps(limitWaitTrace(null))
    expect(w.get('[data-testid="step-1"] [data-testid="step-error"]').text()).toContain('等限流超时')
  })
})

describe('TraceSteps action attempts', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  it('lists the attempts of an action step without a requests column', () => {
    const w = mountSteps(actionTrace(action({ attempts: [at({ outcome: 'telegram_rate_limited', requests: undefined, retry_after_ms: 1000 }), at({ requests: undefined })] })))
    const box = w.get('[data-testid="action-1-attempts"]')
    expect(box.findAll('thead th').map((th) => th.text())).toEqual(['#', 'Started', 'Took', 'Result', 'retry-after'])
    const rows = box.findAll('tbody tr')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('Rate limited by Telegram')
    expect(rows[0].text()).toContain('1.00 s')
    expect(rows[1].text()).toContain('Succeeded')
  })

  it('shows the stop line of an action that ran out of retries', () => {
    const w = mountSteps(
      actionTrace(
        action({
          result: 'rate_limited',
          reason: 'rate_limited',
          attempts: [at({ outcome: 'telegram_rate_limited', requests: undefined }), at({ outcome: 'telegram_rate_limited', requests: undefined }), at({ outcome: 'telegram_rate_limited', requests: undefined, stop: 'retries_exhausted' })],
        }),
      ),
    )
    const box = w.get('[data-testid="action-1-attempts"]')
    expect(box.findAll('tbody tr')).toHaveLength(3)
    expect(box.get('[data-testid="attempts-stop"]').text()).toBe('Not tried again: no retries left')
  })

  it('gives every admin of a DM its own attempts', async () => {
    const w = mountSteps(
      actionTrace(
        action({
          action: 'dm_admins',
          text: 'hi',
          recipients: [
            recipient(7, [at({ outcome: 'telegram_rate_limited', requests: undefined, retry_after_ms: 3000 }), at({ requests: undefined, duration_ms: 95 })]),
            recipient(8, [at({ requests: undefined, duration_ms: 64 })]),
            recipient(9, null),
          ],
        }),
      ),
    )
    expect(w.find('[data-testid="action-1-attempts"]').exists()).toBe(false)

    const first = w.get('[data-testid="action-1-recipient-7-attempts"]')
    const rows = first.findAll('tbody tr')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('Rate limited by Telegram')
    expect(rows[0].text()).toContain('3.00 s')
    expect(rows[1].text()).toContain('95 ms')
    expect(first.findAll('thead th').map((th) => th.text())).not.toContain('Requests')

    const second = w.get('[data-testid="action-1-recipient-8-attempts"]')
    expect(second.find('table').exists()).toBe(false)
    await second.get('[data-testid="attempts-toggle"]').trigger('click')
    expect(second.findAll('tbody tr')).toHaveLength(1)
    expect(second.get('tbody tr').text()).toContain('64 ms')

    expect(w.find('[data-testid="action-1-recipient-9-attempts"]').exists()).toBe(false)
  })
})

describe('TraceAttempts', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  it('leaves out the requests column when asked to', () => {
    const w = mount(TraceAttempts, {
      props: { attempts: [at({ outcome: 'telegram_rate_limited', requests: undefined, retry_after_ms: 1000 }), at({ requests: undefined })], requests: false, category: 'action' },
      global: { plugins: [i18n] },
    })
    expect(w.findAll('thead th').map((th) => th.text())).toEqual(['#', 'Started', 'Took', 'Result', 'retry-after'])
    expect(w.findAll('tbody tr')[0].text()).toContain('Rate limited by Telegram')
  })
})

describe('TraceSteps quota used up', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  function quotaTrace(resetAt?: string): Trace {
    const t = trace(null)
    t.outcome = 'failed'
    const step = t.main.steps![1]
    t.main.steps![1] = {
      ...step,
      status: 'failed',
      port: null,
      error: { category: 'quota', reason: 'quota_exhausted' },
      decision: { ...step.decision!, requests: 0, input_tokens: null, output_tokens: null, ...(resetAt ? { quota_reset_at: resetAt } : {}) },
    }
    return t
  }

  it('says the quota is used up and when it resets', () => {
    const resetAt = '2026-12-28T00:00:00Z'
    const w = mountSteps(quotaTrace(resetAt))
    const err = w.get('[data-testid="step-1"] [data-testid="step-error"]').text()
    expect(err).toContain('Quota used up')
    expect(err).toContain('quota_exhausted')
    expect(w.get('[data-testid="step-1-quota-reset"]').text()).toBe(`resets ${dateTime(resetAt)}`)
  })

  it('leaves out the reset time when there is none', () => {
    const w = mountSteps(quotaTrace())
    expect(w.get('[data-testid="step-1"] [data-testid="step-error"]').text()).toContain('Quota used up')
    expect(w.find('[data-testid="step-1-quota-reset"]').exists()).toBe(false)
  })

  it('shows Chinese text', () => {
    i18n.global.locale.value = 'zh-CN'
    const resetAt = '2026-12-28T00:00:00Z'
    const w = mountSteps(quotaTrace(resetAt))
    expect(w.get('[data-testid="step-1"] [data-testid="step-error"]').text()).toContain('额度已用完')
    expect(w.get('[data-testid="step-1-quota-reset"]').text()).toBe(`${dateTime(resetAt)} 重置`)
  })
})

describe('TraceSteps KV steps', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  type KVStepIn = NonNullable<Step['kv']>
  const kvStep = (node: string, kind: 'kv_read' | 'kv_write', kvIn: KVStepIn, over: Partial<Step> = {}): Step => ({
    node_id: node,
    kind,
    name: node,
    started_at: '2026-12-19T10:00:01Z',
    duration_ms: 12,
    status: 'ok',
    port: 'out',
    kv: kvIn,
    ...over,
  })

  const STEPS: Step[] = [
    kvStep('r1', 'kv_read', { op: 'get', args: { key: 'warn:42' }, write: false, waited_ms: 0, result: { exists: true, value: '3', number: 3, full: false } }),
    kvStep('w1', 'kv_write', { op: 'incr', args: { key: 'warn:42', amount: '1' }, write: true, waited_ms: 0, result: { value: 4, full: false } }),
    kvStep('w2', 'kv_write', { op: 'set_add', args: { key: 'seen', member: '42' }, write: true, waited_ms: 0, result: { value: 0, full: true } }),
    kvStep('w3', 'kv_write', { op: 'set', args: { key: 'note:42', value: 'Alice said "hi"', expires_in: '600' }, write: true, waited_ms: 1200, result: { ok: true, full: false } }),
    kvStep('w4', 'kv_write', { op: 'incr', args: { key: 'warn:42', amount: '1' }, write: true, waited_ms: 30000 }, { status: 'failed', port: null, error: { category: 'group_kv', reason: 'group_kv_busy' } }),
    kvStep('w5', 'kv_write', { op: 'set', args: { key: 'cd:42', value: '1' }, write: true, dry_run: true, waited_ms: 0, result: { ok: true, full: false } }),
  ]

  function kvTrace(steps: Step[]): Trace {
    const t = trace(null)
    t.main.steps = [t.main.steps![0], ...steps]
    return t
  }

  it('shows the op in words and the rendered fields in one line, quoting those with whitespace', () => {
    const w = mountSteps(kvTrace(STEPS))
    expect(w.get('[data-testid="kv-1-op"]').text()).toBe('Read')
    expect(w.get('[data-testid="kv-1-command"]').text()).toBe('warn:42')
    expect(w.get('[data-testid="kv-1-command"]').classes()).toContain('mono')
    expect(w.get('[data-testid="kv-3-op"]').text()).toBe('Add')
    expect(w.get('[data-testid="kv-3-command"]').text()).toBe('seen 42')
    expect(w.get('[data-testid="kv-4-command"]').text()).toBe('note:42 "Alice said \\"hi\\"" 600')
  })

  it('still shows an older step that has a command and a list of arguments', () => {
    const old = { command: 'SADD', args: ['seen', 'a b'], write: true, waited_ms: 0 } as unknown as KVStepIn
    const w = mountSteps(kvTrace([kvStep('w2', 'kv_write', old)]))
    expect(w.find('[data-testid="kv-1-op"]').exists()).toBe(false)
    expect(w.get('[data-testid="kv-1-command"]').text()).toBe('SADD seen "a b"')
  })

  it('lists the fields of the result', () => {
    const w = mountSteps(kvTrace(STEPS))
    const read = w.get('[data-testid="kv-1-result"]')
    expect(read.findAll('dt').map((d) => d.text())).toEqual(['value', 'exists', 'number'])
    expect(read.findAll('dd').map((d) => d.text())).toEqual(['"3"', 'true', '3'])
    expect(w.get('[data-testid="kv-2-result"]').text()).toContain('4')
    expect(w.get('[data-testid="kv-4-result"]').findAll('dt').map((d) => d.text())).toEqual(['ok'])
    expect(w.find('[data-testid="kv-1-full"]').exists()).toBe(false)
  })

  it('marks a write that was not done because the group KV store is full', () => {
    const w = mountSteps(kvTrace(STEPS))
    expect(w.get('[data-testid="kv-1"]').classes()).toContain('is-kv')
    expect(w.get('[data-testid="kv-1"]').classes()).not.toContain('is-dry')
    expect(w.get('[data-testid="kv-3-full"]').text()).toBe('Group KV store full, nothing written')
    expect(w.get('[data-testid="kv-3-full"]').classes()).toContain('tone-warning')
  })

  it('says how long it waited only when it waited', () => {
    const w = mountSteps(kvTrace(STEPS))
    expect(w.get('[data-testid="kv-4-waited"]').text()).toBe('Waited 1.20 s')
    expect(w.find('[data-testid="kv-1-waited"]').exists()).toBe(false)
    expect(w.get('[data-testid="kv-5-waited"]').text()).toBe('Waited 30.0 s')
  })

  it('says the step failed because the group KV store was busy', () => {
    const w = mountSteps(kvTrace(STEPS))
    const err = w.get('[data-testid="step-5"] [data-testid="step-error"]').text()
    expect(err).toContain('Group KV store busy')
    expect(err).toContain('group_kv_busy')
    expect(w.get('[data-testid="kv-5-command"]').text()).toBe('warn:42 1')
    expect(w.find('[data-testid="kv-5-result"]').exists()).toBe(false)
  })

  it('shows a dry-run write as what it would do', () => {
    const w = mountSteps(kvTrace(STEPS))
    expect(w.find('[data-testid="step-6-dry"]').exists()).toBe(true)
    const box = w.get('[data-testid="kv-6"]')
    expect(box.classes()).toContain('is-dry')
    expect(box.classes()).toContain('is-kv')
    expect(w.get('[data-testid="kv-6-would"]').text()).toBe('Would do')
    expect(box.text()).toContain('Not carried out')
    expect(w.find('[data-testid="step-2-dry"]').exists()).toBe(false)
    expect(w.find('[data-testid="kv-2-would"]').exists()).toBe(false)
  })

  it('marks where the field template failed to render', () => {
    const value = 'v {{ d1.x.y }}'
    const t = kvTrace([
      kvStep('w9', 'kv_write', { op: 'set', args: {}, write: true, waited_ms: 0, error: { code: 'expr_other', from: 2, to: 14, param: '', detail: 'boom', field: 'value' } }, {
        status: 'failed',
        port: null,
        error: { category: 'expression', reason: 'expr_other' },
      }),
    ])
    const graph = { schema: 4, nodes: [{ id: 'w9', kind: 'kv_write', config: { op: 'set', key: 'a:{{ d1.x.y }}', value, max_wait: 10 } }], edges: [] } as unknown as Graph
    const w = mount(TraceSteps, { props: { trace: t, graph, selected: null }, global: { plugins: [i18n] } })
    expect(w.get('[data-testid="kv-1-template"]').text()).toBe(value)
    expect(w.get('[data-testid="kv-1-mark"]').text()).toBe('{{ d1.x.y }}')
    expect(w.get('[data-testid="kv-1-error"]').text()).toContain('boom')
    expect(w.get('[data-testid="step-1"] [data-testid="step-error"]').text()).not.toContain('·')
  })

  it('shows Chinese text', () => {
    i18n.global.locale.value = 'zh-CN'
    const w = mountSteps(kvTrace(STEPS))
    expect(w.get('[data-testid="kv-3-full"]').text()).toBe('群KV库已满，没有写入')
    expect(w.get('[data-testid="kv-4-waited"]').text()).toBe('等了 1.20 s')
    expect(w.get('[data-testid="step-5"] [data-testid="step-error"]').text()).toContain('群KV库繁忙')
    expect(w.get('[data-testid="kv-6-would"]').text()).toBe('会做什么')
  })
})

describe('TraceSteps group service bot failures', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  function changedTrace(): Trace {
    const t = actionTrace(action({ action: 'delete_message', result: 'failed', reason: 'service_bot_changed' }))
    t.outcome = 'failed'
    t.main.steps![1] = { ...t.main.steps![1], status: 'failed', port: null, error: { category: 'service_bot_changed', reason: 'service_bot_changed' } }
    return t
  }

  it('says the step failed because the group service bot changed', () => {
    const w = mountSteps(changedTrace())
    const err = w.get('[data-testid="step-1"] [data-testid="step-error"]').text()
    expect(err).toContain(`Group service bot changed · ${i18n.global.t('failure.reason.service_bot_changed')}`)
    expect(err).toContain('service_bot_changed')
    expect(w.get('[data-testid="action-1-reason"]').text()).toContain(i18n.global.t('failure.reason.service_bot_changed'))
  })

  it('names an action that failed because the token is no longer valid', () => {
    const w = mountSteps(actionTrace(action({ result: 'failed', reason: 'token_invalid' })))
    const reason = w.get('[data-testid="action-1-reason"]').text()
    expect(reason).toContain('The token is no longer valid; register the bot again')
    expect(reason).toContain('token_invalid')
  })

  it('shows Chinese text', () => {
    i18n.global.locale.value = 'zh-CN'
    expect(mountSteps(changedTrace()).get('[data-testid="step-1"] [data-testid="step-error"]').text()).toContain('群服务 Bot 已更换')
    expect(mountSteps(actionTrace(action({ result: 'failed', reason: 'token_invalid' }))).get('[data-testid="action-1-reason"]').text()).toContain('token 失效，请重新登记')
  })
})

describe('TraceSteps macro nodes', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))
  const HELP = 'evt.message.text == "/help"'
  const START = 'evt.message.text == "/start"'
  const GRAPH: Graph = {
    schema: 4,
    nodes: [
      { id: 'message', kind: 'event_source', name: '', ref: '', pos: [0, 0], config: { enrich: {} } },
      { id: 'q1', kind: 'quick_condition', name: '常规排除', ref: 'q1', pos: [240, 0], config: { not_admin: true, not_bot: true } },
      { id: 'sw', kind: 'switch', name: '命令', ref: 'sw1', pos: [480, 0], config: { branches: [{ id: 'b1', name: '/help', expr: HELP }, { id: 'b2', name: '', expr: START }] } },
    ],
    edges: [],
  }

  function quick(over: Partial<Step>): Step {
    return { node_id: 'q1', kind: 'quick_condition', name: '常规排除', started_at: '2026-12-19T10:00:00.200Z', duration_ms: 1, status: 'ok', port: 'yes', ...over }
  }

  function sw(over: Partial<Step>): Step {
    return { node_id: 'sw', kind: 'switch', name: '命令', started_at: '2026-12-19T10:00:00.200Z', duration_ms: 1, status: 'ok', port: null, ...over }
  }

  function mountWith(...steps: Step[]) {
    return mount(TraceSteps, { props: { trace: v4Trace({ steps: [sourceStep(), ...steps] }), graph: GRAPH, selected: null }, global: { plugins: [i18n] } })
  }

  type W = ReturnType<typeof mountWith>
  const has = (w: W, testid: string) => w.find(`[data-testid="${testid}"]`).exists()
  const portLine = (w: W, i: number) => w.findAll('.tv-step-line')[i].get('span.mono').text()

  describe('quick condition', () => {
    it('says no and names the items that were not met', () => {
      const w = mountWith(quick({ port: 'no', result: 'no', unmet: ['not_admin', 'not_bot'] }))
      expect(w.get('[data-testid="quick-1-result"]').text()).toBe(t('trace.condition.no'))
      expect(w.findAll('[data-testid^="quick-1-unmet-"]').map((e) => [e.attributes('data-testid'), e.text()])).toEqual([
        ['quick-1-unmet-not_admin', t('blueprintTerms.quick.not_admin')],
        ['quick-1-unmet-not_bot', t('blueprintTerms.quick.not_bot')],
      ])
      expect(has(w, 'quick-1-all-met')).toBe(false)
    })

    it('says yes with every item met', () => {
      const w = mountWith(quick({ result: 'yes', unmet: [] }))
      expect(w.get('[data-testid="quick-1-result"]').text()).toBe(t('trace.condition.yes'))
      expect(w.get('[data-testid="quick-1-all-met"]').text()).toBe(t('trace.quick.allMet'))
      expect(w.findAll('[data-testid^="quick-1-unmet-"]')).toEqual([])
    })

    it('shows the key of an item it has no name for', () => {
      const w = mountWith(quick({ port: 'no', result: 'no', unmet: ['not_premium'] }))
      expect(w.get('[data-testid="quick-1-unmet-not_premium"]').text()).toBe('not_premium')
    })

    it('shows no result for a quick condition step that failed', () => {
      const w = mountWith(quick({ status: 'failed', port: null, error: { category: 'internal', reason: 'internal' } }))
      expect(has(w, 'quick-1')).toBe(false)
      expect(has(w, 'step-error')).toBe(true)
    })
  })

  describe('switch', () => {
    it('names the branch taken, falling back to its condition, with the value and reads of every branch evaluated', () => {
      const w = mountWith(
        sw({
          port: 'b2',
          branch: 'b2',
          evals: [
            { branch: 'b1', value: false, reads: [{ path: 'evt.message.text', nil: false, value: '/start' }] },
            { branch: 'b2', value: true, reads: [{ path: 'evt.message.text', nil: false, value: '/start' }] },
          ],
        }),
      )
      expect(w.get('[data-testid="switch-1-taken"]').text()).toBe(START)
      expect(portLine(w, 1)).toBe(`→ ${START}`)
      expect(w.findAll('[data-testid^="switch-1-eval-"][data-testid$="-value"]').map((e) => [e.attributes('data-testid'), e.text()])).toEqual([
        ['switch-1-eval-b1-value', 'false'],
        ['switch-1-eval-b2-value', 'true'],
      ])
      expect(w.get('[data-testid="switch-1-eval-b1"]').text()).toContain('/help')
      expect(w.get('[data-testid="switch-1-eval-b1-expr"]').text()).toBe(HELP)
      expect(w.get('[data-testid="switch-1-eval-b2-expr"]').text()).toBe(START)
      expect(w.get('[data-testid="read-1-b1-evt.message.text"]').text()).toContain('"/start"')
      expect([w.get('[data-testid="switch-1-eval-b1"]').classes('hit'), w.get('[data-testid="switch-1-eval-b2"]').classes('hit')]).toEqual([false, true])
      expect(has(w, 'switch-1-else-note')).toBe(false)
    })

    it('shows the branch name on the port line when the branch has one', () => {
      const w = mountWith(sw({ port: 'b1', branch: 'b1', evals: [{ branch: 'b1', value: true, reads: [] }] }))
      expect(w.get('[data-testid="switch-1-taken"]').text()).toBe('/help')
      expect(portLine(w, 1)).toBe('→ /help')
    })

    it('says else when no branch was met', () => {
      const w = mountWith(
        sw({
          port: 'else',
          branch: 'else',
          evals: [
            { branch: 'b1', value: false, reads: [] },
            { branch: 'b2', value: null, reads: [] },
          ],
        }),
      )
      expect(w.get('[data-testid="switch-1-taken"]').text()).toBe(t('trace.switch.else'))
      expect(portLine(w, 1)).toBe(`→ ${t('trace.switch.else')}`)
      expect(w.get('[data-testid="switch-1-eval-b2-value"]').text()).toBe(t('trace.condition.none'))
      expect(w.get('[data-testid="switch-1-else-note"]').text()).toBe(t('trace.switch.noneMatched'))
    })

    it('says a switch node without branches went to else', () => {
      const w = mountWith(sw({ port: 'else', branch: 'else', evals: [] }))
      expect(w.get('[data-testid="switch-1-else-note"]').text()).toBe(t('trace.switch.noBranches'))
    })

    it('says the switch failed when an expression errs, marking that branch, without taking a branch', () => {
      const error = { code: 'expr_other', detail: 'evt.message.text is nil', from: 0, to: 16, param: 'evt.message.text' }
      const w = mountWith(
        sw({
          status: 'failed',
          error: { category: 'expression', reason: 'expr_other' },
          evals: [
            { branch: 'b1', value: false, reads: [] },
            { branch: 'b2', value: null, reads: [{ path: 'evt.message.text', nil: true }], error },
          ],
        }),
      )
      expect(w.get('[data-testid="switch-1-taken"]').text()).toBe(t('trace.switch.failed'))
      expect(w.get('[data-testid="switch-1-eval-b2-value"]').text()).toBe(t('trace.switch.error'))
      expect(w.get('[data-testid="switch-1-eval-b1-value"]').text()).toBe('false')
      const shown = w.get('[data-testid="switch-1-eval-b2-error"]')
      expect([shown.get('span').text(), shown.get('code').text()]).toEqual([t('graphError.expr_other', { param: 'evt.message.text', detail: 'evt.message.text is nil' }), 'expr_other'])
      expect(w.get('[data-testid="switch-1-eval-b2-expr"] mark').text()).toBe('evt.message.text')
      expect(w.get('[data-testid="switch-1-eval-b2"]').classes('failed')).toBe(true)
      expect(w.findAll('.tv-step-line')[1].find('span.mono').exists()).toBe(false)
      // 原因已经写在那条分支上，步骤那一行只留种类和原因码
      expect(w.get('[data-testid="step-1"] [data-testid="step-error"]').text()).toBe(`${t('failure.category.expression')}expr_other`)
      expect(has(w, 'switch-1-else-note')).toBe(false)
    })
  })
})

describe('TraceSteps sub blueprint calls', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
    placeholders({ 'trace.inputs.got.snapshot': ['path'], 'trace.inputs.got.nilAt': ['path'], 'trace.call.stepsOf': ['name'] })
  })

  const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))
  const GRAPHS = { [SUB_BLUEPRINT.key]: SUB_GRAPH }

  function mountNested(tr: Trace = nestedTrace(), graphs: Record<string, Graph> | undefined = GRAPHS) {
    return mount(TraceSteps, { props: { trace: tr, graph: null, graphs, selected: null }, global: { plugins: [i18n] }, attachTo: document.body })
  }

  type W = ReturnType<typeof mountNested>
  const has = (w: W, testid: string) => w.find(`[data-testid="${testid}"]`).exists()
  const ids = (w: W, prefix: string) =>
    w
      .findAll(`[data-testid^="${prefix}"]`)
      .map((e) => e.attributes('data-testid')!)
      .filter((id) => /^step-[\d.]+$/.test(id))

  it('folds the steps of a sub blueprint call until its block is opened, then lists them with the frame path in front', async () => {
    const w = mountNested()
    const toggle = w.get('[data-testid="call-1-toggle"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(has(w, 'frame-1')).toBe(false)
    expect(ids(w, 'step-')).toEqual(['step-0', 'step-1', 'step-2', 'step-3', 'step-4'])
    expect(toggle.text()).toContain(SUB_BLUEPRINT.name)
    expect(toggle.text()).toContain(t('trace.call.version', { n: SUB_BLUEPRINT.version }))
    expect(toggle.text()).toContain(t('trace.call.stepCount', { n: 3 }))

    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(ids(w, 'step-')).toEqual(['step-0', 'step-1', 'step-1.0', 'step-1.1', 'step-1.2', 'step-2', 'step-3', 'step-4'])
    expect(w.get('[data-testid="step-1.1"] .tv-step-name').text()).toBe('有链接')
    expect(has(w, 'frame-3')).toBe(false)

    await toggle.trigger('click')
    expect(has(w, 'frame-1')).toBe(false)
  })

  it('folds the calls again for another execution chain', async () => {
    const w = mountNested()
    await w.get('[data-testid="call-1-toggle"]').trigger('click')
    await w.setProps({ trace: nestedTrace({ task: 'task2' }) })
    expect(w.get('[data-testid="call-1-toggle"]').attributes('aria-expanded')).toBe('false')
    expect(has(w, 'frame-1')).toBe(false)
  })

  it.each(['returned', 'stopped', 'bypassed', 'aborted'] as const)('says how a call that %s ended', (end) => {
    const call = end === 'bypassed' || end === 'stopped' ? { end } : { end, frame: subFrame([startStep()]) }
    const w = mountNested(v4Trace({ steps: [sourceStep(), callStep('c1', call, { port: end === 'returned' || end === 'bypassed' ? 'out' : null })] }))
    expect(w.get('[data-testid="call-1-end"]').text()).toBe(t(`trace.call.end.${end}`))
    expect(w.get('[data-testid="call-1-note"]').text()).toBe(t(`trace.call.note.${end}`))
  })

  it('tells a failure the failed output caught from one that failed the run', () => {
    const w = mountNested()
    expect(w.get('[data-testid="call-3-end"]').text()).toBe(t('trace.call.end.failed'))
    expect(w.get('[data-testid="call-3-note"]').text()).toBe(t('trace.call.note.caught'))

    const [src, c1, , c3] = nestedTrace().main.steps!
    const lost = mountNested(nestedTrace({ outcome: 'failed', steps: [src, c1, c3] }))
    expect(lost.get('[data-testid="call-2-end"]').text()).toBe(t('trace.call.end.failed'))
    expect(lost.get('[data-testid="call-2-note"]').text()).toBe(t('trace.call.note.failed'))
    expect(t('trace.call.note.failed')).not.toBe(t('trace.call.note.caught'))
  })

  it('marks a bypassed call on its name and offers no frame to open', () => {
    const w = mountNested()
    expect(w.get('[data-testid="step-2-bypassed"]').text()).toBe(t('trace.call.end.bypassed'))
    expect(w.get('[data-testid="step-2"]').classes()).toContain('bypassed')
    expect(w.get('[data-testid="step-2"]').classes().filter((c) => c.startsWith('cat-'))).toEqual(['cat-call'])
    expect(has(w, 'call-2-toggle')).toBe(false)
    expect(has(w, 'call-2-canvas')).toBe(false)
    expect(has(w, 'frame-2')).toBe(false)
    expect(has(w, 'step-1-bypassed')).toBe(false)
    expect(has(w, 'step-3-bypassed')).toBe(false)
  })

  it('lists the plain inputs the frame got', async () => {
    const w = mountNested()
    await w.get('[data-testid="call-1-toggle"]').trigger('click')
    const box = w.get('[data-testid="frame-1-inputs"]')
    expect(box.findAll('li').map((l) => l.attributes('data-testid'))).toEqual(['frame-1-input-target', 'frame-1-input-limit'])
    expect(w.get('[data-testid="frame-1-input-target"]').text()).toBe(`input.target${t('trace.inputs.got.snapshot', { path: 'reply_message' })}`)
    expect(w.get('[data-testid="frame-1-input-limit"]').text()).toBe('input.limit3')
  })

  it('shows for each data input what was filled in and what it read, naming call inputs after the start node of the sub blueprint', () => {
    const w = mountNested()
    const row = (k: string) => w.get(`[data-testid="inputs-1-${k}"]`)
    expect(row('i_target').get('.tv-input-name').text()).toBe('target')
    expect(w.get('[data-testid="inputs-1-i_target-filled"]').text()).toBe('evt.reply_message')
    expect(w.get('[data-testid="inputs-1-i_target-got"]').text()).toBe(t('trace.inputs.got.snapshot', { path: 'reply_message' }))
    expect(row('i_limit').get('.tv-input-name').text()).toBe('limit')
    expect(w.get('[data-testid="inputs-1-i_limit-filled"]').text()).toBe(`${t('trace.inputs.const')}3`)
    expect(w.get('[data-testid="inputs-1-i_limit-got"]').text()).toBe('3')
    expect(has(w, 'inputs-0')).toBe(false)
  })

  it('falls back to the input ID when the graph of the sub blueprint is not there', () => {
    const w = mountNested(nestedTrace(), {})
    expect(w.get('[data-testid="inputs-1-i_target"] .tv-input-name').text()).toBe('i_target')
  })

  it('says a data input read empty, and where it read it from', () => {
    const w = mountNested(
      v4Trace({
        steps: [
          sourceStep(),
          step('d1', 'delete_message', {
            inputs: { message: { ref: 'evt.reply_message', got: { nil: true, snapshot: 'reply_message' } }, other: { ref: 'evt.sender', got: { nil: true } } },
          }),
        ],
      }),
    )
    expect(w.get('[data-testid="inputs-1-message-filled"]').text()).toBe('evt.reply_message')
    expect(w.get('[data-testid="inputs-1-message-got"]').text()).toBe(t('trace.inputs.got.nilAt', { path: 'reply_message' }))
    expect(w.get('[data-testid="inputs-1-other-got"]').text()).toBe(t('trace.inputs.got.nil'))
  })

  it('marks a record step whose replied-to subject was not there', async () => {
    const w = mountNested()
    await w.get('[data-testid="call-1-toggle"]').trigger('click')
    expect(w.get('[data-testid="step-1.2-subject-missing"]').text()).toBe(t('trace.record.subjectMissing'))
    expect(w.get('[data-testid="record-1.2-subject-missing"]').text()).toBe(t('trace.record.subjectMissingHint'))
    expect(w.findAll('[data-testid$="-subject-missing"]').map((e) => e.attributes('data-testid'))).toEqual(['step-1.2-subject-missing', 'record-1.2-subject-missing'])
  })

  it('opens the calls on the way down to a step it is asked to show', async () => {
    const scrolled: Element[] = []
    Element.prototype.scrollIntoView = function (this: Element) {
      scrolled.push(this)
    }
    const w = mountNested()
    ;(w.vm as unknown as { show: (id: string, frame?: string) => void }).show('skip', 'main/3')
    await flushPromises()
    expect(w.get('[data-testid="call-3-toggle"]').attributes('aria-expanded')).toBe('true')
    expect(w.get('[data-testid="call-1-toggle"]').attributes('aria-expanded')).toBe('false')
    expect(scrolled).toEqual([w.get('[data-testid="step-3.2"]').element])
  })

  it('tells which frame a picked step belongs to, leaving it out for the main blueprint', async () => {
    const w = mountNested()
    await w.get('[data-testid="step-4"] .tv-step-title').trigger('click')
    expect(w.emitted('select')!.at(-1)).toStrictEqual(['a1', true])
    await w.get('[data-testid="call-3-toggle"]').trigger('click')
    await w.get('[data-testid="step-3.2"] .tv-step-title').trigger('click')
    expect(w.emitted('select')!.at(-1)).toStrictEqual(['skip', true, 'main/3'])
    await w.get('[data-testid="step-3.1"] .tv-step-title').trigger('mouseenter')
    expect(w.emitted('select')!.at(-1)).toStrictEqual(['cnd', false, 'main/3'])
  })

  it('marks as focused only the step of the frame that is selected', async () => {
    const w = mountNested()
    await w.get('[data-testid="call-1-toggle"]').trigger('click')
    await w.get('[data-testid="call-3-toggle"]').trigger('click')
    await w.setProps({ selected: 'cnd', selectedFrame: 'main/3' })
    expect(w.findAll('.tv-step.focused').map((e) => e.attributes('data-testid'))).toEqual(['step-3.1'])
  })

  it('asks to show a call on the canvas', async () => {
    const w = mountNested()
    await w.get('[data-testid="call-3-canvas"]').trigger('click')
    expect(w.emitted('openFrame')).toEqual([['main/3']])
  })
})
