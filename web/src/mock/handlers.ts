import { Faker, base, en } from '@faker-js/faker'
import { HttpResponse, http, type HttpHandler } from 'msw'
import { createMswHandlers, type MswHandlerFactories } from '../api/gen/msw.gen'
import * as fakes from '../api/gen/@faker-js/faker.gen'
import type {
  BlueprintCommitDetail,
  BlueprintIssues,
  BlueprintPlainInput,
  BlueprintProblem,
  CommittedBlueprint,
  GetMeResponses,
  Graph,
  Trace,
  PollLoginRequestResponses,
  WorkspaceBody,
} from '../api/gen/types.gen'
import { newMainGraph } from '../blueprint/workspace'
import * as fx from './fixtures'
import { graphScope } from './scope'
import { STATIC } from './static'

const SEED = 20261222
const ANON_KEY = 'madoumaki-mock-anonymous'

function hash(text: string): number {
  let h = SEED
  for (let i = 0; i < text.length; i++) h = (Math.imul(h, 31) + text.charCodeAt(i)) | 0
  return h >>> 0
}

type FakeFn = (options?: { faker?: Faker }) => unknown
const fakeTable = fakes as unknown as Record<string, FakeFn | undefined>

// 每个请求按 方法+路径+查询 重新播种，保证同一 URL 每次得到同样的假数据，截图可复现
function fakeHandler(key: keyof MswHandlerFactories, factory: MswHandlerFactories[keyof MswHandlerFactories]): HttpHandler {
  const prefix = `fake${key[0].toUpperCase()}${key.slice(1)}Response`
  const status = [200, 201].find((s) => fakeTable[`${prefix}${s}`])
  const make = status ? fakeTable[`${prefix}${status}`] : undefined
  return (factory as (r: unknown) => HttpHandler)(({ request }: { request: Request }) => {
    if (!make) return new HttpResponse(null, { status: 204 })
    const url = new URL(request.url)
    const faker = new Faker({ locale: [en, base] })
    faker.seed(hash(request.method + url.pathname + url.search))
    faker.setDefaultRefDate(new Date('2026-12-22T10:00:00Z'))
    return HttpResponse.json(make({ faker }) as object, { status })
  })
}

const anonymous = () => sessionStorage.getItem(ANON_KEY) === '1'

function problem(status: number, title: string, reason?: string) {
  return HttpResponse.json({ title, status }, { status, headers: reason ? { 'X-Madoumaki-Reason': reason } : undefined })
}

// 演示用的提交只活在这个页面里：每个群一串提交，没提交过的群（fx.EMPTY_GROUP_ID）从空的主蓝图开始
const commits = new Map<number, fx.MockCommit[]>()

function chain(groupId: number): fx.MockCommit[] {
  let c = commits.get(groupId)
  if (!c) {
    c = groupId === fx.EMPTY_GROUP_ID ? [] : [fx.firstCommit()]
    commits.set(groupId, c)
  }
  return c
}

const headOf = (groupId: number) => chain(groupId).at(-1) ?? null

const mainDisabled = new Set([fx.MAIN_DISABLED_GROUP_ID])

const bypasses = new Map<number, Set<string>>()
function bypassesOf(groupId: number): Set<string> {
  let b = bypasses.get(groupId)
  if (!b) {
    b = new Set(chain(groupId).length ? [fx.CALL_NODE_ID] : [])
    bypasses.set(groupId, b)
  }
  return b
}
const manages = (groupId: number) => fx.MY_GROUPS.some((g) => g.id === groupId && g.admin_type)

function detail(c: fx.MockCommit): BlueprintCommitDetail {
  return { commit: c.ref, blueprints: c.blueprints, folders: c.folders }
}

type Resolved = Map<string, { name: string; folder: string | null; graph: Graph; main: boolean }>

