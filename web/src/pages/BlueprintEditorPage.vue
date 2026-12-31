<script setup lang="ts">
import { computed, h, nextTick, type FunctionalComponent, onBeforeUnmount, onMounted, provide, reactive, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { NButton, NDrawer, NDrawerContent, NSpin, useMessage } from 'naive-ui'
import type { Connection } from '@xyflow/vue'
import { clearBlueprintTraces, getBlueprintCommit, getBlueprintTrace, listBlueprintTraces, runBlueprintDryRun, updateBlueprint } from '../api/gen/sdk.gen'
import type { BlueprintIssues, BlueprintProblem, BlueprintTraceSummary, BlueprintTurnedOff, DryRunSample, Graph, Input, RootRef, Trace, UpdateBlueprintInputBody } from '../api/gen/types.gen'
import { HttpError, statusOf, unwrap, type FieldError } from '../api/result'
import { useGroup } from '../composables/useGroup'
import { useAuthStore } from '../stores/auth'
import { dateTime, dateTimeSeconds } from '../format'
import AppIcon from '../components/AppIcon.vue'
import ListPager from '../components/ListPager.vue'
import DialogShell from '../components/DialogShell.vue'
import BlueprintCanvas from '../blueprint/BlueprintCanvas.vue'
import TraceView from '../blueprint/TraceView.vue'
import DryRunDialog from '../blueprint/DryRunDialog.vue'
import DryRunDrawer from '../blueprint/DryRunDrawer.vue'
import CommitDialog, { type Committed } from '../blueprint/commit/CommitDialog.vue'
import ConflictMarkers from '../blueprint/commit/ConflictMarkers.vue'
import { useRefusalText } from '../blueprint/commit/refusal'
import SettingsDrawer from '../blueprint/SettingsDrawer.vue'
import { formatMs, OUTCOME_TONE, RECORDED_TONE, useTraceText, walkedEdges } from '../blueprint/trace'
import { defaultConfig, type AddLabelsConfig, type ConditionConfig, type DecisionConfig, type EventKind, type KVConfig, type RecordConfig, type SourceConfig } from '../blueprint/config'
import { linkDescriptions } from '../blueprint/describe'
import { canvasHostKey, pendingInputKey, revealKey, type RevealRequest, CATEGORY, ICON, isActionKind, KIND_ORDER, type Category, type NodeWalk } from '../blueprint/context'
import {
  connectionProblem,
  deriveEvents,
  withPrefill,
  DROP_TYPE,
  edgeId,
  flowToGraph,
  graphToFlow,
  newId,
  renameNodeRef,
  replacedEdge,
  uniqueName,
  unreachableNodes,
  type CanvasEdge,
  type CanvasNode,
  type NodeInputs,
  type NodeKind,
} from '../blueprint/flow'
import { EMPTY_PORTS, kindPorts, newRef, nodePorts, portLookup, portNames, portTable } from '../blueprint/ports'
import { useWorkspaceCheck } from '../blueprint/check'
import { usePresenceStore } from '../blueprint/presence'
import { changeKey } from '../blueprint/history'
import { applySwitch } from '../composables/switchRevert'
import { useConfirm } from '../composables/useConfirm'
import { countIssues, issuesUnder, locate, type GraphIssues, type Issue } from '../blueprint/issues'
import { useIssueText, usePortText } from '../blueprint/text'
import { useUnsavedGuard } from '../blueprint/unsaved'
import { MAIN_KEY, startInputs, useWorkspaceStore, type WorkspaceBlueprint } from '../blueprint/workspace'
import ActionInspector from '../blueprint/inspector/ActionInspector.vue'
import ConditionInspector from '../blueprint/inspector/ConditionInspector.vue'
import DecisionInspector from '../blueprint/inspector/DecisionInspector.vue'
import EventSourceInspector from '../blueprint/inspector/EventSourceInspector.vue'
import KVInspector from '../blueprint/inspector/KVInspector.vue'
import FieldIssues from '../blueprint/inspector/FieldIssues.vue'
import AddLabelsInspector from '../blueprint/inspector/AddLabelsInspector.vue'
import RecordSinkInspector from '../blueprint/inspector/RecordSinkInspector.vue'
import StopInspector from '../blueprint/inspector/StopInspector.vue'
import SwitchInspector from '../blueprint/inspector/SwitchInspector.vue'
import QuickConditionInspector from '../blueprint/inspector/QuickConditionInspector.vue'
import { quickDefaults, type QuickConfig, type SwitchConfig } from '../blueprint/macro'
import StartInspector from '../blueprint/inspector/StartInspector.vue'
import CallInspector from '../blueprint/inspector/CallInspector.vue'
import { folderGroups, nextName, startEvent, subList, type CallConfig, type StartConfig } from '../blueprint/sub'
import { eventVars } from '../blueprint/expr/complete'
import ImportDialog from '../blueprint/import/ImportDialog.vue'
import UpstreamPicker from '../blueprint/import/UpstreamPicker.vue'
import { abandonImport, activeImport, placeFragment, type ImportResult, type UpstreamNeed } from '../blueprint/import/session'
import ExportDialog, { type ExportKind } from '../blueprint/export/ExportDialog.vue'
import '../blueprint/editor.css'

type Notice = { tone: 'tone-red' | 'tone-warning' | 'tone-good'; text: string; issues?: string }
type CanvasApi = InstanceType<typeof BlueprintCanvas>
type GraphState = 'gone' | 'failed'
type OpenedTrace = { trace: Trace; graph: Graph | null; graphs: Record<string, Graph>; graphState: GraphState | null }

const props = defineProps<{ blueprintKey?: string }>()

const MANAGE = 'group.blueprints.manage'
const CATEGORIES: Category[] = ['trigger', 'condition', 'action', 'data']
const SHORTCUTS = ['marquee', 'multi', 'delete', 'arrows', 'undo', 'redo', 'save', 'help', 'esc'] as const
// 消息源每种事件固定一个，开始节点每张子蓝图固定一个，都不从节点面板加
const FIXED_KINDS: readonly string[] = ['event_source', 'start']
// 调用节点不按种类列，主蓝图面板里每张子蓝图各是一项，放下时就填好要调哪张
const CALL_KIND = 'call_blueprint'

const { t } = useI18n()
const { confirm } = useConfirm()
const route = useRoute()
const router = useRouter()
const message = useMessage()
const { group } = useGroup()
const auth = useAuthStore()
const ws = useWorkspaceStore()
const issueText = useIssueText()
const traceText = useTraceText()
const refusalText = useRefusalText()

const loadError = ref<number | null>(null)
const nodes = ref<CanvasNode[]>([])
const edges = ref<CanvasEdge[]>([])
const selection = ref<{ node: string | null; edge: string | null }>({ node: null, edge: null })
const notice = ref<Notice | null>(null)
const patching = ref<keyof UpdateBlueprintInputBody | null>(null)
const settingsOpen = ref(false)
const descDraft = ref('')
const descError = ref<string | null>(null)
const settingError = ref<string | null>(null)
const tracesOpen = ref(false)
const traces = ref<BlueprintTraceSummary[] | null>(null)
const tracesLoading = ref(false)
const tracesRefreshing = ref(false)
const tracesTick = ref(0)
const tracesError = ref<number | null>(null)
const tracesPage = ref(1)
const tracesTotal = ref(0)
const traceNotice = ref<string | null>(null)
const openedTrace = shallowRef<OpenedTrace | null>(null)
const traceLoading = ref<string | null>(null)
const paletteQuery = ref('')
const canvas = ref<CanvasApi | null>(null)
const work = ref<HTMLElement | null>(null)
const issuesOpen = ref(false)
const now = ref(Date.now())
const dryRunOpen = ref(false)
const dryRunning = ref(false)
const dryRunError = ref<string | null>(null)
const dryRunFields = ref<FieldError[]>([])
const dryResult = shallowRef<{ trace: Trace; graph: Graph; graphs: Record<string, Graph>; key: string } | null>(null)
const dryDrawerOpen = ref(false)
const highlighted = ref<string | null>(null)
const dryDialog = ref<InstanceType<typeof DryRunDialog> | null>(null)
const commitOpen = ref(false)
const shortcutsOpen = ref(false)
const settingsDrawer = ref<InstanceType<typeof SettingsDrawer> | null>(null)
// 撤销记录按蓝图分开存在工作区里，换一张蓝图各自的记录还在；GraphHistory 本身不是响应式的，这里包一层
const history = computed(() => reactive(ws.history(key.value)))
let nextKey: string | null = null
let refEdit: { id: string; nodes: CanvasNode[] } | null = null

const groupId = computed(() => group.value.id)
const userId = computed(() => auth.me?.telegram_id ?? 0)
const loaded = computed(() => ws.status === 'ready' && ws.groupId === groupId.value && ws.userId === userId.value)
const routeKey = computed(() => props.blueprintKey ?? (typeof route.params.blueprintId === 'string' ? route.params.blueprintId : MAIN_KEY))
// 记录页、繁忙提示等处的旧链接还按蓝图 ID 指过来；键和 ID 撞上时以键为准
const key = computed(() => {
  const k = routeKey.value
  if (k in ws.view || !/^\d+$/.test(k)) return k
  return ws.list?.blueprints?.find((b) => b.id === Number(k))?.key ?? k
})
const entry = computed(() => (loaded.value ? ws.view[key.value] : undefined))
const item = computed(() => ws.list?.blueprints?.find((b) => b.key === key.value) ?? null)
const blueprintId = computed(() => item.value?.id ?? 0)
const isMain = computed(() => key.value === MAIN_KEY)
const mainDisabled = computed(() => loaded.value && !!ws.list?.main_disabled)
const title = computed(() => (isMain.value ? t('blueprintEditor.mainName') : (entry.value?.name ?? '')))
const options = computed(() => ws.options)
const canManage = computed(() => (group.value.allowed_actions ?? []).includes(MANAGE))
const readonly = computed(() => !canManage.value)
// 画布转回的图沿用这张蓝图自己的结构版本：若取 options 的，options 先到、图后到时 graphString 会单独变一次，把空画布写进工作区
const schema = computed(() => entry.value?.graph.schema ?? 0)
const graphString = computed(() => JSON.stringify(flowToGraph(nodes.value, edges.value, schema.value)))
const uncommitted = computed(() => ws.changedKeys.includes(key.value))
const canUndo = computed(() => canManage.value && history.value.canUndo)
const canRedo = computed(() => canManage.value && history.value.canRedo)
const table = computed(() => portTable(options.value))
const ports = computed(() => portLookup(nodes.value, table.value))
const description = computed(() => (blueprintId.value ? (item.value?.description ?? '') : (entry.value?.description ?? '')))

const check = useWorkspaceCheck({ readonly: () => readonly.value })
const presence = usePresenceStore()
watch(
  () => check.head.value,
  (next) => { presence.seeHead(next); },
)
const checked = computed(() => check.of(key.value))
const errorMap = computed(() => byEdge(locate(checked.value.errors)))
const warningMap = computed(() => byEdge(locate(checked.value.warnings.filter((w) => w.code !== 'unreachable'))))
const unreachable = computed(() => unreachableNodes(checked.value.warnings))
const nodeEvents = computed(() => ws.nodeEvents(key.value))
const events = computed(() => deriveEvents(nodes.value, edges.value, (options.value?.events ?? []).map((e) => e.event), nodeEvents.value))
// 一个节点一生只预填一次：只给本次会话里新放下、还没预填过的节点。标记不进图文档；撤销再重做放下的节点 ID 不变，还算同一个
const prefillPending = new Set<string>()
const scope = computed(() => ws.scope(key.value))
const checkErrors = computed(() => Object.fromEntries(Object.entries(check.result.value?.blueprints ?? {}).map(([k, r]) => [k, r.errors])))

const edgeErrors = computed(() => new Set(errorMap.value.edges.keys()))
// 合到一半时冲突的连线也走警告的样式，悬停写出他的、我的连到哪
const conflictEdges = computed(() => {
  const out = new Map<string, string>()
  const g = entry.value?.graph
  const target = (v: unknown) => (typeof v === 'string' ? nodeName(v) : t('blueprintConflict.unlinked'))
  for (const c of ws.pendingConflicts) {
    if (c.blueprint !== key.value || !c.node || !c.port || !g) continue
    out.set(edgeId(c.node, c.port), t('blueprintConflict.edgeMark', { name: c.by.name, theirs: target(c.theirs), mine: target(c.mine) }))
  }
  return out
})
const edgeWarnings = computed(() => new Map([...[...warningMap.value.edges].map(([id, list]) => [id, list.map((w) => issueText.warning(w)).join(' · ')] as const), ...conflictEdges.value]))
const errorCount = computed(() => countIssues(errorMap.value))
const nodeLimit = computed(() => options.value?.limits.nodes ?? 0)
const descLimit = computed(() => options.value?.limits.description ?? 0)
const descLength = computed(() => Array.from(descDraft.value).length)
const nodeDescLimit = computed(() => options.value?.limits.node_description ?? 0)
const nodeDescLength = computed(() => Array.from(selectedNode.value?.data.description ?? '').length)
const nodeDescIssues = computed(() => selectedIssues.value.filter((i) => i.path === 'description'))
const descChanged = computed(() => !!entry.value && descDraft.value.trim() !== description.value)
const debugLeft = computed(() => {
  const until = item.value?.debug_until
  const ms = until ? Date.parse(until) - now.value : 0
  return ms > 0 ? ms : 0
})

const selectedNode = computed(() => nodes.value.find((n) => n.id === selection.value.node) ?? null)
const selectedEvent = computed(() => (selectedNode.value ? nodeEvents.value[selectedNode.value.id] : undefined))
// 子蓝图从开始节点单独试跑，样例的事件种类跟开始节点走
const dryEvent = computed(() => ((isMain.value ? selectedEvent.value : startEvent(entry.value?.graph)) ?? 'message') as EventKind)
const dryInputs = computed(() => (isMain.value ? undefined : (startInputs(entry.value?.graph) ?? [])))
const dryVars = computed(() => eventVars(options.value, dryEvent.value))
const selectedEdge = computed(() => edges.value.find((e) => e.id === selection.value.edge) ?? null)
const selectedPorts = computed(() => portNames((selectedNode.value ? ports.value(selectedNode.value.id) : undefined) ?? EMPTY_PORTS))
const selectedIssues = computed(() => (selectedNode.value ? errorMap.value.nodes.get(selectedNode.value.id) ?? [] : []))
const selectedWarnings = computed(() => (selectedNode.value ? warningMap.value.nodes.get(selectedNode.value.id) ?? [] : []))
const listedWarnings = computed(() =>
  selectedWarnings.value.filter(
    (w) => w.path !== 'config/expr' && w.path !== 'config/text' && !((selectedNode.value?.type === 'kv_read' || selectedNode.value?.type === 'kv_write') && (w.path === 'config' || w.path.startsWith('config/'))) &&
      !((selectedNode.value?.type === 'event_source' || selectedNode.value?.type === 'start') && w.code === 'grant_off') &&
      !(selectedNode.value?.type === 'decision' && w.code === 'images_not_allowed') &&
      !(selectedNode.value?.type === 'switch' && /^config\/branches\/\d+\/expr$/.test(w.path)) &&
      // 数据输入上没有字符区间的提示由引用输入框自己列出
      !(/^inputs\/[^/]+$/.test(w.path) && (w.from === undefined || w.to === undefined)) &&
      !(selectedNode.value?.type === 'add_labels' && w.code === 'labels_unrecorded') &&
      !(selectedNode.value?.type === 'record_sink' && w.path === 'config/image_storage' && (w.code === 'grant_off' || w.code === 'image_storage_inactive')),
  ),
)
const nodeLevelIssues = computed(() => selectedIssues.value.filter((i) => i.path === '' || i.path === 'kind').map((i) => i.code))
const flaggedNodes = computed(() => nodes.value.filter((n) => errorMap.value.nodes.has(n.id) || warningMap.value.nodes.has(n.id)))
const issueCount = computed(() => errorCount.value + countIssues(warningMap.value))
const selectedPortIssues = computed(() => issuesUnder(selectedIssues.value, 'ports'))
const inspectorOpen = computed(() => !!selectedNode.value || !!selectedEdge.value || issuesOpen.value)
// 只挪了位置、或改了又改回去，试跑结果都还算数：比的是每张蓝图现在的样子，不是工作区里记了哪些改动
const liveKey = computed(() => {
  if (!loaded.value) return ''
  const view = ws.view
  return JSON.stringify(
    Object.keys(view)
      .sort()
      .map((k) => [k, view[k].name, view[k].folder, view[k].description ?? null, shapeKey(view[k].graph)]),
  )
})
const dryStale = computed(() => !!dryResult.value && dryResult.value.key !== liveKey.value)
const walkedNodeMap = computed(() => {
  const r = dryResult.value
  if (!r || dryStale.value) return undefined
  const m = new Map<string, NodeWalk>()
  ;(r.trace.main.steps ?? []).forEach((s, i) => {
    if (!m.has(s.node_id)) m.set(s.node_id, { step: i + 1, failed: s.status === 'failed' })
  })
  return m
})
const walkedEdgeSet = computed(() => (dryResult.value && !dryStale.value ? walkedEdges(dryResult.value.graph, dryResult.value.trace.main.steps ?? []) : undefined))

const placement = computed(() => new Map((options.value?.node_kinds ?? []).map((k) => [k.kind, k.placement])))
const macroKinds = computed(() => new Set((options.value?.node_kinds ?? []).filter((k) => k.macro).map((k) => k.kind)))
const palette = computed(() => {
  const q = paletteQuery.value.trim().toLowerCase()
  const here = isMain.value ? 'main' : 'sub'
  const kinds = KIND_ORDER.filter((k) => table.value.kinds.has(k) && !FIXED_KINDS.includes(k) && k !== CALL_KIND && [here, 'both'].includes(placement.value.get(k) ?? 'both'))
    .filter((k) => !q || `${t(`blueprintTerms.kind.${k}`)} ${k}`.toLowerCase().includes(q))
  const groups: { cat: Category | 'macro'; kinds: NodeKind[] }[] = [
    { cat: 'macro', kinds: kinds.filter((k) => macroKinds.value.has(k)) },
    ...CATEGORIES.map((cat) => ({ cat, kinds: kinds.filter((k) => !macroKinds.value.has(k) && CATEGORY[k] === cat) })),
  ]
  return groups.filter((g) => g.kinds.length)
})

const subEntries = computed(() => subList(ws.view, MAIN_KEY))
// null：这张画布上放不了调用节点
const paletteSubs = computed(() => {
  if (!table.value.kinds.has(CALL_KIND) || ![isMain.value ? 'main' : 'sub', 'both'].includes(placement.value.get(CALL_KIND) ?? 'both')) return null
  const q = paletteQuery.value.trim().toLowerCase()
  return subEntries.value.filter((b) => !q || `${b.name} ${b.key}`.toLowerCase().includes(q))
})
// 有文件夹时面板里的子蓝图按文件夹分组，和左边的树同一个顺序；搜索时空的组不列
const paletteFolders = computed(() => {
  const shown = paletteSubs.value
  if (!shown) return []
  const keys = new Set(shown.map((b) => b.key))
  const hasFolders = Object.keys(ws.folders).length > 0
  return folderGroups(ws.view, ws.folders, MAIN_KEY)
    .map((g) => ({ ...g, subs: g.subs.filter((b) => keys.has(b.key)) }))
    .filter((g) => g.subs.length && (hasFolders || g.key === null))
    .map((g) => ({ ...g, heading: hasFolders }))
})
const subFull = computed(() => !!ws.list && subEntries.value.length >= ws.list.blueprint_limit)

const newPorts = (kind: NodeKind) => kindPorts(table.value, kind)

const upstreamNames = computed(() => {
  const m = new Map<string, string>()
  for (const p of options.value?.llm_upstreams.platform ?? []) m.set(`platform:${p.id}`, p.name)
  for (const g of options.value?.llm_upstreams.group ?? []) m.set(`group:${g.id}`, g.name)
  return m
})

provide(canvasHostKey, {
  errorCount: (id: string) => errorMap.value.nodes.get(id)?.length ?? 0,
  warningCount: (id: string) => warningMap.value.nodes.get(id)?.length ?? 0,
  nodeWarnings: (id: string) => warningMap.value.nodes.get(id) ?? [],
  portIssues: (id: string, port: string) => (errorMap.value.nodes.get(id) ?? []).filter((i: Issue) => i.path === `ports/${port}`),
  upstreamName: (r: { kind?: string; id?: number } | undefined) => (r?.kind ? upstreamNames.value.get(`${r.kind}:${r.id}`) ?? null : null),
  inSub: () => !isMain.value,
  placedMark: (id: string) => placedMarks.value.get(id) ?? null,
  conflictCount: (id: string) => ws.pendingConflicts.filter((c) => c.blueprint === key.value && c.node === id && !c.port).length,
})

const pendingInputs = ref(new Map<string, string>())
const reveal = ref<RevealRequest | null>(null)
provide(revealKey, reveal)
provide(pendingInputKey, (k, problem) => {
  const next = new Map(pendingInputs.value)
  if (problem) next.set(k, problem)
  else next.delete(k)
  pendingInputs.value = next
})

// 检查结果把连线定位成 edges/<from>/<port>，画布上的连线 ID 是 from/port
function byEdge(i: GraphIssues): GraphIssues {
  const out = new Map<string, Issue[]>()
  for (const [from, list] of i.edges) {
    for (const x of list) {
      const [port = '', ...rest] = x.path.split('/')
      const id = edgeId(from, port)
      out.set(id, [...(out.get(id) ?? []), { ...x, path: rest.join('/') }])
    }
  }
  return { ...i, edges: out }
}

function blockedByInput(): boolean {
  const first = [...pendingInputs.value.values()][0]
  if (!first) return false
  notice.value = { tone: 'tone-red', text: t('blueprintEditor.pendingInput', { problem: first }) }
  void focusFirstInvalid()
  return true
}

// 改动随时写进浏览器，离开页面不会丢；只有写不进去时才拦
useUnsavedGuard(() => ws.dirty && ws.persistFailed)

function rootName(r: RootRef | null | undefined) {
  if (!r) return t('common.unknown')
  return r.display_name || String(r.telegram_id)
}

function duration(ms: number) {
  const mins = Math.max(1, Math.ceil(ms / 60_000))
  const hrs = Math.floor(mins / 60)
  return hrs ? t('blueprintTerms.hm', { h: hrs, m: mins % 60 }) : t('blueprintTerms.m', { m: mins })
}

function normalized(graph: Graph): string {
  const flow = graphToFlow(graph)
  return JSON.stringify(flowToGraph(flow.nodes, flow.edges, graph.schema))
}

function shapeKey(graph: Graph): string {
  const g = JSON.parse(normalized(graph)) as Graph
  return JSON.stringify({ ...g, nodes: (g.nodes ?? []).map((n) => ({ ...n, pos: undefined })) })
}

function setDraft(graph: Graph) {
  const flow = graphToFlow(graph, table.value)
  nodes.value = flow.nodes
  edges.value = flow.edges
  selection.value = { node: null, edge: null }
  refEdit = null
  nextKey = null
  // 回到一张编辑过的蓝图：图没变就接着用它的撤销记录；离开期间被别处改过（另一个标签页、清掉调用节点的输入），这次变化记成一步。
  // 还没有任何撤销记录时照旧重置：打开时图会因节点表到位等原因再来一遍，不能算一步
  const h = history.value
  if (!h.canUndo && !h.canRedo) h.reset(graphString.value)
  else h.record(graphString.value, null)
}

// 提交对话框里点了另一张蓝图上的问题：切过去，等那张图上了画布再定位
let pendingReveal: { key: string; location?: string } | null = null

watch(
  [key, () => entry.value?.graph] as const,
  ([k, graph], [prevKey]) => {
    if (!graph) return
    if (k !== prevKey) {
      clearDryRun()
      notice.value = null
      tracesOpen.value = false
      descDraft.value = description.value
      setDraft(graph)
      if (pendingReveal?.key === k) {
        const { location } = pendingReveal
        pendingReveal = null
        void nextTick(() => onCommitOpen(k, location))
      }
    } else if (normalized(graph) !== graphString.value) setDraft(graph)
  },
  { immediate: true },
)

watch(
  () => ws.base,
  () => { history.value.reset(graphString.value); },
)

watch(graphString, (next) => {
  const prev = history.value.present
  const k = nextKey ?? (prev ? changeKey(JSON.parse(prev) as Graph, JSON.parse(next) as Graph) : null)
  nextKey = null
  history.value.record(next, k)
  const cur = entry.value
  if (readonly.value || !cur || normalized(cur.graph) === next) return
  // 撤销回提交时的样子要交回提交里的原图，工作区才认得出没改（画布转回来的图会多出空的 ref 等字段）
  const base = ws.committed[key.value] as WorkspaceBlueprint | undefined
  ws.setGraph(key.value, base && normalized(base.graph) === next ? base.graph : (JSON.parse(next) as Graph))
})

watch(description, (d) => {
  if (!descChanged.value || descDraft.value.trim() === d) descDraft.value = d
})

function applyHistory(state: string | null) {
  if (state === null) return
  const flow = graphToFlow(JSON.parse(state) as Graph, table.value)
  const { node, edge } = selection.value
  nodes.value = flow.nodes.map((n) => ({ ...n, selected: n.id === node }))
  edges.value = flow.edges.map((e) => ({ ...e, selected: e.id === edge }))
  if ((node && !flow.nodes.some((n) => n.id === node)) || (edge && !flow.edges.some((e) => e.id === edge))) selection.value = { node: null, edge: null }
  refEdit = null
}

function undo() {
  if (canUndo.value) applyHistory(history.value.undo())
}

function redo() {
  if (canRedo.value) applyHistory(history.value.redo())
}

function inTextField(target: EventTarget | null) {
  return target instanceof Element && !!target.closest('input, textarea, select, [contenteditable=""], [contenteditable="true"], .cm-editor')
}

function onKeydown(e: KeyboardEvent) {
  if (e.defaultPrevented || e.isComposing || !entry.value || !options.value) return
  if (e.target instanceof Element && e.target.closest('.n-modal, .n-dialog')) return
  const mod = (e.ctrlKey || e.metaKey) && !e.altKey
  const k = e.key.toLowerCase()
  if (mod && k === 's') {
    if (!canManage.value) return
    e.preventDefault()
    if (ws.dirty) openCommit()
    return
  }
  if (inTextField(e.target)) return
  if (mod && (k === 'z' || (k === 'y' && e.ctrlKey && !e.shiftKey))) {
    if (!canManage.value) return
    e.preventDefault()
    if (k === 'y' || e.shiftKey) redo()
    else undo()
    return
  }
  if (e.key === '?' && !e.ctrlKey && !e.metaKey && !e.altKey) {
    e.preventDefault()
    shortcutsOpen.value = true
  }
}

let generation = 0

async function load() {
  const gen = ++generation
  dryRunGeneration++
  dryRunning.value = false
  clearDryRun()
  loadError.value = null
  try {
    await ws.load(groupId.value, userId.value)
    if (gen !== generation) return
    check.reset()
    if (ws.status === 'base_gone') return
    if (!(key.value in ws.view)) {
      loadError.value = 404
      return
    }
    notice.value = null
    descDraft.value = description.value
    descError.value = null
    if (route.query.traces !== undefined) {
      const query = { ...route.query }
      delete query.traces
      void router.replace({ query })
      openTraces()
    }
  } catch (err) {
    if (gen !== generation) return
    loadError.value = statusOf(err) || 500
  }
}

watch(key, (k) => {
  if (loaded.value) loadError.value = k in ws.view ? null : 404
})

const baseGone = computed(() => ws.status === 'base_gone' && ws.groupId === groupId.value)
const leavingGone = ref(false)

// 基础提交已被清理：改动没法再和任何提交对上，只能下载留底或丢掉
async function leaveBaseGone() {
  if (leavingGone.value) return
  const ok = !ws.dirty || (await confirm({
    tone: 'danger',
    title: t('blueprintEditor.baseGone.discardTitle'),
    content: t('blueprintEditor.baseGone.discardConfirm', { n: ws.changedKeys.length }),
    positiveText: t('blueprintEditor.baseGone.discard'),
    action: () => Promise.resolve(),
  }))
  if (!ok) return
  leavingGone.value = true
  try {
    await ws.adoptCommit()
    check.reset()
    loadError.value = key.value in ws.view ? null : 404
  } catch (err) {
    notice.value = errorNotice(err, t('blueprintEditor.baseGone.failed'))
  } finally {
    leavingGone.value = false
  }
}

function select(id: string | null) {
  nodes.value = nodes.value.map((n) => ({ ...n, selected: n.id === id }))
  edges.value = edges.value.map((e) => ({ ...e, selected: false }))
  selection.value = { node: id, edge: null }
}

function inspectorEl() {
  return work.value?.querySelector<HTMLElement>('.bp-inspector') ?? null
}

function closeInspector() {
  const id = selection.value.node
  const hadFocus = !!inspectorEl()?.contains(document.activeElement)
  issuesOpen.value = false
  select(null)
  if (!hadFocus) return
  const back = [...(work.value?.querySelectorAll<HTMLElement>('.vue-flow__node') ?? [])].find((el) => el.dataset.id === id)
  ;(back ?? work.value?.querySelector<HTMLElement>('.bp-canvas'))?.focus({ preventScroll: true })
}

function onWorkKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape' || e.isComposing || e.defaultPrevented || !inspectorOpen.value) return
  e.preventDefault()
  closeInspector()
}

