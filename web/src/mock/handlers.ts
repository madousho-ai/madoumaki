import { Faker, base, en } from '@faker-js/faker'
import { HttpResponse, http, type HttpHandler } from 'msw'
import { createMswHandlers, type MswHandlerFactories } from '../api/gen/msw.gen'
import * as fakes from '../api/gen/@faker-js/faker.gen'
import type {
  BlueprintCommitDetail,
  BlueprintIssues,
  BlueprintPlainInput,
  BlueprintProblem,
  BlueprintTraceSummary,
  CommittedBlueprint,
  DryRunInputBody,
  Frame,
  Input,
  Step,
  GetMeResponses,
  Graph,
  Trace,
  PollLoginRequestResponses,
  WorkspaceBody,
} from '../api/gen/types.gen'
import { newMainGraph } from '../blueprint/workspace'
import * as fx from './fixtures'
import * as hist from './history'
import * as tr from './traces'
import { mergeDemo, mergeDemoOf } from './merge'
import { exportBundle } from './export'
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
// 提交 ID 和后端一样全实例自增：群 12 的演示历史占到 HEAD_COMMIT_ID，别的群的那一个初始提交用 10 以下没被占的号
let lastCommitId = fx.HEAD_COMMIT_ID
const newCommitId = () => ++lastCommitId
let lastSeedId = 0

function chain(groupId: number): fx.MockCommit[] {
  let c = commits.get(groupId)
  if (!c) {
    if (groupId === fx.EMPTY_GROUP_ID) c = []
    else if (groupId === fx.GROUP_ID) c = hist.demoHistory()
    else {
      const seed = fx.firstCommit()
      c = [{ ...seed, ref: { ...seed.ref, id: ++lastSeedId }, parent: null }]
    }
    commits.set(groupId, c)
  }
  return c
}

const headOf = (groupId: number) => chain(groupId).at(-1) ?? null

// 清理删掉的提交从链上拿掉（提交 11 本来就不在链上）：读这个提交（取、差异、回到这里）和没见过的 ID 一样是 404；以它为基础的检查、提交、试跑是 410 base_gone（resolve 找不到基础）

function cleanable(groupId: number): fx.MockCommit[] {
  const c = chain(groupId)
  return c.filter((x) => x !== c.at(-1) && x.ref.id < hist.GC_BEFORE)
}

function gcCount(groupId: number) {
  const list = cleanable(groupId)
  return { commits: list.length, versions: list.reduce((n, x) => n + (x.ref.changed?.length ?? 0), 0) }
}

function gcRun(groupId: number) {
  const out = gcCount(groupId)
  const drop = new Set(cleanable(groupId))
  commits.set(groupId, chain(groupId).filter((x) => !drop.has(x)))
  return out
}

const owner = (groupId: number) => fx.MY_GROUPS.find((g) => g.id === groupId)?.admin_type === 'owner'

// 页面演示用的拒绝：工作区里有一张叫这些名字的蓝图、或提交说明里含这些词就触发；节点数超出限额是真算的
export const REFUSAL_NAMES = { rateLimited: '演示限流', baseGone: '演示基础已清理', tooMany: '演示蓝图太多' } as const

function refusal(body: WorkspaceBody & { message?: string }): Response | null {
  const names = Object.values(body.blueprints).map((b) => b.name)
  const has = (w: string) => names.includes(w) || (body.message ?? '').includes(w)
  if (has(REFUSAL_NAMES.rateLimited)) return HttpResponse.json({ title: 'Too Many Requests', status: 429 }, { status: 429, headers: { 'X-Madoumaki-Reason': 'rate_limited', 'Retry-After': '3' } })
  if (has(REFUSAL_NAMES.baseGone)) return problem(410, 'Gone', 'base_gone')
  const errors = has(REFUSAL_NAMES.tooMany) ? [{ location: 'body.blueprints', message: 'too_many', value: {} }] : []
  for (const [k, b] of Object.entries(body.blueprints)) {
    if ((b.graph.nodes ?? []).length > STATIC.blueprint_options.limits.nodes) errors.push({ location: `body.blueprints/${k}/graph/nodes`, message: 'too_many_nodes', value: {} })
  }
  if (errors.length) return HttpResponse.json({ title: 'Unprocessable Entity', status: 422, errors }, { status: 422, headers: { 'X-Madoumaki-Reason': 'invalid_input' } })
  return null
}

// 提交新建的子蓝图记下它来自哪个 bundle（已有的蓝图、主蓝图不记），导入预览靠它认出「以前导入过」
const bundleRefs = new Map<number, Map<string, { id: string; key: string }>>()
const bundleRefsOf = (groupId: number) => bundleRefs.get(groupId) ?? bundleRefs.set(groupId, new Map()).get(groupId) ?? new Map<string, { id: string; key: string }>()

