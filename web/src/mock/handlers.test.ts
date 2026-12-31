import { setupServer } from 'msw/node'
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Bundle, Graph, MergeConflictError } from '../api/gen/types.gen'
import { conflictValue, mergeConflictOf } from '../blueprint/workspace'
import { MERGE_DEMO_NAMES } from './merge'
import { EMPTY_GROUP_ID, SWITCH_ELSE, AD_BLUEPRINT_ID, AD_SUB_KEY, BLUEPRINT_ID, BROKEN_SUB_KEY, FOLDER_LIMIT, UNCALLED_SUB_KEY, blueprintList, firstCommit, BYPASS_UNAVAILABLE_GROUP_ID, KV_HIDDEN_GROUP_ID, CALL_NODE_ID, GROUP_ID, HEAD_COMMIT_ID, JOIN_RECORD_ID, ME, PRESENCE_NEW_SUB_KEY, PRESENCE_SELF_TAB, PRESENCE_UNAVAILABLE_GROUP_ID, MAIN_GRAPH, QUICK_NODE_ID, SWITCH_NODE_ID } from './fixtures'
import { buildHandlers, fakedOperations, REFUSAL_NAMES } from './handlers'
import { FIRST_COMMIT_ID, GC_BEFORE, GONE_COMMIT_ID, RESTORE_INVALID_COMMIT_ID, RESTORED_FROM_ID } from './history'
import { STATIC } from './static'
import en from '../i18n/en'
import zhCN from '../i18n/zh-CN'
import { GRAPH_UNAVAILABLE_RECORD_ID, PRUNED_RECORD_ID, RECORD_DETAILS, TRACES } from './traces'

describe('mock handlers', () => {
  // 新接口会先出现在这里。给它在 fixtures.ts 和 handlers.ts 里补上演示数据，或者确认假数据够用，再更新这份清单
  it('lists the operations still answered with generated fake data', () => {
    expect(fakedOperations()).toMatchInlineSnapshot(`
      [
        "addAllowlistEntry",
        "approveAdmissionRequest",
        "cancelRecordExport",
        "clearProfileCache",
        "createGroupLlmUpstream",
        "createLlmUpstream",
        "createLlmUpstreamPreset",
        "createLlmUpstreamTemplate",
        "deleteGroupLlmUpstream",
        "deleteGroupRetentionCap",
        "deleteLlmUpstream",
        "deleteLlmUpstreamGroupQuota",
        "deleteLlmUpstreamKey",
        "deleteLlmUpstreamPreset",
        "deleteLlmUpstreamTemplate",
        "deleteRecordExport",
        "deleteSession",
        "downloadRecordExport",
        "getGroupImage",
        "listGroupLlmUpstreamQuotas",
        "listLlmUpstreamGroupQuotas",
        "refreshGroupInfo",
        "rejectAdmissionRequest",
        "removeAllowlistEntry",
        "restoreAdmissionRequest",
        "setAccessMode",
        "setBlueprintSettings",
        "setGrantDefaults",
        "setGroupGrants",
        "setGroupLimits",
        "setGroupLookupBudget",
        "setGroupRetention",
        "setGroupRetentionCap",
        "setGroupSettings",
        "setLlmUpstreamDelegation",
        "setLlmUpstreamGroupQuota",
        "setLlmUpstreamSettings",
        "setLookupBudgetDefaults",
        "setProfileCache",
        "setRecordExportDelegation",
        "setRecordExportSettings",
        "setRetentionSettings",
        "testGroupLlmUpstream",
        "testLlmUpstream",
        "testLlmUpstreamTemplate",
        "updateBlueprint",
        "updateGroupLlmUpstream",
        "updateLlmUpstream",
        "updateLlmUpstreamPreset",
        "updateLlmUpstreamTemplate",
      ]
    `)
  })
})

describe('mock bypass', () => {
  const server = setupServer(...buildHandlers())
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const put = (group: number, node: string, bypass: boolean) =>
    fetch(`${location.origin}/api/groups/${String(group)}/main-blueprint/nodes/${node}/bypass`, { method: 'PUT', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ bypass }) })
  const listed = async () => ((await (await fetch(`${location.origin}/api/groups/${String(GROUP_ID)}/blueprints`)).json()) as { bypasses: string[] }).bypasses

  it('echoes the switch on a committed call node and lists it without making a commit', async () => {
    expect(await listed()).toEqual([CALL_NODE_ID])
    const off = await put(GROUP_ID, CALL_NODE_ID, false)
    expect([off.status, await off.json()]).toEqual([200, { bypass: false }])
    expect(await listed()).toEqual([])
    const on = await put(GROUP_ID, CALL_NODE_ID, true)
    expect([on.status, await on.json()]).toEqual([200, { bypass: true }])
    expect(await listed()).toEqual([CALL_NODE_ID])
  })

  it('answers 404 for a node that is not a call node in the head main blueprint', async () => {
    expect((await put(GROUP_ID, 'k1', true)).status).toBe(404)
    expect((await put(GROUP_ID, 'nope', true)).status).toBe(404)
  })

  it('answers 503 in the group that demonstrates an outage', async () => {
    expect((await put(BYPASS_UNAVAILABLE_GROUP_ID, CALL_NODE_ID, true)).status).toBe(503)
  })
})

describe('mock check of macro nodes', () => {
  const server = setupServer(...buildHandlers())
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  type Node = NonNullable<typeof MAIN_GRAPH.nodes>[number]
  type Problem = { location: string; code: string }
  const check = async (edit: (nodes: Node[]) => Node[]) => {
    const graph = { ...MAIN_GRAPH, nodes: edit(structuredClone(MAIN_GRAPH.nodes ?? [])) }
    const res = await fetch(`${location.origin}/api/groups/${String(GROUP_ID)}/blueprint-check`, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ base: HEAD_COMMIT_ID, blueprints: { main: { name: '主蓝图', folder: null, graph } }, folders: { f1: '反垃圾' } }),
    })
    const main = ((await res.json()) as { blueprints: Record<string, { errors: Problem[]; warnings: Problem[] }> }).blueprints.main
    return { errors: main.errors, warnings: main.warnings.filter((w) => w.code !== 'unreachable') }
  }
  const config = (nodes: Node[], id: string, cfg: object) => nodes.map((n) => (n.id === id ? ({ ...n, config: cfg } as Node) : n))
  const branches = (bs: { id: string; expr: string }[]) => ({ branches: bs.map((b) => ({ ...b, name: '' })) })

  it('passes the committed demo graph with no errors and no maybe_nil', async () => {
    // 入群申请的消息源直接接着决策节点 d2：这条提示正是要演示的
    expect(await check((n) => n)).toEqual({ errors: [], warnings: [{ location: 'nodes/d2', code: 'decision_unfiltered' }] })
  })

  it('warns decision_unfiltered only on the first decision reached without a filter', async () => {
    const { warnings } = await check((n) => n.map((x) => (x.id === QUICK_NODE_ID ? ({ ...x, kind: 'add_labels', config: { labels: [] } }) : x)))
    expect(warnings.filter((w) => w.code === 'decision_unfiltered')).toEqual([{ location: 'nodes/d2', code: 'decision_unfiltered' }])
  })

  it('reports a ticked item that does not belong to the line', async () => {
    const { errors } = await check((n) => config(n, QUICK_NODE_ID, { not_admin: true, not_added_by_admin: true }))
    expect(errors).toEqual([{ location: `nodes/${QUICK_NODE_ID}/config/not_added_by_admin`, code: 'not_applicable' }])
  })

  it('reports reserved and duplicate branch IDs and empty conditions', async () => {
    const { errors } = await check((n) =>
      config(n, SWITCH_NODE_ID, branches([{ id: 'else', expr: 'true' }, { id: 'a', expr: 'true' }, { id: 'a', expr: ' ' }, { id: 'in', expr: 'true' }])),
    )
    const at = `nodes/${SWITCH_NODE_ID}/config/branches`
    expect(errors).toEqual([
      { location: `${at}/0/id`, code: 'reserved' },
      { location: `${at}/2/id`, code: 'duplicate' },
      { location: `${at}/2/expr`, code: 'required' },
      { location: `${at}/3/id`, code: 'reserved' },
    ])
  })

  it('reports too many branches', async () => {
    const many = Array.from({ length: STATIC.blueprint_options.limits.switch_branches + 1 }, (_, i) => ({ id: `b${String(i)}`, expr: 'true' }))
    const { errors } = await check((n) => config(n, SWITCH_NODE_ID, branches(many)))
    expect(errors).toEqual([{ location: `nodes/${SWITCH_NODE_ID}/config/branches`, code: 'too_many' }])
  })

  it('warns maybe_nil on evt.sender once the quick condition no longer checks not_admin', async () => {
    const { warnings } = await check((n) => config(n, QUICK_NODE_ID, { not_bot: true }))
    expect(warnings).toEqual([{ location: 'nodes/a6/inputs/participant', code: 'maybe_nil' }, { location: 'nodes/d2', code: 'decision_unfiltered' }])
  })
})