function openIssues() {
  select(null)
  issuesOpen.value = true
}

async function focusFirstInvalid() {
  await nextTick()
  const root = inspectorEl()
  if (!root) return
  for (const d of root.querySelectorAll<HTMLDetailsElement>('details:not([open])')) if (d.querySelector('[aria-invalid="true"], .error')) d.open = true
  for (const b of root.querySelectorAll<HTMLElement>('[aria-expanded="false"]')) if (b.querySelector('.bp-question-flag')) b.click()
  await nextTick()
  const field =
    root.querySelector<HTMLElement>('[aria-invalid="true"]') ??
    root.querySelector<HTMLElement>('.error')?.closest('.rg-field')?.querySelector<HTMLElement>('input, select, textarea, [contenteditable="true"], button') ??
    null
  if (!field) return
  field.scrollIntoView?.({ block: 'center' })
  field.focus({ preventScroll: true })
}

watch(
  () => selection.value.node,
  async (id) => {
    if (!id) return
    await nextTick()
    canvas.value?.keepVisible?.(id, inspectorEl()?.offsetWidth ?? 0)
  },
)
watch(
  () => selection.value.node ?? selection.value.edge,
  (picked) => {
    if (picked) issuesOpen.value = false
  },
)
watch(issueCount, (n) => {
  if (!n) issuesOpen.value = false
})
watch(errorCount, (n) => {
  if (!n && notice.value?.issues) notice.value = null
})
const noticeText = computed(() => (notice.value?.issues ? t(notice.value.issues, { n: errorCount.value }) : (notice.value?.text ?? '')))

