import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import type { BlueprintCheck, BlueprintIssues, Graph } from '../api/gen/types.gen'
import { CHECK_DELAY, checkKey, useWorkspaceCheck } from './check'
import { STATIC } from '../mock/static'
import { newMainGraph, useWorkspaceStore } from './workspace'

const api = vi.hoisted(() => ({ checkBlueprintSet: vi.fn(), listBlueprints: vi.fn(), getBlueprintCommit: vi.fn(), getBlueprintOptions: vi.fn() }))
vi.mock('../api/gen/sdk.gen', () => api)

function reply<T>(data: T) {
  return { data, response: new Response(null, { status: 200 }) }
}

const LIST = {
  blueprint_count: 0,
  blueprint_limit: 20,
  blueprint_limit_custom: false,
  blueprints: [{ id: 0, key: 'main', is_main: true, name: '主蓝图', folder: null, description: '', debug_until: null, version: 0, signature: { event: '', inputs: [] } }],
  bypasses: [],
  folder_limit: 20,
  folders: [],
  main_disabled: false,
}

function graph(expr: string, x = 0): Graph {
  const g = newMainGraph(STATIC.blueprint_options)
  return {
    ...g,
    nodes: [...(g.nodes ?? []), { id: 'c1', kind: 'condition', name: '条件', ref: 'c1', pos: [x, 0], config: { expr } }],
    edges: [{ from: 'message', port: 'out', to: 'c1' }],
  }
}

function issues(over: Partial<BlueprintIssues> = {}): BlueprintIssues {
  return { errors: [], warnings: [], node_events: {}, scope: {}, ...over }
}

function result(main: Partial<BlueprintIssues> = {}): BlueprintCheck {
  return { blueprints: { main: issues(main) } }
}

function deferred<T>() {
  let resolve!: (v: T) => void
  const promise = new Promise<T>((a) => {
    resolve = a
  })
  return { promise, resolve }
}

async function setup(readonly = false, load = true) {
  const ws = useWorkspaceStore()
  if (load) await ws.load(12, 7)
  const ro = ref(readonly)
  const scope = effectScope()
  const check = scope.run(() => useWorkspaceCheck({ readonly: () => ro.value }))!
  return { ws, ro, check, stop: () => { scope.stop() } }
}

async function settle() {
  await vi.advanceTimersByTimeAsync(CHECK_DELAY)
  await nextTick()
}

function sentGraph(call: number): Graph | undefined {
  return api.checkBlueprintSet.mock.calls[call][0].body.blueprints.main?.graph
}