function kvCollisions(keys: readonly string[], templates: readonly string[]): string[] {
  const names = fx.kvEntries('', 1, 100_000).items.map((e) => e.name)
  const hit = keys.filter((k) => names.includes(k))
  for (const t of templates) {
    const lead = t.split('{{')[0]
    if (lead && names.some((n) => n.startsWith(lead))) hit.push(t)
  }
  return [...new Set(hit)]
}

// 每个群只演示一次：Bob 的提交写进历史后，用户在它上面再提交就是普通的快进
const mergeDemoFired = new Set<number>()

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

// 和后端的 Resolve 一样：取自基础的子蓝图，文件夹不在请求的文件夹表里就放到不在文件夹里（删文件夹不用把里面的子蓝图都带上）；
// 请求带了的子蓝图不改，由检查报 folder_missing
function resolve(groupId: number, body: WorkspaceBody): Resolved | null {
  const base = body.base === null ? null : (chain(groupId).find((c) => c.ref.id === body.base) ?? undefined)
  if (base === undefined) return null
  const out: Resolved = new Map()
  if (base) for (const b of base.blueprints) out.set(b.key, { name: b.name, folder: b.folder !== null && b.folder in body.folders ? b.folder : null, graph: b.graph, main: b.is_main })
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
      else errors.push(...callInputProblems(id, fx.signature(target.graph).inputs ?? [], n.inputs ?? {}))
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
      const plain = root === 'input' && !more.length ? declared.find((x) => x.name === prop) : undefined
      const v = plain ? { type: plain.type } : root === 'evt' && !more.length ? (prop === undefined ? vars[0] : vars.find((x) => x.name === prop)) : undefined
      if (!v) errors.push({ location: at, code: 'ref_unknown', param: path })
      else if (p.type && p.type !== v.type && !(typeGroups[p.type] ?? []).includes(v.type)) errors.push({ location: at, code: 'ref_type', param: path })
    }
  }
  if (main) warnings.push(...unfiltered(nodes, graph.edges ?? []))
  return { errors, warnings, node_events: events, scope: graphScope(graph, protocolOf) }
}

// 照后端 bindCallInputs 的前两条：缺必填、多出来的；值本身对不对只在后端
function callInputProblems(id: string, declared: readonly { id: string; name: string; required: boolean }[], inputs: Record<string, unknown>): BlueprintProblem[] {
  const out: BlueprintProblem[] = []
  for (const p of declared) if (p.required && !(p.id in inputs)) out.push({ location: `nodes/${id}/inputs/${p.id}`, code: 'input_required', param: p.name })
  for (const k of Object.keys(inputs).sort()) if (!declared.some((p) => p.id === k)) out.push({ location: `nodes/${id}/inputs/${k}`, code: 'input_unknown' })
  return out
}

const FILTERS = new Set(['condition', 'quick_condition', 'switch'])

// 每条执行线只报路上第一个决策节点；调用节点不跟进子蓝图，接着走主蓝图里它后面的线
function unfiltered(nodes: GraphNode[], edges: NonNullable<Graph['edges']>): BlueprintProblem[] {
  const kind = new Map(nodes.map((n) => [n.id ?? '', n.kind]))
  const queue = nodes.filter((n) => n.kind === 'event_source').map((n) => n.id ?? '')
  const seen = new Set<string>()
  const out: BlueprintProblem[] = []
  while (queue.length) {
    const at = queue.shift() ?? ''
    if (seen.has(at)) continue
    seen.add(at)
    const k = kind.get(at)
    if (k === 'decision') {
      out.push({ location: `nodes/${at}`, code: 'decision_unfiltered' })
      continue
    }
    if (k && FILTERS.has(k)) continue
    for (const e of edges) if (e.from === at) queue.push(e.to)
  }
  return out
}

function calledKeys(set: Resolved): Set<string> {
  const main = [...set.values()].find((b) => b.main)
  return new Set((main?.graph.nodes ?? []).filter((n) => n.kind === 'call_blueprint').map((n) => (n.config as { blueprint?: string } | undefined)?.blueprint ?? ''))
}

const FOLDER_KEY = /^[A-Za-z0-9_-]{1,16}$/
const BLUEPRINT_KEY = FOLDER_KEY
const BAD_NAME_CHAR = /[\s\p{Cc}]/u

// 文件夹表不属于哪张蓝图，问题都报在主蓝图上；重名按键排序，靠后的报
function folderProblems(folders: Record<string, string>): BlueprintProblem[] {
  const out: BlueprintProblem[] = []
  if (Object.keys(folders).length > fx.FOLDER_LIMIT) out.push({ location: 'folders', code: 'too_many' })
  const seen = new Set<string>()
  for (const k of Object.keys(folders).sort()) {
    if (!FOLDER_KEY.test(k)) {
      out.push({ location: `folders/${k}`, code: 'invalid_chars' })
      continue
    }
    const name = folders[k]
    const at = `folders/${k}/name`
    const code = nameCode(name, STATIC.blueprint_options.limits.folder_name)
    if (code) out.push({ location: at, code })
    else if (seen.has(name)) out.push({ location: at, code: 'dup_name' })
    else seen.add(name)
  }
  return out
}

