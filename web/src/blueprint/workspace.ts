import { defineStore } from 'pinia'
import { markRaw } from 'vue'
import { getBlueprintCommit, getBlueprintOptions, listBlueprints } from '../api/gen/sdk.gen'
import type {
  BlueprintCommitDetail,
  BlueprintCommitRef,
  BlueprintIssues,
  BlueprintEvent,
  BlueprintList,
  BlueprintOptions,
  EventSourceNode,
  StartNode,
  Graph,
  MergeConflictError,
  MergeConflictItem,
  MergeHead,
  MergeRenamed,
  Shape,
  WorkspaceBody,
} from '../api/gen/types.gen'
import { HttpError, unwrap } from '../api/result'
import { saveJson } from './download'
import { GraphHistory } from './history'
import idLists from '../api/gen/id-lists.gen.json'

export const MAIN_KEY = 'main'
const STORAGE_VERSION = 1

export interface BundleSource {
  id: string
  key: string
}

export interface WorkspaceBlueprint {
  name: string
  folder: string | null
  graph: Graph
  description?: string
  bundle?: BundleSource
}

export type WorkspaceConflict = MergeConflictItem & { resolved: boolean }

// 合到一半：409 conflict 交回来的新 head 和合并自动改过的名字；提交成功或全部丢弃时清掉
export interface WorkspaceMerge {
  head: MergeHead
  renamed: MergeRenamed[]
}

interface StoredHead {
  v: number
  base: number | null
  folders: Record<string, string> | null
  deleted: string[]
  conflicts: WorkspaceConflict[]
  merge?: WorkspaceMerge
}

// 409 conflict 带着合并结果才算合到一半；head_moved、没有响应体的 409 和其它状态都走原来的失败处理
export function mergeConflictOf(status: number, reason: string | null, body: unknown): MergeConflictError | null {
  if (status !== 409 || reason !== 'conflict' || !body || typeof body !== 'object') return null
  const b = body as Partial<MergeConflictError>
  if (!b.head || typeof b.head !== 'object' || !b.workspace || typeof b.workspace !== 'object') return null
  return body as MergeConflictError
}

function readMerge(v: unknown): WorkspaceMerge | null {
  if (!v || typeof v !== 'object') return null
  const m = v as Partial<WorkspaceMerge>
  if (!m.head || typeof m.head !== 'object') return null
  return { head: m.head, renamed: Array.isArray(m.renamed) ? m.renamed : [] }
}

const ID_LISTS: Record<string, Record<string, string> | undefined> = idLists

function field(v: unknown, seg: string): unknown {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>)[seg] : undefined
}

function itemKey(x: unknown, key: string): unknown {
  return x && typeof x === 'object' ? (x as Record<string, unknown>)[key] : undefined
}

// 冲突那条路径现在的值：节点里按点分的字段（按项合并的列表按键找那一项）、连线的目标、蓝图字段、文件夹名。不在了读作 null。
// 顺序冲突给的是键的顺序，读成现在列表的键
export function conflictValue(c: MergeConflictItem, view: Record<string, WorkspaceBlueprint>, folders: Record<string, string>): unknown {
  if (c.folder) return folders[c.folder] ?? null
  const b = c.blueprint ? (view[c.blueprint] as WorkspaceBlueprint | undefined) : undefined
  if (!b) return null
  if (!c.node) return (c.path ? c.path.split('.').reduce<unknown>(field, b) : null) ?? null
  const node = (b.graph.nodes ?? []).find((n) => n.id === c.node)
  if (!node) return null
  if (c.port) return (b.graph.edges ?? []).find((e) => e.from === c.node && e.port === c.port)?.to ?? null
  if (!c.path) return node
  const segs = c.path.split('.')
  const key = segs[0] === 'config' && segs.length >= 2 ? ID_LISTS[node.kind]?.[segs[1]] : undefined
  let v: unknown = node
  for (const [i, seg] of segs.entries()) {
    if (key && i === 2) v = Array.isArray(v) ? (v.find((x) => itemKey(x, key) === seg) as unknown) : undefined
    else v = field(v, seg)
  }
  if (key && segs.length === 2 && c.kind === 'order') return Array.isArray(v) ? v.map((x) => itemKey(x, key) ?? null) : null
  return v ?? null
}

export type WorkspaceStatus = 'idle' | 'loading' | 'ready' | 'error' | 'base_gone'

