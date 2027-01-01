import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, ref } from 'vue'
import type { BlueprintCommitRef, BlueprintEditor, BlueprintPresence } from '../api/gen/types.gen'
import { newTabId, PRESENCE_INTERVAL_MS, PRESENCE_SOON_MS, PRESENCE_STALE_MS, usePresenceReporter, usePresenceStore, type PresenceClock } from './presence'

const api = vi.hoisted(() => ({ reportBlueprintPresence: vi.fn() }))
vi.mock('../api/gen/sdk.gen', () => api)
// 上报失败不提示：任何一种提示都会经过 useMessage
const message = vi.hoisted(() => ({ error: vi.fn(), warning: vi.fn(), info: vi.fn(), success: vi.fn(), create: vi.fn(), loading: vi.fn() }))
vi.mock('naive-ui', async (orig) => ({ ...(await orig<typeof import('naive-ui')>()), useMessage: () => message }))

const GROUP = 12
const ME = 7
const TAB = 'tfixedtab001'

function editor(id: number, name: string | null, tab: string, open: string | null, dirty: string[] | null): BlueprintEditor {
  return { user: { telegram_id: id, display_name: name }, tab, open, dirty, at: '2026-12-31T10:00:00Z' }
}

function ref42(by = 2): BlueprintCommitRef {
  return { id: 42, changed: ['k1'], committed_by: { telegram_id: by, display_name: 'Bob' }, created_at: '2026-12-31T10:00:00Z' }
}

// 只按调用的先后走：到点的计时器按时刻顺序一个个跑，每跑一个等请求回来
class FakeClock implements PresenceClock {
  t = 0
  private seq = 0
  private timers: { id: number; at: number; fn: () => void }[] = []
  now = () => this.t
  setTimeout = (fn: () => void, ms: number) => {
    const id = ++this.seq
    this.timers.push({ id, at: this.t + ms, fn })
    return id
  }
  clearTimeout = (id: unknown) => {
    this.timers = this.timers.filter((x) => x.id !== id)
  }
  pending(): number[] {
    return this.timers.map((x) => x.at)
  }
  async advance(ms: number) {
    const end = this.t + ms
    // 先让已经回来的请求落定，它们排的计时器从现在算
    await flushPromises()
    for (;;) {
      const next = [...this.timers].sort((a, b) => a.at - b.at || a.id - b.id)[0] as { id: number; at: number; fn: () => void } | undefined
      if (!next || next.at > end) break
      this.timers = this.timers.filter((x) => x.id !== next.id)
      this.t = next.at
      next.fn()
      await flushPromises()
    }
    this.t = end
    await flushPromises()
  }
}

type Answer = { kind: 'ok'; body: BlueprintPresence } | { kind: 'fail'; status: number } | { kind: 'wait'; done: Promise<unknown> }

// 一次性的应答队列：用完了再被调用就记下来（上报吞掉所有异常，只抛错会被当成一次失败漏过去），afterEach 断言没有多出来的请求
let answers: Answer[] = []
let overrun: unknown[] = []

function ok(body: Partial<BlueprintPresence> = {}): Answer {
  return { kind: 'ok', body: { editors: [], ...body } }
}

function fail(status = 500): Answer {
  return { kind: 'fail', status }
}

function deferred(): { answer: Answer; resolve: (a: BlueprintPresence) => void } {
  let resolve!: (a: BlueprintPresence) => void
  const done = new Promise<unknown>((r) => {
    resolve = (body) => {
      r({ data: body, response: new Response(null, { status: 200 }) })
    }
  })
  return { answer: { kind: 'wait', done }, resolve }
}

function serve(...more: Answer[]) {
  answers.push(...more)
}

api.reportBlueprintPresence.mockImplementation((args: unknown) => {
  const a = answers.shift()
  if (!a) {
    overrun.push(args)
    return Promise.reject(new Error('no presence answer left'))
  }
  if (a.kind === 'wait') return a.done
  if (a.kind === 'fail') return Promise.resolve({ data: undefined, error: {}, response: new Response(null, { status: a.status }) })
  return Promise.resolve({ data: structuredClone(a.body), response: new Response(null, { status: 200 }) })
})

