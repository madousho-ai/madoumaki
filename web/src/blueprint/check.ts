import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { checkBlueprintSet } from '../api/gen/sdk.gen'
import type { BlueprintCommitRef, BlueprintIssues, BlueprintProblem, Shape, WorkspaceBody } from '../api/gen/types.gen'
import { unwrap } from '../api/result'
import { locate, NO_ISSUES, type GraphIssues } from './issues'
import { useWorkspaceStore } from './workspace'

export const CHECK_DELAY = 800

export interface BlueprintCheckResult {
  errors: BlueprintProblem[]
  warnings: BlueprintProblem[]
  nodeEvents: Record<string, string>
  scope: Record<string, Shape>
  issues: GraphIssues
}

export interface CheckResult {
  blueprints: Record<string, BlueprintCheckResult>
  head: BlueprintCommitRef | null
}

export interface WorkspaceCheckOptions {
  readonly: () => boolean
}

const EMPTY: BlueprintCheckResult = { errors: [], warnings: [], nodeEvents: {}, scope: {}, issues: NO_ISSUES }

// 只挪了节点位置不必重新检查
export function checkKey(body: WorkspaceBody): string {
  const blueprints = Object.fromEntries(
    Object.entries(body.blueprints).map(([k, b]) => [k, { ...b, graph: { ...b.graph, nodes: (b.graph.nodes ?? []).map((n) => ({ ...n, pos: undefined })) } }]),
  )
  return JSON.stringify({ ...body, blueprints })
}

function normalize(r: BlueprintIssues): BlueprintCheckResult {
  const errors = r.errors ?? []
  const warnings = r.warnings ?? []
  return { errors, warnings, nodeEvents: r.node_events, scope: r.scope, issues: locate([...errors, ...warnings]) }
}

export function useWorkspaceCheck(opts: WorkspaceCheckOptions) {
  const ws = useWorkspaceStore()
  const result = shallowRef<CheckResult | null>(null)
  const failed = ref(false)
  const key = computed(() => (ws.status === 'ready' && ws.groupId !== null ? checkKey(ws.toBody()) : null))
  let seq = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let inflight = false
  let again = false
  let sent: string | null = null

  function cancel() {
    clearTimeout(timer)
    timer = undefined
  }

  // 同一时间只发一个：在途时只记 again，回来后按当时的工作区再发一次，中间的版本都跳过
  async function run(force = false) {
    if (inflight) {
      again = true
      return
    }
    const groupId = ws.groupId
    if (groupId === null || ws.status !== 'ready' || opts.readonly()) return
    const body = ws.toBody()
    const k = checkKey(body)
    if (!force && k === sent) return
    const n = ++seq
    inflight = true
    sent = k
    try {
      const r = unwrap(await checkBlueprintSet({ path: { group_id: groupId }, body }))
      if (n === seq) {
        const blueprints = Object.fromEntries(Object.entries(r.blueprints).map(([k, v]) => [k, normalize(v)]))
        result.value = { blueprints, head: r.head ?? null }
        ws.applyCheck(r.blueprints)
        failed.value = false
      }
    } catch {
      if (n === seq) failed.value = true
      sent = null
    } finally {
      inflight = false
    }
    if (again) {
      again = false
      void run()
    }
  }

  function schedule() {
    cancel()
    if (key.value === null || opts.readonly()) return
    timer = setTimeout(() => {
      timer = undefined
      void run()
    }, CHECK_DELAY)
  }

  watch([key, () => opts.readonly()], schedule, { immediate: true })

  onScopeDispose(() => {
    cancel()
    again = false
    seq++
  })

  function reset() {
    seq++
    again = false
    sent = null
    result.value = null
    failed.value = false
    ws.applyCheck({})
    schedule()
  }

  function retry() {
    cancel()
    void run(true)
  }

  return {
    result,
    of: (bp: string): BlueprintCheckResult => result.value?.blueprints[bp] ?? EMPTY,
    hasErrors: computed(() => Object.values(result.value?.blueprints ?? {}).some((b) => b.errors.length > 0)),
    head: computed(() => result.value?.head ?? null),
    failed,
    reset,
    retry,
  }
}