export function storageKey(userId: number, groupId: number, blueprint?: string): string {
  const head = `rg.ws.${String(userId)}.${String(groupId)}`
  return blueprint === undefined ? head : `${head}.${blueprint}`
}

// 从没提交过的群，后端不给主蓝图的图；照 Go 的 NewMainGraph 按 blueprint-options 的事件补消息源，节点 ID 就是事件种类
export function newMainGraph(options: { events: readonly BlueprintEvent[] | null; schema_version: number }): Graph {
  const nodes: EventSourceNode[] = (options.events ?? []).map((ev, i) => ({
    id: ev.event,
    kind: 'event_source',
    pos: [0, 160 * i],
    config: { enrich: Object.fromEntries((ev.config_fields ?? []).map((f) => [f, false])) },
  }))
  return { schema: options.schema_version, nodes, edges: [] }
}

function enrichOff(options: { events: readonly BlueprintEvent[] | null }, event: string): Record<string, boolean> {
  const ev = (options.events ?? []).find((e) => e.event === event)
  return Object.fromEntries((ev?.config_fields ?? []).map((f) => [f, false]))
}

// 开始节点的引用名必须为空，后端否则报 ref_invalid
export function newSubGraph(options: { events: readonly BlueprintEvent[] | null; schema_version: number }): Graph {
  const start: StartNode = { id: 'start', kind: 'start', ref: '', pos: [0, 0], config: { event: 'message', inputs: [], enrich: enrichOff(options, 'message') } }
  return { schema: options.schema_version, nodes: [start], edges: [] }
}

const KEY_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789'

export function newBlueprintKey(taken: Iterable<string>, random: () => number = Math.random): string {
  const used = new Set(taken)
  for (;;) {
    let k = 'k'
    for (let i = 0; i < 7; i++) k += KEY_CHARS[Math.floor(random() * KEY_CHARS.length) % KEY_CHARS.length]
    if (!used.has(k)) return k
  }
}

// 文件夹键和蓝图键一样在浏览器里随机生成：后端只要求 ^[A-Za-z0-9_-]{1,16}$
export function newFolderKey(taken: Iterable<string>, random: () => number = Math.random): string {
  const used = new Set(taken)
  for (;;) {
    let k = 'f'
    for (let i = 0; i < 7; i++) k += KEY_CHARS[Math.floor(random() * KEY_CHARS.length) % KEY_CHARS.length]
    if (!used.has(k)) return k
  }
}

type StartInputs = NonNullable<NonNullable<StartNode['config']>['inputs']>

export function startInputs(graph: Graph | undefined): StartInputs | null {
  const start = (graph?.nodes ?? []).find((n): n is StartNode => n.kind === 'start')
  return start ? (start.config?.inputs ?? []) : null
}

function clone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T
}

function canonical(v: unknown): string {
  if (Array.isArray(v)) return `[${v.map(canonical).join(',')}]`
  if (v && typeof v === 'object') {
    const o = v as Record<string, unknown>
    return `{${Object.keys(o)
      .filter((k) => o[k] !== undefined)
      .sort()
      .map((k) => `${JSON.stringify(k)}:${canonical(o[k])}`)
      .join(',')}}`
  }
  return JSON.stringify(v ?? null)
}

function same(a: unknown, b: unknown): boolean {
  return canonical(a) === canonical(b)
}

function readJSON(key: string): unknown {
  try {
    const raw = localStorage.getItem(key)
    return raw === null ? null : (JSON.parse(raw) as unknown)
  } catch {
    return null
  }
}

function readStoredHead(key: string): StoredHead | null {
  const v = readJSON(key) as Partial<StoredHead> | null
  if (!v || typeof v !== 'object' || v.v !== STORAGE_VERSION) return null
  const merge = readMerge(v.merge)
  return {
    v: STORAGE_VERSION,
    base: typeof v.base === 'number' ? v.base : null,
    folders: v.folders && typeof v.folders === 'object' ? v.folders : null,
    deleted: Array.isArray(v.deleted) ? v.deleted.filter((k): k is string => typeof k === 'string') : [],
    conflicts: Array.isArray(v.conflicts) ? (v.conflicts) : [],
    ...(merge ? { merge } : {}),
  }
}