describe('useWorkspaceCheck', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.useFakeTimers()
    api.checkBlueprintSet.mockReset()
    api.checkBlueprintSet.mockResolvedValue(reply(result()))
    api.listBlueprints.mockReset()
    api.listBlueprints.mockResolvedValue(reply(LIST))
    api.getBlueprintOptions.mockReset()
    api.getBlueprintOptions.mockResolvedValue(reply(STATIC.blueprint_options))
  })
  afterEach(() => vi.useRealTimers())

  it('checks the whole workspace once, 800 ms after it is loaded', async () => {
    const { stop } = await setup()
    await vi.advanceTimersByTimeAsync(CHECK_DELAY - 1)
    expect(api.checkBlueprintSet).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
    expect(api.checkBlueprintSet).toHaveBeenCalledWith({ path: { group_id: 12 }, body: { base: null, blueprints: {}, deleted: [], folders: {} } })
    stop()
  })

  it('sends one request for several changes within 800 ms, with the latest workspace', async () => {
    const { ws, stop } = await setup()
    await settle()
    api.checkBlueprintSet.mockClear()
    ws.setGraph('main', graph('evt.message.text'))
    await vi.advanceTimersByTimeAsync(300)
    ws.setGraph('main', graph('evt.message.text =='))
    await vi.advanceTimersByTimeAsync(CHECK_DELAY - 1)
    ws.setGraph('main', graph('evt.message.text == "a"'))
    await vi.advanceTimersByTimeAsync(CHECK_DELAY - 1)
    expect(api.checkBlueprintSet).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
    expect(sentGraph(0)).toEqual(graph('evt.message.text == "a"'))
    stop()
  })

  it('does not check again when only a position changed', async () => {
    const { ws, stop } = await setup()
    ws.setGraph('main', graph('true'))
    await settle()
    ws.setGraph('main', graph('true', 480))
    await settle()
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
    const body = (g: Graph) => ({ base: null, blueprints: { main: { name: '主蓝图', folder: null, graph: g } }, deleted: [], folders: {} })
    expect(checkKey(body(graph('true', 480)))).toBe(checkKey(body(graph('true'))))
    expect(checkKey(body(graph('false')))).not.toBe(checkKey(body(graph('true'))))
    stop()
  })

  it('keeps one request in flight and sends only the latest workspace when it returns', async () => {
    const first = deferred<ReturnType<typeof reply>>()
    api.checkBlueprintSet.mockReturnValueOnce(first.promise)
    const { ws, check, stop } = await setup()
    ws.setGraph('main', graph('a'))
    await settle()
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
    ws.setGraph('main', graph('b'))
    await settle()
    ws.setGraph('main', graph('c'))
    await settle()
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
    api.checkBlueprintSet.mockResolvedValueOnce(reply(result({ node_events: { c1: 'member_join' } })))
    first.resolve(reply(result({ node_events: { c1: 'message' } })))
    await vi.advanceTimersByTimeAsync(0)
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(2)
    expect(sentGraph(1)).toEqual(graph('c'))
    await vi.runAllTimersAsync()
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(2)
    expect(check.of('main').nodeEvents).toEqual({ c1: 'member_join' })
    stop()
  })

  it('does not send again when the workspace is back to what was in flight', async () => {
    const first = deferred<ReturnType<typeof reply>>()
    api.checkBlueprintSet.mockReturnValueOnce(first.promise)
    const { ws, stop } = await setup()
    ws.setGraph('main', graph('a'))
    await settle()
    ws.setGraph('main', graph('b'))
    await settle()
    ws.setGraph('main', graph('a'))
    first.resolve(reply(result()))
    await vi.runAllTimersAsync()
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
    stop()
  })

  it('groups the result by blueprint key and stores node events and scope in the workspace', async () => {
    api.checkBlueprintSet.mockResolvedValue(
      reply({
        blueprints: {
          main: issues({
            errors: [{ location: 'nodes/c1/config/expr', code: 'expr_syntax', from: 0, to: 2 }],
            node_events: { message: 'message', c1: 'message' },
            scope: { run: { kind: 'struct' } },
          }),
          k1: issues({ warnings: [{ location: 'graph', code: 'uncalled' }] }),
        },
        head: { id: 41, changed: ['main'], committed_by: { telegram_id: 3, display_name: 'a' }, created_at: '2026-12-30T00:00:00Z' },
      }),
    )
    const { ws, check, stop } = await setup()
    await settle()
    expect(check.of('main').errors.map((e) => e.code)).toEqual(['expr_syntax'])
    expect(check.of('main').issues.nodes.get('c1')?.map((i) => [i.code, i.path])).toEqual([['expr_syntax', 'config/expr']])
    expect(check.of('k1').warnings.map((e) => e.code)).toEqual(['uncalled'])
    expect(check.of('k1').issues.graph.map((i) => i.code)).toEqual(['uncalled'])
    expect(check.of('nope').errors).toEqual([])
    expect(check.hasErrors.value).toBe(true)
    expect(check.head.value?.id).toBe(41)
    expect(ws.nodeEvents('main')).toEqual({ message: 'message', c1: 'message' })
    expect(ws.scope('main')).toEqual({ run: { kind: 'struct' } })
    expect(ws.nodeEvents('k1')).toEqual({})
    stop()
  })

  it('keeps the last result when a request fails, and tries again on the next change', async () => {
    const { ws, check, stop } = await setup()
    api.checkBlueprintSet.mockResolvedValueOnce(reply(result({ errors: [{ location: 'nodes/c1/config/expr', code: 'expr_syntax', from: 0, to: 2 }] })))
    await settle()
    expect(check.of('main').errors.map((e) => e.code)).toEqual(['expr_syntax'])
    api.checkBlueprintSet.mockResolvedValueOnce({ data: undefined, error: { status: 503 }, response: new Response(null, { status: 503 }) })
    ws.setGraph('main', graph('false'))
    await settle()
    expect(check.failed.value).toBe(true)
    expect(check.of('main').errors.map((e) => e.code)).toEqual(['expr_syntax'])
    api.checkBlueprintSet.mockRejectedValueOnce(new TypeError('network'))
    ws.setGraph('main', graph('true'))
    await settle()
    expect(check.of('main').errors.map((e) => e.code)).toEqual(['expr_syntax'])
    ws.setGraph('main', graph('true and true'))
    await settle()
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(4)
    expect(check.failed.value).toBe(false)
    expect(check.of('main').errors).toEqual([])
    stop()
  })

  it('does not check while read-only', async () => {
    const { ws, ro, stop } = await setup(true)
    await settle()
    ws.setGraph('main', graph('false'))
    await settle()
    expect(api.checkBlueprintSet).not.toHaveBeenCalled()
    ro.value = false
    await settle()
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
    ro.value = true
    ws.setGraph('main', graph('true'))
    await settle()
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
    stop()
  })

  it('waits for the workspace to load, and forgets the result on reset', async () => {
    const { ws, check, stop } = await setup(false, false)
    await settle()
    expect(api.checkBlueprintSet).not.toHaveBeenCalled()
    api.checkBlueprintSet.mockResolvedValue(reply(result({ warnings: [{ location: 'nodes/c1', code: 'unreachable' }], node_events: { c1: 'message' } })))
    await ws.load(12, 7)
    await settle()
    expect(check.of('main').warnings).toHaveLength(1)
    check.reset()
    expect(check.result.value).toBeNull()
    expect(ws.nodeEvents('main')).toEqual({})
    await settle()
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(2)
    expect(check.of('main').warnings).toHaveLength(1)
    stop()
  })

  it('stops its timer with its scope', async () => {
    const { ws, stop } = await setup()
    ws.setGraph('main', graph('false'))
    await nextTick()
    stop()
    await settle()
    expect(api.checkBlueprintSet).not.toHaveBeenCalled()
  })

  it('says when the check failed and checks again on retry', async () => {
    api.checkBlueprintSet.mockResolvedValueOnce({ data: undefined, error: {}, response: new Response(null, { status: 500 }) })
    const { check, stop } = await setup()
    await settle()
    expect(check.failed.value).toBe(true)
    check.retry()
    await nextTick()
    await vi.advanceTimersByTimeAsync(0)
    expect(api.checkBlueprintSet).toHaveBeenCalledTimes(2)
    expect(check.failed.value).toBe(false)
    stop()
  })

  // ---- T102（US4）：限流退避、失败和结构错误分开、基础已清理 ----

  function refused(status: number, reason: string, retryAfter?: string) {
    const headers: Record<string, string> = { 'X-Madoumaki-Reason': reason }
    if (retryAfter !== undefined) headers['Retry-After'] = retryAfter
    return { data: undefined, error: { status }, response: new Response(null, { status, headers }) }
  }

  describe('429 rate_limited (T102)', () => {
    // 时间线：t=800 第一次检查被拒（Retry-After 3）→ 期间的改动照常 800 毫秒后也不发 → t=3800 才发，带最新的工作区
    it('waits the Retry-After seconds before checking again, then sends the latest workspace once', async () => {
      api.checkBlueprintSet.mockResolvedValueOnce(refused(429, 'rate_limited', '3'))
      const { ws, check, stop } = await setup()
      await settle()
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
      ws.setGraph('main', graph('a'))
      await vi.advanceTimersByTimeAsync(2999)
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(1)
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(2)
      expect(sentGraph(1)).toEqual(graph('a'))
      await vi.advanceTimersByTimeAsync(CHECK_DELAY * 5)
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(2)
      expect(check.failed.value).toBe(false)
      stop()
    })

    it('sends the refused workspace again after the wait even when nothing changed', async () => {
      api.checkBlueprintSet.mockResolvedValueOnce(refused(429, 'rate_limited', '2'))
      const { ws, stop } = await setup()
      ws.setGraph('main', graph('a'))
      await settle()
      await vi.advanceTimersByTimeAsync(1999)
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(1)
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(2)
      expect(sentGraph(1)).toEqual(graph('a'))
      expect(sentGraph(0)).toEqual(graph('a'))
      stop()
    })

    it('goes back to checking 800 ms after a change once the wait is over', async () => {
      api.checkBlueprintSet.mockResolvedValueOnce(refused(429, 'rate_limited', '1'))
      const { ws, stop } = await setup()
      await settle()
      await vi.advanceTimersByTimeAsync(1000)
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(2)
      ws.setGraph('main', graph('b'))
      await vi.advanceTimersByTimeAsync(CHECK_DELAY - 1)
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(2)
      await vi.advanceTimersByTimeAsync(1)
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(3)
      expect(sentGraph(2)).toEqual(graph('b'))
      stop()
    })

    it('keeps the last result while waiting, without calling it a failure', async () => {
      const { ws, check, stop } = await setup()
      api.checkBlueprintSet.mockResolvedValueOnce(reply(result({ errors: [{ location: 'nodes/c1/config/expr', code: 'expr_syntax', from: 0, to: 2 }] })))
      await settle()
      api.checkBlueprintSet.mockResolvedValueOnce(refused(429, 'rate_limited', '5'))
      ws.setGraph('main', graph('false'))
      await settle()
      expect(check.failed.value).toBe(false)
      expect(check.of('main').errors.map((e) => e.code)).toEqual(['expr_syntax'])
      stop()
    })
  })

  describe('a failed check is not a structure error (T102)', () => {
    it.each([
      ['a network error', () => Promise.reject(new TypeError('network'))],
      ['a 500', () => Promise.resolve(refused(500, 'internal'))],
      ['a 503', () => Promise.resolve(refused(503, 'unavailable'))],
    ])('says the check failed on %s, with no structure error made up', async (_, answer) => {
      api.checkBlueprintSet.mockImplementationOnce(answer)
      const { check, stop } = await setup()
      await settle()
      expect(check.failed.value).toBe(true)
      expect(check.hasErrors.value).toBe(false)
      expect(check.result.value).toBeNull()
      stop()
    })

    it('reports structure errors as a result, not as a failure', async () => {
      api.checkBlueprintSet.mockResolvedValue(reply(result({ errors: [{ location: 'nodes/c1/config/expr', code: 'expr_syntax', from: 0, to: 2 }] })))
      const { check, stop } = await setup()
      await settle()
      expect(check.failed.value).toBe(false)
      expect(check.hasErrors.value).toBe(true)
      stop()
    })
  })

  describe('410 base_gone (T102)', () => {
    it('puts the workspace into base gone and stops checking, without calling it a failure', async () => {
      api.checkBlueprintSet.mockResolvedValueOnce(refused(410, 'base_gone'))
      const { ws, check, stop } = await setup()
      await settle()
      expect(ws.status).toBe('base_gone')
      expect(check.failed.value).toBe(false)
      await vi.advanceTimersByTimeAsync(CHECK_DELAY * 10)
      expect(api.checkBlueprintSet).toHaveBeenCalledTimes(1)
      stop()
    })
  })
})