const calls = () => api.reportBlueprintPresence.mock.calls.length
const sent = (i: number) => api.reportBlueprintPresence.mock.calls[i][0] as { path: { group_id: number }; body: { tab: string; open: string | null; dirty: string[] } }

let clock: FakeClock
const enabled = ref(true)
const hidden = ref(false)
const groupId = ref(GROUP)
const me = ref(ME)
const open = ref<string | null>('main')
const dirty = ref<string[]>([])

function mountReporter() {
  const Host = defineComponent({
    setup() {
      usePresenceReporter({
        groupId: () => groupId.value,
        me: () => me.value,
        open: () => open.value,
        dirty: () => dirty.value,
        enabled: () => enabled.value,
        clock,
        hidden: () => hidden.value,
      })
      return () => h('div')
    },
  })
  return mount(Host)
}

function visibility(isHidden: boolean) {
  hidden.value = isHidden
  document.dispatchEvent(new Event('visibilitychange'))
}

enableAutoUnmount(afterEach)

beforeEach(() => {
  setActivePinia(createPinia())
  usePresenceStore().tab = TAB
  api.reportBlueprintPresence.mockClear()
  for (const fn of Object.values(message)) fn.mockReset()
  answers = []
  overrun = []
  clock = new FakeClock()
  clock.t = 1_000_000
  enabled.value = true
  hidden.value = false
  groupId.value = GROUP
  me.value = ME
  open.value = 'main'
  dirty.value = []
})

afterEach(() => {
  expect(overrun).toEqual([])
})

describe('newTabId', () => {
  // 每个随机数用一次，多要一个就抛错
  function randoms(...values: number[]) {
    const left = [...values]
    const fn = () => {
      if (!left.length) throw new Error('no random number left')
      return left.shift()!
    }
    return { fn, left }
  }

  it('is t and 11 characters of a-z0-9, one random number each', () => {
    const r = randoms(0, 0.5 / 36, 25.5 / 36, 26.5 / 36, 35.5 / 36, 0.999999, 1.5 / 36, 2.5 / 36, 30.5 / 36, 12.5 / 36, 0)
    expect(newTabId(r.fn)).toBe('taaz099bc4ma')
    expect(r.left).toEqual([])
  })

  it('fits what the backend accepts as a tab', () => {
    const r = randoms(...Array.from({ length: 11 }, () => 0.999999))
    const id = newTabId(r.fn)
    expect(id).toBe('t99999999999')
    expect(/^[A-Za-z0-9_-]{1,32}$/.test(id)).toBe(true)
  })

  // 默认用 Math.random，值不可知，只能看形状
  it('gives each store a tab id of that shape', () => {
    setActivePinia(createPinia())
    expect(usePresenceStore().tab).toMatch(/^t[a-z0-9]{11}$/)
  })
})