// 后端 ValidName：不能带任何空白，默认名、导入加的后缀都得守这条
function nameCode(name: string, max: number): string | null {
  if (!name) return 'required'
  if (BAD_NAME_CHAR.test(name)) return 'invalid_chars'
  if (Array.from(name).length > max) return 'too_long'
  return null
}

// 蓝图名每张都查，图没变也查（主蓝图也是）；重名从主蓝图开始按键排序，靠后的报
function nameProblems(set: Resolved): Map<string, BlueprintProblem[]> {
  const out = new Map<string, BlueprintProblem[]>()
  const add = (k: string, code: string) => out.set(k, [...(out.get(k) ?? []), { location: 'name', code }])
  const seen = new Set<string>()
  for (const k of [...set.keys()].sort((a, b) => (a === 'main' ? -1 : b === 'main' ? 1 : a < b ? -1 : a > b ? 1 : 0))) {
    const name = set.get(k)?.name ?? ''
    const code = nameCode(name, STATIC.blueprint_options.limits.name)
    if (code) add(k, code)
    if (seen.has(name)) add(k, 'dup_name')
    seen.add(name)
  }
  return out
}

// 后端只对这次改到的子蓝图报 uncalled；子蓝图数只拦新建的
// graphKeys 照后端 ValidateSet 的范围：只查这些蓝图和主蓝图的图；别的子蓝图只出签名，只查名字，没问题就不出现在结果里。
// 不给 graphKeys 就全查（试跑按它自己的范围拦）
function checkSet(set: Resolved, folders: Record<string, string>, changed: readonly string[] = [], baseKeys: ReadonlySet<string> = new Set(), graphKeys?: readonly string[]): Record<string, BlueprintIssues> {
  const full = (k: string) => !graphKeys || k === 'main' || graphKeys.includes(k)
  const out: Record<string, BlueprintIssues> = Object.fromEntries([...set].filter(([k]) => full(k)).map(([k, b]) => [k, checkGraph(b.graph, b.main, set)]))
  const meta = (k: string): BlueprintIssues => (out[k] ??= { errors: [], warnings: [], node_events: {}, scope: {} })
  // 没发来的蓝图，后端解析时已经把它们从不存在的文件夹里挪出来了
  for (const [k, b] of set) if (full(k) && !b.main && b.folder !== null && !(b.folder in folders)) out[k].errors = [...(out[k].errors ?? []), { location: 'folder', code: 'folder_missing' }]
  for (const [k, ps] of nameProblems(set)) meta(k).errors = [...(meta(k).errors ?? []), ...ps]
  if ('main' in out) out.main.errors = [...(out.main.errors ?? []), ...folderProblems(folders)]
  if (set.get('main')?.folder) meta('main').errors = [...(meta('main').errors ?? []), { location: 'folder', code: 'not_applicable' }]
  const called = calledKeys(set)
  for (const k of changed) if (k in out && !set.get(k)?.main && !called.has(k)) out[k].warnings = [...(out[k].warnings ?? []), { location: 'graph', code: 'uncalled' }]
  const subs = [...set.values()].filter((b) => !b.main).length
  if (subs > fx.SUB_LIMIT) for (const k of changed) if (k in out && !baseKeys.has(k)) out[k].errors = [...(out[k].errors ?? []), { location: 'graph', code: 'limit' }]
  return out
}