function resolve(groupId: number, body: WorkspaceBody): Resolved | null {
  const base = body.base === null ? null : (chain(groupId).find((c) => c.ref.id === body.base) ?? undefined)
  if (base === undefined) return null
  const out: Resolved = new Map()
  if (base) for (const b of base.blueprints) out.set(b.key, { name: b.name, folder: b.folder, graph: b.graph, main: b.is_main })
  else out.set('main', { name: fx.MAIN_KEY_NAME, folder: null, graph: newMainGraph(STATIC.blueprint_options), main: true })
  for (const [k, b] of Object.entries(body.blueprints)) out.set(k, { name: b.name, folder: b.folder, graph: b.graph, main: k === 'main' })
  for (const k of body.deleted ?? []) if (k !== 'main') out.delete(k)
  return out
}

const protocolOf = (ref: { kind: 'platform' | 'group'; id: number }) => fx.BLUEPRINT_OPTIONS.llm_upstreams[ref.kind]?.find((u) => u.id === ref.id)?.protocol
const portsOf = (kind: string) => STATIC.blueprint_options.node_kinds.find((k) => k.kind === kind)?.ports ?? []
const typeGroups = STATIC.blueprint_options.type_groups

// 只做演示需要的几条：沿执行线推事件种类，没接上的提示「不会执行」，必填的数据输入、引用的属性和蓝图类型。别的规则只在后端
type GraphNode = NonNullable<Graph['nodes']>[number]
type Entry = { id: string; event: string }

function entries(nodes: GraphNode[]): Entry[] {
  return nodes.flatMap((n): Entry[] => {
    if (n.kind === 'event_source') return [{ id: n.id ?? '', event: n.id ?? '' }]
    if (n.kind === 'start') return [{ id: n.id ?? '', event: (n.config as { event?: string } | undefined)?.event ?? '' }]
    return []
  })
}

// 后端的 maybe_nil 是按路径算的；这里只认一种：必填输入直接填 evt.sender，而上游没有勾着 not_admin 的快捷条件的「是」
function adminGuarded(nodes: GraphNode[], edges: NonNullable<Graph['edges']>): Set<string> {
  const gates = new Set(nodes.filter((n) => n.kind === 'quick_condition' && (n.config as Record<string, boolean> | undefined)?.not_admin).map((n) => n.id))
  const queue = edges.filter((e) => gates.has(e.from) && e.port === 'yes').map((e) => e.to)
  const out = new Set<string>()
  while (queue.length) {
    const at = queue.shift() ?? ''
    if (out.has(at)) continue
    out.add(at)
    for (const e of edges) if (e.from === at) queue.push(e.to)
  }
  return out
}

function switchProblems(id: string, cfg: { branches?: { id?: string; expr?: string }[] } | undefined): BlueprintProblem[] {
  const out: BlueprintProblem[] = []
  const branches = cfg?.branches ?? []
  const at = `nodes/${id}/config/branches`
  if (branches.length > STATIC.blueprint_options.limits.switch_branches) out.push({ location: at, code: 'too_many' })
  const seen = new Set<string>()
  branches.forEach((b, i) => {
    const bid = b.id ?? ''
    if (bid === 'else' || bid === 'in') out.push({ location: `${at}/${String(i)}/id`, code: 'reserved' })
    else if (seen.has(bid)) out.push({ location: `${at}/${String(i)}/id`, code: 'duplicate' })
    seen.add(bid)
    if (!b.expr?.trim()) out.push({ location: `${at}/${String(i)}/expr`, code: 'required' })
  })
  return out
}

function plainInputs(graph: Graph): BlueprintPlainInput[] {
  return fx.signature(graph).inputs ?? []
}

