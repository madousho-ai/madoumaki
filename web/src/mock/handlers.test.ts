import { setupServer } from 'msw/node'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { BYPASS_UNAVAILABLE_GROUP_ID, CALL_NODE_ID, GROUP_ID } from './fixtures'
import { buildHandlers, fakedOperations } from './handlers'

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