describe('mock commit history, restore and clean up', () => {
  const server = setupServer(...buildHandlers())
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const url = (path: string) => `${location.origin}/api/groups/${String(GROUP_ID)}/${path}`
  const json = async <T>(r: Response) => (await r.json()) as T
  type Entry = { id: number; kind: string; changed: string[]; restored_from: number | null; mine?: unknown }
  const page = async (cursor?: string) => json<{ items: Entry[]; next_cursor: string | null }>(await fetch(url(`blueprint-commits?limit=20${cursor ? `&cursor=${cursor}` : ''}`)))
  const restore = (commit: number, seen: number) => fetch(url(`blueprint-commits/${String(commit)}/restore`), { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ seen_head: seen }) })

  it('pages the history newest first and covers every kind', async () => {
    const first = await page()
    expect(first.items).toHaveLength(20)
    expect(first.items[0].id).toBe(HEAD_COMMIT_ID)
    expect(first.next_cursor).not.toBeNull()
    const second = await page(first.next_cursor ?? '')
    expect(second.next_cursor).toBeNull()
    const all = [...first.items, ...second.items]
    expect(all.at(-1)?.id).toBe(FIRST_COMMIT_ID)
    expect(new Set(all.map((e) => e.kind))).toEqual(new Set(['normal', 'merge', 'restore', 'import']))
    const merge = all.find((e) => e.kind === 'merge') as { committed_by: unknown; mine?: { committed_by: unknown } } | undefined
    expect(merge?.mine?.committed_by).toEqual(merge?.committed_by)
    expect(all.find((e) => e.kind === 'restore')?.restored_from).toBe(RESTORED_FROM_ID)
    expect(all.every((e) => (e.changed.length ?? 0) > 0)).toBe(true)
  })

  it('diffs a commit against its parent, the first one against nothing, and says when the parent is gone', async () => {
    type Diff = { parent: number | null; parent_gone: boolean; blueprints: { key: string; change: string; nodes: { id: string; fields: { field: string; position?: boolean; order?: boolean }[] }[] }[]; folders: { key: string; change: string }[] }
    const diff = async (n: number) => json<Diff>(await fetch(url(`blueprint-commits/${String(n)}/diff`)))
    expect(await diff(FIRST_COMMIT_ID)).toMatchObject({ parent: null, parent_gone: false, blueprints: [{ key: 'main', change: 'added' }] })
    expect(await diff(12)).toMatchObject({ parent: GONE_COMMIT_ID, parent_gone: true })
    expect((await diff(13)).blueprints[0].nodes[0].fields).toEqual([expect.objectContaining({ field: 'pos', position: true })])
    expect((await diff(35)).blueprints[0].nodes[0].fields).toEqual([expect.objectContaining({ field: 'config.labels', order: true })])
    expect((await diff(37)).folders).toEqual([expect.objectContaining({ key: 'f1', change: 'added' })])
  })

  it('refuses a restore on a moved head, of an unknown commit, and of a commit that no longer passes the check', async () => {
    expect((await restore(30, HEAD_COMMIT_ID - 1)).status).toBe(409)
    expect((await restore(999, HEAD_COMMIT_ID)).status).toBe(404)
    const bad = await restore(RESTORE_INVALID_COMMIT_ID, HEAD_COMMIT_ID)
    expect([bad.status, bad.headers.get('X-Madoumaki-Reason')]).toEqual([422, 'graph_invalid'])
    expect((await json<{ workspace: { base: number } }>(bad)).workspace.base).toBe(HEAD_COMMIT_ID)
  })

  it('answers 200 when the commit equals the head, and makes a restore commit otherwise', async () => {
    expect((await restore(HEAD_COMMIT_ID, HEAD_COMMIT_ID)).status).toBe(200)
    const ok = await restore(30, HEAD_COMMIT_ID)
    expect(ok.status).toBe(201)
    expect((await json<{ commit: { id: number } }>(ok)).commit.id).toBe(HEAD_COMMIT_ID + 1)
    expect((await page()).items[0]).toMatchObject({ id: HEAD_COMMIT_ID + 1, kind: 'restore', restored_from: 30 })
  })

  it('cleans up old commits for the owner only, and previews nothing afterwards', async () => {
    const preview = async (g: number) => fetch(`${location.origin}/api/groups/${String(g)}/blueprint-gc`)
    expect((await preview(13)).status).toBe(403)
    const before = await json<{ commits: number; versions: number }>(await preview(GROUP_ID))
    expect(before.commits).toBe(GC_BEFORE - FIRST_COMMIT_ID - 1)
    const run = await json<{ commits: number }>(await fetch(url('blueprint-gc'), { method: 'POST' }))
    expect(run.commits).toBe(before.commits)
    expect(await json<{ commits: number; versions: number }>(await preview(GROUP_ID))).toEqual({ commits: 0, versions: 0 })
    // 和后端一样：读一个已清理的提交是 404，以它为基础的检查是 410 base_gone
    expect((await fetch(url(`blueprint-commits/${String(FIRST_COMMIT_ID)}`))).status).toBe(404)
    expect((await fetch(url(`blueprint-commits/${String(GONE_COMMIT_ID)}`))).status).toBe(404)
    const onGone = await fetch(url('blueprint-check'), { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ base: FIRST_COMMIT_ID, blueprints: {}, folders: {} }) })
    expect([onGone.status, onGone.headers.get('X-Madoumaki-Reason')]).toEqual([410, 'base_gone'])
    expect((await fetch(url('blueprint-commits/9'))).status).toBe(404)
  })

  it('refuses checks on purpose: rate limited, base gone, too many blueprints and too many nodes', async () => {
    const graph = { schema: 4, nodes: [], edges: [] }
    const check = (blueprints: object) => fetch(url('blueprint-check'), { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ base: HEAD_COMMIT_ID + 1, blueprints, folders: {} }) })
    const limited = await check({ kx: { name: REFUSAL_NAMES.rateLimited, folder: null, graph } })
    expect([limited.status, limited.headers.get('Retry-After')]).toEqual([429, '3'])
    expect((await check({ kx: { name: REFUSAL_NAMES.baseGone, folder: null, graph } })).status).toBe(410)
    const many = await check({ kx: { name: REFUSAL_NAMES.tooMany, folder: null, graph } })
    expect((await json<{ errors: { location: string; message: string }[] }>(many)).errors).toEqual([expect.objectContaining({ location: 'body.blueprints', message: 'too_many' })])
    const big = { ...graph, nodes: Array.from({ length: STATIC.blueprint_options.limits.nodes + 1 }, (_, i) => ({ id: `n${String(i)}`, kind: 'condition', pos: [0, 0], config: { expr: 'true' } })) }
    const nodes = await check({ main: { name: '主蓝图', folder: null, graph: big } })
    expect([nodes.status, nodes.headers.get('X-Madoumaki-Reason')]).toEqual([422, 'invalid_input'])
    expect((await json<{ errors: { location: string; message: string }[] }>(nodes)).errors).toEqual([expect.objectContaining({ location: 'body.blueprints/main/graph/nodes', message: 'too_many_nodes' })])
  })
})