function checkGraph(graph: Graph, main: boolean, set: Resolved): BlueprintIssues {
  const nodes = graph.nodes ?? []
  const events: Record<string, string> = {}
  const declared = plainInputs(graph)
  const edges = graph.edges ?? []
  // 和后端一样：按事件顺序逐个入口走，先到的事件占住节点，下游跟着它
  const order: string[] = STATIC.blueprint_options.events.map((e) => e.event)
  const sources = entries(nodes)
  sources.sort((a, b) => order.indexOf(a.event) - order.indexOf(b.event))
  for (const src of sources) {
    const seen = new Set([src.id])
    const queue = [src.id]
    while (queue.length) {
      const from = queue.shift() ?? ''
      events[from] ??= src.event
      for (const e of edges) {
        if (e.from !== from || seen.has(e.to)) continue
        seen.add(e.to)
        queue.push(e.to)
      }
    }
  }
  const guarded = adminGuarded(nodes, edges)
  const errors: BlueprintProblem[] = []
  for (const e of edges) {
    const from = events[e.from] as string | undefined
    const to = events[e.to] as string | undefined
    if (from && to && from !== to) errors.push({ location: `edges/${e.from}/${e.port}`, code: 'event_mixed' })
  }
  const warnings: BlueprintProblem[] = []
  for (const n of nodes) {
    const id = n.id ?? ''
    const event = events[id] as string | undefined
    if (!event) {
      warnings.push({ location: `nodes/${id}`, code: 'unreachable' })
      continue
    }
    const vars = STATIC.blueprint_options.events.find((e) => e.event === event)?.vars ?? []
    if (n.kind === 'quick_condition') {
      const allowed = new Set((STATIC.blueprint_options.events.find((e) => e.event === event)?.quick_items ?? []).map((q) => q.key))
      for (const [k, on] of Object.entries((n.config ?? {}) as Record<string, boolean>)) if (on && !allowed.has(k)) errors.push({ location: `nodes/${id}/config/${k}`, code: 'not_applicable' })
      continue
    }
    if (n.kind === 'switch') {
      errors.push(...switchProblems(id, n.config))
      continue
    }
    if (n.kind === 'call_blueprint') {
      const callee = (n.config as { blueprint?: string } | undefined)?.blueprint ?? ''
      const target = set.get(callee)
      if (!target || target.main) errors.push({ location: `nodes/${id}/config/blueprint`, code: 'callee_missing' })
      else if (fx.signature(target.graph).event !== event) errors.push({ location: `nodes/${id}`, code: 'callee_event' })
      continue
    }
    for (const p of portsOf(n.kind).filter((x) => x.kind === 'data_in')) {
      const path = n.inputs?.[p.name]?.ref
      const at = `nodes/${id}/inputs/${p.name}`
      if (!path) {
        if (p.required) errors.push({ location: at, code: 'required' })
        continue
      }
      if (p.required && path === 'evt.sender' && !guarded.has(id)) warnings.push({ location: at, code: 'maybe_nil' })
      const [root, prop, ...more] = path.split('.')
      if (root === 'input' && main) {
        errors.push({ location: at, code: 'input_outside_sub', param: path })
        continue
      }
      const plain = root === 'input' && !more.length ? declared.find((x) => x.id === prop) : undefined
      const v = plain ? { type: plain.type } : root === 'evt' && !more.length ? (prop === undefined ? vars[0] : vars.find((x) => x.name === prop)) : undefined
      if (!v) errors.push({ location: at, code: 'ref_unknown', param: path })
      else if (p.type && p.type !== v.type && !(typeGroups[p.type] ?? []).includes(v.type)) errors.push({ location: at, code: 'ref_type', param: path })
    }
  }
  return { errors, warnings, node_events: events, scope: graphScope(graph, protocolOf) }
}

function calledKeys(set: Resolved): Set<string> {
  const main = [...set.values()].find((b) => b.main)
  return new Set((main?.graph.nodes ?? []).filter((n) => n.kind === 'call_blueprint').map((n) => (n.config as { blueprint?: string } | undefined)?.blueprint ?? ''))
}