function storedKeys(prefix: string): string[] {
  const out: string[] = []
  for (let i = 0; i < localStorage.length; i++) {
    const k = localStorage.key(i)
    // 前缀带上「.」：群 2 的 rg.ws.1.2 不能吃掉群 23 的 rg.ws.1.23
    if (k?.startsWith(`${prefix}.`)) out.push(k.slice(prefix.length + 1))
  }
  return out
}

function fromCommit(detail: BlueprintCommitDetail) {
  const blueprints: Record<string, WorkspaceBlueprint> = {}
  for (const b of detail.blueprints ?? []) blueprints[b.key] = { name: b.name, folder: b.folder, graph: clone(b.graph) }
  const folders = Object.fromEntries((detail.folders ?? []).map((f) => [f.key, f.name]))
  return { blueprints, folders }
}

export interface WorkspaceState {
  groupId: number | null
  userId: number | null
  status: WorkspaceStatus
  // 载入时服务器的 head；base 可能比它旧（浏览器里存着的改动是从旧提交开始的）
  head: BlueprintCommitRef | null
  list: BlueprintList | null
  options: BlueprintOptions | null
  base: number | null
  committed: Record<string, WorkspaceBlueprint>
  committedFolders: Record<string, string>
  blueprints: Record<string, WorkspaceBlueprint>
  deleted: string[]
  folders: Record<string, string>
  conflicts: WorkspaceConflict[]
  merge: WorkspaceMerge | null
  checks: Record<string, BlueprintIssues>
  persistFailed: boolean
  overwritten: string[]
  histories: Map<string, GraphHistory>
}