describe('mock execution chains, records and dry runs (US6)', () => {
  const server = setupServer(...buildHandlers())
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const url = (path: string) => `${location.origin}/api/groups/${String(GROUP_ID)}/${path}`
  const json = async <T>(r: Response) => (await r.json()) as T
  const post = (path: string, body: object) => fetch(url(path), { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })
  type Item = { id: number; commit_id: number; summary: { failed?: { blueprint: string; node: string } } }
  const records = async (q = '') => json<{ items: Item[]; total: number }>(await fetch(url(`records?limit=100${q}`)))
  type Summary = { id: string; kept_for: string; failed_blueprint: string | null; failed_node: string | null }
  const traces = async (bp: number) => (await json<{ items: Summary[] }>(await fetch(url(`blueprints/${String(bp)}/traces`)))).items

  it('covers every call end, nested frame inputs by name and call inputs by ID', () => {
    const calls = Object.values(TRACES).flatMap((t) => (t.main.steps ?? []).filter((s) => s.call))
    expect(new Set(calls.map((s) => s.call?.end))).toEqual(new Set(['returned', 'stopped', 'failed', 'aborted']))
    const returned = calls.find((s) => s.call?.end === 'returned')
    expect(Object.keys(returned?.inputs ?? {})).toEqual(['i_msg', 'i_who', 'i_thr'])
    expect(Object.keys(returned?.call?.frame?.inputs ?? {})).toEqual(['消息', '发送者', '阈值', '备注'])
    expect(returned?.call?.frame?.steps?.[0].kind).toBe('start')
    const nil = TRACES.nilInput.main.steps?.find((s) => s.call)
    expect([nil?.call?.frame, nil?.port, nil?.inputs?.i_who.got]).toEqual([undefined, 'failed', { snapshot: 'sender', nil: true }])
    expect(TRACES.stopped.recorded).toEqual([{ blueprint: AD_SUB_KEY, node: 'r1' }])
    const sub = TRACES.stopped.main.steps?.find((s) => s.call)?.call?.frame?.steps?.find((s) => s.kind === 'record_sink')
    expect(sub?.record).toMatchObject({ subject_missing: true })
    const formal = RECORD_DETAILS.flatMap((r) => r.trace.main.steps ?? []).filter((s) => s.record)
    expect(formal.every((s) => s.record && !('would_record' in s.record))).toBe(true)
  })

  it('lists records with failed nodes inside the sub blueprint and filters by blueprint', async () => {
    const all = await records()
    expect(all.items.filter((r) => r.summary.failed).map((r) => r.summary.failed)).toEqual([expect.objectContaining({ blueprint: AD_SUB_KEY, node: '删掉' })])
    const through = await records(`&through_blueprint=${String(AD_BLUEPRINT_ID)}`)
    expect(through.total).toBeGreaterThan(0)
    expect(through.total).toBeLessThan(all.total)
    expect(through.items.some((r) => r.id === JOIN_RECORD_ID)).toBe(false)
    const recorded = await records(`&recorded_in_blueprint=${String(AD_BLUEPRINT_ID)}`)
    expect(recorded.items.map((r) => r.id).sort()).toEqual([1004, 1007])
  })

  it('refuses the blueprint filter on delete and export, as the backend does', async () => {
    const bad = { filter: { through_blueprint: AD_BLUEPRINT_ID } }
    for (const [path, extra] of [['records/delete', {}], ['record-exports', { limit: { mode: 'all', n: 0 } }], ['record-exports/preview', { limit: { mode: 'all', n: 0 } }]] as const) {
      const r = await post(path, { ...bad, ...extra })
      expect([path, r.status]).toEqual([path, 422])
      expect((await json<{ errors: { location: string; message: string }[] }>(r)).errors).toEqual([expect.objectContaining({ location: 'body.filter.through_blueprint', message: 'unexpected property' })])
    }
    expect((await post('records/delete', { ids: [1001] })).status).toBe(200)
  })

  it('answers the graph of a record: the whole set, 404 for a pruned commit, 503 for an outage', async () => {
    const commit = async (record: number) => fetch(url(`blueprint-commits/${String((await json<{ commit_id: number }>(await fetch(url(`records/${String(record)}`)))).commit_id)}`))
    const ok = await json<{ blueprints: { key: string; graph: typeof MAIN_GRAPH }[] }>(await commit(1001))
    const start = ok.blueprints.find((b) => b.key === AD_SUB_KEY)?.graph.nodes?.find((n) => n.kind === 'start')
    expect((start?.config as { inputs: unknown[] }).inputs).toHaveLength(4)
    expect((await commit(PRUNED_RECORD_ID)).status).toBe(404)
    expect((await commit(GRAPH_UNAVAILABLE_RECORD_ID)).status).toBe(503)
  })

  it('keeps a sub blueprint its own temporary logs, points the main list into the sub blueprint, and clears one list only', async () => {
    const sub = await traces(AD_BLUEPRINT_ID)
    expect(sub.map((t) => [t.id, t.kept_for])).toEqual([[`task22-${String(AD_BLUEPRINT_ID)}`, 'failed'], [`task20-${String(AD_BLUEPRINT_ID)}`, 'debug']])
    const log = await json<{ trace: { main: { blueprint: { key: string }; steps: { kind: string }[] } } }>(await fetch(url(`blueprints/${String(AD_BLUEPRINT_ID)}/traces/${sub[0].id}`)))
    expect([log.trace.main.blueprint.key, log.trace.main.steps[0].kind]).toEqual([AD_SUB_KEY, 'start'])
    const main = await traces(BLUEPRINT_ID)
    expect(main.filter((t) => t.failed_blueprint === AD_SUB_KEY).map((t) => t.failed_node)).toEqual(['a1', 'k1'])
    // 前面的用例回到了 30（没有广告检测），所以直接看 head 为 41 时的列表
    const listed = blueprintList(firstCommit())
    expect(Date.parse((listed.blueprints ?? []).find((b) => b.key === AD_SUB_KEY)?.debug_until ?? '')).toBeGreaterThan(Date.now())
    expect((await fetch(url(`blueprints/${String(AD_BLUEPRINT_ID)}/traces`), { method: 'DELETE' })).status).toBe(204)
    expect(await traces(AD_BLUEPRINT_ID)).toEqual([])
    expect(await traces(BLUEPRINT_ID)).toHaveLength(main.length)
  })

  const dry = (over: object) => post('blueprint-dry-run', { base: HEAD_COMMIT_ID, blueprints: {}, deleted: [], folders: { f1: '反垃圾' }, sample: { record_id: 1001 }, target: 'main', ...over })
  type Dry = { trace: { workspace: boolean; outcome: string; error?: { category: string; reason?: string }; main: { blueprint: { key: string; version: number }; steps: { kind: string; call?: { end: string } }[] } } }
  const filled = { i_msg: { ref: 'evt.message' }, i_who: { ref: 'evt.sender' } }

  it('dry-runs a sub blueprint alone from its start node, and the main one with the bypass as it is', async () => {
    const sub = await json<Dry>(await dry({ target: AD_SUB_KEY, inputs: filled }))
    expect([sub.trace.workspace, sub.trace.outcome, sub.trace.main.blueprint.key, sub.trace.main.blueprint.version, sub.trace.main.steps[0].kind]).toEqual([true, 'ok', AD_SUB_KEY, 1, 'start'])
    const ad = (await json<{ blueprints: { key: string; name: string; folder: string | null; graph: object }[] }>(await fetch(url(`blueprint-commits/${String(HEAD_COMMIT_ID)}`)))).blueprints.find((b) => b.key === AD_SUB_KEY)
    const edited = await json<Dry>(await dry({ target: AD_SUB_KEY, inputs: filled, blueprints: { [AD_SUB_KEY]: { name: ad?.name, folder: ad?.folder, graph: ad?.graph } } }))
    expect(edited.trace.main.blueprint.version).toBe(0)
    const main = await json<Dry>(await dry({}))
    expect(main.trace.main.steps.find((s) => s.call)?.call?.end).toBe('bypassed')
  })

  it('refuses a dry run with the reasons the backend gives, and fails one whose required input reads nil', async () => {
    const reason = async (r: Response) => [r.status, r.headers.get('X-Madoumaki-Reason'), ((await r.json()) as { errors?: { location: string; message: string }[] }).errors?.[0]]
    expect(await reason(await dry({ target: 'knope00' }))).toEqual([422, 'invalid_input', expect.objectContaining({ location: 'body.target', message: 'unknown_value' })])
    expect(await reason(await dry({ target: AD_SUB_KEY, inputs: { i_msg: { ref: 'evt.message' } } }))).toEqual([422, 'invalid_input', expect.objectContaining({ location: 'body.inputs/i_who', message: 'input_required' })])
    expect((await reason(await dry({ target: AD_SUB_KEY, inputs: filled, sample: { record_id: JOIN_RECORD_ID } }))).slice(0, 2)).toEqual([422, 'sample_invalid'])
    const nil = await dry({ target: AD_SUB_KEY, inputs: { ...filled, i_msg: { ref: 'evt.reply_message' } } })
    const t = (await json<Dry>(nil)).trace
    // 和后端 dryRunSub 一样：读不到就不进子蓝图，帧里没有步骤，原因是输入 ID
    expect([nil.status, t.outcome, t.error, t.main.blueprint.key, t.main.steps]).toEqual([200, 'failed', { category: 'nil_input', reason: 'i_msg' }, AD_SUB_KEY, []])
  })
})