// 后端只对这次改到的子蓝图报 uncalled；子蓝图数只拦新建的
function checkSet(set: Resolved, changed: readonly string[] = [], baseKeys: ReadonlySet<string> = new Set()): Record<string, BlueprintIssues> {
  const out = Object.fromEntries([...set].map(([k, b]) => [k, checkGraph(b.graph, b.main, set)]))
  const called = calledKeys(set)
  for (const k of changed) if (k in out && !set.get(k)?.main && !called.has(k)) out[k].warnings = [...(out[k].warnings ?? []), { location: 'graph', code: 'uncalled' }]
  const subs = [...set.values()].filter((b) => !b.main).length
  if (subs > fx.SUB_LIMIT) for (const k of changed) if (k in out && !baseKeys.has(k)) out[k].errors = [...(out[k].errors ?? []), { location: 'graph', code: 'limit' }]
  return out
}

// 已提交的「旧的举报处理」本身带着错误，用来演示检查结果；提交和试跑只拦这次改到的蓝图，否则这个群永远提交不了
function rejects(issues: Record<string, BlueprintIssues>, keys: readonly string[]): boolean {
  return keys.some((k) => issues[k]?.errors?.length)
}

function changedOf(body: WorkspaceBody): string[] {
  return [...Object.keys(body.blueprints), ...(body.deleted ?? [])]
}

function baseKeysOf(groupId: number, body: WorkspaceBody): Set<string> {
  return new Set(chain(groupId).find((c) => c.ref.id === body.base)?.blueprints.map((b) => b.key) ?? [])
}

// 删掉的子蓝图还被调用时，错误报在主蓝图的调用节点上，主蓝图也得算进拦截范围
function blocking(changed: string[]): string[] {
  return changed.length ? [...changed, 'main'] : []
}

