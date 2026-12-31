import { setupServer } from 'msw/node'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { AD_BLUEPRINT_ID, AD_SUB_KEY, BLUEPRINT_ID, blueprintList, firstCommit, BYPASS_UNAVAILABLE_GROUP_ID, CALL_NODE_ID, GROUP_ID, HEAD_COMMIT_ID, JOIN_RECORD_ID, MAIN_GRAPH, QUICK_NODE_ID, SWITCH_NODE_ID } from './fixtures'
import { buildHandlers, fakedOperations, REFUSAL_NAMES } from './handlers'
import { FIRST_COMMIT_ID, GC_BEFORE, GONE_COMMIT_ID, RESTORE_INVALID_COMMIT_ID, RESTORED_FROM_ID } from './history'
import { STATIC } from './static'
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
    expect(await check((n) => n)).toEqual({ errors: [], warnings: [] })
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
    expect(warnings).toEqual([{ location: 'nodes/a6/inputs/participant', code: 'maybe_nil' }])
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
    expect(all.find((e) => e.kind === 'merge')?.mine).toBeTruthy()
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
  type Dry = { trace: { workspace: boolean; outcome: string; error?: { category: string }; main: { blueprint: { key: string; version: number }; steps: { kind: string; call?: { end: string } }[] } } }
  const filled = { i_msg: { ref: 'evt.message' }, i_who: { ref: 'evt.sender' } }

  it('dry-runs a sub blueprint alone from its start node, and the main one with the bypass as it is', async () => {
    const sub = await json<Dry>(await dry({ target: AD_SUB_KEY, inputs: filled }))
    expect([sub.trace.workspace, sub.trace.outcome, sub.trace.main.blueprint.key, sub.trace.main.blueprint.version, sub.trace.main.steps[0].kind]).toEqual([true, 'ok', AD_SUB_KEY, 3, 'start'])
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
    expect([nil.status, t.outcome, t.error?.category]).toEqual([200, 'failed', 'nil_input'])
  })
})