describe('mock folders (US7)', () => {
  // 前面的用例把 head 改成了回到 30 的提交；换一份新载入的 handlers，从 head 41 开始
  const server = setupServer()
  beforeAll(async () => {
    vi.resetModules()
    const fresh = await import('./handlers')
    server.use(...fresh.buildHandlers())
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const url = (path: string) => `${location.origin}/api/groups/${String(GROUP_ID)}/${path}`
  const json = async <T>(r: Response) => (await r.json()) as T
  const post = (path: string, body: object) => fetch(url(path), { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })
  type Problem = { location: string; code: string }
  type Issues = Record<string, { errors: Problem[] }>
  const FOLDERS = { f1: '反垃圾', f2: '欢迎' }
  const check = async (folders: Record<string, string>, blueprints: object = {}) =>
    (await json<{ blueprints: Issues }>(await post('blueprint-check', { base: HEAD_COMMIT_ID, blueprints, folders }))).blueprints
  const folderErrors = (i: Issues) => (i.main?.errors ?? []).filter((e) => e.location.startsWith('folders'))

  it('lists two folders with one sub blueprint each and one outside any folder', async () => {
    const list = await json<{ folders: { key: string; name: string }[]; folder_limit: number; blueprints: { key: string; folder: string | null }[] }>(await fetch(url('blueprints')))
    expect(list.folders).toEqual([{ key: 'f1', name: '反垃圾' }, { key: 'f2', name: '欢迎' }])
    expect(list.folder_limit).toBe(FOLDER_LIMIT)
    expect(Object.fromEntries(list.blueprints.filter((b) => b.key !== 'main').map((b) => [b.key, b.folder]))).toEqual({ [AD_SUB_KEY]: 'f1', [UNCALLED_SUB_KEY]: 'f2', [BROKEN_SUB_KEY]: null })
  })

  it('reports folder problems on the main blueprint', async () => {
    expect(folderErrors(await check(FOLDERS))).toEqual([])
    const bad = await check({ f1: '反垃圾', f2: '反垃圾', f3: '', f4: 'a b', f5: 'x'.repeat(STATIC.blueprint_options.limits.folder_name + 1), 'bad key': 'ok' })
    expect(folderErrors(bad)).toEqual([
      { location: 'folders/bad key', code: 'invalid_chars' },
      { location: 'folders/f2/name', code: 'dup_name' },
      { location: 'folders/f3/name', code: 'required' },
      { location: 'folders/f4/name', code: 'invalid_chars' },
      { location: 'folders/f5/name', code: 'too_long' },
    ])
    const many = Object.fromEntries(Array.from({ length: FOLDER_LIMIT + 1 }, (_, i) => [`f${String(i)}`, `夹${String(i)}`]))
    expect(folderErrors(await check(many))).toEqual([{ location: 'folders', code: 'too_many' }])
  })

  it('reports folder_missing on a sent sub blueprint, and moves an unsent one out of a deleted folder', async () => {
    const ad = (await json<{ blueprints: { key: string; name: string; graph: object }[] }>(await fetch(url(`blueprint-commits/${String(HEAD_COMMIT_ID)}`)))).blueprints.find((b) => b.key === AD_SUB_KEY)
    const sent = await check({ f2: '欢迎' }, { [AD_SUB_KEY]: { name: ad?.name, folder: 'f1', graph: ad?.graph } })
    expect(sent[AD_SUB_KEY].errors).toEqual([{ location: 'folder', code: 'folder_missing' }])
    // 没发来、也没有名字问题的子蓝图不在结果里（后端 ValidateSet 的范围）
    expect((await check({ f2: '欢迎' }))[AD_SUB_KEY]).toBeUndefined()
  })

  it('takes the default names of a new sub blueprint and folder, and refuses names with whitespace', async () => {
    const fill = (tpl: string, n: number) => tpl.replace('{n}', String(n))
    const sub = (name: string) => ({ knew001: { name, folder: null, graph: { schema: STATIC.blueprint_options.schema_version, nodes: [], edges: [] } } })
    const nameErrors = (i: Issues, k: string) => (i[k]?.errors ?? []).filter((e) => e.location === 'name')
    for (const [bp, folder] of [[zhCN.blueprintTree.newName, zhCN.blueprintTree.newFolderName], [en.blueprintTree.newName, en.blueprintTree.newFolderName]]) {
      const issues = await check({ ...FOLDERS, f3: fill(folder, 3) }, sub(fill(bp, 4)))
      expect([nameErrors(issues, 'knew001'), folderErrors(issues)]).toEqual([[], []])
    }
    const spaced = await check({ ...FOLDERS, f3: '新 文件夹' }, sub('子蓝图 1'))
    expect(nameErrors(spaced, 'knew001')).toEqual([{ location: 'name', code: 'invalid_chars' }])
    expect(folderErrors(spaced)).toEqual([{ location: 'folders/f3/name', code: 'invalid_chars' }])
    expect(nameErrors(await check(FOLDERS, sub('广告检测')), 'knew001')).toEqual([{ location: 'name', code: 'dup_name' }])
    expect(nameErrors(await check(FOLDERS, sub('x'.repeat(STATIC.blueprint_options.limits.name + 1))), 'knew001')).toEqual([{ location: 'name', code: 'too_long' }])
  })

  it('commits a folder-only workspace: the history and diff show it, versions stay', async () => {
    const r = await post('blueprint-commits', { base: HEAD_COMMIT_ID, blueprints: {}, deleted: [], folders: { f2: '欢迎', f3: '新人' } })
    expect(r.status).toBe(201)
    const { commit } = await json<{ commit: { id: number; changed: string[] } }>(r)
    expect(commit.changed).toEqual([AD_SUB_KEY])
    const head = await json<{ blueprints: { key: string; folder: string | null; version: number }[]; folders: { key: string }[] }>(await fetch(url(`blueprint-commits/${String(commit.id)}`)))
    expect(head.folders.map((f) => f.key)).toEqual(['f2', 'f3'])
    expect(head.blueprints.find((b) => b.key === AD_SUB_KEY)).toMatchObject({ folder: null, version: 1 })
    const diff = await json<{ folders: { key: string; change: string }[] }>(await fetch(url(`blueprint-commits/${String(commit.id)}/diff`)))
    expect(diff.folders).toEqual([expect.objectContaining({ key: 'f3', change: 'added' }), expect.objectContaining({ key: 'f1', change: 'removed' })])
    expect((await post('blueprint-commits', { base: commit.id, blueprints: {}, deleted: [], folders: { f2: '欢迎', f3: '欢迎' } })).status).toBe(422)
  })
})

describe('mock blueprint presence (US5)', () => {
  const server = setupServer(...buildHandlers())
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const put = (group: number, body: object) => fetch(`${location.origin}/api/groups/${String(group)}/blueprint-presence`, { method: 'PUT', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })
  type Presence = { editors: { user: { telegram_id: number }; tab: string; open: string | null; dirty: string[]; at: string }[]; head?: { id: number } }
  const report = { tab: 'my-tab', open: 'main', dirty: [] }

  it('lists the other tabs of group 12 with the head, leaving the reporting tab out', async () => {
    const r = await put(GROUP_ID, report)
    const body = (await r.json()) as Presence
    expect(r.status).toBe(200)
    expect(body.editors.map((e) => [e.user.telegram_id, e.open, e.dirty])).toEqual([
      [222, AD_SUB_KEY, [AD_SUB_KEY, 'main']],
      [ME.telegram_id, 'main', []],
      [111, PRESENCE_NEW_SUB_KEY, [PRESENCE_NEW_SUB_KEY]],
    ])
    expect(body.editors.every((e) => Date.now() - Date.parse(e.at) < 60_000)).toBe(true)
    expect(typeof body.head?.id).toBe('number')
    const check = await fetch(`${location.origin}/api/groups/${String(GROUP_ID)}/blueprint-check`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ base: body.head?.id, blueprints: {}, folders: {} }) })
    expect(((await check.json()) as { head?: unknown }).head).toEqual(body.head)
    const self = (await (await put(GROUP_ID, { ...report, tab: PRESENCE_SELF_TAB })).json()) as Presence
    expect(self.editors.map((e) => e.tab)).not.toContain(PRESENCE_SELF_TAB)
  })

  it('gives an empty list with the head where Valkey is unavailable, and 404 to a group the user does not manage', async () => {
    const down = (await (await put(PRESENCE_UNAVAILABLE_GROUP_ID, report)).json()) as Presence
    expect(down.editors).toEqual([])
    expect(down.head).toBeDefined()
    expect((await put(15, report)).status).toBe(200)
    expect((await put(999, report)).status).toBe(404)
  })

  it('refuses a bad tab, too many dirty keys and a bad dirty key', async () => {
    const loc = async (r: Response) => [r.status, ((await r.json()) as { errors: { location: string }[] }).errors[0].location]
    expect(await loc(await put(GROUP_ID, { ...report, tab: 'has space' }))).toEqual([422, 'body.tab'])
    expect(await loc(await put(GROUP_ID, { ...report, tab: 'x'.repeat(33) }))).toEqual([422, 'body.tab'])
    expect(await loc(await put(GROUP_ID, { ...report, dirty: Array.from({ length: 1002 }, (_, i) => `k${String(i)}`) }))).toEqual([422, 'body.dirty'])
    const bad = await put(GROUP_ID, { ...report, dirty: ['main', 'no/slash'] })
    expect([bad.headers.get('X-Madoumaki-Reason'), ...(await loc(bad))]).toEqual(['invalid_input', 422, 'body.dirty'])
  })
})