describe('presence store', () => {
  const AT = 5_000_000

  function entered() {
    const s = usePresenceStore()
    s.enter(GROUP, ME)
    return s
  }

  it('shows nobody before the first answer', () => {
    const s = entered()
    s.tick(AT)
    expect(s.lines).toEqual([])
    expect([...s.byKey.entries()]).toEqual([])
  })

  it('gives one line per person, others by name first, my other tab last, keys in the order they come', () => {
    const s = entered()
    s.received(
      GROUP,
      {
        editors: [
          editor(2, 'Bob', 'tb1', 'main', ['main', 'k1']),
          editor(ME, 'Aaron', 'tme', 'k1', []),
          editor(1, 'Alice', 'ta1', 'k2', null),
          editor(2, 'Bob', 'tb2', 'k3', ['k3']),
        ],
      },
      AT,
    )
    expect(s.lines).toEqual([
      { user: { id: 1, name: 'Alice', self: false }, keys: [{ key: 'k2', dirty: false }] },
      {
        user: { id: 2, name: 'Bob', self: false },
        keys: [
          { key: 'main', dirty: true },
          { key: 'k1', dirty: true },
          { key: 'k3', dirty: true },
        ],
      },
      { user: { id: ME, name: 'Aaron', self: true }, keys: [{ key: 'k1', dirty: false }] },
    ])
  })

  it('marks a key one tab has open and another has uncommitted as uncommitted, once', () => {
    const s = entered()
    s.received(GROUP, { editors: [editor(2, 'Bob', 'tb1', 'k1', []), editor(2, 'Bob', 'tb2', null, ['k1'])] }, AT)
    expect(s.lines).toEqual([{ user: { id: 2, name: 'Bob', self: false }, keys: [{ key: 'k1', dirty: true }] }])
  })

  it('leaves out a tab with nothing open and nothing uncommitted, and names a person without a name by id', () => {
    const s = entered()
    s.received(GROUP, { editors: [editor(3, 'Carol', 'tc', null, []), editor(4, null, 'td', 'k2', null)] }, AT)
    expect(s.lines).toEqual([{ user: { id: 4, name: '4', self: false }, keys: [{ key: 'k2', dirty: false }] }])
  })

  it('lists who has each key open and who has it uncommitted, each person once', () => {
    const s = entered()
    s.received(
      GROUP,
      {
        editors: [
          editor(2, 'Bob', 'tb1', 'k1', ['k1', 'k2']),
          editor(2, 'Bob', 'tb2', 'k1', ['k2']),
          editor(1, 'Alice', 'ta1', 'k2', []),
          editor(ME, 'Aaron', 'tme', 'main', null),
        ],
      },
      AT,
    )
    const bob = { id: 2, name: 'Bob', self: false }
    const alice = { id: 1, name: 'Alice', self: false }
    expect(Object.fromEntries(s.byKey)).toEqual({
      k1: { open: [bob], dirty: [bob] },
      k2: { open: [alice], dirty: [bob] },
      main: { open: [{ id: ME, name: 'Aaron', self: true }], dirty: [] },
    })
  })

  it('keeps the list up to 60 s after the last answer, exactly 60 s included, and drops it after', () => {
    const s = entered()
    s.received(GROUP, { editors: [editor(2, 'Bob', 'tb1', 'k1', [])] }, AT)
    s.tick(AT + PRESENCE_STALE_MS - 1)
    expect(s.lines.length).toBe(1)
    s.tick(AT + 60_000)
    expect(s.lines.length).toBe(1)
    expect(s.byKey.size).toBe(1)
    s.tick(AT + 60_001)
    expect(s.lines).toEqual([])
    expect(s.byKey.size).toBe(0)
    s.received(GROUP, { editors: [editor(2, 'Bob', 'tb1', 'k1', [])] }, AT + 90_000)
    expect(s.lines.length).toBe(1)
  })

  it('takes an empty list when the server has none, as when Valkey is down', () => {
    const s = entered()
    s.received(GROUP, { editors: [editor(2, 'Bob', 'tb1', 'k1', [])] }, AT)
    s.received(GROUP, { editors: null, head: ref42() }, AT + 1)
    expect(s.lines).toEqual([])
    expect(s.head).toEqual(ref42())
  })

  it('ignores an answer for a group it has left', () => {
    const s = entered()
    s.enter(13, ME)
    s.received(GROUP, { editors: [editor(2, 'Bob', 'tb1', 'k1', [])], head: ref42() }, AT)
    expect(s.lines).toEqual([])
    expect(s.head).toBeNull()
  })

  it('starts over on another group or another user, and keeps everything on the same ones', () => {
    const s = entered()
    s.received(GROUP, { editors: [editor(2, 'Bob', 'tb1', 'k1', [])], head: ref42() }, AT)
    s.dismiss()
    s.enter(GROUP, ME)
    expect([s.lines.length, s.head?.id, s.dismissed]).toEqual([1, 42, 42])
    s.enter(13, ME)
    expect([s.lines.length, s.head, s.dismissed, s.groupId]).toEqual([0, null, null, 13])
    s.received(13, { editors: [editor(2, 'Bob', 'tb1', 'k1', [])], head: ref42() }, AT)
    s.dismiss()
    s.enter(13, 8)
    expect([s.lines.length, s.head, s.dismissed, s.me]).toEqual([0, null, null, 8])
  })

  it('only moves the head to a newer commit', () => {
    const s = entered()
    s.seeHead(null)
    s.seeHead(undefined)
    expect(s.head).toBeNull()
    s.seeHead({ ...ref42(), id: 41 })
    expect(s.head?.id).toBe(41)
    s.seeHead(ref42())
    expect(s.head?.id).toBe(42)
    s.seeHead({ ...ref42(), id: 40 })
    s.seeHead({ ...ref42(), id: 42, changed: ['other'] })
    expect(s.head).toEqual(ref42())
    // 上报的旧响应晚到也不倒退
    s.received(GROUP, { editors: [], head: { ...ref42(), id: 41 } }, AT)
    expect(s.head?.id).toBe(42)
    s.received(GROUP, { editors: [], head: { ...ref42(), id: 43 } }, AT)
    expect(s.head?.id).toBe(43)
  })

  it('remembers the commit dismissed', () => {
    const s = entered()
    s.dismiss()
    expect(s.dismissed).toBeNull()
    s.seeHead(ref42())
    s.dismiss()
    expect(s.dismissed).toBe(42)
    s.seeHead({ ...ref42(), id: 43 })
    expect([s.head?.id, s.dismissed]).toEqual([43, 42])
  })
})