function updateNode(id: string, patch: { name?: string; description?: string; config?: Record<string, unknown>; inputs?: NodeInputs }) {
  nextKey = `node:${id}:${Object.keys(patch).join(',')}`
  nodes.value = nodes.value.map((n) => (n.id === id ? { ...n, data: { ...n.data, ...patch } } : n))
  const node = nodes.value.find((n) => n.id === id)
  // 分流节点删掉分支，端口跟着没了，接在上面的线一并删掉（和节点、线的改动同一步撤销）
  if (patch.config && node?.type === 'switch') {
    const outs = new Set(nodePorts(table.value, node).outputs.map((p) => p.name))
    const kept = edges.value.filter((e) => e.source !== id || outs.has(e.sourceHandle ?? ''))
    if (kept.length !== edges.value.length) edges.value = kept
  }
}

function editRef(id: string, value: string) {
  if (readonly.value) return
  if (refEdit?.id !== id) refEdit = { id, nodes: nodes.value }
  nextKey = `ref:${id}`
  nodes.value = renameNodeRef(refEdit.nodes, id, value)
}

function endRefEdit() {
  refEdit = null
}

watch(() => selection.value.node, endRefEdit)

function canAdd() {
  return !readonly.value && nodes.value.length < nodeLimit.value
}

function paletteTitle(kind: NodeKind) {
  if (nodes.value.length >= nodeLimit.value) return t('blueprintEditor.tooManyNodes', { n: nodeLimit.value })
  return t(`blueprintTerms.kindDesc.${kind}`)
}

function addNode(kind: NodeKind, position?: { x: number; y: number }, callee?: string) {
  if (!canAdd()) return
  const at = position ?? spread(canvas.value?.centerPosition?.(kind) ?? { x: 0, y: 0 })
  const first = (options.value?.events?.[0]?.event ?? 'message')
  const calleeName = callee === undefined ? undefined : ws.view[callee]?.name
  const node: CanvasNode = {
    id: newId(nodes.value.map((n) => n.id)),
    type: kind,
    position: { x: Math.round(at.x / 4) * 4, y: Math.round(at.y / 4) * 4 },
    data: {
      name: uniqueName(calleeName || t(`blueprintTerms.kind.${kind}`), nodes.value.map((n) => n.data.name)),
      ref: newRef(table.value, kind, nodes.value.map((n) => n.data.ref)),
      config: callee === undefined ? defaultConfig(kind, first, options.value?.events) : ({ blueprint: callee } satisfies CallConfig),
    },
    deletable: !FIXED_KINDS.includes(kind),
  }
  prefillPending.add(node.id)
  nodes.value = [...nodes.value.map((n) => ({ ...n, selected: false })), { ...node, selected: true }]
  selection.value = { node: node.id, edge: null }
  void focusInInspector('[data-testid="node-name"]')
}

async function focusInInspector(selector: string) {
  await nextTick()
  await nextTick()
  inspectorEl()?.querySelector<HTMLElement>(selector)?.focus({ preventScroll: true })
}

function focusCanvas() {
  void nextTick(() => work.value?.querySelector<HTMLElement>('.bp-canvas')?.focus({ preventScroll: true }))
}

function spread(p: { x: number; y: number }) {
  const taken = (q: { x: number; y: number }) => nodes.value.some((n) => Math.abs(n.position.x - q.x) < 40 && Math.abs(n.position.y - q.y) < 40)
  let q = p
  for (let i = 1; i < 30 && taken(q); i++) q = { x: p.x + i * 28, y: p.y + i * 28 }
  return q
}

// 画布放下时只带回种类；拖的是哪张子蓝图记在这里，拖放都在这一页里
let dragCallee: string | undefined

function onPaletteDrag(e: DragEvent, kind: NodeKind, callee?: string) {
  dragCallee = callee
  if (!canAdd() || !e.dataTransfer) {
    e.preventDefault()
    return
  }
  e.dataTransfer.setData(DROP_TYPE, kind)
  e.dataTransfer.effectAllowed = 'copy'
}

function onDropKind(kind: NodeKind, p: { x: number; y: number }) {
  addNode(kind, p, kind === CALL_KIND ? dragCallee : undefined)
  dragCallee = undefined
}

function newSubFromPalette() {
  if (readonly.value || subFull.value) return
  openBlueprint(ws.createSub(nextName(Object.values(ws.view).map((b) => b.name), (n) => t('blueprintTree.newName', { n }))))
}

// 快捷条件的勾选项按事件种类不同，放下时还不知道事件：和预填一样，等第一次接上执行线再按那条线的默认勾上。
// 只在配置还是空的时候填，接线前不可能勾过
function withQuickDefaults(n: CanvasNode, event: string): CanvasNode {
  if (n.type !== 'quick_condition' || Object.keys(n.data.config).length) return n
  return { ...n, data: { ...n.data, config: quickDefaults(options.value?.events, event) } }
}

function onConnect(c: Connection) {
  if (readonly.value || !c.sourceHandle) return
  const old = replacedEdge(c, edges.value, ports.value)
  if (old) message.info(t('blueprintEditor.connectReplaced', { from: nodeName(old.source), to: nodeName(old.target) }))
  const event = events.value[c.source]
  if (prefillPending.has(c.target) && event) {
    prefillPending.delete(c.target)
    nodes.value = nodes.value.map((n) => (n.id === c.target ? withQuickDefaults(withPrefill(n, options.value?.node_kinds, event), event) : n))
  }
  edges.value = [
    ...edges.value.filter((e) => e !== old),
    { id: edgeId(c.source, c.sourceHandle), source: c.source, sourceHandle: c.sourceHandle, target: c.target, targetHandle: c.targetHandle },
  ]
}

function deletable(id: string) {
  const kind = nodes.value.find((n) => n.id === id)?.type
  return !!kind && !FIXED_KINDS.includes(kind)
}

function deleteNode(id: string) {
  if (readonly.value || !deletable(id)) return
  nodes.value = nodes.value.filter((n) => n.id !== id)
  edges.value = edges.value.filter((e) => e.source !== id && e.target !== id)
  selection.value = { node: null, edge: null }
  focusCanvas()
}

function deleteEdge(id: string) {
  if (readonly.value) return
  edges.value = edges.value.filter((e) => e.id !== id)
  selection.value = { node: null, edge: null }
  focusCanvas()
}

const picked = computed(() => nodes.value.filter((n) => n.selected && deletable(n.id)))
// 导出片段：主蓝图上框选的节点，消息源不算（片段从执行线接进去）
const exportPicked = computed(() => (isMain.value ? nodes.value.filter((n) => n.selected && n.type !== 'event_source').map((n) => n.id) : []))

const importOpen = ref(false)
const exportOpen = ref(false)
const exportKind = ref<ExportKind>('group')
const exportNodes = ref<string[]>([])

function openExport(kind: ExportKind) {
  exportKind.value = kind
  exportNodes.value = kind === 'fragment' ? exportPicked.value : []
  exportOpen.value = true
}

// 导入模式：带片段的 bundle 写完子蓝图后，等用户在主蓝图画布上点一下
const pendingImport = computed(() => (canManage.value ? activeImport(groupId.value) : null))
const placing = computed(() => (pendingImport.value && isMain.value && !readonly.value ? t('blueprintImport.placeHint', { n: pendingImport.value.graph.nodes?.length ?? 0 }) : null))
const placedMarks = ref<Map<string, { entry: boolean; exits: string[] }>>(new Map())
const placedNote = ref<string | null>(null)
const upstreamNeeds = ref<UpstreamNeed[]>([])
const upstreamOpen = ref(false)
const upstreamPicker = ref<InstanceType<typeof UpstreamPicker> | null>(null)

function onImported(r: ImportResult) {
  message.success(t('blueprintImport.done', { n: Object.keys(r.keys).length - r.replaced.length, replaced: r.replaced.length }))
  if (r.placing && !isMain.value) openBlueprint(MAIN_KEY)
}

function onPlace(at: { x: number; y: number }) {
  const placed = placeFragment(ws, [Math.round(at.x), Math.round(at.y)])
  if (!placed) return
  const marks = new Map<string, { entry: boolean; exits: string[] }>()
  for (const id of placed.entries) marks.set(id, { entry: true, exits: [] })
  for (const x of placed.exits) {
    const m = marks.get(x.node) ?? { entry: false, exits: [] }
    m.exits.push(x.port)
    marks.set(x.node, m)
  }
  placedMarks.value = marks
  placedNote.value = t('blueprintImport.placed', { n: placed.nodes.length, entries: placed.entries.length, exits: placed.exits.length })
  if (placed.needsUpstream.length) {
    upstreamNeeds.value = placed.needsUpstream
    upstreamOpen.value = true
  }
}

function closePlaced() {
  placedMarks.value = new Map()
  placedNote.value = null
}

function applyUpstreams() {
  upstreamPicker.value?.apply()
  upstreamOpen.value = false
}

function deletePicked() {
  if (readonly.value) return
  const ids = new Set(picked.value.map((n) => n.id))
  if (!ids.size) return
  nodes.value = nodes.value.filter((n) => !ids.has(n.id))
  edges.value = edges.value.filter((e) => !ids.has(e.source) && !ids.has(e.target))
  selection.value = { node: null, edge: null }
  focusCanvas()
}

function nodeName(id: string) {
  return nodes.value.find((n) => n.id === id)?.data.name ?? id
}

const portText = usePortText()

const PortLabel: FunctionalComponent<{ name: string }> = (p) =>
  p.name === 'in' || p.name === 'out' || portText.translated(p.name)
    ? h('span', { class: 'bp-port-name' }, [portText.name(p.name), h('code', { class: 'mono bp-raw' }, p.name)])
    : h('code', { class: 'mono' }, p.name)
PortLabel.props = ['name']

function endName(node: string, port: string | null | undefined) {
  return port ? t('blueprintEditor.edit.end', { node: nodeName(node), port: portText.name(port) }) : nodeName(node)
}

function edgeTitle(id: string) {
  const e = edges.value.find((x) => x.id === id)
  return e ? t('blueprintEditor.edgeFrom', { from: endName(e.source, e.sourceHandle), to: nodeName(e.target) }) : id
}

function selectEdge(id: string) {
  nodes.value = nodes.value.map((n) => (n.selected ? { ...n, selected: false } : n))
  edges.value = edges.value.map((e) => ({ ...e, selected: e.id === id }))
  selection.value = { node: null, edge: id }
}