describe('mock merge conflict demo (US5)', () => {
  const server = setupServer()
  // 每个用例从载入时的 head 41 开始：演示会往历史里写 Bob 的提交
  beforeEach(async () => {
    vi.resetModules()
    const fresh = await import('./handlers')
    server.resetHandlers(...fresh.buildHandlers())
  })
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const url = (path: string) => `${location.origin}/api/groups/${String(GROUP_ID)}/${path}`
  const json = async <T>(r: Response) => (await r.json()) as T
  const send = (method: string, path: string, body: object) => fetch(url(path), { method, headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })
  const commit = (base: number, message: string) => send('POST', 'blueprint-commits', { base, blueprints: {}, deleted: [], folders: { f1: '反垃圾', f2: '欢迎' }, message })
  type Detail = { commit: { id: number; committed_by: { telegram_id: number } }; blueprints: { key: string; name: string; folder: string | null; graph: Graph }[]; folders: { key: string; name: string }[] }

  it('writes Bob’s commit and answers a half merge whose workspace holds mine at every conflict', async () => {
    const r = await commit(HEAD_COMMIT_ID, MERGE_DEMO_NAMES.conflict)
    expect([r.status, r.headers.get('X-Madoumaki-Reason')]).toEqual([409, 'conflict'])
    const body = await json<MergeConflictError>(r)
    expect(mergeConflictOf(409, 'conflict', body)).not.toBeNull()
    expect(body.head).toMatchObject({ id: HEAD_COMMIT_ID + 1, by: { id: 222, name: 'Bob' } })
    expect(body.workspace.base).toBe(body.head.id)
    expect((body.conflicts ?? []).map((c) => c.kind).sort()).toEqual(['callee', 'deleted', 'edge_target', 'order', 'value', 'value'])
    expect(body.conflicts?.find((c) => c.kind === 'edge_target')).toMatchObject({ port: expect.any(String) as string })
    expect(body.conflicts?.find((c) => c.kind === 'edge_target')?.path).toBeUndefined()
    expect(body.conflicts?.some((c) => c.folder)).toBe(true)
    expect((body.renamed ?? []).map((x) => x.kind).sort()).toEqual(['id', 'name', 'ref'])
    expect(body.issues).toEqual({})
    const head = await json<Detail>(await fetch(url(`blueprint-commits/${String(body.head.id)}`)))
    expect(head.commit.committed_by.telegram_id).toBe(222)
    const view = Object.fromEntries(head.blueprints.map((b) => [b.key, { name: b.name, folder: b.folder, graph: b.graph }]))
    Object.assign(view, body.workspace.blueprints)
    // 和 workspace.ts 的 sameAsMine 一样：先后顺序的冲突比 ID
    const ids = (v: unknown) => (Array.isArray(v) && v.every((x) => !!x && typeof x === 'object' && 'id' in x) ? v.map((x: { id: unknown }) => x.id) : v)
    for (const c of body.conflicts ?? []) expect([c.id, c.kind === 'order' ? ids(conflictValue(c, view, body.workspace.folders)) : conflictValue(c, view, body.workspace.folders)]).toEqual([c.id, c.mine])
    const changed = new Set(Object.keys(body.workspace.blueprints))
    for (const b of head.blueprints) if (changed.has(b.key)) expect(JSON.stringify(view[b.key])).not.toBe(JSON.stringify({ name: b.name, folder: b.folder, graph: b.graph }))
  })

  it('makes Bob’s commit the head everywhere, then takes a normal commit on it and does not fire twice', async () => {
    const first = await json<MergeConflictError>(await commit(HEAD_COMMIT_ID, MERGE_DEMO_NAMES.conflict))
    const id = first.head.id
    const history = await json<{ items: { id: number }[] }>(await fetch(url('blueprint-commits?limit=1')))
    expect(history.items[0].id).toBe(id)
    const check = await json<{ head: { id: number } }>(await send('POST', 'blueprint-check', { base: id, blueprints: {}, folders: {} }))
    expect(check.head.id).toBe(id)
    const presence = await json<{ head: { id: number } }>(await send('PUT', 'blueprint-presence', { tab: 't1', open: null, dirty: [] }))
    expect(presence.head.id).toBe(id)
    const stale = await commit(HEAD_COMMIT_ID, '')
    expect([stale.status, mergeConflictOf(409, stale.headers.get('X-Madoumaki-Reason'), await stale.json())]).toEqual([409, null])
    const next = await send('POST', 'blueprint-commits', { ...first.workspace, message: MERGE_DEMO_NAMES.conflict })
    expect(next.status).toBe(201)
    expect((await json<{ commit: { id: number } }>(next)).commit.id).toBe(id + 1)
  })

  it('takes the returned workspace as it is, every conflict handled, as a normal commit on Bob’s', async () => {
    const r = await commit(HEAD_COMMIT_ID, `顺手：${MERGE_DEMO_NAMES.conflict}一下`)
    expect(r.status).toBe(409)
    const { head, workspace } = await json<MergeConflictError>(r)
    const callee = workspace.blueprints[BROKEN_SUB_KEY]
    expect(callee.graph.nodes?.find((n) => n.kind === 'delete_message')?.inputs?.message).toEqual({ ref: 'evt.message' })
    const next = await send('POST', 'blueprint-commits', { ...workspace, message: '处理完冲突' })
    expect(next.status).toBe(201)
    const done = await json<{ commit: { id: number; parent: number | null } }>(next)
    expect(done.commit).toMatchObject({ id: head.id + 1 })
  })

  it('fires only on a blueprint name that is exactly the trigger', async () => {
    const r = await send('POST', 'blueprint-commits', { base: HEAD_COMMIT_ID, blueprints: { kx: { name: `${MERGE_DEMO_NAMES.conflict}2`, folder: null, graph: { schema: STATIC.blueprint_options.schema_version, nodes: [], edges: [] } } }, deleted: [], folders: { f1: '反垃圾', f2: '欢迎' }, message: '' })
    expect(r.status).not.toBe(409)
  })

  it('answers a merge with no conflicts that fails the check on too many nodes', async () => {
    const r = await commit(HEAD_COMMIT_ID, MERGE_DEMO_NAMES.tooMany)
    const body = await json<MergeConflictError>(r)
    expect([r.status, body.conflicts, body.renamed]).toEqual([409, [], []])
    expect(body.issues.main.errors).toEqual([{ location: 'graph', code: 'too_many_nodes' }])
    expect((body.workspace.blueprints.main.graph.nodes ?? []).length).toBe(STATIC.blueprint_options.limits.nodes + 1)
  })
})

