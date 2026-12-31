import { setupServer } from 'msw/node'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { BYPASS_UNAVAILABLE_GROUP_ID, CALL_NODE_ID, GROUP_ID, HEAD_COMMIT_ID, MAIN_GRAPH, QUICK_NODE_ID, SWITCH_NODE_ID } from './fixtures'
import { buildHandlers, fakedOperations } from './handlers'
import { STATIC } from './static'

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
        "createRecordExport",
        "deleteExecutionRecords",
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
        "previewAllBlueprintGc",
        "previewBlueprintGc",
        "previewRecordExport",
        "refreshGroupInfo",
        "rejectAdmissionRequest",
        "removeAllowlistEntry",
        "restoreAdmissionRequest",
        "runAllBlueprintGc",
        "runBlueprintGc",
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