function nodeIssueLine(id: string) {
  const errs = errorMap.value.nodes.get(id) ?? []
  if (errs.length) return errs.map((i) => issueText.error(i)).join(' · ')
  return (warningMap.value.nodes.get(id) ?? []).map((w) => issueText.warning(w)).join(' · ')
}

const connectTargets = computed(() => {
  const from = selectedNode.value
  if (!from || readonly.value) return []
  const out = ports.value(from.id)?.outputs ?? []
  const list: { value: string; label: string }[] = []
  for (const o of out) {
    for (const n of nodes.value) {
      if (n.id === from.id) continue
      for (const i of ports.value(n.id)?.inputs ?? []) {
        const conn = { source: from.id, sourceHandle: o.name, target: n.id, targetHandle: i.name }
        if (edges.value.some((e) => e.source === conn.source && e.sourceHandle === conn.sourceHandle && e.target === conn.target)) continue
        if (connectionProblem(conn, edges.value, ports.value, { replace: true, events: events.value })) continue
        list.push({ value: JSON.stringify(conn), label: `${portText.name(o.name)} → ${nodeName(n.id)}` })
      }
    }
  }
  return list
})

function connectFromInspector(e: Event) {
  const el = e.target as HTMLSelectElement
  if (el.value) onConnect(JSON.parse(el.value) as Connection)
  el.value = ''
}

function nodeDescError(i: Issue): string {
  if (i.code === 'too_long') return t('blueprintEditor.nodeDescriptionTooLong', { n: nodeDescLimit.value })
  if (i.code === 'invalid_chars') return t('blueprintEditor.nodeDescriptionInvalidChars')
  return issueText.error(i)
}

function errorNotice(err: unknown, fallback: string): Notice {
  if (statusOf(err) === 404) return { tone: 'tone-red', text: t('blueprints.reason.gone') }
  if (statusOf(err) === 503) return { tone: 'tone-red', text: t('common.unavailable') }
  return { tone: 'tone-red', text: fallback }
}

function turnedOffText(list: BlueprintTurnedOff[]) {
  const items = list.map((x) =>
    t(x.field === 'image_storage' ? 'blueprintEditor.turnedOffStorage' : 'blueprintEditor.turnedOffItem', { item: t(`blueprintTerms.grant.${x.field}`) }),
  )
  return t('blueprintEditor.turnedOff', { items: [...new Set(items)].join(t('blueprintTerms.listSep')) })
}

function openCommit() {
  if (!canManage.value || blockedByInput()) return
  notice.value = null
  commitOpen.value = true
}

function onCommitted(r: Committed) {
  refused.value = {}
  check.reset()
  const off = Object.values(r.turnedOff).flat()
  const notes = [
    ...(off.length ? [turnedOffText(off)] : []),
    ...(checked.value.warnings.length ? [t('blueprintEditor.warningsFound', { n: checked.value.warnings.length })] : []),
  ]
  if (notes.length) notice.value = { tone: 'tone-warning', text: notes.join(' ') }
}

const refused = shallowRef<Record<string, BlueprintIssues>>({})
watch(() => check.result.value, () => (refused.value = {}))

function onCommitInvalid(issues: Record<string, BlueprintIssues>) {
  refused.value = issues
  check.retry()
  if (issues[key.value]?.errors?.length) notice.value = { tone: 'tone-red', text: '', issues: 'blueprintCommit.errorsHere' }
}

async function focusPath(path: string): Promise<boolean> {
  await nextTick()
  await nextTick()
  const root = inspectorEl()
  if (!root) return false
  const marks = [...root.querySelectorAll<HTMLElement>('[data-issue-path]')]
  const mark =
    marks.find((m) => m.dataset.issuePath === path) ??
    marks
      .filter((m) => path.startsWith(`${m.dataset.issuePath}/`))
      .sort((a, b) => (b.dataset.issuePath ?? '').length - (a.dataset.issuePath ?? '').length)[0]
  if (!mark) return false
  const field = mark.tabIndex === -1 && mark.tagName === 'LI'
    ? mark
    : mark.closest('.rg-field, fieldset, .bp-question, .bp-switch-row, .bp-group')?.querySelector<HTMLElement>('input, select, textarea, [contenteditable="true"], button')
  if (!field) return false
  field.scrollIntoView?.({ block: 'center' })
  field.focus({ preventScroll: true })
  return true
}

async function revealFirst(errors: readonly BlueprintProblem[]): Promise<boolean> {
  const loc = errors[0]?.location ?? ''
  const edge = /^edges\/([^/]+)\/([^/]+)$/.exec(loc)
  if (edge) {
    const id = edgeId(edge[1], edge[2])
    if (!edges.value.some((e) => e.id === id)) return false
    selectEdge(id)
    return true
  }
  const node = /^nodes\/([^/]+)(?:\/(.+))?$/.exec(loc)
  if (!node || !nodes.value.some((n) => n.id === node[1])) return false
  select(node[1])
  if (node[2]) {
    reveal.value = { path: node[2], n: (reveal.value?.n ?? 0) + 1 }
    if (await focusPath(node[2])) return true
  }
  await focusFirstInvalid()
  return true
}

function openBlueprint(k: string) {
  void router.push(k === MAIN_KEY ? `/groups/${groupId.value}/blueprints` : `/groups/${groupId.value}/blueprints/${k}`)
}

// 冲突面板里点一条：不带位置的是蓝图本身（名字、文件夹），打开那张就行
function onConflictOpen(k: string, location?: string) {
  if (location === undefined) {
    if (k !== key.value) openBlueprint(k)
    return
  }
  void onCommitOpen(k, location)
}

async function onCommitOpen(k: string, location?: string) {
  if (k !== key.value) {
    pendingReveal = { key: k, location }
    openBlueprint(k)
    return
  }
  // 拒绝提交时服务器给的错误最准；检查重跑回来前先用它
  const all = refused.value[k]?.errors?.length ? refused.value[k].errors : checked.value.errors
  const errors = location ? [...(all ?? []).filter((e) => e.location === location), { code: '', location }] : (all ?? [])
  if (!(await revealFirst(errors))) openIssues()
}

async function patch(body: UpdateBlueprintInputBody): Promise<unknown> {
  const id = blueprintId.value
  if (!id || !canManage.value) return null
  const field = Object.keys(body)[0] as keyof UpdateBlueprintInputBody
  patching.value = field
  notice.value = null
  settingError.value = null
  try {
    const next = unwrap(await updateBlueprint({ path: { group_id: groupId.value, blueprint_id: id }, body }))
    const list = ws.list?.blueprints ?? []
    const i = list.findIndex((b) => b.id === id)
    if (i >= 0) list[i] = { ...list[i], description: next.description, debug_until: next.debug_until }
    now.value = Date.now()
    return null
  } catch (err) {
    if (field !== 'description') {
      notice.value = errorNotice(err, t('blueprintEditor.settingFailed'))
      settingError.value = notice.value.text
    }
    return err
  } finally {
    patching.value = null
  }
}

const TRACE_PAGE_SIZE = 50

let dryRunGeneration = 0

function openDryRun() {
  if (!dryRunning.value) {
    dryRunError.value = null
    dryRunFields.value = []
  }
  dryRunOpen.value = true
}

function clearDryRun() {
  dryResult.value = null
  dryDrawerOpen.value = false
  highlighted.value = null
}

let dryAbort: AbortController | null = null

function cancelDryRun() {
  if (!dryRunning.value) return
  dryAbort?.abort()
  dryAbort = null
  dryRunGeneration++
  dryRunning.value = false
}

function dryRunErrorText(err: unknown): string {
  const reason = err instanceof HttpError ? err.reason : null
  const status = statusOf(err)
  if (reason === 'sample_not_found') return t('blueprintEditor.dryRun.error.notFound')
  if (reason === 'sample_invalid' && !isMain.value) return t('blueprintEditor.dryRun.error.sampleEvent')
  if (reason === 'sample_invalid' || (status === 422 && reason === 'invalid_input')) return t('blueprintEditor.dryRun.error.invalid')
  if (status === 413) return t('blueprintEditor.dryRun.error.tooLarge')
  if (reason === 'dry_run_rate_limited' || status === 429) {
    const n = err instanceof HttpError ? err.retryAfter : null
    return n ? t('blueprintEditor.dryRun.error.rateLimited', { n }) : t('blueprintEditor.dryRun.error.rateLimitedSoon')
  }
  if (reason === 'dry_run_unavailable' || status === 503) return t('blueprintEditor.dryRun.error.unavailable')
  if (status === 404) return t('blueprints.reason.gone')
  return t('blueprintEditor.dryRun.error.failed')
}

async function runDryRun(sample: DryRunSample, images: string[], runAt?: number, inputs?: Record<string, Input>) {
  if (!entry.value || dryRunning.value) return
  const gen = ++dryRunGeneration
  const abort = new AbortController()
  dryAbort = abort
  const graph = flowToGraph(nodes.value, edges.value, schema.value)
  const body = ws.toBody()
  const graphs = Object.fromEntries(Object.entries(ws.view).map(([k, b]) => [k, b.graph]))
  const sent = liveKey.value
  dryRunning.value = true
  dryRunError.value = null
  dryRunFields.value = []
  try {
    const r = unwrap(
      await runBlueprintDryRun({
        path: { group_id: groupId.value },
        body: { ...body, target: key.value, sample, ...(images.length ? { images } : {}), ...(runAt ? { run_at: runAt } : {}), ...(inputs && !isMain.value ? { inputs } : {}) },
        signal: abort.signal,
      }),
    )
    if (gen !== dryRunGeneration) return
    if (liveKey.value !== sent) {
      notice.value = { tone: 'tone-warning', text: t('blueprintEditor.dryRun.stale') }
      return
    }
    dryResult.value = { trace: r.trace, graph, graphs, key: sent }
    highlighted.value = null
    dryRunOpen.value = false
    dryDrawerOpen.value = true
    message.success(t('blueprintEditor.dryRun.done'))
  } catch (err) {
    if (gen !== dryRunGeneration) return
    if (err instanceof HttpError && err.reason === 'graph_invalid') {
      dryRunOpen.value = false
      if (liveKey.value !== sent) notice.value = { tone: 'tone-warning', text: t('blueprintEditor.dryRun.stale') }
      else {
        check.retry()
        notice.value = { tone: 'tone-red', text: '', issues: 'blueprintEditor.dryRun.error.graphInvalid' }
      }
      return
    }
    const text = dryRunErrorText(err)
    if (err instanceof HttpError && err.status === 422) {
      dryRunFields.value = err.errors
      dryRunOpen.value = true
    }
    if (err instanceof HttpError && err.reason === 'sample_not_found') dryDialog.value?.refresh()
    if (dryRunOpen.value) dryRunError.value = text
    else notice.value = { tone: statusOf(err) === 429 ? 'tone-warning' : 'tone-red', text }
  } finally {
    if (gen === dryRunGeneration) {
      dryRunning.value = false
      dryAbort = null
    }
  }
}

function canvasCover() {
  const stage = work.value?.querySelector<HTMLElement>('.bp-canvas')
  if (!stage) return 0
  const right = stage.getBoundingClientRect().right
  const over = (el: Element | null | undefined) => (el ? Math.max(0, right - el.getBoundingClientRect().left) : 0)
  return Math.max(inspectorOpen.value ? over(inspectorEl()) : 0, dryDrawerOpen.value ? over(document.querySelector('.dr-drawer')) : 0)
}

function locateStep(id: string) {
  highlighted.value = id
  canvas.value?.keepVisible?.(id, canvasCover())
}

let tracesGeneration = 0

function openSettings() {
  settingError.value = null
  settingsOpen.value = true
}

function openMainDisabled() {
  openSettings()
  void settingsDrawer.value?.focusMainDisabled()
}

function descriptionError(err: unknown) {
  for (const f of err instanceof HttpError ? err.errors : []) {
    if (f.location.replace(/^body\./, '') !== 'description') continue
    if (f.message === 'too_long') return t('blueprintEditor.descriptionTooLong', { n: descLimit.value })
    if (f.message === 'invalid_chars') return t('blueprintEditor.descriptionInvalid')
    return t('blueprints.field.invalid')
  }
  return errorNotice(err, t('blueprintEditor.settingFailed')).text
}

// 没提交过的蓝图还没有蓝图行，简介先放进工作区，第一次提交时随蓝图一起建
async function saveDescription() {
  if (!descChanged.value || patching.value === 'description') return
  descError.value = null
  const text = descDraft.value.trim()
  if (!blueprintId.value) {
    ws.setBlueprint(key.value, { description: text })
    descDraft.value = text
    message.success(t('blueprintEditor.descriptionSaved'))
    return
  }
  const err = await patch({ description: text })
  if (err) {
    descError.value = descriptionError(err)
    return
  }
  descDraft.value = description.value
  message.success(t('blueprintEditor.descriptionSaved'))
}

function revertDescription() {
  descDraft.value = description.value
  descError.value = null
}

async function loadTraces(opts?: { silent?: boolean }) {
  const id = blueprintId.value
  if (!id) return
  const gen = ++tracesGeneration
  const page = tracesPage.value
  if (opts?.silent) tracesRefreshing.value = true
  else tracesLoading.value = true
  try {
    const r = unwrap(await listBlueprintTraces({ path: { group_id: groupId.value, blueprint_id: id }, query: { page, limit: TRACE_PAGE_SIZE } }))
    if (gen !== tracesGeneration) return
    const last = Math.max(1, Math.ceil(r.total / TRACE_PAGE_SIZE))
    if (!r.items?.length && page > last) {
      tracesPage.value = last
      void loadTraces()
      return
    }
    traces.value = r.items ?? []
    tracesTotal.value = r.total
    tracesError.value = null
  } catch (err) {
    if (gen === tracesGeneration) tracesError.value = statusOf(err)
  } finally {
    if (gen === tracesGeneration) {
      tracesLoading.value = false
      tracesRefreshing.value = false
    }
  }
}