describe('mock bundle export / import (US8)', () => {
  const server = setupServer()
  // 每个用例从载入时的 head 41 开始：导入预览要看提交记下的 bundle 标识
  beforeEach(async () => {
    vi.resetModules()
    const fresh = await import('./handlers')
    server.resetHandlers(...fresh.buildHandlers())
  })
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const url = (group: number, path: string) => `${location.origin}/api/groups/${String(group)}/${path}`
  const send = (path: string, body: object, group = GROUP_ID) => fetch(url(group, path), { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })
  const exportOf = (body: object) => send('blueprint-export', { commit: HEAD_COMMIT_ID, ...body })
  type Problem = { errors?: { location: string; message: string; value?: { param: string } }[] }
  const refusal = async (body: object) => {
    const r = await exportOf(body)
    const p = (await r.json()) as Problem
    return [r.status, r.headers.get('X-Madoumaki-Reason'), (p.errors ?? []).map((e) => [e.location, e.message, e.value?.param])]
  }

  it('exports only the picked sub blueprints, without folders', async () => {
    const r = await exportOf({ kind: 'subs', blueprints: [AD_SUB_KEY] })
    expect(r.status).toBe(200)
    const b = (await r.json()) as Bundle
    expect(b).toMatchObject({ format: 'madoumaki.blueprints', version: 2, kind: 'subs' })
    expect(b.id).toMatch(/^\w+$/)
    expect(b.blueprints?.map((x) => x.key)).toEqual([AD_SUB_KEY])
    expect(b.blueprints?.[0]).not.toHaveProperty('folder')
    expect(b).not.toHaveProperty('folders')
    expect(b).not.toHaveProperty('main')
  })

  it('exports a fragment with its inner edges, the subs it calls and redacted config', async () => {
    const ids = [SWITCH_NODE_ID, CALL_NODE_ID, 'k1', 'c0']
    const r = await exportOf({ kind: 'fragment', nodes: ids })
    expect(r.status).toBe(200)
    const b = (await r.json()) as Bundle
    expect(b.fragment?.event).toBe('message')
    expect(b.fragment?.graph.nodes?.map((n) => n.id).sort()).toEqual([...ids].sort())
    expect(b.fragment?.graph.edges?.map((e) => `${e.from}>${e.to}`).sort()).toEqual([`${CALL_NODE_ID}>k1`, 'k1>c0', `${SWITCH_NODE_ID}>${CALL_NODE_ID}`])
    expect(b.blueprints?.map((x) => x.key)).toEqual([AD_SUB_KEY])
    const k1 = b.fragment?.graph.nodes?.find((n) => n.id === 'k1')?.config as Record<string, unknown>
    expect(k1).not.toHaveProperty('llm_upstream')
    expect(k1).not.toHaveProperty('model')
    expect(k1.protocol).toBe('openai-compatible')
  })

  it('exports the whole group with the main blueprint, every sub and the folders, and prefixes KV keys', async () => {
    const r = await exportOf({ kind: 'group', kv_prefix: 'antispam:' })
    expect(r.status).toBe(200)
    const b = (await r.json()) as Bundle
    expect(b.main?.name).toBeTruthy()
    expect(b.kv_prefix).toBe('antispam:')
    expect(b.blueprints?.map((x) => x.key).sort()).toEqual([AD_SUB_KEY, BROKEN_SUB_KEY, UNCALLED_SUB_KEY].sort())
    expect(b.blueprints?.find((x) => x.key === AD_SUB_KEY)?.folder).toBe('f1')
    expect(b.folders).toEqual([{ key: 'f1', name: '反垃圾' }, { key: 'f2', name: '欢迎' }])
    const keys = (b.main?.graph.nodes ?? []).filter((n) => n.kind.startsWith('kv_')).map((n) => (n.config as { key: string }).key)
    expect(keys.length).toBeGreaterThan(0)
    for (const k of keys) expect(k.startsWith('antispam:')).toBe(true)
  })

  it('refuses what it cannot export', async () => {
    expect((await send('blueprint-export', { commit: GONE_COMMIT_ID, kind: 'group' })).status).toBe(404)
    expect(await refusal({ kind: 'subs', blueprints: [] })).toEqual([422, 'invalid_input', [['body.blueprints', 'required', undefined]]])
    expect(await refusal({ kind: 'subs', blueprints: [AD_SUB_KEY, 'main'] })).toEqual([422, 'invalid_input', [['body.blueprints/1', 'unknown_value', undefined]]])
    expect(await refusal({ kind: 'subs', blueprints: ['nope'] })).toEqual([422, 'invalid_input', [['body.blueprints/0', 'unknown_value', undefined]]])
    expect(await refusal({ kind: 'fragment', nodes: [] })).toEqual([422, 'invalid_input', [['body.nodes', 'required', undefined]]])
    expect(await refusal({ kind: 'fragment', nodes: ['c0', 'zz'] })).toEqual([422, 'invalid_input', [['body.nodes/1', 'unknown_value', undefined]]])
    expect(await refusal({ kind: 'fragment', nodes: ['message'] })).toEqual([422, 'invalid_input', [['body.nodes/0', 'not_applicable', undefined]]])
    expect(await refusal({ kind: 'group', kv_prefix: 'a{{' })).toEqual([422, 'invalid_input', [['body.kv_prefix', 'invalid_chars', undefined]]])
    expect(await refusal({ kind: 'fragment', nodes: [QUICK_NODE_ID, 'w1'] })).toEqual([422, 'fragment_events', [['nodes/q1', 'event_mixed', 'message']]])
    expect(await refusal({ kind: 'fragment', nodes: ['c0'] })).toEqual([422, 'fragment_outside_vars', [['nodes/c0/config/expr', 'outside_var', 'd1']]])
    const [status, reason, errors] = await refusal({ kind: 'group', kv_prefix: 'a b:' })
    expect([status, reason]).toEqual([422, 'kv_prefix_invalid'])
    expect(errors).toContainEqual(['blueprints/main/nodes/n2/config/key', 'kv_key_invalid', undefined])
    const long = await refusal({ kind: 'group', kv_prefix: 'x'.repeat(255) })
    expect(long[2]).toContainEqual(['blueprints/main/nodes/n4/config/key', 'kv_too_large', undefined])
  })

  type Preview = { kv_collisions: string[]; imported: { bundle_key: string; key: string; name: string }[] }
  const preview = async (body: object, group = GROUP_ID) => (await (await send('blueprint-import-preview', body, group)).json()) as Preview

  it('finds KV collisions unless the KV store is hidden', async () => {
    const body = { bundle_id: 'b0', kv_keys: ['ad:hits', 'never:used'], kv_templates: ['warn:{{ evt.sender.id }}', 'zzz:{{ x }}'] }
    expect((await preview(body)).kv_collisions).toEqual(['ad:hits', 'warn:{{ evt.sender.id }}'])
    expect((await preview(body, KV_HIDDEN_GROUP_ID)).kv_collisions).toEqual([])
    expect((await send('blueprint-import-preview', { bundle_id: 'x'.repeat(65) })).status).toBe(422)
  })

  it('recognises a bundle once its sub blueprints are committed', async () => {
    expect((await preview({ bundle_id: 'b1' })).imported).toEqual([])
    const graph = (await import('./fixtures')).firstCommit().blueprints.find((b) => b.key === AD_SUB_KEY)?.graph
    const r = await send('blueprint-commits', { base: HEAD_COMMIT_ID, blueprints: { kx: { name: '导入的', folder: null, graph, bundle: { id: 'b1', key: 'orig' } } }, deleted: [], folders: { f1: '反垃圾', f2: '欢迎' }, message: '导入' })
    expect(r.status).toBe(201)
    expect((await preview({ bundle_id: 'b1' })).imported).toMatchObject([{ bundle_key: 'orig', key: 'kx', name: '导入的' }])
    expect((await preview({ bundle_id: 'b1', keys: ['other'] })).imported).toEqual([])
  })
})