// 试跑用：已提交的「旧的举报处理」本身带着错误，试跑只拦这次改到的蓝图，否则这个群永远试跑不了。
// 名字和文件夹的问题不看这次改了哪张：图没变的蓝图后端也查
function rejects(issues: Record<string, BlueprintIssues>, keys: readonly string[]): boolean {
  const folderIssue = (p: BlueprintProblem) => p.location === 'name' || p.location === 'folder' || p.location === 'folders' || p.location.startsWith('folders/')
  return keys.some((k) => issues[k]?.errors?.length) || Object.values(issues).some((i) => i.errors?.some(folderIssue))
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

// 子蓝图试跑的拒绝和后端同序：target → 检查 → 普通输入 → 样例的事件种类。普通输入只认 evt 的一层属性
type DryRunSample = DryRunInputBody['sample']
const REPLY_PROPS = new Set(['reply_message', 'reply_sender'])
const REF_TYPES = new Set(['message', 'participant'])

function sampleEvent(sample: DryRunSample): string {
  if (sample.form) return sample.form.event
  if (sample.record_id !== undefined) return tr.recordDetail(sample.record_id)?.event ?? 'message'
  if (sample.trace_id !== undefined) return sample.trace_id === fx.JOIN_TRACE_ID ? 'join_request' : 'message'
  return 'message'
}

// 演示的执行记录、临时执行日志都没有被回复的消息；手填的样例看有没有填「回复了一条消息」
const sampleHasReply = (sample: DryRunSample) => Boolean(sample.form?.reply)

type FieldError = { location: string; message: string; value?: unknown }

function invalidInput(errors: FieldError[]) {
  return HttpResponse.json({ title: 'Unprocessable Entity', status: 422, errors }, { status: 422, headers: { 'X-Madoumaki-Reason': 'invalid_input' } })
}

function bindErrors(sig: ReturnType<typeof fx.signature>, inputs: Record<string, Input>): FieldError[] {
  const vars = STATIC.blueprint_options.events.find((e) => e.event === sig.event)?.vars ?? []
  const declared = sig.inputs ?? []
  const out: FieldError[] = []
  for (const id of Object.keys(inputs)) if (!declared.some((p) => p.id === id)) out.push({ location: `body.inputs/${id}`, message: 'input_unknown' })
  for (const p of declared) {
    const v = inputs[p.id] as Input | undefined
    const at = `body.inputs/${p.id}`
    if (v?.ref === undefined && v?.const === undefined) {
      if (p.required) out.push({ location: at, message: 'input_required' })
      continue
    }
    if (REF_TYPES.has(p.type) !== (v.ref !== undefined)) {
      out.push({ location: at, message: 'not_applicable' })
      continue
    }
    if (v.ref === undefined) continue
    const [root, prop, ...more] = v.ref.split('.')
    if (root !== 'evt' || more.length || vars.find((x) => x.name === prop)?.type !== p.type) out.push({ location: at, message: 'ref_unknown' })
  }
  return out
}

function evtGot(prop: string, reply: boolean) {
  return REPLY_PROPS.has(prop) && !reply ? { snapshot: prop, nil: true } : { snapshot: prop }
}

// 只沿第一条出线走（「失败」除外）；节点各自的结果（决策、动作）不算，只列步骤和数据输入
function walkSub(graph: Graph, frameInputs: NonNullable<Frame['inputs']>, reply: boolean): Step[] {
  const nodes = new Map((graph.nodes ?? []).map((n) => [n.id ?? '', n]))
  const edges = graph.edges ?? []
  const out: Step[] = []
  const seen = new Set<string>()
  let at: GraphNode | undefined = (graph.nodes ?? []).find((n) => n.kind === 'start')
  const startedAt = new Date().toISOString()
  while (at && !seen.has(at.id ?? '')) {
    const id: string = at.id ?? ''
    seen.add(id)
    const edge: NonNullable<Graph['edges']>[number] | undefined = edges.find((e) => e.from === id && e.port !== 'failed')
    const inputs: NonNullable<Step['inputs']> = {}
    for (const [name, v] of Object.entries(at.inputs ?? {})) {
      if (v.ref?.startsWith('input.')) inputs[name] = { ref: v.ref, got: frameInputs[v.ref.slice(6)] ?? {} }
      else if (v.ref?.startsWith('evt.')) inputs[name] = { ref: v.ref, got: evtGot(v.ref.slice(4), reply) }
      else if (v.ref) inputs[name] = { ref: v.ref, got: { snapshot: 'message' } }
      else inputs[name] = { const: v.const, got: { value: v.const } }
    }
    const port = at.kind === 'stop' ? null : (edge?.port ?? portsOf(at.kind).find((p) => p.kind === 'exec_out')?.name ?? null)
    const st: Step = { node_id: id, kind: at.kind, name: at.name ?? '', started_at: startedAt, duration_ms: 0, status: 'ok', port, ...(Object.keys(inputs).length ? { inputs } : {}) }
    if (at.kind === 'record_sink') st.record = { downgraded: false, image_storage: 'metadata', labels: [], would_record: true, ...(inputs.subject?.got.nil ? { subject_missing: true } : {}) }
    out.push(st)
    at = edge ? nodes.get(edge.to) : undefined
  }
  return out
}

function dryRunSub(groupId: number, body: DryRunInputBody, key: string, graph: Graph, name: string): Response {
  const sig = fx.signature(graph)
  const inputs = body.inputs ?? {}
  const errors = bindErrors(sig, inputs)
  if (errors.length) return invalidInput(errors)
  if (sampleEvent(body.sample) !== sig.event) return problem(422, 'Unprocessable Entity', 'sample_invalid')
  const reply = sampleHasReply(body.sample)
  const baseBp = chain(groupId).find((c) => c.ref.id === body.base)?.blueprints.find((b) => b.key === key)
  const blueprint = { id: baseBp?.id ?? 0, key, name, version: key in body.blueprints || !baseBp ? 0 : baseBp.version }
  const frameInputs: NonNullable<Frame['inputs']> = {}
  const base = sig.event === 'join_request' ? fx.JOIN_DRY_RUN : fx.KV_DRY_RUN
  const run = { ...base, error: undefined, commit: body.base, event: sig.event, labels: [], recorded: [], profiles: [] }
  for (const p of sig.inputs ?? []) {
    const v = inputs[p.id] as Input | undefined
    if (v?.ref !== undefined) {
      const got = evtGot(v.ref.slice(4), reply)
      if (got.nil && p.required) return HttpResponse.json({ trace: { ...run, outcome: 'failed', main: { blueprint, steps: [] }, error: { category: 'nil_input', reason: p.id } } })
      frameInputs[p.name] = got
    } else if (v?.const !== undefined) frameInputs[p.name] = { value: v.const }
    else frameInputs[p.name] = p.default === undefined ? { nil: true } : { value: p.default }
  }
  const steps = walkSub(graph, frameInputs, reply)
  const recorded = steps.filter((st) => st.kind === 'record_sink').map((st) => ({ blueprint: key, node: st.node_id }))
  return HttpResponse.json({ trace: { ...run, outcome: 'ok', recorded, main: { blueprint, inputs: frameInputs, steps } } })
}

// 执行日志清空只清那一张蓝图的
const clearedTraces = new Map<number, Set<number>>()

function tracesOf(groupId: number, blueprintId: number): BlueprintTraceSummary[] {
  if (clearedTraces.get(groupId)?.has(blueprintId)) return []
  if (groupId === fx.KV_BUSY_GROUP_ID) return blueprintId === fx.BLUEPRINT_ID ? (fx.KV_TRACES.items ?? []) : []
  if (groupId !== fx.GROUP_ID) return []
  if (blueprintId === fx.BLUEPRINT_ID) return [...Object.entries(tr.MAIN_TRACES).map(([k, t]) => tr.traceSummary(k, t)), ...(fx.MACRO_TRACE_LIST.items ?? [])]
  if (blueprintId === fx.AD_BLUEPRINT_ID) return Object.entries(tr.SUB_TRACES).map(([k, t]) => tr.traceSummary(k, t))
  return []
}

const BLUEPRINT_FILTER = ['through_blueprint', 'recorded_in_blueprint']

// 删除、导出的筛选不认按蓝图筛选：后端的请求体校验当作多出来的属性
function filterRefused(body: { filter?: object } | null): Response | null {
  const bad = BLUEPRINT_FILTER.filter((k) => body?.filter && k in body.filter)
  if (!bad.length) return null
  return HttpResponse.json({ title: 'Unprocessable Entity', status: 422, errors: bad.map((k) => ({ location: `body.filter.${k}`, message: 'unexpected property', value: (body?.filter as Record<string, unknown>)[k] })) }, { status: 422 })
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
    pick.reportBlueprintPresence(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      if (!manages(groupId)) return problem(404, 'Not Found')
      const body = await request.json()
      // tab、open 的格式和 dirty 的条数是请求体模式里的约束（没有原因头）；dirty 的每个键是处理器查的
      const schema: FieldError[] = []
      if (!/^[A-Za-z0-9_-]{1,32}$/.test(body.tab)) schema.push({ location: 'body.tab', message: 'expected string to match pattern ^[A-Za-z0-9_-]{1,32}$', value: body.tab })
      if (body.open !== null && !BLUEPRINT_KEY.test(body.open)) schema.push({ location: 'body.open', message: 'expected string to match pattern ^[A-Za-z0-9_-]{1,16}$', value: body.open })
      if ((body.dirty ?? []).length > 1001) schema.push({ location: 'body.dirty', message: 'expected array length <= 1001' })
      if (schema.length) return HttpResponse.json({ title: 'Unprocessable Entity', status: 422, errors: schema }, { status: 422 })
      if ((body.dirty ?? []).some((k) => !BLUEPRINT_KEY.test(k))) return invalidInput([{ location: 'body.dirty', message: 'invalid_chars' }])
      const head = headOf(groupId)
      const editors = groupId === fx.GROUP_ID ? fx.presenceEditors(Date.now()).filter((e) => e.tab !== body.tab) : []
      return HttpResponse.json({ editors, ...(head ? { head: head.ref } : {}) })
    }),
    pick.exportBlueprints(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      if (!fx.MY_GROUPS.some((g) => g.id === groupId)) return problem(404, 'Not Found')
      const body = await request.json()
      const c = chain(groupId).find((x) => x.ref.id === body.commit)
      if (!c) return problem(404, 'Not Found')
      const r = exportBundle(c, body, {
        protocolOf,
        nodeEvents: (g) => checkGraph(g, true, new Map()).node_events ?? {},
        newId: () => crypto.randomUUID().replaceAll('-', ''),
      })
      if ('bundle' in r) return HttpResponse.json(r.bundle)
      return HttpResponse.json({ title: 'Unprocessable Entity', status: r.status, errors: r.errors }, { status: r.status, headers: r.reason ? { 'X-Madoumaki-Reason': r.reason } : undefined })
    }),
    pick.previewBlueprintImport(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      if (!manages(groupId)) return problem(404, 'Not Found')
      const body = await request.json()
      if (body.bundle_id.length > 64) return HttpResponse.json({ title: 'Unprocessable Entity', status: 422, errors: [{ location: 'body.bundle_id', message: 'expected length <= 64' }] }, { status: 422 })
      const keys = body.keys ?? []
      const refs = bundleRefsOf(groupId)
      const imported = (headOf(groupId)?.blueprints ?? [])
        .flatMap((b) => {
          const r = refs.get(b.key)
          return r?.id === body.bundle_id && (!keys.length || keys.includes(r.key)) ? [{ bundle_key: r.key, id: b.id, key: b.key, name: b.name }] : []
        })
        .sort((a, b) => (a.bundle_key < b.bundle_key ? -1 : a.bundle_key > b.bundle_key ? 1 : 0))
      const kv_collisions = groupId === fx.KV_HIDDEN_GROUP_ID ? [] : kvCollisions(body.kv_keys ?? [], body.kv_templates ?? [])
      return HttpResponse.json({ kv_collisions, imported })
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
      const groupId = id(params, 'group_id')
      const commitId = id(params, 'commit_id')
      if (commitId === tr.GRAPH_UNAVAILABLE_COMMIT_ID) return problem(503, 'Service Unavailable')
      const c = chain(groupId).find((x) => x.ref.id === commitId)
      return c ? HttpResponse.json(detail(c)) : problem(404, 'Not Found')
    }),
    pick.listBlueprintCommits(({ params, request }) => {
      const q = new URL(request.url).searchParams
      const limit = Number(q.get('limit') ?? 20)
      const cursor = q.get('cursor')
      const all = [...chain(id(params, 'group_id'))].reverse().filter((c) => cursor === null || c.ref.id < Number(cursor))
      const page = all.slice(0, limit)
      return HttpResponse.json({ items: page.map(hist.entryOf), next_cursor: all.length > limit ? String(page.at(-1)?.ref.id) : null })
    }),
    pick.diffBlueprintCommit(({ params }) => {
      const list = chain(id(params, 'group_id'))
      const c = list.find((x) => x.ref.id === id(params, 'commit_id'))
      return c ? HttpResponse.json(hist.diffOf(list, c)) : problem(404, 'Not Found')
    }),
    pick.restoreBlueprintCommit(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      const list = chain(groupId)
      const old = list.find((x) => x.ref.id === id(params, 'commit_id'))
      const head = headOf(groupId)
      if (!old || !head || !manages(groupId)) return problem(404, 'Not Found')
      const { seen_head } = await request.json()
      if (seen_head !== head.ref.id) return problem(409, 'Conflict', 'head_moved')
      const strip = (c: fx.MockCommit) => JSON.stringify({ b: c.blueprints.map((b) => [b.key, b.name, b.folder, b.graph]), f: c.folders })
      if (strip(old) === strip(head)) return HttpResponse.json({ issues: {}, turned_off: {} })
      if (old.ref.id === hist.RESTORE_INVALID_COMMIT_ID) {
        const main = old.blueprints.find((b) => b.is_main)
        const issues = { main: { errors: [{ location: 'nodes/k1/config/llm_upstream', code: 'llm_upstream_not_found' }], warnings: [], node_events: {}, scope: {} } }
        const workspace: WorkspaceBody = {
          base: head.ref.id,
          blueprints: main ? { main: { name: main.name, folder: main.folder, graph: main.graph } } : {},
          deleted: head.blueprints.filter((b) => !old.blueprints.some((o) => o.key === b.key)).map((b) => b.key),
          folders: Object.fromEntries(old.folders.map((f) => [f.key, f.name])),
        }
        return HttpResponse.json({ title: 'Unprocessable Entity', status: 422, issues, workspace }, { status: 422, headers: { 'X-Madoumaki-Reason': 'graph_invalid' } })
      }
      const before = new Map(head.blueprints.map((b) => [b.key, b]))
      const blueprints = old.blueprints.map((b) => {
        const h = before.get(b.key)
        if (h && JSON.stringify(h.graph) === JSON.stringify(b.graph)) return { ...b, version: h.version }
        return { ...b, version: (h?.version ?? 0) + 1 }
      })
      const moved = (b: CommittedBlueprint) => {
        const h = before.get(b.key)
        return h ? h.version !== b.version || h.name !== b.name || h.folder !== b.folder : true
      }
      const changed = [...blueprints.filter(moved).map((b) => b.key), ...[...before.keys()].filter((k) => !old.blueprints.some((b) => b.key === k))]
      const ref = { id: newCommitId(), changed, committed_by: fx.ME_REF, created_at: new Date().toISOString() }
      list.push({ ref, blueprints, folders: old.folders, parent: head.ref.id, kind: 'restore', message: '', restored_from: old.ref.id })
      return HttpResponse.json({ commit: ref, issues: {}, turned_off: {} }, { status: 201 })
    }),
    pick.previewBlueprintGc(({ params }) => (owner(id(params, 'group_id')) ? HttpResponse.json(gcCount(id(params, 'group_id'))) : problem(403, 'Forbidden'))),
    pick.runBlueprintGc(({ params }) => (owner(id(params, 'group_id')) ? HttpResponse.json(gcRun(id(params, 'group_id'))) : problem(403, 'Forbidden'))),
    pick.previewAllBlueprintGc(() => {
      const per = fx.MY_GROUPS.map((g) => gcCount(g.id))
      return HttpResponse.json({ groups: per.filter((x) => x.commits > 0).length, commits: per.reduce((n, x) => n + x.commits, 0), versions: per.reduce((n, x) => n + x.versions, 0) })
    }),
    pick.runAllBlueprintGc(() =>
      HttpResponse.json({ results: fx.MY_GROUPS.map((g) => ({ group_id: g.id, title: g.title, ...gcRun(g.id), error: null as unknown as 'internal' })) }),
    ),
    pick.getBlueprintOptions({ body: fx.BLUEPRINT_OPTIONS }),
    pick.listBlueprintTraces(({ params, request }) => {
      const event = new URL(request.url).searchParams.get('event')
      const shown = tracesOf(id(params, 'group_id'), id(params, 'blueprint_id')).filter((t) => !event || t.event === event)
      return HttpResponse.json({ items: shown, total: shown.length })
    }),
    pick.getBlueprintTrace(({ params }) => {
      const known: Record<string, Trace | undefined> = { ...fx.MACRO_TRACES, ...tr.MAIN_TRACES, ...tr.SUB_TRACES, [fx.KV_TRACE_ID]: fx.KV_TRACE, [fx.JOIN_TRACE_ID]: fx.JOIN_TRACE }
      return HttpResponse.json({ trace: known[params.trace_id] ?? tr.TRACES.returned })
    }),
    pick.runBlueprintDryRun(async ({ params, request }) => {
      const body = await request.json()
      const set = resolve(id(params, 'group_id'), body)
      if (!set) return problem(410, 'Gone', 'base_gone')
      const groupId = id(params, 'group_id')
      const target = (body.target as string | undefined) ?? 'main'
      const bp = set.get(target)
      if (!bp) return invalidInput([{ location: 'body.target', message: 'unknown_value', value: target }])
      const changed = changedOf(body)
      const issues = checkSet(set, body.folders, changed, baseKeysOf(groupId, body))
      if (rejects(issues, bp.main ? blocking(changed) : [target])) return HttpResponse.json({ title: 'Unprocessable Entity', status: 422, issues }, { status: 422, headers: { 'X-Madoumaki-Reason': 'graph_invalid' } })
      if (!bp.main) return dryRunSub(groupId, body, target, bp.graph, bp.name)
      if (Object.keys(body.inputs ?? {}).length) return invalidInput([{ location: 'body.inputs', message: 'not_applicable' }])
      const base = body.base
      const join = body.sample.form?.event === 'join_request' || body.sample.record_id === fx.JOIN_RECORD_ID || body.sample.trace_id === fx.JOIN_TRACE_ID
      const trace = join ? fx.JOIN_DRY_RUN : bypassesOf(groupId).has(fx.CALL_NODE_ID) ? fx.KV_DRY_RUN : fx.kvDryRun(tr.CALL_RETURNED)
      return HttpResponse.json({ trace: { ...trace, commit: base } })
    }),
    pick.checkBlueprintSet(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      const body = await request.json()
      const refused = refusal(body)
      if (refused) return refused
      const set = resolve(groupId, body)
      if (!set) return problem(410, 'Gone', 'base_gone')
      const head = headOf(groupId)
      return HttpResponse.json({ blueprints: checkSet(set, body.folders, changedOf(body), baseKeysOf(groupId, body), Object.keys(body.blueprints)), ...(head ? { head: head.ref } : {}) })
    }),
    pick.commitBlueprints(async ({ params, request }) => {
      const groupId = id(params, 'group_id')
      const body = await request.json()
      const refused = refusal(body)
      if (refused) return refused
      const head = headOf(groupId)
      const set = resolve(groupId, body)
      if (!set) return problem(410, 'Gone', 'base_gone')
      const demo = head?.ref.id === body.base && !mergeDemoFired.has(groupId) ? mergeDemoOf(body) : null
      const merged = demo === null || head === null ? null : mergeDemo(demo, head, body, newCommitId)
      if (merged) {
        mergeDemoFired.add(groupId)
        chain(groupId).push(merged.commit)
        return HttpResponse.json(merged.body, { status: 409, headers: { 'X-Madoumaki-Reason': 'conflict' } })
      }
      // 不做三方合并：基础不是最新时（演示之外）当作合不上，只给 ErrorModel；前端的 mergeConflictOf 认不出，按一般的冲突提示
      if (body.base !== (head?.ref.id ?? null)) return problem(409, 'Conflict', 'conflict')
      const touched = changedOf(body)
      // 提交前后端先把图没变的蓝图换回基础的版本（reuseVersions），它们也就只查名字
      const baseBps = new Map((chain(groupId).find((c) => c.ref.id === body.base)?.blueprints ?? []).map((b) => [b.key, b]))
      const graphKeys = Object.entries(body.blueprints).filter(([k, b]) => JSON.stringify(baseBps.get(k)?.graph) !== JSON.stringify(b.graph)).map(([k]) => k)
      const issues = checkSet(set, body.folders, touched, baseKeysOf(groupId, body), graphKeys)
      if (Object.values(issues).some((i) => i.errors?.length)) {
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
      const nextId = newCommitId()
      let fresh = Math.max(fx.BLUEPRINT_ID, ...(head?.blueprints ?? []).map((b) => b.id))
      // 名字、文件夹不进版本：只改了它们的蓝图算进 changed，版本照旧
      const blueprints: CommittedBlueprint[] = [...set].map(([k, b]) => {
        const old = before.get(k)
        const same = old && JSON.stringify(old.graph) === JSON.stringify(b.graph)
        return { id: old?.id ?? (k === 'main' ? fx.BLUEPRINT_ID : ++fresh), key: k, is_main: b.main, name: b.name, folder: b.folder, graph: b.graph, version: same ? old.version : (old?.version ?? 0) + 1 }
      })
      const commit: fx.MockCommit = {
        ref: { id: nextId, changed: [...changed.map(([k]) => k), ...gone], committed_by: fx.ME_REF, created_at: new Date().toISOString() },
        blueprints,
        folders,
        parent: head?.ref.id ?? null,
        // 后端：请求里任何一张带 bundle 就算导入，不管它是新建还是替换
        kind: Object.values(body.blueprints).some((b) => b.bundle) ? 'import' : 'normal',
        message: body.message ?? '',
        restored_from: null,
      }
      chain(groupId).push(commit)
      for (const [k, b] of Object.entries(body.blueprints)) if (b.bundle && k !== 'main' && !before.has(k)) bundleRefsOf(groupId).set(k, b.bundle)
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
      const through = Number(q.get('through_blueprint') ?? 0)
      const recordedIn = Number(q.get('recorded_in_blueprint') ?? 0)
      const all = tr.RECORDS.filter(
        (r) =>
          (!through || tr.recordBlueprints(r.id).through.has(through)) &&
          (!recordedIn || tr.recordBlueprints(r.id).recorded.has(recordedIn)) &&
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
      const r = tr.recordDetail(id(params, 'record_id'))
      return r ? HttpResponse.json(r) : problem(404, 'Not Found')
    }),
    pick.findExecutionRecordByTrace(({ params }) => {
      const task = params.trace_id.split('-')[0]
      const r = tr.RECORD_DETAILS.find((x) => x.trace.task === task)
      return r ? HttpResponse.json({ record_id: r.id }) : problem(404, 'Not Found')
    }),
    pick.deleteExecutionRecords(async ({ request }) => {
      const body = await request.json()
      const refused = filterRefused(body)
      if (refused) return refused
      return HttpResponse.json({ deleted: body.ids?.length ?? 0, remaining: 0 })
    }),
    pick.previewRecordExport(async ({ request }) => {
      const refused = filterRefused(await request.json())
      return refused ?? HttpResponse.json({ matched: tr.RECORDS.length, will_export: tr.RECORDS.length })
    }),
    pick.createRecordExport(async ({ request }) => {
      const refused = filterRefused(await request.json())
      return refused ?? HttpResponse.json({ ...(fx.RECORD_EXPORTS.items ?? [])[0], id: 5, status: 'queued', progress: 0, ahead: 0 }, { status: 201 })
    }),
    pick.listActionLogs({ body: { items: fx.ACTION_LOGS, total: fx.ACTION_LOGS.length } }),
    pick.listActionFailures({ body: { items: [] } }),
    pick.listQuotaFailures({ body: { items: [] } }),
    pick.listFailedTraces(({ params }) => {
      const groupId = id(params, 'group_id')
      if (groupId === fx.KV_BUSY_GROUP_ID) return HttpResponse.json({ items: [{ blueprint_id: fx.BLUEPRINT_ID, count: 2 }] })
      const items = [fx.BLUEPRINT_ID, fx.AD_BLUEPRINT_ID]
        .map((b) => ({ blueprint_id: b, count: tracesOf(groupId, b).filter((t) => t.kept_for === 'failed').length }))
        .filter((x) => x.count > 0)
      return HttpResponse.json({ items })
    }),
    pick.clearBlueprintTraces(({ params }) => {
      const groupId = id(params, 'group_id')
      clearedTraces.set(groupId, (clearedTraces.get(groupId) ?? new Set()).add(id(params, 'blueprint_id')))
      return new HttpResponse(null, { status: 204 })
    }),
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