function openTraces() {
  if (!blueprintId.value) return
  tracesOpen.value = true
  openedTrace.value = null
  traceNotice.value = null
  tracesPage.value = 1
  traces.value = null
  void loadTraces()
}

function turnTracesPage(n: number) {
  tracesPage.value = n
  void loadTraces()
}

// 只缓存取到的和确定已清理的（null）；取图失败不缓存，下次再打开还会重试
const commitGraphs = new Map<number, Record<string, Graph> | null>()

// 临时执行日志不带图：按它记下的提交去取当时的整套图（子蓝图帧也要）；提交已被清理（404）就没有图可画，其它失败照常抛出
async function graphsAt(trace: Trace): Promise<Record<string, Graph> | null> {
  if (trace.commit === null) return null
  const cached = commitGraphs.get(trace.commit)
  if (cached !== undefined) return cached
  try {
    const c = unwrap(await getBlueprintCommit({ path: { group_id: groupId.value, commit_id: trace.commit } }))
    const graphs = Object.fromEntries((c.blueprints ?? []).map((b) => [b.key, b.graph]))
    commitGraphs.set(trace.commit, graphs)
    return graphs
  } catch (err) {
    if (statusOf(err) !== 404) throw err
    commitGraphs.set(trace.commit, null)
    return null
  }
}

async function openTrace(id: string) {
  traceNotice.value = null
  traceLoading.value = id
  try {
    const { trace } = unwrap(await getBlueprintTrace({ path: { group_id: groupId.value, blueprint_id: blueprintId.value, trace_id: id } }))
    let graphs: Record<string, Graph> | null = null
    let graphState: GraphState | null = null
    try {
      graphs = await graphsAt(trace)
      if (!graphs?.[trace.main.blueprint.key]) graphState = 'gone'
    } catch {
      graphState = 'failed'
    }
    if (graphState === 'gone' && trace.commit !== null) traceNotice.value = t('blueprintEditor.versionGone')
    else if (graphState === 'failed') traceNotice.value = t('common.loadFailed')
    openedTrace.value = { trace, graph: graphs?.[trace.main.blueprint.key] ?? null, graphs: graphs ?? {}, graphState }
  } catch (err) {
    traceNotice.value = statusOf(err) === 404 ? t('blueprintEditor.traceExpired') : t('common.loadFailed')
    if (statusOf(err) === 404) void loadTraces()
  } finally {
    traceLoading.value = null
  }
}

const TRACE_POLL_MS = 5_000
let tracesPoll: ReturnType<typeof setInterval> | undefined

function pollTraces() {
  tracesTick.value++
  if (document.hidden || tracesLoading.value) return
  void loadTraces({ silent: true })
}

function restartTracesPoll() {
  clearInterval(tracesPoll)
  tracesTick.value++
  tracesPoll = setInterval(pollTraces, TRACE_POLL_MS)
}

function refreshTracesNow() {
  if (tracesLoading.value) return
  void loadTraces({ silent: true })
  restartTracesPoll()
}

async function askClearTraces() {
  try {
    const ok = await confirm({
      tone: 'danger',
      title: t('blueprintEditor.tracesClearTitle'),
      content: t('blueprintEditor.tracesClearConfirm'),
      positiveText: t('blueprintEditor.tracesClear'),
      action: async () => {
        const { response } = await clearBlueprintTraces({ path: { group_id: groupId.value, blueprint_id: blueprintId.value } })
        if (response?.status !== 204) throw new HttpError(response?.status ?? 0)
      },
    })
    if (!ok) return
  } catch (err) {
    traceNotice.value = errorNotice(err, t('common.actionFailed')).text
    return
  }
  message.success(t('blueprintEditor.tracesCleared'))
  tracesPage.value = 1
  void loadTraces()
  restartTracesPoll()
}

watch([tracesOpen, openedTrace], ([open, opened], [, wasOpened]) => {
  clearInterval(tracesPoll)
  tracesPoll = undefined
  if (!open || opened) return
  if (wasOpened) void loadTraces({ silent: true })
  restartTracesPoll()
})

// 失败的那一步可能在别的蓝图里（主蓝图那份临时执行日志里调用到的子蓝图）
function traceNodeName(id: string | null, blueprint?: string | null) {
  if (!id) return null
  if (blueprint && blueprint !== key.value) {
    const b = ws.view[blueprint] as WorkspaceBlueprint | undefined
    const name = b?.graph.nodes?.find((n) => n.id === id)?.name || id
    return t('trace.inBlueprint', { blueprint: blueprint === MAIN_KEY ? t('blueprintEditor.mainName') : (b?.name ?? blueprint), node: name })
  }
  return nodes.value.find((n) => n.id === id)?.data.name ?? id
}

async function retryTraceGraph() {
  const o = openedTrace.value
  if (!o) return
  try {
    const graphs = await graphsAt(o.trace)
    if (openedTrace.value !== o) return
    const graph = graphs?.[o.trace.main.blueprint.key] ?? null
    openedTrace.value = { ...o, graph, graphs: graphs ?? {}, graphState: graph ? null : 'gone' }
    traceNotice.value = graph ? null : t('blueprintEditor.versionGone')
  } catch {
    // 还是取不到，留在「取图失败」
  }
}

const narrowQuery = typeof window !== 'undefined' && window.matchMedia ? window.matchMedia('(max-width: 650px)') : null
const narrow = ref(!!narrowQuery?.matches)
const onNarrow = (e: MediaQueryListEvent) => (narrow.value = e.matches)
narrowQuery?.addEventListener?.('change', onNarrow)
onBeforeUnmount(() => narrowQuery?.removeEventListener?.('change', onNarrow))

let describer: MutationObserver | null = null
watch(
  () => work.value,
  (el) => {
    describer?.disconnect()
    describer = null
    if (!el || typeof MutationObserver === 'undefined') return
    linkDescriptions(el)
    describer = new MutationObserver(() => {
      linkDescriptions(el)
    })
    describer.observe(el, { childList: true, subtree: true, characterData: true })
  },
  { flush: 'post' },
)
onBeforeUnmount(() => describer?.disconnect())

let timer: ReturnType<typeof setInterval> | undefined
const onStorage = (e: StorageEvent) => void ws.onStorage(e)
onMounted(() => {
  timer = setInterval(() => (now.value = Date.now()), 60_000)
  document.addEventListener('keydown', onKeydown)
  window.addEventListener('storage', onStorage)
})
onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKeydown)
  window.removeEventListener('storage', onStorage)
  dryAbort?.abort()
  clearInterval(timer)
  clearInterval(tracesPoll)
})

watch([groupId, userId], () => void load(), { immediate: true })
</script>