describe('mock step data, commit IDs and call inputs', () => {
  const server = setupServer()
  beforeEach(async () => {
    vi.resetModules()
    const fresh = await import('./handlers')
    server.resetHandlers(...fresh.buildHandlers())
  })
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const send = (group: number, path: string, body: object) =>
    fetch(`${location.origin}/api/groups/${String(group)}/${path}`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })

  it('gives every switch step that went on the branch it took, else included', () => {
    const steps: { kind?: string; status?: string; port?: string | null; branch?: string }[] = []
    const walk = (v: unknown) => {
      if (Array.isArray(v)) v.forEach(walk)
      else if (v && typeof v === 'object') {
        const o = v as Record<string, unknown>
        if (o.kind === 'switch' && 'node_id' in o) steps.push(o)
        Object.values(o).forEach(walk)
      }
    }
    walk([TRACES, RECORD_DETAILS, SWITCH_ELSE])
    expect(steps.length).toBeGreaterThan(0)
    for (const st of steps) expect(st.status === 'ok' ? st.branch : (st.branch ?? null)).toBe(st.status === 'ok' ? st.port : null)
  })

  it('numbers commits across groups, so a first commit never takes an ID another group has', async () => {
    const r = await send(EMPTY_GROUP_ID, 'blueprint-commits', { base: null, blueprints: {}, deleted: [], folders: { f1: '新的' }, message: '' })
    expect(r.status).toBe(201)
    const first = ((await r.json()) as { commit: { id: number } }).commit.id
    expect(first).toBe(HEAD_COMMIT_ID + 1)
    const again = await send(GROUP_ID, 'blueprint-commits', { base: HEAD_COMMIT_ID, blueprints: {}, deleted: [], folders: { f1: '反广告', f2: '欢迎' }, message: '' })
    expect(((await again.json()) as { commit: { id: number } }).commit.id).toBe(first + 1)
    const other = (await (await fetch(`${location.origin}/api/groups/13/blueprint-commits?limit=1`)).json()) as { items: { id: number }[] }
    expect(other.items[0].id).toBeLessThan(FIRST_COMMIT_ID)
  })

  it('reports a required plain input the call node does not fill, and one the callee no longer has', async () => {
    const { firstCommit: fc } = await import('./fixtures')
    const ad = fc().blueprints.find((b) => b.key === AD_SUB_KEY)
    if (!ad) throw new Error('no ad sub')
    const graph = structuredClone(ad.graph)
    const start = graph.nodes?.find((n) => n.kind === 'start') as { config: { inputs: { id: string; name: string; required: boolean }[] } } | undefined
    if (!start) throw new Error('no start')
    start.config.inputs = [...start.config.inputs.filter((p) => p.id !== 'i_thr'), { id: 'i_new', name: '新输入', type: 'text', required: true, help: '' } as never]
    const body = { base: HEAD_COMMIT_ID, blueprints: { [AD_SUB_KEY]: { name: ad.name, folder: ad.folder, graph } }, deleted: [], folders: { f1: '反垃圾', f2: '欢迎' }, message: '' }
    const check = (await (await send(GROUP_ID, 'blueprint-check', body)).json()) as { blueprints: Record<string, { errors: { location: string; code: string; param?: string }[] }> }
    expect(check.blueprints.main.errors).toEqual([
      { location: `nodes/${CALL_NODE_ID}/inputs/i_new`, code: 'input_required', param: '新输入' },
      { location: `nodes/${CALL_NODE_ID}/inputs/i_thr`, code: 'input_unknown' },
    ])
    const r = await send(GROUP_ID, 'blueprint-commits', body)
    expect([r.status, r.headers.get('X-Madoumaki-Reason')]).toEqual([422, 'graph_invalid'])
  })
})