describe('presence reporter', () => {
  it('reports at once with this tab, the open key and the uncommitted keys, then every 30 s', async () => {
    open.value = 'k1'
    dirty.value = ['k1', 'main']
    serve(ok(), ok(), ok())
    mountReporter()
    await flushPromises()
    expect(calls()).toBe(1)
    expect(sent(0)).toEqual({ path: { group_id: 12 }, body: { tab: TAB, open: 'k1', dirty: ['k1', 'main'] } })
    await clock.advance(PRESENCE_INTERVAL_MS - 1)
    expect(calls()).toBe(1)
    await clock.advance(1)
    expect(calls()).toBe(2)
    await clock.advance(29_999)
    expect(calls()).toBe(2)
    await clock.advance(1)
    expect(calls()).toBe(3)
    expect(sent(2).body).toEqual({ tab: TAB, open: 'k1', dirty: ['k1', 'main'] })
  })

  it('sends a null open key and no uncommitted keys as they are', async () => {
    open.value = null
    serve(ok())
    mountReporter()
    await flushPromises()
    expect(sent(0).body).toEqual({ tab: TAB, open: null, dirty: [] })
  })

  it('puts what the server answered into the store, stamped with the clock', async () => {
    serve(ok({ editors: [editor(2, 'Bob', 'tb1', 'k1', [])], head: ref42() }))
    mountReporter()
    await flushPromises()
    const s = usePresenceStore()
    expect([s.groupId, s.me, s.receivedAt, s.head?.id]).toEqual([12, ME, 1_000_000, 42])
    expect(s.lines).toEqual([{ user: { id: 2, name: 'Bob', self: false }, keys: [{ key: 'k1', dirty: false }] }])
  })

  it('does not report while it may not, and reports at once when it may', async () => {
    enabled.value = false
    mountReporter()
    await clock.advance(120_000)
    expect(calls()).toBe(0)
    expect(clock.pending()).toEqual([])
    serve(ok())
    enabled.value = true
    await flushPromises()
    expect(calls()).toBe(1)
  })

  it('stops when it may no longer report', async () => {
    serve(ok())
    mountReporter()
    await clock.advance(1000)
    enabled.value = false
    await flushPromises()
    expect(clock.pending()).toEqual([])
    await clock.advance(120_000)
    expect(calls()).toBe(1)
  })

  describe('reporting again soon after a change', () => {
    it('reports 1 s after the uncommitted set changes, then every 30 s from that report', async () => {
      serve(ok(), ok(), ok())
      mountReporter()
      await clock.advance(5000)
      dirty.value = ['k1']
      await flushPromises()
      await clock.advance(PRESENCE_SOON_MS - 1)
      expect(calls()).toBe(1)
      await clock.advance(1)
      expect(calls()).toBe(2)
      expect(sent(1).body).toEqual({ tab: TAB, open: 'main', dirty: ['k1'] })
      await clock.advance(29_999)
      expect(calls()).toBe(2)
      await clock.advance(1)
      expect(calls()).toBe(3)
    })

    it('reports 1 s after another blueprint is opened', async () => {
      serve(ok(), ok())
      mountReporter()
      await clock.advance(5000)
      open.value = 'k2'
      await flushPromises()
      await clock.advance(999)
      expect(calls()).toBe(1)
      await clock.advance(1)
      expect(calls()).toBe(2)
      expect(sent(1).body.open).toBe('k2')
    })

    it('does not report again when nothing changed, or only the order of the uncommitted keys did', async () => {
      dirty.value = ['k1', 'k2']
      serve(ok(), ok())
      mountReporter()
      await clock.advance(5000)
      dirty.value = ['k2', 'k1']
      open.value = 'main'
      await flushPromises()
      await clock.advance(PRESENCE_INTERVAL_MS - 5000 - 1)
      expect(calls()).toBe(1)
      await clock.advance(1)
      expect(calls()).toBe(2)
    })

    it('reports once for changes in a row, with the latest state', async () => {
      serve(ok(), ok())
      mountReporter()
      await clock.advance(5000)
      dirty.value = ['k1']
      await flushPromises()
      await clock.advance(300)
      open.value = 'k1'
      await flushPromises()
      await clock.advance(300)
      dirty.value = ['k1', 'k2']
      await flushPromises()
      await clock.advance(PRESENCE_SOON_MS + 1000)
      expect(calls()).toBe(2)
      expect(sent(1).body).toEqual({ tab: TAB, open: 'k1', dirty: ['k1', 'k2'] })
      await clock.advance(25_000)
      expect(calls()).toBe(2)
    })

    it('reports once more after the request in flight comes back when things changed meanwhile', async () => {
      const first = deferred()
      serve(first.answer, ok())
      mountReporter()
      await flushPromises()
      dirty.value = ['k1']
      await flushPromises()
      await clock.advance(10_000)
      expect(calls()).toBe(1)
      first.resolve({ editors: [] })
      await flushPromises()
      await clock.advance(PRESENCE_SOON_MS)
      expect(calls()).toBe(2)
      expect(sent(1).body.dirty).toEqual(['k1'])
      await clock.advance(PRESENCE_INTERVAL_MS - 1)
      expect(calls()).toBe(2)
    })

    it('waits the full 30 s after a slow request when nothing changed meanwhile', async () => {
      const first = deferred()
      serve(first.answer, ok())
      mountReporter()
      await clock.advance(10_000)
      first.resolve({ editors: [] })
      await flushPromises()
      await clock.advance(PRESENCE_INTERVAL_MS - 1)
      expect(calls()).toBe(1)
      await clock.advance(1)
      expect(calls()).toBe(2)
    })
  })

  describe('switching group or user', () => {
    it('reports to the new group at once and no more to the old one', async () => {
      serve(ok({ editors: [editor(2, 'Bob', 'tb1', 'k1', [])] }), ok(), ok())
      mountReporter()
      await clock.advance(10_000)
      groupId.value = 13
      await flushPromises()
      expect(calls()).toBe(2)
      expect(sent(1).path).toEqual({ group_id: 13 })
      expect(usePresenceStore().groupId).toBe(13)
      expect(clock.pending()).toEqual([1_010_000 + PRESENCE_INTERVAL_MS])
      await clock.advance(PRESENCE_INTERVAL_MS)
      expect(sent(2).path).toEqual({ group_id: 13 })
    })

    it('starts over for another user', async () => {
      serve(ok({ editors: [editor(2, 'Bob', 'tb1', 'k1', [])] }), ok())
      mountReporter()
      await clock.advance(10_000)
      me.value = 8
      await flushPromises()
      expect(calls()).toBe(2)
      expect(usePresenceStore().me).toBe(8)
      expect(clock.pending()).toEqual([1_010_000 + PRESENCE_INTERVAL_MS])
    })
  })

  describe('hidden page', () => {
    it('stops while the page is hidden and reports at once when it is back', async () => {
      serve(ok(), ok(), ok())
      mountReporter()
      await clock.advance(10_000)
      visibility(true)
      await flushPromises()
      expect(clock.pending()).toEqual([])
      await clock.advance(120_000)
      expect(calls()).toBe(1)
      visibility(false)
      await flushPromises()
      expect(calls()).toBe(2)
      await clock.advance(PRESENCE_INTERVAL_MS - 1)
      expect(calls()).toBe(2)
      await clock.advance(1)
      expect(calls()).toBe(3)
    })

    it('does not report when mounted on a hidden page, nor when a page it may not report on comes back', async () => {
      hidden.value = true
      enabled.value = false
      mountReporter()
      await clock.advance(60_000)
      visibility(false)
      await clock.advance(60_000)
      expect(calls()).toBe(0)
      hidden.value = true
      enabled.value = true
      await clock.advance(60_000)
      expect(calls()).toBe(0)
      serve(ok())
      visibility(false)
      await flushPromises()
      expect(calls()).toBe(1)
    })
  })

  describe('unmounting', () => {
    it('sends nothing more after unmount, a pending report after a change included', async () => {
      serve(ok())
      const w = mountReporter()
      await clock.advance(5000)
      dirty.value = ['k1']
      await flushPromises()
      w.unmount()
      expect(clock.pending()).toEqual([])
      await clock.advance(120_000)
      expect(calls()).toBe(1)
    })

    it('no longer listens to the page coming back', async () => {
      serve(ok())
      const w = mountReporter()
      await flushPromises()
      w.unmount()
      visibility(true)
      visibility(false)
      await clock.advance(60_000)
      expect(calls()).toBe(1)
    })

    it('does not go on after a request that was in flight at unmount comes back', async () => {
      const first = deferred()
      serve(first.answer)
      const w = mountReporter()
      await flushPromises()
      w.unmount()
      first.resolve({ editors: [] })
      await flushPromises()
      expect(clock.pending()).toEqual([])
      await clock.advance(120_000)
      expect(calls()).toBe(1)
    })
  })

  describe('failures', () => {
    it('says nothing on a failure and keeps reporting every 30 s', async () => {
      serve(fail(500), fail(503), ok())
      mountReporter()
      await flushPromises()
      await clock.advance(PRESENCE_INTERVAL_MS - 1)
      expect(calls()).toBe(1)
      await clock.advance(1)
      await clock.advance(PRESENCE_INTERVAL_MS)
      expect(calls()).toBe(3)
      for (const fn of Object.values(message)) expect(fn).not.toHaveBeenCalled()
    })

    it('says nothing when the request itself throws', async () => {
      api.reportBlueprintPresence.mockImplementationOnce(() => Promise.reject(new TypeError('network')))
      serve(ok())
      mountReporter()
      await flushPromises()
      await clock.advance(PRESENCE_INTERVAL_MS)
      expect(calls()).toBe(2)
      for (const fn of Object.values(message)) expect(fn).not.toHaveBeenCalled()
    })

    // 时间线：0 成功（Bob）→ 30 秒、60 秒失败（距成功正好 60 秒，还显示）→ 90 秒失败（超过 60 秒，不显示）→ 120 秒成功又显示
    it('keeps showing the last list until more than 60 s after the last success', async () => {
      const bob = editor(2, 'Bob', 'tb1', 'k1', [])
      serve(ok({ editors: [bob] }), fail(), fail(), fail(), ok({ editors: [bob] }))
      mountReporter()
      await flushPromises()
      const s = usePresenceStore()
      expect(s.lines.length).toBe(1)
      await clock.advance(30_000)
      expect(s.lines.length).toBe(1)
      await clock.advance(30_000)
      expect(calls()).toBe(3)
      expect(s.lines.length).toBe(1)
      await clock.advance(30_000)
      expect(calls()).toBe(4)
      expect(s.lines).toEqual([])
      await clock.advance(30_000)
      expect(calls()).toBe(5)
      expect(s.lines.length).toBe(1)
    })

    it('returns send and stop for the page to use', async () => {
      serve(ok(), ok())
      let r!: ReturnType<typeof usePresenceReporter>
      const Host = defineComponent({
        setup() {
          r = usePresenceReporter({ groupId: () => GROUP, me: () => ME, open: () => 'main', dirty: () => [], enabled: () => true, clock, hidden: () => false })
          return () => h('div')
        },
      })
      mount(Host)
      await flushPromises()
      await r.send()
      expect(calls()).toBe(2)
      r.stop()
      expect(clock.pending()).toEqual([])
      await r.send()
      await clock.advance(120_000)
      expect(calls()).toBe(2)
    })
  })
})