<template>
  <div class="bp-page">
    <section
      v-if="baseGone"
      class="rg-state tone-warning bp-base-gone"
      role="alert"
      data-testid="editor-base-gone"
    >
      <AppIcon
        name="history"
        :size="22"
      />
      <h2>{{ t('blueprintEditor.baseGone.title') }}</h2>
      <p>{{ ws.dirty ? t('blueprintEditor.baseGone.desc', { n: ws.changedKeys.length }) : t('blueprintEditor.baseGone.descClean') }}</p>
      <p
        v-if="notice"
        class="error"
        data-testid="base-gone-error"
      >
        {{ noticeText }}
      </p>
      <span class="bp-base-gone-actions">
        <NButton
          v-if="ws.dirty"
          size="small"
          class="rg-subtle"
          data-testid="base-gone-download"
          @click="ws.downloadChanges()"
        >
          <AppIcon
            name="download"
            :size="13"
          />{{ t('blueprintEditor.baseGone.download') }}
        </NButton>
        <NButton
          size="small"
          :type="ws.dirty ? 'error' : 'primary'"
          :ghost="ws.dirty"
          :loading="leavingGone"
          data-testid="base-gone-discard"
          @click="leaveBaseGone"
        >
          {{ ws.dirty ? t('blueprintEditor.baseGone.discard') : t('blueprintEditor.baseGone.reload') }}
        </NButton>
      </span>
    </section>

    <section
      v-else-if="loadError === 404 || loadError === 403"
      class="rg-state"
      data-testid="editor-not-found"
    >
      <AppIcon
        name="search"
        :size="22"
      />
      <h2>{{ t('common.notFound') }}</h2>
      <p>{{ t('blueprintEditor.notFoundDesc') }}</p>
      <RouterLink
        :to="`/groups/${groupId}/blueprints`"
        class="rg-link"
      >{{ t('blueprintEditor.back') }}<AppIcon
        name="arrow"
        :size="13"
      /></RouterLink>
    </section>

    <section
      v-else-if="loadError !== null"
      class="rg-state tone-red"
      role="alert"
      data-testid="editor-load-error"
    >
      <AppIcon
        name="warn"
        :size="22"
      />
      <h2>{{ loadError === 503 ? t('common.unavailable') : t('blueprintEditor.loadFailed') }}</h2>
      <NButton
        size="small"
        :loading="ws.status === 'loading'"
        @click="load"
      >
        {{ t('common.retry') }}
      </NButton>
    </section>

    <section
      v-else-if="!entry || !options"
      class="rg-state"
      :aria-busy="true"
    >
      <NSpin size="small" />
    </section>

    <template v-else>
      <div
        v-if="mainDisabled"
        class="rg-notice tone-red"
        role="status"
        data-testid="main-disabled-banner"
      >
        <AppIcon
          name="warn"
          :size="16"
        /><span>{{ t('blueprintEditor.mainDisabledBanner') }}</span>
        <NButton
          v-if="canManage"
          size="tiny"
          class="rg-subtle"
          data-testid="main-disabled-open"
          @click="openMainDisabled"
        >
          {{ t('blueprintEditor.mainDisabledOpen') }}
        </NButton>
      </div>
      <header
        class="bp-head"
      >
        <div class="bp-title">
          <p class="bp-eyebrow mono">
            <span>04</span><i
              class="sep"
              aria-hidden="true"
            >◆</i>
            <RouterLink
              :to="`/groups/${groupId}/blueprints`"
              class="bp-crumb"
            >{{ t('blueprintEditor.section') }}</RouterLink>
          </p>
          <div class="bp-title-row">
            <h1 data-testid="editor-title">
              {{ title }}
            </h1>
            <div
              class="bp-version"
              data-testid="version-strip"
            >
              <span
                v-if="uncommitted"
                class="badge tone-warning"
                data-testid="version-state"
              >{{ t('blueprintEditor.uncommitted') }}</span>
              <span
                v-else-if="ws.base === null"
                class="badge"
                data-testid="version-state"
              >{{ t('blueprintEditor.neverCommitted') }}</span>
              <span
                v-else
                class="badge tone-good"
                data-testid="version-state"
              ><i class="dot" />{{ t('blueprintEditor.committed') }}</span>
            </div>
          </div>
          <p
            v-if="description"
            class="bp-summary"
            :title="description"
            data-testid="editor-description"
          >
            {{ description }}
          </p>
          <p class="bp-meta">
            <span
              v-if="!isMain && item?.signature.event"
              class="badge"
              data-testid="editor-event"
            >{{ t(`blueprintTerms.event.${item.signature.event}`) }}</span>
            <span
              v-if="ws.head"
              class="muted"
              data-testid="editor-head"
            >{{ t('blueprintEditor.headBy', { name: rootName(ws.head.committed_by), time: dateTime(ws.head.created_at) }) }}</span>
          </p>
        </div>

        <div class="bp-bar">
          <div class="bp-settings">
            <span
              v-if="debugLeft > 0"
              class="badge tone-warning mono"
              data-testid="debug-badge"
            >{{ t('blueprintEditor.debugBadge', { time: duration(debugLeft) }) }}</span>
            <span
              v-if="canManage"
              class="bp-tool-group"
              role="group"
              :aria-label="t('blueprintEditor.edit.group')"
            >
              <button
                type="button"
                class="bp-tool"
                :disabled="!canUndo"
                :aria-label="t('blueprintEditor.edit.undo')"
                :title="t('blueprintEditor.edit.undoKey')"
                data-testid="undo"
                @click="undo"
              >
                <AppIcon
                  name="undo"
                  :size="14"
                />
              </button>
              <button
                type="button"
                class="bp-tool"
                :disabled="!canRedo"
                :aria-label="t('blueprintEditor.edit.redo')"
                :title="t('blueprintEditor.edit.redoKey')"
                data-testid="redo"
                @click="redo"
              >
                <AppIcon
                  name="redo"
                  :size="14"
                />
              </button>
            </span>
            <button
              type="button"
              class="bp-tool"
              :aria-label="t('blueprintEditor.edit.shortcuts')"
              :title="t('blueprintEditor.edit.shortcuts')"
              data-testid="open-shortcuts"
              @click="shortcutsOpen = true"
            >
              <AppIcon
                name="keyboard"
                :size="14"
              />
            </button>
            <NButton
              size="small"
              class="rg-subtle"
              data-testid="open-settings"
              @click="openSettings"
            >
              <AppIcon
                name="settings"
                :size="14"
              />{{ t('blueprintEditor.settings') }}
            </NButton>
            <NButton
              size="small"
              class="rg-subtle"
              :disabled="!blueprintId"
              :title="blueprintId ? undefined : t('blueprintEditor.needsCommit')"
              data-testid="open-traces"
              @click="openTraces"
            >
              <AppIcon
                name="lines"
                :size="14"
              />{{ t('blueprintEditor.traces') }}
            </NButton>
            <NButton
              v-if="canManage"
              size="small"
              class="rg-subtle bp-dry-open"
              :class="{ busy: dryRunning }"
              :aria-busy="dryRunning"
              data-testid="open-dry-run"
              @click="openDryRun"
            >
              <NSpin
                v-if="dryRunning"
                :size="12"
                class="bp-dry-spin"
              /><AppIcon
                v-else
                name="bolt"
                :size="14"
              />{{
                dryRunning ? t('blueprintEditor.dryRun.running') : t('blueprintEditor.dryRun.open')
              }}
            </NButton>
            <template v-if="dryResult">
              <NButton
                size="small"
                class="rg-subtle"
                data-testid="dry-run-result"
                @click="dryDrawerOpen = true"
              >
                <AppIcon
                  name="bolt"
                  :size="14"
                />{{ t('blueprintEditor.edit.dryResult') }}
                <span
                  v-if="dryStale"
                  class="badge compact tone-warning"
                  data-testid="dry-run-result-stale"
                >{{ t('blueprintEditor.dryRun.staleBadge') }}</span>
              </NButton>
              <NButton
                size="small"
                class="rg-subtle"
                data-testid="dry-run-clear-marks"
                @click="clearDryRun"
              >
                <AppIcon
                  name="cross"
                  :size="12"
                />{{ t('blueprintEditor.dryRun.clear') }}
              </NButton>
            </template>
            <NButton
              v-if="canManage && ws.status === 'ready'"
              size="small"
              class="rg-subtle"
              data-testid="open-import"
              @click="importOpen = true"
            >
              <AppIcon
                name="upload"
                :size="14"
              />{{ t('blueprintImport.open') }}
            </NButton>
            <NButton
              size="small"
              class="rg-subtle"
              :disabled="ws.base === null"
              :title="ws.base === null ? t('blueprintExport.never') : t('blueprintExport.title.group')"
              data-testid="open-export-group"
              @click="openExport('group')"
            >
              <AppIcon
                name="download"
                :size="14"
              />{{ t('blueprintExport.openGroup') }}
            </NButton>
            <NButton
              v-if="canManage"
              size="small"
              type="primary"
              :disabled="!ws.dirty"
              :title="ws.dirty ? t('blueprintEditor.commitCount', { n: ws.changedKeys.length }) : undefined"
              data-testid="commit"
              @click="openCommit"
            >
              {{ t('blueprintCommit.open') }}
            </NButton>
          </div>
        </div>
      </header>

      <div
        v-if="!canManage"
        class="rg-notice"
        role="status"
        data-testid="readonly-notice"
      >
        <AppIcon
          name="lock"
          :size="16"
        /><span>{{ t('blueprintEditor.readonly') }}</span>
      </div>
      <div
        v-if="notice"
        class="rg-notice"
        :class="notice.tone"
        role="alert"
        data-testid="editor-notice"
      >
        <AppIcon
          :name="notice.tone === 'tone-good' ? 'check' : 'warn'"
          :size="16"
        />
        <span>{{ noticeText }}</span>
        <button
          type="button"
          class="bp-notice-close"
          :aria-label="t('common.close')"
          data-testid="notice-close"
          @click="notice = null"
        >
          <AppIcon
            name="cross"
            :size="13"
          />
        </button>
      </div>

      <div
        v-if="pendingImport && !isMain"
        class="rg-notice tone-warning"
        role="status"
        data-testid="placing-elsewhere"
      >
        <AppIcon
          name="branch"
          :size="16"
        /><span>{{ t('blueprintImport.placeOnMain') }}</span>
        <NButton
          size="tiny"
          class="rg-subtle"
          data-testid="placing-go-main"
          @click="openBlueprint(MAIN_KEY)"
        >
          {{ t('blueprintImport.goMain') }}
        </NButton>
        <NButton
          size="tiny"
          class="rg-subtle"
          data-testid="placing-abandon"
          @click="abandonImport()"
        >
          {{ t('blueprintImport.placeCancel') }}
        </NButton>
      </div>
      <div
        v-if="placedNote && isMain"
        class="rg-notice tone-good"
        role="status"
        data-testid="placed-notice"
      >
        <AppIcon
          name="check"
          :size="16"
        /><span>{{ placedNote }}</span>
        <button
          type="button"
          class="bp-notice-close"
          :aria-label="t('common.close')"
          data-testid="placed-close"
          @click="closePlaced"
        >
          <AppIcon
            name="cross"
            :size="13"
          />
        </button>
      </div>

      <ConflictMarkers
        v-if="canManage"
        @open="onConflictOpen"
      />

      <div
        ref="work"
        class="bp-work"
        :class="{ inspecting: inspectorOpen, 'no-palette': readonly }"
        @keydown="onWorkKeydown"
        @focusout="history.seal()"
      >
        <aside
          v-if="!readonly"
          class="bp-palette"
          :aria-label="t('blueprintEditor.palette')"
        >
          <div class="bp-panel-head">
            <h2>{{ t('blueprintEditor.palette') }}</h2>
          </div>
          <div class="bp-palette-body">
            <label class="rg-search bp-palette-search">
              <AppIcon
                name="search"
                :size="13"
              />
              <input
                v-model="paletteQuery"
                :aria-label="t('blueprintEditor.paletteSearch')"
                :placeholder="t('blueprintEditor.paletteSearch')"
              >
            </label>
            <p class="bp-hint bp-palette-hint-wide">
              {{ t('blueprintEditor.paletteHint') }}
            </p>
            <p class="bp-hint bp-palette-hint-touch">
              {{ t('blueprintEditor.paletteHintTouch') }}
            </p>
            <div class="bp-palette-groups">
              <section
                v-if="paletteSubs && (paletteSubs.length || !paletteQuery.trim())"
                class="bp-palette-group"
                data-testid="palette-subs"
              >
                <h3>{{ t('blueprintEditor.paletteSubs') }}</h3>
                <template
                  v-for="g in paletteFolders"
                  :key="g.key ?? ''"
                >
                  <h4
                    v-if="g.heading"
                    class="bp-palette-folder"
                    :data-testid="g.key !== null ? `palette-folder-${g.key}` : 'palette-unfiled'"
                  >
                    <AppIcon
                      v-if="g.key !== null"
                      name="folder"
                      :size="11"
                    />{{ g.key !== null ? g.name : t('blueprintTree.unfiled') }}
                  </h4>
                  <button
                    v-for="b in g.subs"
                    :key="b.key"
                    type="button"
                    class="bp-palette-item cat-action bp-palette-sub"
                    :draggable="canAdd()"
                    :disabled="!canAdd()"
                    :title="nodes.length >= nodeLimit ? paletteTitle(CALL_KIND as NodeKind) : t('blueprintEditor.paletteSubTitle', { name: b.name })"
                    :aria-label="t('blueprintEditor.paletteSubAdd', { name: b.name })"
                    :data-testid="`palette-sub-${b.key}`"
                    @click="addNode(CALL_KIND as NodeKind, undefined, b.key)"
                    @dragstart="onPaletteDrag($event, CALL_KIND as NodeKind, b.key)"
                    @dragend="dragCallee = undefined"
                  >
                    <AppIcon
                      :name="ICON.call_blueprint"
                      :size="13"
                    />
                    <span class="bp-palette-name">{{ b.name }}</span>
                  </button>
                </template>
                <button
                  v-if="!paletteSubs.length"
                  type="button"
                  class="bp-palette-new"
                  :disabled="subFull"
                  :title="subFull ? t('blueprintTree.full', { n: ws.list?.blueprint_limit ?? 0 }) : undefined"
                  data-testid="palette-new-sub"
                  @click="newSubFromPalette"
                >
                  <AppIcon
                    name="plus"
                    :size="13"
                  />{{ t('blueprintTree.new') }}
                </button>
              </section>
              <section
                v-for="g in palette"
                :key="g.cat"
                class="bp-palette-group"
              >
                <h3>{{ t(`blueprintTerms.category.${g.cat}`) }}</h3>
                <button
                  v-for="k in g.kinds"
                  :key="k"
                  type="button"
                  class="bp-palette-item"
                  :class="`cat-${CATEGORY[k]}`"
                  :draggable="canAdd()"
                  :disabled="!canAdd()"
                  :title="paletteTitle(k)"
                  :aria-label="t('blueprintEditor.add', { kind: t(`blueprintTerms.kind.${k}`) })"
                  :data-testid="`palette-${k}`"
                  @click="addNode(k)"
                  @dragstart="onPaletteDrag($event, k)"
                >
                  <AppIcon
                    :name="ICON[k]"
                    :size="13"
                  />
                  <span class="bp-palette-name">{{ t(`blueprintTerms.kind.${k}`) }}</span>
                  <code class="mono">{{ k }}</code>
                </button>
              </section>
              <p
                v-if="!palette.length && !paletteSubs?.length"
                class="bp-hint"
              >
                {{ t('blueprintEditor.paletteNoMatch') }}
              </p>
            </div>
          </div>
        </aside>

        <div
          class="bp-stage"
          :class="{ halted: mainDisabled }"
        >
          <BlueprintCanvas
            ref="canvas"
            v-model:nodes="nodes"
            v-model:edges="edges"
            :readonly="readonly"
            :ports="ports"
            :kind-ports="newPorts"
            :unreachable="unreachable"
            :node-events="events"
            :edge-errors="edgeErrors"
            :edge-warnings="edgeWarnings"
            :walked-nodes="walkedNodeMap"
            :walked-edges="walkedEdgeSet"
            :label="title"
            :highlight="highlighted"
            :cover="canvasCover"
            :placing="placing"
            @place="onPlace"
            @cancel-place="abandonImport()"
            @connect="onConnect"
            @drag-end="history.seal()"
            @select="(s) => (selection = s)"
            @drop-kind="onDropKind"
          />
          <div
            v-if="(picked.length > 1 && !readonly) || exportPicked.length"
            class="bp-multi"
            role="toolbar"
            :aria-label="t('blueprintEditor.edit.picked', { n: picked.length })"
            data-testid="multi-bar"
          >
            <span>{{ t('blueprintEditor.edit.picked', { n: Math.max(picked.length, exportPicked.length) }) }}</span>
            <NButton
              v-if="exportPicked.length"
              size="tiny"
              class="rg-subtle"
              :disabled="ws.base === null"
              data-testid="export-picked"
              @click="openExport('fragment')"
            >
              <AppIcon
                name="download"
                :size="12"
              />{{ t('blueprintExport.openFragment') }}
            </NButton>
            <NButton
              v-if="picked.length > 1 && !readonly"
              size="tiny"
              class="rg-danger"
              data-testid="delete-picked"
              @click="deletePicked"
            >
              <AppIcon
                name="trash"
                :size="12"
              />{{ t('blueprintEditor.edit.deletePicked') }}
            </NButton>
          </div>
          <p
            v-if="check.failed.value && !readonly"
            class="bp-check-failed"
            role="alert"
            data-testid="check-failed"
          >
            <AppIcon
              name="warn"
              :size="12"
            />{{ t('blueprintEditor.checkFailed') }}
            <button
              type="button"
              class="rg-link"
              data-testid="check-retry"
              @click="check.retry()"
            >
              {{ t('blueprintEditor.checkRetry') }}
            </button>
          </p>
          <p
            v-else-if="check.refused.value && !readonly"
            class="bp-check-failed"
            role="alert"
            data-testid="check-refused"
          >
            <AppIcon
              name="warn"
              :size="12"
            />{{ t('blueprintEditor.checkRefused', { reason: check.refused.value.map(refusalText).join(t('blueprintTerms.listSep')) }) }}
          </p>
          <button
            v-if="issueCount && !issuesOpen"
            type="button"
            class="bp-issues-chip"
            :class="errorCount ? 'tone-red' : 'tone-warning'"
            data-testid="open-issues"
            @click="openIssues"
          >
            <AppIcon
              :name="errorCount ? 'cross' : 'warn'"
              :size="12"
            />{{ t('blueprintEditor.issuesOpen', { n: issueCount }) }}
          </button>
        </div>

        <NDrawer
          :show="inspectorOpen"
          :to="work ?? undefined"
          :width="narrow ? undefined : 'var(--bp-drawer-w)'"
          :height="narrow ? '55%' : undefined"
          :placement="narrow ? 'bottom' : 'right'"
          class="bp-inspector"
          :aria-label="t('blueprintEditor.inspector')"
          data-testid="inspector"
          :show-mask="false"
          :mask-closable="false"
          :block-scroll="false"
          :trap-focus="false"
          :auto-focus="false"
          :close-on-esc="false"
          @update:show="(v: boolean) => !v && closeInspector()"
        >
          <NDrawerContent
            closable
            :body-content-style="{ padding: 0 }"
          >
            <template #header>
              <span class="bp-traces-title">
                {{ t('blueprintEditor.inspector') }}
                <span
                  v-if="readonly && (selectedNode || selectedEdge)"
                  class="badge compact"
                >{{ t('blueprintEditor.readonlyField') }}</span>
              </span>
            </template>
            <div
              v-if="selectedNode"
              :key="selectedNode.id"
              class="bp-inspector-body"
              :data-testid="`inspector-${selectedNode.id}`"
            >
              <section class="bp-section">
                <p
                  class="bp-kind"
                  :class="`cat-${CATEGORY[selectedNode.type!]}`"
                >
                  <AppIcon
                    :name="ICON[selectedNode.type!]"
                    :size="13"
                  />
                  {{ t(`blueprintTerms.category.${CATEGORY[selectedNode.type!]}`) }} · {{ t(`blueprintTerms.kind.${selectedNode.type}`) }}
                </p>
                <h3 class="bp-node-title">
                  {{ selectedNode.data.name }}
                </h3>
                <p class="bp-desc">
                  {{ t(`blueprintTerms.kindDesc.${selectedNode.type}`) }}
                </p>
                <FieldIssues :codes="nodeLevelIssues" />
                <ul
                  v-if="listedWarnings.length"
                  class="bp-warnings"
                  data-testid="inspector-warnings"
                >
                  <li
                    v-for="(w, i) in listedWarnings"
                    :key="i"
                  >
                    <AppIcon
                      name="warn"
                      :size="12"
                    />{{ issueText.warning(w) }}
                  </li>
                </ul>
              </section>
              <ConflictMarkers
                v-if="canManage"
                :blueprint="key"
                :node="selectedNode.id"
              />
              <section class="bp-section">
                <h4>{{ t('blueprintEditor.nodeInfo') }}</h4>
                <dl class="bp-info">
                  <dt>{{ t('blueprintEditor.nodeId') }}</dt>
                  <dd class="mono">
                    {{ selectedNode.id }}
                  </dd>
                </dl>
                <label class="rg-field">
                  <span class="label">{{ t('blueprintEditor.nodeName') }}</span>
                  <input
                    class="rg-input"
                    :value="selectedNode.data.name"
                    :maxlength="options.limits.name"
                    :disabled="readonly"
                    :aria-invalid="selectedIssues.some((i) => i.path === 'name')"
                    data-testid="node-name"
                    @input="updateNode(selectedNode.id, { name: ($event.target as HTMLInputElement).value })"
                  >
                  <FieldIssues :codes="selectedIssues.filter((i) => i.path === 'name' || i.path === 'position')" />
                </label>
                <div class="rg-field">
                  <span class="bp-config-label">
                    <label
                      for="bp-node-description"
                      class="label"
                    >{{ t('blueprintEditor.nodeDescription') }}</label>
                    <span
                      class="mono bp-config-count"
                      :class="{ full: nodeDescLength >= nodeDescLimit }"
                      data-testid="node-description-count"
                    >{{
                      t('blueprintEditor.descriptionCount', { n: nodeDescLength, limit: nodeDescLimit })
                    }}</span>
                  </span>
                  <input
                    id="bp-node-description"
                    class="rg-input"
                    :value="selectedNode.data.description ?? ''"
                    :maxlength="nodeDescLimit"
                    :disabled="readonly"
                    :placeholder="readonly ? undefined : t('blueprintEditor.nodeDescriptionPlaceholder')"
                    :aria-invalid="nodeDescIssues.length > 0"
                    :aria-describedby="nodeDescIssues.length ? 'bp-node-description-issues' : undefined"
                    autocomplete="off"
                    data-testid="node-description"
                    @input="updateNode(selectedNode.id, { description: ($event.target as HTMLInputElement).value })"
                  >
                  <p
                    v-if="nodeDescIssues.length"
                    id="bp-node-description-issues"
                    class="error"
                    role="alert"
                    data-testid="node-description-issues"
                  >
                    {{ nodeDescIssues.map(nodeDescError).join(' · ') }}
                  </p>
                </div>
                <label class="rg-field">
                  <span class="label">{{ t('blueprintEditor.nodeRef') }}</span>
                  <input
                    class="rg-input mono"
                    :value="selectedNode.data.ref"
                    :maxlength="options.limits.ref"
                    :disabled="readonly"
                    :aria-invalid="selectedIssues.some((i) => i.path === 'ref')"
                    aria-describedby="bp-node-ref-hint"
                    spellcheck="false"
                    autocapitalize="off"
                    autocomplete="off"
                    data-testid="node-ref"
                    @input="editRef(selectedNode.id, ($event.target as HTMLInputElement).value)"
                    @change="endRefEdit"
                  >
                  <span
                    id="bp-node-ref-hint"
                    class="hint"
                  >{{ t('blueprintEditor.nodeRefHint') }}</span>
                  <FieldIssues
                    :codes="selectedIssues.filter((i) => i.path === 'ref')"
                    data-testid="node-ref-issues"
                  />
                </label>
              </section>
              <section class="bp-section">
                <h4>{{ t('blueprintEditor.params') }}</h4>
                <EventSourceInspector
                  v-if="selectedNode.type === 'event_source'"
                  :event="selectedNode.id"
                  :config="selectedNode.data.config as SourceConfig"
                  :events="options?.events"
                  :grants="options?.grants"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings"
                  :readonly="readonly"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                />
                <DecisionInspector
                  v-else-if="selectedNode.type === 'decision'"
                  :config="selectedNode.data.config as DecisionConfig"
                  :options="options"
                  :event="(selectedEvent ?? dryEvent) as EventKind"
                  :inputs="selectedNode.data.inputs"
                  :scope="scope"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings"
                  :readonly="readonly"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                  @update-inputs="(v) => updateNode(selectedNode!.id, { inputs: v })"
                />
                <SwitchInspector
                  v-else-if="selectedNode.type === 'switch'"
                  :config="selectedNode.data.config as unknown as SwitchConfig"
                  :options="options"
                  :event="selectedEvent"
                  :scope="scope"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings"
                  :readonly="readonly"
                  @update="(c) => updateNode(selectedNode!.id, { config: { ...c } })"
                />
                <QuickConditionInspector
                  v-else-if="selectedNode.type === 'quick_condition'"
                  :config="selectedNode.data.config as QuickConfig"
                  :options="options"
                  :event="events[selectedNode.id]"
                  :issues="selectedIssues"
                  :readonly="readonly"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                />
                <ConditionInspector
                  v-else-if="selectedNode.type === 'condition'"
                  :config="selectedNode.data.config as ConditionConfig"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings.filter((w) => w.path === 'config/expr')"
                  :scope="scope"
                  :options="options"
                  :event="selectedEvent"
                  :readonly="readonly"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                />
                <RecordSinkInspector
                  v-else-if="selectedNode.type === 'record_sink'"
                  :config="selectedNode.data.config as RecordConfig"
                  :grants="options?.grants"
                  :options="options"
                  :inputs="selectedNode.data.inputs"
                  :event="selectedEvent"
                  :scope="scope"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings"
                  :readonly="readonly"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                  @update-inputs="(v) => updateNode(selectedNode!.id, { inputs: v })"
                />
                <AddLabelsInspector
                  v-else-if="selectedNode.type === 'add_labels'"
                  :config="selectedNode.data.config as AddLabelsConfig"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings"
                  :readonly="readonly"
                  :max-labels="options.limits.labels_per_node"
                  :max-length="options.limits.label"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                />
                <ActionInspector
                  v-else-if="isActionKind(selectedNode.type)"
                  :kind="selectedNode.type"
                  :config="selectedNode.data.config"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings"
                  :scope="scope"
                  :readonly="readonly"
                  :max-seconds="options.limits.mute_seconds"
                  :limits="options.limits"
                  :admins="group.admins ?? []"
                  :options="options"
                  :inputs="selectedNode.data.inputs"
                  :event="selectedEvent"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                  @update-inputs="(v) => updateNode(selectedNode!.id, { inputs: v })"
                />
                <KVInspector
                  v-else-if="selectedNode.type === 'kv_read' || selectedNode.type === 'kv_write'"
                  :kind="selectedNode.type"
                  :config="selectedNode.data.config as Partial<KVConfig>"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings"
                  :scope="scope"
                  :readonly="readonly"
                  :limits="options.limits"
                  :options="options"
                  :event="selectedEvent"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                />
                <StartInspector
                  v-else-if="selectedNode.type === 'start'"
                  :config="selectedNode.data.config as StartConfig"
                  :options="options"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings"
                  :readonly="readonly"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                />
                <CallInspector
                  v-else-if="selectedNode.type === 'call_blueprint'"
                  :node-id="selectedNode.id"
                  :config="selectedNode.data.config as CallConfig"
                  :inputs="selectedNode.data.inputs"
                  :options="options"
                  :event="selectedEvent"
                  :scope="scope"
                  :issues="selectedIssues"
                  :warnings="selectedWarnings"
                  :readonly="readonly"
                  @update="(c) => updateNode(selectedNode!.id, { config: c })"
                  @update-inputs="(v) => updateNode(selectedNode!.id, { inputs: v })"
                  @open="openBlueprint"
                />
                <StopInspector
                  v-else
                  :issues="selectedIssues"
                />
              </section>
              <section class="bp-section">
                <h4>{{ t('blueprintEditor.ports') }}</h4>
                <dl class="bp-info">
                  <dt>{{ t('blueprintTerms.port.in') }}</dt>
                  <dd>
                    <template
                      v-for="(p, n) in selectedPorts.inputs"
                      :key="p"
                    >
                      {{ n ? ', ' : '' }}<PortLabel :name="p" />
                    </template>
                    <template v-if="!selectedPorts.inputs.length">
                      {{ t('blueprintEditor.noPorts') }}
                    </template>
                  </dd>
                  <dt>{{ t('blueprintTerms.port.out') }}</dt>
                  <dd>
                    <template
                      v-for="(p, n) in selectedPorts.outputs"
                      :key="p"
                    >
                      {{ n ? ', ' : '' }}<PortLabel :name="p" />
                    </template>
                    <template v-if="!selectedPorts.outputs.length">
                      {{ t('blueprintEditor.noPorts') }}
                    </template>
                  </dd>
                </dl>
                <ul
                  v-if="selectedPortIssues.length"
                  class="bp-port-issues"
                  role="alert"
                  data-testid="port-issues"
                >
                  <li
                    v-for="(i, n) in selectedPortIssues"
                    :key="n"
                    tabindex="-1"
                    :data-issue-path="i.path"
                  >
                    <PortLabel :name="i.path.slice('ports/'.length)" />
                    <span>{{ issueText.error(i) }}</span>
                  </li>
                </ul>
                <label
                  v-if="!readonly && connectTargets.length"
                  class="rg-field"
                >
                  <span class="label">{{ t('blueprintEditor.edit.connectTo') }}</span>
                  <select
                    class="rg-input"
                    value=""
                    data-testid="connect-to"
                    @change="connectFromInspector($event)"
                  >
                    <option
                      value=""
                      disabled
                    >{{ t('blueprintEditor.edit.connectPick') }}</option>
                    <option
                      v-for="c in connectTargets"
                      :key="c.value"
                      :value="c.value"
                    >{{ c.label }}</option>
                  </select>
                  <span class="hint">{{ t('blueprintEditor.edit.connectHint') }}</span>
                </label>
              </section>
              <section
                v-if="!readonly && deletable(selectedNode.id)"
                class="bp-section"
              >
                <NButton
                  size="small"
                  class="rg-danger"
                  data-testid="delete-node"
                  @click="deleteNode(selectedNode.id)"
                >
                  <AppIcon
                    name="trash"
                    :size="13"
                  />{{ t('blueprintEditor.deleteNode') }}
                </NButton>
              </section>
            </div>

            <div
              v-else-if="selectedEdge"
              class="bp-inspector-body"
              data-testid="inspector-edge"
            >
              <section class="bp-section">
                <p class="bp-kind">
                  {{ t('blueprintEditor.edgeSelected') }}
                </p>
                <p class="bp-desc">
                  {{ t('blueprintEditor.edgeFrom', { from: endName(selectedEdge.source, selectedEdge.sourceHandle), to: nodeName(selectedEdge.target) }) }}
                </p>
                <dl class="bp-info">
                  <dt>ID</dt>
                  <dd class="mono">
                    {{ selectedEdge.id }}
                  </dd>
                </dl>
                <FieldIssues :codes="errorMap.edges.get(selectedEdge.id) ?? []" />
                <ConflictMarkers
                  v-if="canManage && selectedEdge.sourceHandle"
                  :blueprint="key"
                  :edge="{ from: selectedEdge.source, port: selectedEdge.sourceHandle }"
                />
                <ul
                  v-if="warningMap.edges.get(selectedEdge.id)?.length"
                  class="bp-warnings"
                  data-testid="edge-warnings"
                >
                  <li
                    v-for="(w, i) in warningMap.edges.get(selectedEdge.id)"
                    :key="i"
                  >
                    <AppIcon
                      name="warn"
                      :size="12"
                    />{{ issueText.warning(w) }}
                  </li>
                </ul>
              </section>
              <section
                v-if="!readonly"
                class="bp-section"
              >
                <NButton
                  size="small"
                  class="rg-danger"
                  data-testid="delete-edge"
                  @click="deleteEdge(selectedEdge.id)"
                >
                  <AppIcon
                    name="trash"
                    :size="13"
                  />{{ t('blueprintEditor.deleteEdge') }}
                </NButton>
              </section>
            </div>

            <div
              v-else
              class="bp-inspector-body"
              data-testid="inspector-overview"
            >
              <section
                v-if="errorMap.graph.length || flaggedNodes.length || errorMap.edges.size || warningMap.edges.size || warningMap.graph.length"
                class="bp-section"
                data-testid="graph-issues"
              >
                <h4>{{ t('blueprintEditor.graphIssues') }}</h4>
                <p
                  v-if="errorCount"
                  class="bp-count-line tone-red"
                >
                  {{ t('blueprintEditor.issueErrors', { n: errorCount }) }}
                </p>
                <FieldIssues :codes="errorMap.graph" />
                <ul class="bp-flagged">
                  <li
                    v-for="n in flaggedNodes"
                    :key="n.id"
                  >
                    <button
                      type="button"
                      class="bp-flagged-node"
                      :data-testid="`flagged-${n.id}`"
                      @click="select(n.id)"
                    >
                      <AppIcon
                        :name="errorMap.nodes.has(n.id) ? 'cross' : 'warn'"
                        :size="12"
                      />
                      <span>{{ n.data.name }}</span>
                      <em>{{ nodeIssueLine(n.id) }}</em>
                    </button>
                  </li>
                  <li
                    v-for="[id, list] in errorMap.edges"
                    :key="`e-${id}`"
                  >
                    <button
                      type="button"
                      class="bp-flagged-node bp-flagged-edge"
                      :data-testid="`flagged-edge-${id}`"
                      @click="selectEdge(id)"
                    >
                      <AppIcon
                        name="cross"
                        :size="12"
                      />
                      <span>{{ edgeTitle(id) }}</span>
                      <em>{{ list.map((c) => issueText.error(c)).join(' · ') }}</em>
                    </button>
                  </li>
                  <li
                    v-for="[id, list] in warningMap.edges"
                    :key="`w-${id}`"
                  >
                    <button
                      type="button"
                      class="bp-flagged-node bp-flagged-edge warning"
                      :data-testid="`flagged-edge-warning-${id}`"
                      @click="selectEdge(id)"
                    >
                      <AppIcon
                        name="warn"
                        :size="12"
                      />
                      <span>{{ edgeTitle(id) }}</span>
                      <em>{{ list.map((c) => issueText.warning(c)).join(' · ') }}</em>
                    </button>
                  </li>
                  <li
                    v-for="(w, n) in warningMap.graph"
                    :key="`g-${n}`"
                    class="bp-flagged-edge warning"
                  >
                    <span>{{ issueText.warning(w) }}</span>
                  </li>
                </ul>
              </section>
            </div>
          </NDrawerContent>
        </NDrawer>
      </div>

      <NDrawer
        v-model:show="tracesOpen"
        width="max(70vw, min(100vw, 760px))"
        placement="right"
        :auto-focus="false"
      >
        <NDrawerContent
          closable
          :body-content-style="{ padding: '14px 16px' }"
        >
          <template #header>
            <span class="bp-traces-title">
              <NButton
                v-if="openedTrace"
                size="tiny"
                class="rg-subtle"
                data-testid="traces-back"
                @click="openedTrace = null"
              >
                <AppIcon
                  name="arrow"
                  :size="12"
                  class="bp-flip"
                />{{ t('blueprintEditor.tracesBack') }}
              </NButton>
              {{ t('blueprintEditor.traces') }}
            </span>
          </template>
          <div
            v-if="traceNotice"
            class="rg-notice tone-warning"
            role="alert"
            data-testid="trace-notice"
          >
            <AppIcon
              name="warn"
              :size="16"
            /><span>{{ traceNotice }}</span>
          </div>
          <TraceView
            v-if="openedTrace"
            :trace="openedTrace.trace"
            :graph="openedTrace.graph"
            :graphs="openedTrace.graphs"
            :graph-state="openedTrace.graphState"
            :node-kinds="options.node_kinds"
            @retry-graph="retryTraceGraph"
          />
          <template v-else>
            <div class="bp-traces-head">
              <p class="muted">
                {{ t('blueprintEditor.tracesDesc') }}
              </p>
              <label
                class="rg-toggle bp-traces-debug"
                :title="t('blueprintEditor.debugHint')"
              >
                <input
                  type="checkbox"
                  role="switch"
                  class="rg-switch"
                  :checked="debugLeft > 0"
                  :disabled="!canManage || patching === 'debug'"
                  data-testid="traces-toggle-debug"
                  @change="applySwitch($event, () => debugLeft > 0, (v) => patch({ debug: v }))"
                >
                <span>{{ t('blueprintEditor.debug') }}</span>
                <span
                  v-if="debugLeft > 0"
                  class="badge compact tone-warning mono"
                >{{ t('blueprintEditor.debugRemaining', { time: duration(debugLeft) }) }}</span>
              </label>
              <NButton
                size="small"
                class="rg-subtle bp-traces-auto"
                :title="t('blueprintEditor.tracesAuto')"
                :aria-busy="tracesLoading || tracesRefreshing"
                data-testid="traces-refresh"
                @click="refreshTracesNow"
              >
                <span
                  :key="tracesTick"
                  class="bp-traces-auto-fill"
                  aria-hidden="true"
                />
                <AppIcon
                  name="refresh"
                  :size="13"
                  class="bp-traces-auto-icon"
                  :class="{ spinning: tracesLoading || tracesRefreshing }"
                />{{ t('blueprintEditor.tracesRefresh') }}
              </NButton>
              <NButton
                v-if="canManage"
                size="small"
                class="rg-danger"
                :disabled="!traces?.length"
                data-testid="traces-clear"
                @click="askClearTraces"
              >
                <AppIcon
                  name="trash"
                  :size="13"
                />{{ t('blueprintEditor.tracesClear') }}
              </NButton>
            </div>
            <div
              v-if="tracesError !== null"
              class="rg-notice tone-red"
              role="alert"
            >
              <AppIcon
                name="warn"
                :size="16"
              /><span>{{ tracesError === 503 ? t('common.unavailable') : t('common.loadFailed') }}</span>
              <NButton
                size="small"
                @click="loadTraces()"
              >
                {{ t('common.retry') }}
              </NButton>
            </div>
            <div
              v-else-if="!traces"
              class="rg-more"
            >
              <NSpin size="small" />{{ t('common.loading') }}
            </div>
            <p
              v-else-if="!traces.length"
              class="bp-traces-empty"
              data-testid="traces-empty"
            >
              <AppIcon
                name="lines"
                :size="18"
              />
              <span>{{ t('blueprintEditor.tracesEmpty') }}</span>
            </p>
            <ol
              v-else
              class="bp-traces"
              data-testid="traces"
            >
              <li
                v-for="s in traces"
                :key="s.id"
              >
                <button
                  type="button"
                  class="bp-trace"
                  :class="{ failed: s.outcome === 'failed' }"
                  :aria-busy="traceLoading === s.id"
                  :data-testid="`trace-${s.id}`"
                  @click="openTrace(s.id)"
                >
                  <span class="mono bp-trace-time">{{ dateTimeSeconds(s.started_at) }}</span>
                  <span
                    v-if="s.outcome !== 'expired'"
                    class="badge compact"
                    :class="OUTCOME_TONE[s.outcome]"
                  >{{ traceText.outcome(s.outcome) }}</span>
                  <span
                    v-if="s.recorded"
                    class="badge compact"
                    :class="RECORDED_TONE"
                    :data-testid="`trace-recorded-${s.id}`"
                  >{{ t('trace.recorded') }}</span>
                  <span
                    v-if="s.kept_for === 'expired'"
                    class="badge compact"
                    data-testid="trace-kept-expired"
                  >{{ traceText.keptFor(s.kept_for) }} · {{ t('trace.queuedFor', { time: formatMs(s.queued_ms ?? 0) }) }}</span>
                  <span
                    v-else
                    class="badge compact"
                    :class="s.kept_for === 'failed' ? 'tone-red' : 'tone-warning'"
                  >{{ traceText.keptFor(s.kept_for) }}</span>
                  <span
                    v-if="s.edited"
                    class="badge compact"
                  >{{ t('trace.edited') }}</span>
                  <span
                    v-if="s.error"
                    class="bp-trace-error"
                    :data-testid="`trace-error-${s.id}`"
                  >
                    <template v-if="s.failed_node"><b>{{ traceNodeName(s.failed_node, s.failed_blueprint) }}</b> · </template>{{ traceText.failure(s.error) }}
                  </span>
                  <NSpin
                    v-if="traceLoading === s.id"
                    size="small"
                    class="bp-trace-spin"
                  />
                  <AppIcon
                    v-else
                    name="chevron"
                    :size="13"
                    class="bp-trace-go"
                  />
                </button>
              </li>
            </ol>
            <ListPager
              v-if="traces?.length"
              class="bp-traces-pager"
              :page="tracesPage"
              :total="tracesTotal"
              :page-size="TRACE_PAGE_SIZE"
              :disabled="tracesLoading"
              @update:page="turnTracesPage"
            />
          </template>
        </NDrawerContent>
      </NDrawer>

      <DryRunDialog
        v-if="canManage"
        ref="dryDialog"
        v-model:show="dryRunOpen"
        :group-id="groupId"
        :blueprint-id="blueprintId"
        :event="dryEvent"
        :plain-inputs="dryInputs"
        :vars="dryVars"
        :type-groups="options?.type_groups"
        :blueprint-name="isMain ? undefined : title"
        :running="dryRunning"
        :error="dryRunError"
        :field-errors="dryRunFields"
        @run="runDryRun"
        @cancel="cancelDryRun"
      />
      <DryRunDrawer
        v-if="dryResult"
        v-model:show="dryDrawerOpen"
        :trace="dryResult.trace"
        :graph="dryResult.graph"
        :graphs="dryResult.graphs"
        :stale="dryStale"
        @locate="locateStep"
        @clear="clearDryRun"
      />

      <SettingsDrawer
        ref="settingsDrawer"
        v-model:show="settingsOpen"
        :can-manage="canManage"
        :is-main="isMain"
      >
        <section class="bp-config-section">
          <form
            v-if="canManage"
            class="rg-field"
            data-testid="description-form"
            @submit.prevent="saveDescription"
          >
            <span class="bp-config-label">
              <label
                for="bp-description"
                class="label"
              >{{ t('blueprintEditor.description') }}</label>
              <span
                v-if="descChanged"
                class="badge compact tone-warning"
                data-testid="description-unsaved"
              >{{ t('blueprintEditor.unsaved') }}</span>
              <span
                class="mono bp-config-count"
                :class="{ full: descLength >= descLimit }"
                data-testid="description-count"
              >{{ t('blueprintEditor.descriptionCount', { n: descLength, limit: descLimit }) }}</span>
            </span>
            <input
              id="bp-description"
              v-model="descDraft"
              class="rg-input"
              :maxlength="descLimit"
              autocomplete="off"
              :aria-invalid="!!descError"
              aria-describedby="bp-description-help"
              data-testid="description-input"
              @keydown.esc.stop="revertDescription"
            >
            <span
              v-if="descError"
              id="bp-description-help"
              class="error"
              role="alert"
              data-testid="description-error"
            >{{ descError }}</span>
            <span
              v-else
              id="bp-description-help"
              class="hint"
            >{{ t('blueprintEditor.descriptionHint') }}</span>
            <span class="bp-config-actions">
              <NButton
                v-if="descChanged"
                size="small"
                class="rg-subtle"
                :disabled="patching === 'description'"
                data-testid="description-revert"
                @click="revertDescription"
              >
                {{ t('blueprintEditor.descriptionRevert') }}
              </NButton>
              <NButton
                size="small"
                type="primary"
                attr-type="submit"
                :loading="patching === 'description'"
                :disabled="!descChanged"
                data-testid="description-save"
              >
                {{ t('blueprintEditor.descriptionSave') }}
              </NButton>
            </span>
          </form>
          <div
            v-else
            class="rg-field"
          >
            <span class="label">{{ t('blueprintEditor.description') }}</span>
            <p
              v-if="description"
              class="bp-config-text"
              data-testid="description-text"
            >
              {{ description }}
            </p>
            <p
              v-else
              class="bp-config-text muted"
              data-testid="description-text"
            >
              {{ t('blueprintEditor.descriptionNone') }}
            </p>
          </div>
        </section>
        <section class="bp-config-section">
          <h3>{{ t('blueprintEditor.settingsRun') }}</h3>
          <div class="bp-config-row">
            <label class="rg-toggle bp-config-switch">
              <input
                type="checkbox"
                role="switch"
                class="rg-switch"
                :checked="debugLeft > 0"
                :disabled="!canManage || !blueprintId || patching === 'debug'"
                aria-describedby="bp-debug-hint"
                data-testid="toggle-debug"
                @change="applySwitch($event, () => debugLeft > 0, (v) => patch({ debug: v }))"
              >
              <span>
                {{ t('blueprintEditor.debug') }}
                <span
                  v-if="debugLeft > 0"
                  class="badge compact tone-warning mono"
                  data-testid="debug-left"
                >{{ t('blueprintEditor.debugRemaining', { time: duration(debugLeft) }) }}</span>
              </span>
            </label>
            <p
              id="bp-debug-hint"
              class="hint"
            >
              {{ blueprintId ? t('blueprintEditor.debugHint') : t('blueprintEditor.needsCommit') }}
            </p>
          </div>
        </section>
        <div
          v-if="settingError"
          class="rg-notice tone-red"
          role="alert"
          data-testid="settings-notice"
        >
          <AppIcon
            name="warn"
            :size="16"
          /><span>{{ settingError }}</span>
        </div>
      </SettingsDrawer>

      <ImportDialog
        v-if="canManage"
        v-model:show="importOpen"
        @imported="onImported"
      />
      <ExportDialog
        v-model:show="exportOpen"
        :kind="exportKind"
        :nodes="exportNodes"
        :commitable="canManage"
        @commit="openCommit"
      />
      <DialogShell
        v-if="canManage"
        v-model:show="upstreamOpen"
        :title="t('blueprintImport.upstream.title')"
        width="min(520px, calc(100vw - 30px))"
        testid="placed-upstreams"
      >
        <UpstreamPicker
          ref="upstreamPicker"
          :needs="upstreamNeeds"
        />
        <template #footer>
          <NButton
            class="rg-subtle"
            data-testid="placed-upstreams-skip"
            @click="upstreamOpen = false"
          >
            {{ t('blueprintImport.upstream.skip') }}
          </NButton>
          <NButton
            type="primary"
            data-testid="placed-upstreams-done"
            @click="applyUpstreams"
          >
            {{ t('blueprintImport.upstream.done') }}
          </NButton>
        </template>
      </DialogShell>

      <CommitDialog
        v-if="canManage"
        v-model:show="commitOpen"
        :errors="checkErrors"
        @committed="onCommitted"
        @invalid="onCommitInvalid"
        @open="onCommitOpen"
      />

      <DialogShell
        v-model:show="shortcutsOpen"
        :title="t('blueprintEditor.edit.shortcuts')"
        width="min(460px, calc(100vw - 30px))"
      >
        <dl
          class="bp-keys"
          data-testid="shortcuts"
        >
          <template
            v-for="k in SHORTCUTS"
            :key="k"
          >
            <dt>
              <kbd
                v-for="(part, i) in t(`blueprintEditor.keys.${k}.keys`).split(' + ')"
                :key="i"
              >{{ part }}</kbd>
            </dt>
            <dd>{{ t(`blueprintEditor.keys.${k}.does`) }}</dd>
          </template>
        </dl>
      </DialogShell>
    </template>
  </div>
</template>

<style scoped>
/* 停用只停执行：画布照常能改、能提交，只把图压暗；画布控件、小地图不在 viewport 里，不受影响 */
.bp-stage.halted :deep(.vue-flow__viewport) {
  filter: grayscale(1);
  opacity: 0.55;
}
</style>