describe('mock check and commit scope (ValidateSet)', () => {
  const server = setupServer()
  beforeEach(async () => {
    vi.resetModules()
    const fresh = await import('./handlers')
    server.resetHandlers(...fresh.buildHandlers())
  })
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  type Issues = Record<string, { errors?: { location: string; code: string }[] }>
  const send = (path: string, body: object) =>
    fetch(`${location.origin}/api/groups/${String(GROUP_ID)}/${path}`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })
  const FOLDERS = { f1: '反垃圾', f2: '欢迎' }
  const adWithRequired = async () => {
    const { firstCommit: fc } = await import('./fixtures')
    const ad = fc().blueprints.find((b) => b.key === AD_SUB_KEY)
    if (!ad) throw new Error('no ad sub')
    const graph = structuredClone(ad.graph)
    const start = graph.nodes?.find((n) => n.kind === 'start') as { config: { inputs: object[] } } | undefined
    start?.config.inputs.push({ id: 'i_new', name: '新输入', type: 'text', required: true, help: '' })
    return { [AD_SUB_KEY]: { name: ad.name, folder: ad.folder, graph } }
  }

  it('checks only the sent blueprints and the main one, leaving the unchanged broken sub out', async () => {
    const issues = ((await (await send('blueprint-check', { base: HEAD_COMMIT_ID, blueprints: await adWithRequired(), folders: FOLDERS })).json()) as { blueprints: Issues }).blueprints
    expect(Object.keys(issues).sort()).toEqual([AD_SUB_KEY, 'main'].sort())
    expect(issues.main.errors?.map((e) => e.code)).toEqual(['input_required'])
    const r = await send('blueprint-commits', { base: HEAD_COMMIT_ID, blueprints: await adWithRequired(), deleted: [], folders: FOLDERS, message: '' })
    expect([r.status, r.headers.get('X-Madoumaki-Reason')]).toEqual([422, 'graph_invalid'])
    const refused = ((await r.json()) as { issues: Issues }).issues
    expect(BROKEN_SUB_KEY in refused).toBe(false)
    expect(Object.values(refused).flatMap((i) => i.errors ?? [])).toHaveLength(1)
  })

  it('reports the broken sub once it is sent, and lets a commit through that sends it unchanged', async () => {
    const { firstCommit: fc } = await import('./fixtures')
    const broken = fc().blueprints.find((b) => b.key === BROKEN_SUB_KEY)
    if (!broken) throw new Error('no broken sub')
    const sent = { [BROKEN_SUB_KEY]: { name: broken.name, folder: broken.folder, graph: broken.graph } }
    const issues = ((await (await send('blueprint-check', { base: HEAD_COMMIT_ID, blueprints: sent, folders: FOLDERS })).json()) as { blueprints: Issues }).blueprints
    expect(issues[BROKEN_SUB_KEY].errors?.length).toBeGreaterThan(0)
    // 图和基础一样：后端提交前换回基础的版本，只查名字
    const r = await send('blueprint-commits', { base: HEAD_COMMIT_ID, blueprints: { [BROKEN_SUB_KEY]: { ...sent[BROKEN_SUB_KEY], name: '旧的举报处理2' } }, deleted: [], folders: FOLDERS, message: '' })
    expect(r.status).toBe(201)
  })
})

describe('mock import commits and the main blueprint folder', () => {
  const server = setupServer()
  beforeEach(async () => {
    vi.resetModules()
    const fresh = await import('./handlers')
    server.resetHandlers(...fresh.buildHandlers())
  })
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const base = `${location.origin}/api/groups/${String(GROUP_ID)}`
  const send = (path: string, body: object) => fetch(`${base}/${path}`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })
  const FOLDERS = { f1: '反垃圾', f2: '欢迎' }
  const ad = async () => {
    const { firstCommit: fc } = await import('./fixtures')
    const b = fc().blueprints.find((x) => x.key === AD_SUB_KEY)
    if (!b) throw new Error('no ad sub')
    const graph = structuredClone(b.graph)
    graph.nodes = (graph.nodes ?? []).map((n) => (n.id === 'c1' ? { ...n, name: '换了名字' } : n))
    return { name: b.name, folder: b.folder, graph }
  }
  const kindOfHead = async () => ((await (await fetch(`${base}/blueprint-commits?limit=1`)).json()) as { items: { kind: string }[] }).items[0].kind

  it('writes an import commit when any blueprint carries a bundle, replacing included', async () => {
    const r = await send('blueprint-commits', { base: HEAD_COMMIT_ID, blueprints: { [AD_SUB_KEY]: { ...(await ad()), bundle: { id: 'b9', key: 'kfile01' } } }, deleted: [], folders: FOLDERS, message: '' })
    expect(r.status).toBe(201)
    expect(await kindOfHead()).toBe('import')
  })

  it('writes a normal commit without a bundle', async () => {
    const r = await send('blueprint-commits', { base: HEAD_COMMIT_ID, blueprints: { [AD_SUB_KEY]: await ad() }, deleted: [], folders: FOLDERS, message: '' })
    expect(r.status).toBe(201)
    expect(await kindOfHead()).toBe('normal')
  })

  it('refuses the main blueprint in a folder, on the main blueprint’s folder', async () => {
    const { firstCommit: fc } = await import('./fixtures')
    const main = fc().blueprints.find((b) => b.is_main)
    if (!main) throw new Error('no main')
    const body = { base: HEAD_COMMIT_ID, blueprints: { main: { name: main.name, folder: 'f1', graph: main.graph } }, deleted: [], folders: FOLDERS, message: '' }
    const issues = ((await (await send('blueprint-check', body)).json()) as { blueprints: Record<string, { errors?: { location: string; code: string }[] }> }).blueprints
    expect(issues.main.errors).toContainEqual({ location: 'folder', code: 'not_applicable' })
    const r = await send('blueprint-commits', body)
    expect([r.status, r.headers.get('X-Madoumaki-Reason')]).toEqual([422, 'graph_invalid'])
  })
})

describe('mock merge conflict demo carries the bundles back', () => {
  const server = setupServer()
  beforeEach(async () => {
    vi.resetModules()
    const fresh = await import('./handlers')
    server.resetHandlers(...fresh.buildHandlers())
  })
  beforeAll(() => {
    server.listen()
  })
  afterAll(() => {
    server.close()
  })
  const base = `${location.origin}/api/groups/${String(GROUP_ID)}`
  const send = (path: string, body: object) => fetch(`${base}/${path}`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })
  const BUNDLE = { id: 'brp1', key: 'kfile01' }

  it('gives the replaced blueprint its bundle back, none to the other, and the next commit is an import', async () => {
    const { firstCommit: fc } = await import('./fixtures')
    const ad = fc().blueprints.find((b) => b.key === AD_SUB_KEY)
    const welcome = fc().blueprints.find((b) => b.key === UNCALLED_SUB_KEY)
    if (!ad || !welcome) throw new Error('fixtures')
    const graph = structuredClone(ad.graph)
    graph.nodes = (graph.nodes ?? []).map((n) => (n.id === 'c1' ? { ...n, name: '换过的' } : n))
    const r = await send('blueprint-commits', {
      base: HEAD_COMMIT_ID,
      blueprints: { [AD_SUB_KEY]: { name: ad.name, folder: ad.folder, graph, bundle: BUNDLE }, [UNCALLED_SUB_KEY]: { name: '新人欢迎词', folder: welcome.folder, graph: welcome.graph } },
      deleted: [],
      folders: { f1: '反垃圾', f2: '欢迎' },
      message: MERGE_DEMO_NAMES.conflict,
    })
    expect(r.status).toBe(409)
    const { workspace } = (await r.json()) as MergeConflictError
    expect(workspace.blueprints[AD_SUB_KEY].bundle).toEqual(BUNDLE)
    expect(workspace.blueprints[UNCALLED_SUB_KEY].bundle).toBeUndefined()
    const next = await send('blueprint-commits', { ...workspace, message: '处理完冲突' })
    expect(next.status).toBe(201)
    const history = (await (await fetch(`${base}/blueprint-commits?limit=1`)).json()) as { items: { kind: string }[] }
    expect(history.items[0].kind).toBe('import')
  })
})