export const useWorkspaceStore = defineStore('blueprint-workspace', {
  state: (): WorkspaceState => ({
    groupId: null,
    userId: null,
    status: 'idle',
    head: null,
    list: null,
    options: null,
    base: null,
    committed: {},
    committedFolders: {},
    blueprints: {},
    deleted: [],
    folders: {},
    conflicts: [],
    merge: null,
    checks: {},
    persistFailed: false,
    overwritten: [],
    histories: markRaw(new Map<string, GraphHistory>()),
  }),
  getters: {
    view(s): Record<string, WorkspaceBlueprint> {
      const out: Record<string, WorkspaceBlueprint> = {}
      for (const [k, b] of Object.entries(s.committed)) if (!s.deleted.includes(k)) out[k] = b
      for (const [k, b] of Object.entries(s.blueprints)) out[k] = b
      return out
    },
    foldersChanged(s): boolean {
      return !same(s.folders, s.committedFolders)
    },
    changedKeys(s): string[] {
      return [...new Set([...Object.keys(s.blueprints), ...s.deleted])]
    },
    dirty(): boolean {
      return this.changedKeys.length > 0 || this.foldersChanged || this.conflicts.length > 0 || this.merge !== null
    },
    // 「改过」= 和合并时放进去的我的值不同；改回去又算没处理
    pendingConflicts(): WorkspaceConflict[] {
      return this.conflicts.filter((c) => !c.resolved && same(conflictValue(c, this.view, this.folders), c.mine))
    },
    // 不在合并状态时不拦：结构错误由服务器回 422
    canCommit(): boolean {
      if (this.merge === null) return true
      return this.pendingConflicts.length === 0 && !Object.values(this.checks).some((c) => (c.errors ?? []).length > 0)
    },
    nodeEvents(s): (key: string) => Record<string, string> {
      return (key) => s.checks[key]?.node_events ?? {}
    },
    scope(s): (key: string) => Record<string, Shape> {
      return (key) => s.checks[key]?.scope ?? {}
    },
  },
  actions: {
    async load(groupId: number, userId: number): Promise<void> {
      this.$reset()
      this.groupId = groupId
      this.userId = userId
      this.status = 'loading'
      try {
        const [l, o] = await Promise.all([listBlueprints({ path: { group_id: groupId } }), getBlueprintOptions({ path: { group_id: groupId } })])
        const list = unwrap(l)
        const options = unwrap(o)
        this.options = options
        const prefix = storageKey(userId, groupId)
        const stored = readStoredHead(prefix)
        const base = stored ? stored.base : (list.head?.id ?? null)
        this.list = list
        this.head = list.head ?? null
        this.base = base
        let gone = false
        if (base !== null) {
          try {
            const c = fromCommit(unwrap(await getBlueprintCommit({ path: { group_id: groupId, commit_id: base } })))
            this.committed = c.blueprints
            this.committedFolders = c.folders
          } catch (e) {
            if (!(e instanceof HttpError && (e.status === 404 || e.status === 410))) throw e
            gone = true
          }
        } else {
          const main = (list.blueprints ?? []).find((b) => b.is_main)
          this.committed = { [MAIN_KEY]: { name: main?.name ?? '', folder: null, graph: newMainGraph(options) } }
          this.committedFolders = {}
        }
        this.folders = clone(stored?.folders ?? this.committedFolders)
        this.deleted = stored?.deleted ?? []
        this.conflicts = stored?.conflicts ?? []
        this.merge = stored?.merge ?? null
        for (const k of storedKeys(prefix)) {
          const b = readJSON(storageKey(userId, groupId, k)) as WorkspaceBlueprint | null
          if (b && typeof b === 'object' && typeof b.name === 'string' && typeof b.graph === 'object') this.blueprints[k] = b
        }
        this.status = gone ? 'base_gone' : 'ready'
      } catch (e) {
        this.status = 'error'
        throw e
      }
    },

    blueprint(key: string): WorkspaceBlueprint | undefined {
      return this.view[key]
    },

    // 改回和基础提交一样时就不算改动，「未提交」才准
    setBlueprint(key: string, patch: Partial<WorkspaceBlueprint>) {
      if (this.status === 'base_gone') return
      const cur = this.view[key] as WorkspaceBlueprint | undefined
      if (!cur && !patch.graph && !this.options) throw new Error('blueprint options not loaded')
      const next = { ...(cur ?? { name: '', folder: null, graph: { schema: this.options?.schema_version ?? 0, nodes: [], edges: [] } }), ...clone(patch) }
      const base = this.committed[key] as WorkspaceBlueprint | undefined
      // bundle 不是内容：改回到和提交一样（比如冲突里照着别人的改回去）就不再是改动，bundle 跟着扔掉
      const { bundle: _bundle, ...content } = next
      if (base && same(content, base)) {
        // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
        delete this.blueprints[key]
      } else this.blueprints[key] = next
      this.deleted = this.deleted.filter((k) => k !== key)
      if (key !== MAIN_KEY && patch.graph) this.dropCallerInputs(key, patch.graph)
      this.persist()
    },

    // 子蓝图删掉的普通输入，清掉主蓝图上调用它的节点里已填的值。在副本上改：节点对象可能和 committed 共用
    dropCallerInputs(key: string, graph: Graph) {
      const declared = startInputs(graph)
      const main = this.view[MAIN_KEY] as WorkspaceBlueprint | undefined
      if (!declared || !main) return
      const ids = new Set(declared.map((i) => i.id))
      const next = clone(main.graph)
      let changed = false
      for (const n of next.nodes ?? []) {
        if (n.kind !== 'call_blueprint' || n.config?.blueprint !== key || !n.inputs) continue
        for (const id of Object.keys(n.inputs)) {
          if (ids.has(id)) continue
          // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
          delete n.inputs[id]
          changed = true
        }
      }
      if (changed) this.setBlueprint(MAIN_KEY, { graph: next })
    },

    createSub(name: string, folder: string | null = null): string {
      if (this.status === 'base_gone') throw new Error('base commit is gone')
      if (!this.options) throw new Error('blueprint options not loaded')
      const key = newBlueprintKey([...Object.keys(this.committed), ...Object.keys(this.blueprints), ...this.deleted, MAIN_KEY])
      this.blueprints[key] = { name, folder, graph: newSubGraph(this.options) }
      this.persist()
      return key
    },

    remove(key: string) {
      if (this.status === 'base_gone') return
      if (key === MAIN_KEY) return
      // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
      delete this.blueprints[key]
      if (key in this.committed && !this.deleted.includes(key)) this.deleted = [...this.deleted, key]
      this.persist()
    },

    setGraph(key: string, graph: Graph) {
      this.setBlueprint(key, { graph })
    },

    setFolders(folders: Record<string, string>) {
      if (this.status === 'base_gone') return
      this.folders = clone(folders)
      this.persist()
    },

    createFolder(name: string): string {
      if (this.status === 'base_gone') throw new Error('base commit is gone')
      const key = newFolderKey([...Object.keys(this.folders), ...Object.keys(this.committedFolders)])
      this.folders = { ...this.folders, [key]: name }
      this.persist()
      return key
    },

    // 删文件夹只删文件夹：里面的子蓝图（没提交过的也算）都留着，移到不放文件夹
    removeFolder(key: string) {
      if (this.status === 'base_gone' || !(key in this.folders)) return
      for (const [k, b] of Object.entries(this.view)) if (k !== MAIN_KEY && b.folder === key) this.setBlueprint(k, { folder: null })
      const next = { ...this.folders }
      // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
      delete next[key]
      this.folders = next
      this.persist()
    },

    discard(key?: string) {
      if (this.status === 'base_gone') return
      if (key === undefined) {
        this.blueprints = {}
        this.deleted = []
        this.folders = clone(this.committedFolders)
        this.conflicts = []
        this.merge = null
      } else {
        // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
        delete this.blueprints[key]
        this.deleted = this.deleted.filter((k) => k !== key)
      }
      this.persist()
    },

    // 提交成功（或 200 没有改动）后：base 换成 head，丢掉改动。不传就重新取服务器的 head。
    // 给了提交也要重取列表：新建的子蓝图提交后才有 ID，临时执行日志、调试模式都按 ID 找
    async adoptCommit(commit?: BlueprintCommitRef | null): Promise<void> {
      if (this.groupId === null) return
      const groupId = this.groupId
      let id = commit?.id ?? null
      const listing = listBlueprints({ path: { group_id: groupId } })
      if (id === null) {
        const list = unwrap(await listing)
        this.list = list
        id = list.head?.id ?? null
      }
      if (id === null) return
      const [detail, l] = await Promise.all([getBlueprintCommit({ path: { group_id: groupId, commit_id: id } }), listing])
      const c = fromCommit(unwrap(detail))
      this.list = unwrap(l)
      this.base = id
      this.head = commit ?? this.list?.head ?? null
      this.committed = c.blueprints
      this.committedFolders = c.folders
      this.blueprints = {}
      this.deleted = []
      this.folders = clone(c.folders)
      this.conflicts = []
      this.merge = null
      this.checks = {}
      this.histories = markRaw(new Map())
      this.status = 'ready'
      this.persist()
    },

    // 409 conflict：基础换成服务器最新，载入合到一半的工作区。再来一轮时整体替换，上一轮的「已处理」作废。
    // 取不到新 head 时什么都不改、把错误抛给调用方：收下一半会让工作区和基础对不上
    async adoptMerge(body: MergeConflictError): Promise<void> {
      if (this.groupId === null) return
      const groupId = this.groupId
      const detail = unwrap(await getBlueprintCommit({ path: { group_id: groupId, commit_id: body.head.id } }))
      if (this.groupId !== groupId) return
      const c = fromCommit(detail)
      this.base = body.head.id
      this.head = detail.commit
      this.committed = c.blueprints
      this.committedFolders = c.folders
      // 服务器会把请求里带的 bundle 原样带回；旧服务器只给 head 没有的蓝图带。没带回的从合并前的工作区（就是发出去的请求）补，
      // 否则替换遇冲突后再提交就成了 normal。简介只在建蓝图那次提交里用，只给 head 没有的补
      const before = this.blueprints
      this.blueprints = clone(body.workspace.blueprints)
      for (const [k, b] of Object.entries(this.blueprints)) {
        const old = before[k] as WorkspaceBlueprint | undefined
        if (!old) continue
        if (b.bundle === undefined && old.bundle) b.bundle = clone(old.bundle)
        if (!(k in c.blueprints) && b.description === undefined && old.description !== undefined) b.description = old.description
      }
      this.deleted = [...(body.workspace.deleted ?? [])]
      this.folders = clone(body.workspace.folders)
      this.conflicts = (body.conflicts ?? []).map((x) => ({ ...clone(x), resolved: false }))
      this.merge = { head: clone(body.head), renamed: clone(body.renamed ?? []) }
      this.checks = clone(body.issues)
      this.histories = markRaw(new Map())
      this.status = 'ready'
      this.persist()
    },

    resolveConflict(id: string) {
      const c = this.conflicts.find((x) => x.id === id)
      if (!c || c.resolved) return
      c.resolved = true
      this.persist()
    },

    markBaseGone() {
      this.status = 'base_gone'
    },

    clearOverwritten() {
      this.overwritten = []
    },

    // 回到旧提交被 422 拒绝时，服务器把旧状态当作工作区交回来让用户改；只在没有未提交改动时用（页面先拦住）
    async loadWorkspace(body: WorkspaceBody): Promise<void> {
      if (body.base !== this.base) await this.adoptCommit()
      if (body.base !== this.base) throw new Error('workspace base is not the head')
      this.blueprints = clone(body.blueprints)
      this.deleted = [...(body.deleted ?? [])]
      this.folders = clone(body.folders)
      this.conflicts = []
      this.merge = null
      this.persist()
    },

    history(key: string): GraphHistory {
      let h = this.histories.get(key)
      if (!h) {
        h = new GraphHistory()
        this.histories.set(key, h)
      }
      return h
    },

    downloadChanges() {
      saveJson(`madoumaki-workspace-g${String(this.groupId ?? 0)}-c${String(this.base ?? 0)}`, this.toBody())
    },

    // 另一页写了同一份工作区：照收，不写回（写回会把另一页的改动又盖掉）
    async onStorage(e: { key: string | null; oldValue: string | null; newValue: string | null }): Promise<void> {
      if (this.groupId === null || this.userId === null || e.key === null) return
      const prefix = storageKey(this.userId, this.groupId)
      if (e.key !== prefix && !e.key.startsWith(`${prefix}.`)) return
      const mine = new Map([...this.changedKeys].map((k) => [k, canonical(this.view[k] ?? null)]))
      const kept = [...this.overwritten]
      if (e.key === prefix) {
        const head = e.newValue === null ? null : readStoredHead(prefix)
        if (head?.base !== this.base) {
          await this.load(this.groupId, this.userId)
        } else {
          this.deleted = head.deleted
          this.folders = clone(head.folders ?? this.committedFolders)
          this.conflicts = head.conflicts
          this.merge = head.merge ?? null
        }
      } else {
        const k = e.key.slice(prefix.length + 1)
        const b = e.newValue === null ? null : (readJSON(e.key) as WorkspaceBlueprint | null)
        // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
        if (!b || typeof b !== 'object') delete this.blueprints[k]
        else this.blueprints[k] = b
      }
      const lost = [...mine].filter(([k, before]) => canonical(this.view[k] ?? null) !== before).map(([k]) => k)
      this.overwritten = [...new Set([...kept, ...lost])]
    },

    applyCheck(blueprints: Record<string, BlueprintIssues>) {
      this.checks = blueprints
    },

    // 停用不生成提交、不算改动，只跟着服务器改列表里的这一项，不写 localStorage
    setMainDisabled(disabled: boolean) {
      if (this.list) this.list.main_disabled = disabled
    },

    // 直通同理：只跟着服务器改列表里的 bypasses
    setBypass(nodeId: string, on: boolean) {
      if (!this.list) return
      const rest = (this.list.bypasses ?? []).filter((id) => id !== nodeId)
      this.list.bypasses = on ? [...rest, nodeId] : rest
    },

    toBody(): WorkspaceBody {
      const blueprints: WorkspaceBody['blueprints'] = {}
      for (const [k, b] of Object.entries(this.blueprints)) {
        blueprints[k] = {
          name: b.name,
          folder: b.folder,
          graph: b.graph,
          ...(b.description !== undefined ? { description: b.description } : {}),
          ...(b.bundle ? { bundle: { id: b.bundle.id, key: b.bundle.key } } : {}),
        }
      }
      return { base: this.base, blueprints, deleted: [...this.deleted], folders: { ...this.folders } }
    },

    persist() {
      if (this.groupId === null || this.userId === null) return
      const prefix = storageKey(this.userId, this.groupId)
      try {
        for (const k of storedKeys(prefix)) if (!(k in this.blueprints)) localStorage.removeItem(storageKey(this.userId, this.groupId, k))
        if (!this.dirty) {
          localStorage.removeItem(prefix)
          this.persistFailed = false
          return
        }
        const head: StoredHead = {
          v: STORAGE_VERSION,
          base: this.base,
          folders: this.foldersChanged ? this.folders : null,
          deleted: this.deleted,
          conflicts: this.conflicts,
          ...(this.merge ? { merge: this.merge } : {}),
        }
        // 先写各蓝图、最后写总键：总键在就尽量是一份完整的工作区。写到一半失败不回滚，persistFailed 提示用户下载
        for (const [k, b] of Object.entries(this.blueprints)) localStorage.setItem(storageKey(this.userId, this.groupId, k), JSON.stringify(b))
        localStorage.setItem(prefix, JSON.stringify(head))
        this.persistFailed = false
      } catch {
        this.persistFailed = true
      }
    },
  },
})