function handlerParts() {
  const { pick } = createMswHandlers({ baseUrl: '' })
  const id = (params: Record<string, unknown>, name: string) => Number(params[name])

  const overrides: HttpHandler[] = [
    http.get(`${import.meta.env.BASE_URL}healthz`, () => HttpResponse.json({ status: 'ok' })),
    pick.getMe(() =>
      anonymous()
        ? HttpResponse.json({ title: 'Unauthorized', status: 401 }, { status: 401 })
        : HttpResponse.json<GetMeResponses[200]>(fx.ME),
    ),
    pick.createLoginRequest({ body: fx.LOGIN_REQUEST, status: 201 }),
    pick.pollLoginRequest(() => {
      sessionStorage.removeItem(ANON_KEY)
      return HttpResponse.json<PollLoginRequestResponses[200]>({ status: 'confirmed' })
    }),
    pick.logout(() => {
      sessionStorage.setItem(ANON_KEY, '1')
      return new HttpResponse(null, { status: 204 })
    }),
    pick.deleteAllSessions(() => {
      sessionStorage.setItem(ANON_KEY, '1')
      return new HttpResponse(null, { status: 204 })
    }),
    pick.getBotStatus({ body: fx.BOT_STATUS }),
    pick.listSessions({ body: { sessions: fx.SESSIONS } }),
    pick.listMyGroups({ body: { items: fx.MY_GROUPS } }),
    pick.getGroup(({ params }) => HttpResponse.json(fx.group(id(params, 'group_id')))),
    pick.getGroupRetention({ body: fx.RETENTION }),
    pick.listBlueprints(({ params }) => {
      const groupId = id(params, 'group_id')
      return HttpResponse.json(fx.blueprintList(headOf(groupId), mainDisabled.has(groupId), [...bypassesOf(groupId)]))
    }),
    pick.setBlueprintBypass(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      const node = params.node_id
      const main = headOf(groupId)?.blueprints.find((b) => b.is_main)
      if (!manages(groupId) || !main?.graph.nodes?.some((n) => n.id === node && n.kind === 'call_blueprint')) return problem(404, 'Not Found')
      if (groupId === fx.BYPASS_UNAVAILABLE_GROUP_ID) return problem(503, 'Service Unavailable', 'unavailable')
      const { bypass } = await request.json()
      if (bypass) bypassesOf(groupId).add(node)
      else bypassesOf(groupId).delete(node)
      return HttpResponse.json({ bypass })
    }),
    pick.setMainBlueprintDisabled(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      if (!manages(groupId)) return problem(404, 'Not Found')
      const { disabled } = await request.json()
      if (disabled) mainDisabled.add(groupId)
      else mainDisabled.delete(groupId)
      return HttpResponse.json({ disabled })
    }),
    pick.getBlueprintCommit(({ params }) => {
      const c = chain(id(params, 'group_id')).find((x) => x.ref.id === id(params, 'commit_id'))
      return c ? HttpResponse.json(detail(c)) : problem(404, 'Not Found')
    }),
    pick.getBlueprintOptions({ body: fx.BLUEPRINT_OPTIONS }),
    pick.listBlueprintTraces(({ params, request }) => {
      const event = new URL(request.url).searchParams.get('event')
      const groupId = id(params, 'group_id')
      const main = id(params, 'blueprint_id') === fx.BLUEPRINT_ID
      const items = main && groupId === fx.KV_BUSY_GROUP_ID ? (fx.KV_TRACES.items ?? []) : main && groupId === fx.GROUP_ID ? (fx.MACRO_TRACE_LIST.items ?? []) : []
      const shown = items.filter((t) => !event || t.event === event)
      return HttpResponse.json({ items: shown, total: shown.length })
    }),
    pick.getBlueprintTrace(({ params }) =>
      HttpResponse.json({ trace: (fx.MACRO_TRACES[params.trace_id] as Trace | undefined) ?? (params.trace_id === fx.KV_TRACE_ID ? fx.KV_TRACE : params.trace_id === fx.JOIN_TRACE_ID ? fx.JOIN_TRACE : fx.RECORD.trace) }),
    ),
    pick.runBlueprintDryRun(async ({ params, request }) => {
      const body = await request.json()
      const set = resolve(id(params, 'group_id'), body)
      if (!set) return problem(410, 'Gone', 'base_gone')
      const changed = changedOf(body)
      const issues = checkSet(set, changed, baseKeysOf(id(params, 'group_id'), body))
      if (rejects(issues, blocking(changed))) return HttpResponse.json({ title: 'Unprocessable Entity', status: 422, issues }, { status: 422, headers: { 'X-Madoumaki-Reason': 'graph_invalid' } })
      const base = body.base
      const join = body.sample.form?.event === 'join_request' || body.sample.record_id === fx.JOIN_RECORD_ID || body.sample.trace_id === fx.JOIN_TRACE_ID
      const trace = join ? fx.JOIN_DRY_RUN : fx.KV_DRY_RUN
      return HttpResponse.json({ trace: { ...trace, commit: base } })
    }),
    pick.checkBlueprintSet(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      const body = await request.json()
      const set = resolve(groupId, body)
      if (!set) return problem(410, 'Gone', 'base_gone')
      const head = headOf(groupId)
      return HttpResponse.json({ blueprints: checkSet(set, changedOf(body), baseKeysOf(groupId, body)), ...(head ? { head: head.ref } : {}) })
    }),
    pick.commitBlueprints(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      const body = await request.json()
      const head = headOf(groupId)
      const set = resolve(groupId, body)
      if (!set) return problem(410, 'Gone', 'base_gone')
      // 只演示快进：基础不是最新时不做三方合并，当作合不上。冲突清单的响应体 T117 才定，这里只给 ErrorModel
      if (body.base !== (head?.ref.id ?? null)) return problem(409, 'Conflict', 'conflict')
      const touched = changedOf(body)
      const issues = checkSet(set, touched, baseKeysOf(groupId, body))
      if (rejects(issues, blocking(touched))) {
        return HttpResponse.json({ title: 'Unprocessable Entity', status: 422, issues }, { status: 422, headers: { 'X-Madoumaki-Reason': 'graph_invalid' } })
      }
      const before = new Map((head?.blueprints ?? []).map((b) => [b.key, b]))
      const changed = [...set].filter(([k, b]) => {
        const old = before.get(k)
        return old?.name !== b.name || old.folder !== b.folder || JSON.stringify(old.graph) !== JSON.stringify(b.graph)
      })
      const gone = [...before.keys()].filter((k) => !set.has(k))
      const folders = Object.entries(body.folders).map(([key, name]) => ({ key, name }))
      const warningsOnly = Object.fromEntries(Object.entries(issues).map(([k, i]) => [k, { ...i, errors: [] }]))
      if (head && !changed.length && !gone.length && JSON.stringify(folders) === JSON.stringify(head.folders)) {
        return HttpResponse.json({ issues: warningsOnly, turned_off: {} })
      }
      const nextId = (head?.ref.id ?? fx.HEAD_COMMIT_ID - 1) + 1
      let fresh = Math.max(fx.BLUEPRINT_ID, ...(head?.blueprints ?? []).map((b) => b.id))
      const blueprints: CommittedBlueprint[] = [...set].map(([k, b]) => {
        const old = before.get(k)
        const same = old && !changed.some(([c]) => c === k)
        return { id: old?.id ?? (k === 'main' ? fx.BLUEPRINT_ID : ++fresh), key: k, is_main: b.main, name: b.name, folder: b.folder, graph: b.graph, version: same ? old.version : (old?.version ?? 0) + 1 }
      })
      const commit: fx.MockCommit = {
        ref: { id: nextId, changed: [...changed.map(([k]) => k), ...gone], committed_by: { telegram_id: fx.ME.telegram_id, display_name: fx.ME.display_name }, created_at: new Date().toISOString() },
        blueprints,
        folders,
      }
      chain(groupId).push(commit)
      const kept = new Set((set.get('main')?.graph.nodes ?? []).map((n) => n.id))
      bypassesOf(groupId).forEach((n, _, all) => {
        if (!kept.has(n)) all.delete(n)
      })
      return HttpResponse.json({ commit: commit.ref, issues: warningsOnly, turned_off: {} }, { status: 201 })
    }),
    pick.listExecutionRecords(({ request }) => {
      const q = new URL(request.url).searchParams
      const labels = q.getAll('label')
      const since = q.get('since')
      const until = q.get('until')
      const all = fx.RECORDS.filter(
        (r) =>
          (!q.get('event') || r.event === q.get('event')) &&
          (!labels.length || (r.labels ?? []).some((l) => labels.includes(l))) &&
          (!since || r.created_at >= since) &&
          (!until || r.created_at <= until),
      )
      const page = Number(q.get('page') ?? 1)
      const limit = Number(q.get('limit') ?? 50)
      return HttpResponse.json({ items: all.slice((page - 1) * limit, page * limit), total: all.length })
    }),
    pick.getExecutionRecord(({ params }) => {
      const rid = id(params, 'record_id')
      return HttpResponse.json(rid === fx.KV_RECORD_ID ? fx.KV_RECORD : rid === fx.JOIN_RECORD_ID ? fx.JOIN_RECORD : fx.RECORD)
    }),
    pick.findExecutionRecordByTrace({ body: { record_id: fx.RECORD_ID } }),
    pick.listActionLogs({ body: { items: fx.ACTION_LOGS, total: fx.ACTION_LOGS.length } }),
    pick.listActionFailures({ body: { items: [] } }),
    pick.listQuotaFailures({ body: { items: [] } }),
    pick.listFailedTraces(({ params }) =>
      HttpResponse.json({ items: id(params, 'group_id') === fx.KV_BUSY_GROUP_ID ? [{ blueprint_id: fx.BLUEPRINT_ID, count: 2 }] : [] }),
    ),
    pick.clearBlueprintTraces(() => new HttpResponse(null, { status: 204 })),
    pick.getGroupUsage(({ params }) => HttpResponse.json(fx.usage([id(params, 'group_id')]))),
    pick.getRootUsage({ body: fx.usage(fx.MY_GROUPS.map((g) => g.id)) }),
    pick.listGroupLlmUpstreams({ body: fx.GROUP_UPSTREAMS }),
    pick.listLlmUpstreams({ body: fx.PLATFORM_UPSTREAMS }),
    pick.getLlmUpstream({ body: fx.PLATFORM_UPSTREAM_DETAIL }),
    pick.listLlmUpstreamTemplates({ body: fx.TEMPLATES }),
    pick.getLlmUpstreamSettings({ body: fx.UPSTREAM_SETTINGS }),
    pick.listRecordExports({ body: fx.RECORD_EXPORTS }),
    pick.listAllGroups({ body: fx.ALL_GROUPS }),
    pick.listAllowlist({ body: fx.ALLOWLIST }),
    pick.listAdmissionRequests({ body: fx.ADMISSION_REQUESTS }),
    pick.getAccessMode({ body: fx.ACCESS_MODE }),
    pick.getBlueprintSettings({ body: fx.BLUEPRINT_SETTINGS }),
    pick.getGrantDefaults({ body: fx.GRANT_DEFAULTS }),
    pick.getGroupGrants({ body: fx.GROUP_GRANTS }),
    pick.getLookupBudgetDefaults({ body: fx.LOOKUP_BUDGET }),
    pick.getGroupLookupBudget({ body: fx.GROUP_LOOKUP_BUDGET }),
    pick.getGroupServiceBot({ body: fx.SERVICE_BOT }),
    pick.setGroupServiceBot(async ({ request }) => {
      const { kind, bot_id } = (await request.json())
      const c = fx.SERVICE_BOT.candidates?.find((x) => x.kind === kind && x.bot_id === bot_id)
      if (!c || kind === 'instance') return HttpResponse.json(fx.SERVICE_BOT)
      return HttpResponse.json({
        ...fx.SERVICE_BOT,
        current: { ...c, owner: { telegram_id: 42, display_name: '路人甲' }, status: 'present', is_admin: false, reads_all_messages: false, dm_link: `https://t.me/${c.username}` },
      })
    }),
    pick.clearGroupServiceBot({ body: fx.SERVICE_BOT_UNBOUND }),
    pick.setServiceBotDelegation(async ({ request }) => HttpResponse.json((await request.json()))),
    pick.getInstanceBotGrant({ body: fx.INSTANCE_BOT_GRANT }),
    pick.setInstanceBotGrant(async ({ request }) => {
      const { exception } = (await request.json())
      return HttpResponse.json({ exception, default: false, effective: exception ?? false })
    }),
    pick.previewAccessMode({ body: fx.ACCESS_MODE_PREVIEW }),
    pick.listMyBots({ body: fx.MY_BOTS }),
    pick.getMyBot(({ params }) => HttpResponse.json(fx.myBot(id(params, 'bot_id')))),
    pick.getMyBotImpact({ body: fx.MY_BOT_IMPACT }),
    pick.deleteMyBot(() => new HttpResponse(null, { status: 204 })),
    pick.setMyBotGrant(() => new HttpResponse(null, { status: 204 })),
    pick.unbindMyBot(() => new HttpResponse(null, { status: 204 })),
    pick.retryMyBot(() => problem(409, 'Conflict', 'not_occupied')),
    pick.listUserBots({ body: fx.USER_BOTS }),
    pick.getBotLeader({ body: fx.BOT_LEADER }),
    pick.setUserBotDisabled(async ({ request }) => HttpResponse.json((await request.json()))),
    pick.getBotRegistrant(({ params }) => HttpResponse.json(fx.botRegistrant(id(params, 'tg_id')))),
    pick.setBotRegistrant(async ({ params, request }) =>
      HttpResponse.json({ ...fx.botRegistrant(id(params, 'tg_id')), ...((await request.json())) }),
    ),
    pick.getBotSettings({ body: fx.BOT_SETTINGS }),
    pick.setBotSettings(async ({ request }) => HttpResponse.json((await request.json()))),
    pick.getRetentionSettings({ body: fx.RETENTION_SETTINGS }),
    pick.getRecordExportSettings({ body: fx.RECORD_EXPORT_SETTINGS }),
    pick.getProfileCache({ body: fx.PROFILE_CACHE }),
    pick.getGroupKv(({ params }) => HttpResponse.json(fx.kvStatus(id(params, 'group_id')))),
    pick.listGroupKvEntries(({ request }) => {
      const q = new URL(request.url).searchParams
      return HttpResponse.json(fx.kvEntries(q.get('prefix') ?? '', Number(q.get('page') ?? 1), Number(q.get('limit') ?? 50)))
    }),
    pick.getGroupKvEntry(({ request }) => {
      const e = fx.kvEntry(new URL(request.url).searchParams.get('name') ?? '')
      return e ? HttpResponse.json(e) : problem(404, 'Not Found')
    }),
    pick.listGroupKvMembers(({ request }) => {
      const q = new URL(request.url).searchParams
      const r = fx.kvMembers(q.get('name') ?? '', Number(q.get('page') ?? 1), Number(q.get('limit') ?? 50))
      if (r === null) return problem(404, 'Not Found')
      if (r === 'wrong_type') return problem(409, 'Conflict', 'kv_wrong_type')
      return HttpResponse.json(r)
    }),
    pick.editGroupKv(async ({ params, request }) => {
      const body = (await request.json())
      const status = fx.kvStatus(id(params, 'group_id'))
      const exists = fx.kvEntry(body.name) !== null
      if (body.op === 'set_string' && body.if_absent && exists) return problem(409, 'Conflict', 'group_kv_exists')
      if (status.full && !exists && ['set_string', 'add_member', 'set_field'].includes(body.op)) return problem(409, 'Conflict', 'group_kv_full')
      const result = body.op === 'set_string' ? { ok: true, full: false } : { value: body.op === 'delete' && !exists ? 0 : 1, full: false }
      return HttpResponse.json({ result, status })
    }),
    pick.clearGroupKv(({ params }) => {
      const status = fx.kvStatus(id(params, 'group_id'))
      return HttpResponse.json({ deleted_items: status.used, status: { ...status, used: 0, full: false } })
    }),
    pick.listGroupKvBusyFailures(({ params }) => HttpResponse.json({ items: fx.kvBusyFailures(id(params, 'group_id')) })),
    pick.getGroupKvSettings({ body: fx.KV_SETTINGS }),
    pick.setGroupKvSettings(async ({ request }) => HttpResponse.json((await request.json()))),
    pick.getGroupKvLimits(({ params }) => HttpResponse.json(fx.kvLimits(id(params, 'group_id')))),
    pick.setGroupKvLimits(async ({ params, request }) =>
      HttpResponse.json(fx.kvLimits(id(params, 'group_id'), (await request.json()))),
    ),
  ]

  const fallbacks = (Object.keys(pick) as (keyof MswHandlerFactories)[]).map((key) => ({ key, handler: fakeHandler(key, pick[key]) }))
  return { overrides, fallbacks }
}

export function buildHandlers(): HttpHandler[] {
  const { overrides, fallbacks } = handlerParts()
  return [...overrides, ...fallbacks.map((f) => f.handler)]
}

const route = (h: HttpHandler) => `${String(h.info.method)} ${String(h.info.path)}`

// 没有手写演示数据、只能返回生成假数据的接口
export function fakedOperations(): string[] {
  const { overrides, fallbacks } = handlerParts()
  const covered = new Set(overrides.map(route))
  return fallbacks.filter((f) => !covered.has(route(f.handler))).map((f) => f.key).sort()
}
