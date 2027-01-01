import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, ref, type PropType } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { i18n } from '../i18n'
import { groupKey } from '../composables/useGroup'
import type { BlueprintCommitDetail, BlueprintCommitRef, BlueprintList, BlueprintOptions, BlueprintProblem, GroupBody, Graph, WorkspaceBody } from '../api/gen/types.gen'
import type { CanvasNode } from '../blueprint/flow'
import type { PortLookup } from '../blueprint/ports'
import { CHECK_DELAY } from '../blueprint/check'
import { storageKey, useWorkspaceStore } from '../blueprint/workspace'
import { useAuthStore } from '../stores/auth'
import { dateTime } from '../format'
import BlueprintEditorPage from './BlueprintEditorPage.vue'
import ConditionInspector from '../blueprint/inspector/ConditionInspector.vue'
import KVInspector from '../blueprint/inspector/KVInspector.vue'
import RefInput from '../blueprint/RefInput.vue'
import { EVT_FIELDS } from '../testing/events.fixture'
import { STATIC } from '../mock/static'
import { placeholders } from '../testing/i18n'
import { conflictPlaceholders } from '../testing/conflict'
import NodeShell from '../blueprint/nodes/NodeShell.vue'
import { canvasHostKey, canvasKey, type CanvasHost } from '../blueprint/context'
import { inject, provide } from 'vue'
import type { Bundle } from '../api/gen/types.gen'
import { abandonImport, activeImport, importBundle } from '../blueprint/import/session'

const api = vi.hoisted(() => ({
  listBlueprints: vi.fn(),
  getBlueprintOptions: vi.fn(),
  getBlueprintCommit: vi.fn(),
  checkBlueprintSet: vi.fn(),
  commitBlueprints: vi.fn(),
  updateBlueprint: vi.fn(),
  listBlueprintTraces: vi.fn(),
  clearBlueprintTraces: vi.fn(),
  getBlueprintTrace: vi.fn(),
  runBlueprintDryRun: vi.fn(),
  setMainBlueprintDisabled: vi.fn(),
  previewBlueprintImport: vi.fn(),
  exportBlueprints: vi.fn(),
}))
const toast = vi.hoisted(() => ({ success: vi.fn(), warning: vi.fn(), info: vi.fn() }))
const canvasApi = vi.hoisted(() => ({ keepVisible: vi.fn() }))
const dryDialogApi = vi.hoisted(() => ({ refresh: vi.fn() }))
vi.mock('../api/gen/sdk.gen', () => api)

const dialog = vi.hoisted(() => ({ warning: vi.fn(), error: vi.fn() }))
vi.mock('naive-ui', async (orig) => ({
  ...(await orig<typeof import('naive-ui')>()),
  useDialog: () => dialog,
  useMessage: () => toast,
}))

const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))

placeholders({
  'blueprintEditor.baseGone.title': [],
  'blueprintEditor.baseGone.desc': ['n'],
  'blueprintEditor.baseGone.descClean': [],
  'blueprintEditor.baseGone.download': [],
  'blueprintEditor.baseGone.discard': [],
  'blueprintEditor.baseGone.discardTitle': [],
  'blueprintEditor.baseGone.discardConfirm': ['n'],
  'blueprintEditor.baseGone.reload': [],
  'blueprintEditor.baseGone.failed': [],
  'blueprintEditor.checkRefused': ['reason'],
  'blueprintCommit.refusal.tooMany': [],
  'blueprintCommit.refusal.tooManyNodes': ['name', 'n'],
  'blueprintCommit.whereNode': ['name'],
  'blueprintCommit.whereEdge': ['name', 'port'],
  'blueprintCommit.whereSep': [],
})

const CanvasStub = defineComponent({
  props: {
    nodes: { type: Array as PropType<CanvasNode[]>, required: true },
    readonly: Boolean,
    ports: { type: Function as PropType<PortLookup>, default: () => () => undefined },
    edgeWarnings: { type: Map as PropType<Map<string, string>>, default: undefined },
    unreachable: { type: Set as PropType<Set<string>>, default: undefined },
    walkedNodes: { type: Map as PropType<Map<string, { step: number; failed: boolean }>>, default: undefined },
    walkedEdges: { type: Set as PropType<Set<string>>, default: undefined },
  },
  emits: ['select'],
  setup(props, { emit, expose }) {
    expose(canvasApi)
    return () =>
      h(
        'div',
        {
          'data-testid': 'canvas',
          'data-readonly': String(props.readonly),
          'data-unreachable': [...(props.unreachable ?? [])].join(','),
          'data-walked-nodes': props.walkedNodes ? [...props.walkedNodes].map(([id, w]) => `${id}:${w.step}${w.failed ? '!' : ''}`).join(',') : undefined,
          'data-walked-edges': props.walkedEdges ? [...props.walkedEdges].join(',') : undefined,
        },
        [
          ...[...(props.edgeWarnings ?? [])].map(([id, text]) => h('i', { 'data-testid': `edge-warning-${id}` }, text)),
          ...props.nodes.map((n) =>
            h(
              'button',
              {
                'data-testid': `pick-${n.id}`,
                'data-inputs': (props.ports(n.id)?.inputs ?? []).map((p) => `${p.name}${p.stray ? '!' : ''}`).join(','),
                onClick: () => { emit('select', { node: n.id, edge: null }); },
              },
              n.data.name,
            ),
          ),
        ],
      )
  },
})

const Show = defineComponent({
  props: { show: Boolean },
  setup(props, { slots }) {
    return () => (props.show ? h('div', slots.default?.()) : null)
  },
})
const TraceStub = defineComponent({
  name: 'TraceView',
  props: {
    trace: { type: Object, required: true },
    graph: { type: Object, default: null },
    graphs: { type: Object, default: null },
    graphState: { type: String, default: null },
    nodeKinds: { type: Array, default: null },
  },
  emits: ['retry-graph'],
  setup(props, { emit }) {
    return () =>
      h(
        'div',
        {
          'data-testid': 'trace-view',
          'data-trace': (props.trace as { id: string }).id,
          'data-graph': props.graph ? 'yes' : 'none',
          'data-graph-state': props.graphState ?? '',
          'data-kinds': String((props.nodeKinds ?? []).length),
        },
        [h('button', { 'data-testid': 'trace-retry-graph', onClick: () => { emit('retry-graph'); } })],
      )
  },
})
const ExprStub = defineComponent({
  name: 'ExprInput',
  props: { modelValue: { type: String, required: true }, invalid: Boolean, readonly: Boolean, scope: { type: Object, default: undefined } },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () =>
      h('textarea', {
        value: props.modelValue,
        disabled: props.readonly,
        'aria-invalid': String(props.invalid),
        'data-scope': JSON.stringify(props.scope ?? null),
        onInput: (e: Event) => { emit('update:modelValue', (e.target as HTMLTextAreaElement).value); },
      })
  },
})
// 子蓝图试跑时对话框交回的普通输入，按普通输入 ID（引用 / 常量两种形式）
const DRY_INPUTS = { i_who: { ref: 'evt.member_join.member' }, i_n: { const: 3 } }
const DryDialogStub = defineComponent({
  name: 'DryRunDialog',
  props: {
    show: Boolean,
    event: { type: String, default: '' },
    running: Boolean,
    error: { type: String, default: null },
    fieldErrors: { type: Array, default: () => [] },
    blueprintId: { type: Number, default: undefined },
    plainInputs: { type: Array, default: undefined },
    vars: { type: Array, default: undefined },
    blueprintName: { type: String, default: undefined },
  },
  emits: ['run', 'update:show'],
  setup(props, { emit, expose }) {
    expose(dryDialogApi)
    return () =>
      props.show
        ? h('div', { 'data-testid': 'dry-dialog', 'data-event': props.event, 'data-running': String(props.running) }, [
            h('p', { 'data-testid': 'dry-dialog-error' }, props.error ?? ''),
            h('i', { 'data-testid': 'dry-dialog-fields' }, JSON.stringify(props.fieldErrors)),
            h('button', { 'data-testid': 'dry-dialog-run', onClick: () => { emit('run', { record_id: 77 }, []); } }),
            h('button', { 'data-testid': 'dry-dialog-run-inputs', onClick: () => { emit('run', { record_id: 77 }, [], undefined, DRY_INPUTS); } }),
            h('button', { 'data-testid': 'dry-dialog-close', onClick: () => { emit('update:show', false); } }),
          ])
        : null
  },
})
// 试跑结果抽屉跟着 T133 改成新执行日志，这里只看页面怎么接它
const DryDrawerStub = defineComponent({
  name: 'DryRunDrawer',
  props: { show: Boolean, trace: { type: Object, required: true }, graph: { type: Object, default: null }, graphs: { type: Object, default: null }, stale: Boolean },
  emits: ['update:show', 'locate', 'clear'],
  setup(props, { emit }) {
    return () =>
      props.show
        ? h('div', { 'data-testid': 'dry-run-drawer', 'data-trace': (props.trace as { task: string }).task }, [
            props.stale ? h('span', { 'data-testid': 'dry-run-stale' }, 'Out of date') : null,
            h('button', { 'data-testid': 'dry-run-locate', onClick: () => { emit('locate', 'k1'); } }),
            h('button', { 'data-testid': 'dry-run-clear', onClick: () => { emit('clear'); } }),
          ])
        : null
  },
})
const ModalStub = defineComponent({
  props: { show: Boolean },
  setup(props, { slots }) {
    return () => (props.show ? h('div', { 'data-testid': 'modal' }, slots.default?.()) : null)
  },
})
const Pass = defineComponent({ setup: (_, { slots }) => () => h('div', [slots.header?.(), slots.default?.()]) })

const MANAGE = ['group.blueprints.manage']

function group(actions: string[]): GroupBody {
  return {
    id: 12,
    chat_id: -1001234567890,
    title: 'Example group',
    type: 'supergroup',
    bot_status: 'present',
    serving: true,
    joined_at: '2026-12-18T10:00:00Z',
    left_at: null,
    admins_synced_at: '2026-12-18T10:00:00Z',
    admins_stale: false,
    admin_type: 'owner',
    allowed_actions: ['group.view', 'group.blueprints.view', ...actions],
    admins: [],
    settings: { delete_service_messages: [], mute_channel_as_ban: false },
    record_exports: { available: false, delegation: false },
    not_serving_reason: null,
    service_bot: { kind: 'instance', bot_id: null, username: 'madoumaki_bot', implicit: false, delegation: false },
  }
}

type GraphNode = NonNullable<Graph['nodes']>[number]

const GRAPH: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', name: '消息源', pos: [0, 0], config: { enrich: { references: false, public_pages: false, personal_channel: false, images: false } } },
    {
      id: 'k1',
      kind: 'decision',
      name: 'money',
      ref: 'd1',
      pos: [240, 0],
      config: { llm_upstream: { kind: 'platform', id: 3 }, model: { preset_id: 11 }, blocks: ['message'], questions: [{ name: 'q1', type: 'yes_no', instructions: '', options: [] }] },
    },
    { id: 'r1', kind: 'record_sink', name: 'record', ref: 'r1', pos: [480, 0], config: { image_storage: 'metadata' } },
  ],
  edges: [{ from: 'message', port: 'out', to: 'k1' }],
}

// start 不在生成的节点联合类型里（接口只列了主蓝图能有的节点），子蓝图图只好转一下
const SUB: Graph = {
  schema: 4,
  nodes: [
    { id: 'start', kind: 'start', name: 'Start', pos: [0, 0], config: {} },
    { id: 's1', kind: 'record_sink', name: 'record', ref: 'r1', pos: [240, 0], config: { image_storage: 'metadata' } },
  ] as unknown as GraphNode[],
  edges: [{ from: 'start', port: 'out', to: 's1' }],
}

const SAVER = { telegram_id: 111, display_name: 'Alice' }

const HEAD: BlueprintCommitRef = { id: 31, changed: ['main'], committed_by: SAVER, created_at: '2026-12-19T10:05:00Z' }

function list(over: Partial<BlueprintList> = {}): BlueprintList {
  return {
    blueprint_count: 1,
    blueprint_limit: 10,
    blueprint_limit_custom: false,
    folder_limit: 20,
    folders: [],
    bypasses: [],
    main_disabled: false,
    head: HEAD,
    blueprints: [
      { id: 5, key: 'main', name: 'main', is_main: true, folder: null, description: 'Deletes ads', debug_until: null, signature: { event: '', inputs: [] }, version: 3 },
      { id: 9, key: 'k3f9a2', name: 'Ad check', is_main: false, folder: null, description: '', debug_until: null, signature: { event: 'message', inputs: [] }, version: 1 },
    ],
    ...over,
  }
}

function commitDetail(main: Graph = GRAPH): BlueprintCommitDetail {
  return {
    commit: HEAD,
    folders: [],
    blueprints: [
      { id: 5, key: 'main', name: 'main', folder: null, graph: main, is_main: true, version: 3 },
      { id: 9, key: 'k3f9a2', name: 'Ad check', folder: null, graph: SUB, is_main: false, version: 1 },
    ],
  }
}

const OPTIONS: BlueprintOptions = {
  ...STATIC.blueprint_options,
  service_kinds: [],
  llm_upstreams: {
    platform: [{ id: 3, name: 'Jev', protocol: 'jev', allow_images: false, usable: false, reason: 'no_key', presets: [{ id: 11, display_name: 'Jev default' }] }],
    group: [],
  },
  grants: { references: false, public_pages: false, images: false, personal_channel: false, image_storage: false },
}

function res(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

function failed(status: number, reason: string, errors: unknown[] = [], detail?: string) {
  return { data: undefined, error: { status, errors, detail }, response: new Response(null, { status, headers: { 'X-Madoumaki-Reason': reason } }) }
}

function checkResult(main: { errors?: BlueprintProblem[]; warnings?: BlueprintProblem[]; scope?: Record<string, unknown> } = {}) {
  return res({
    blueprints: { main: { errors: main.errors ?? [], warnings: main.warnings ?? [], node_events: { message: 'message', k1: 'message', r1: 'message' }, scope: main.scope ?? {} } },
    head: HEAD,
  })
}

let commits = new Map<number, BlueprintCommitDetail>()

// 服务器收下工作区：新提交 32 的蓝图就是 base 的蓝图叠上这次改过的
function accept(status: 200 | 201 = 201, turnedOff: Record<string, unknown[]> = {}) {
  api.commitBlueprints.mockImplementation(({ body }: { body: WorkspaceBody }) => {
    const ref: BlueprintCommitRef = { id: 32, changed: Object.keys(body.blueprints), committed_by: SAVER, created_at: '2026-12-19T11:00:00Z' }
    const prev = commits.get(body.base ?? 0) ?? commitDetail()
    commits.set(32, { commit: ref, folders: prev.folders, blueprints: (prev.blueprints ?? []).map((b) => (body.blueprints[b.key] ? { ...b, graph: body.blueprints[b.key].graph } : b)) })
    return Promise.resolve(res({ ...(status === 201 ? { commit: ref } : {}), issues: {}, kind: null, turned_off: turnedOff }, status))
  })
}

function refuse(main: BlueprintProblem[]) {
  api.commitBlueprints.mockResolvedValue({
    data: undefined,
    error: { status: 422, issues: { main: { errors: main, warnings: [], node_events: {}, scope: {} } } },
    response: new Response(null, { status: 422, headers: { 'X-Madoumaki-Reason': 'graph_invalid' } }),
  })
  api.checkBlueprintSet.mockResolvedValue(checkResult({ errors: main }))
}

async function mountPage(actions: string[], { realDrawer = false, attach = false, path = '/groups/12/blueprints' } = {}) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/groups/:groupId/blueprints', component: BlueprintEditorPage },
      { path: '/groups/:groupId/blueprints/:blueprintId', component: BlueprintEditorPage },
    ],
  })
  await router.push(path)
  const wrapper = mount(BlueprintEditorPage, {
    global: {
      plugins: [i18n, router],
      stubs: {
        BlueprintCanvas: CanvasStub,
        TraceView: TraceStub,
        ExprInput: ExprStub,
        DryRunDialog: DryDialogStub,
        DryRunDrawer: DryDrawerStub,
        NModal: ModalStub,
        Modal: ModalStub,
        ...(realDrawer ? { transition: false } : { NDrawer: Show, Drawer: Show, NDrawerContent: Pass, DrawerContent: Pass }),
      },
      provide: { [groupKey as symbol]: { group: ref(group(actions)), setGroup: vi.fn(), reload: vi.fn() } },
    },
    attachTo: realDrawer || attach ? document.body : undefined,
  })
  await flushPromises()
  return wrapper
}

type Wrapper = Awaited<ReturnType<typeof mountPage>>

async function rename(wrapper: Wrapper, id: string, name: string) {
  await wrapper.get(`[data-testid="pick-${id}"]`).trigger('click')
  await wrapper.get('[data-testid="node-name"]').setValue(name)
}

async function move(wrapper: Wrapper, id: string, position: { x: number; y: number }) {
  const canvas = wrapper.getComponent(CanvasStub)
  canvas.vm.$emit('update:nodes', canvas.props('nodes').map((n) => (n.id === id ? { ...n, position } : n)))
  await flushPromises()
}

async function commit(wrapper: Wrapper, text = '') {
  await wrapper.get('[data-testid="commit"]').trigger('click')
  await flushPromises()
  if (text) await wrapper.get('[data-testid="commit-message"]').setValue(text)
  await wrapper.get('[data-testid="commit-form"]').trigger('submit')
  await flushPromises()
}

function sent(i = 0): WorkspaceBody & { message: string } {
  return api.commitBlueprints.mock.calls[i][0].body
}

function sentNode(id: string, i = 0) {
  return sent(i).blueprints.main.graph.nodes!.find((n) => n.id === id)!
}

function state(wrapper: Wrapper) {
  return wrapper.get('[data-testid="version-state"]').text()
}

function press(key: string, mods: { ctrl?: boolean; meta?: boolean; shift?: boolean } = {}, target: EventTarget = document) {
  const e = new KeyboardEvent('keydown', { key, ctrlKey: !!mods.ctrl, metaKey: !!mods.meta, shiftKey: !!mods.shift, bubbles: true, cancelable: true })
  target.dispatchEvent(e)
  return e
}

function names(wrapper: Wrapper) {
  return wrapper.findAll('[data-testid^="pick-"]').map((b) => b.text())
}

async function checked() {
  await vi.advanceTimersByTimeAsync(CHECK_DELAY)
  await flushPromises()
}

function fakeCheckTimers() {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
}

enableAutoUnmount(afterEach)
afterEach(() => vi.useRealTimers())

describe('BlueprintEditorPage', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    useAuthStore().me = { telegram_id: 111, display_name: 'Alice', is_root: false, scope: 'full' }
    i18n.global.locale.value = 'en'
    for (const fn of [...Object.values(api), dialog.warning, dialog.error, canvasApi.keepVisible, dryDialogApi.refresh, toast.success, toast.warning, toast.info]) fn.mockReset()
    commits = new Map([[31, commitDetail()]])
    api.listBlueprints.mockImplementation(() => Promise.resolve(res(list())))
    api.getBlueprintOptions.mockResolvedValue(res(OPTIONS))
    api.getBlueprintCommit.mockImplementation(({ path }: { path: { commit_id: number } }) => {
      const c = commits.get(path.commit_id)
      return Promise.resolve(c ? res(c) : failed(404, 'not_found'))
    })
    api.checkBlueprintSet.mockResolvedValue(checkResult())
  })

  it('loads the workspace from the head commit and opens the main blueprint', async () => {
    const wrapper = await mountPage(MANAGE)
    expect(api.listBlueprints).toHaveBeenCalledWith({ path: { group_id: 12 } })
    expect(api.getBlueprintOptions).toHaveBeenCalledWith({ path: { group_id: 12 } })
    expect(api.getBlueprintCommit).toHaveBeenCalledWith({ path: { group_id: 12, commit_id: 31 } })
    expect(wrapper.get('[data-testid="editor-title"]').text()).toBe(t('blueprintEditor.mainName'))
    expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
    expect(wrapper.get('[data-testid="editor-head"]').text()).toBe(t('blueprintEditor.headBy', { name: 'Alice', time: dateTime(HEAD.created_at) }))
    expect(wrapper.find('[data-testid="editor-event"]').exists()).toBe(false)
    expect(names(wrapper)).toEqual(['消息源', 'money', 'record'])
    expect(wrapper.get('[data-testid="commit"]').attributes('disabled')).toBeDefined()
  })

  it('opens a sub blueprint by its key, and by its old numeric ID', async () => {
    for (const path of ['/groups/12/blueprints/k3f9a2', '/groups/12/blueprints/9']) {
      const wrapper = await mountPage(MANAGE, { path })
      expect(wrapper.get('[data-testid="editor-title"]').text()).toBe('Ad check')
      expect(wrapper.get('[data-testid="editor-event"]').text()).toBe('Message')
      expect(names(wrapper)).toEqual(['Start', 'record'])
      wrapper.unmount()
    }
  })

  it('starts the main blueprint of a group that never committed from one event source per event kind', async () => {
    api.listBlueprints.mockResolvedValue(res(list({ head: undefined, blueprints: [{ ...list().blueprints![0], id: 0, version: 0 }] })))
    const wrapper = await mountPage(MANAGE)
    expect(api.getBlueprintCommit).not.toHaveBeenCalled()
    expect(state(wrapper)).toBe(t('blueprintEditor.neverCommitted'))
    expect(wrapper.findAll('[data-testid^="pick-"]').map((b) => b.attributes('data-testid'))).toEqual(OPTIONS.events!.map((e) => `pick-${e.event}`))
    expect(wrapper.get('[data-testid="open-traces"]').attributes('disabled')).toBeDefined()
  })

  it('shows not found for a blueprint the workspace does not have', async () => {
    const wrapper = await mountPage([], { path: '/groups/12/blueprints/nope' })
    expect(wrapper.find('[data-testid="editor-not-found"]').exists()).toBe(true)
  })

  it('says loading failed and loads again on request', async () => {
    api.listBlueprints.mockResolvedValueOnce(failed(503, 'unavailable'))
    const wrapper = await mountPage([])
    expect(wrapper.get('[data-testid="editor-load-error"]').text()).toContain(t('common.unavailable'))
    await wrapper.get('[data-testid="editor-load-error"] button').trigger('click')
    await flushPromises()
    expect(api.listBlueprints).toHaveBeenCalledTimes(2)
    expect(names(wrapper)).toEqual(['消息源', 'money', 'record'])
  })

  it('is read-only without group.blueprints.manage', async () => {
    const wrapper = await mountPage([])
    expect(wrapper.find('[data-testid="commit"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="readonly-notice"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="canvas"]').attributes('data-readonly')).toBe('true')
    expect(wrapper.find('[data-testid="palette-decision"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="toggle-enabled"]').exists()).toBe(false)
    await wrapper.get('[data-testid="open-settings"]').trigger('click')
    expect(wrapper.find('[data-testid="description-input"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="description-text"]').text()).toBe('Deletes ads')
    expect(wrapper.get('[data-testid="toggle-debug"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="on-failure"]').exists()).toBe(false)
    await wrapper.get('[data-testid="pick-k1"]').trigger('click')
    expect(wrapper.get('[data-testid="node-name"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-testid="decision-upstream"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="delete-node"]').exists()).toBe(false)
  })

  it('shows notices from the check on the node and names why', async () => {
    fakeCheckTimers()
    api.checkBlueprintSet.mockResolvedValue(checkResult({ warnings: [{ location: 'nodes/k1', code: 'no_key' }] }))
    const wrapper = await mountPage(MANAGE)
    await checked()
    expect(api.checkBlueprintSet).toHaveBeenCalledWith({ path: { group_id: 12 }, body: { base: 31, blueprints: {}, deleted: [], folders: {} } })
    await wrapper.get('[data-testid="pick-k1"]').trigger('click')
    expect(wrapper.get('[data-testid="inspector-warnings"]').text()).toContain('no platform key')
    expect(wrapper.get('[data-testid="decision-upstream-reason"]').text()).toContain('no platform key')
  })

  it('greys out unreachable nodes instead of listing them as notices', async () => {
    fakeCheckTimers()
    api.checkBlueprintSet.mockResolvedValue(checkResult({ warnings: [{ location: 'nodes/r1', code: 'unreachable' }] }))
    const wrapper = await mountPage(MANAGE)
    await checked()
    expect(wrapper.get('[data-testid="canvas"]').attributes('data-unreachable')).toBe('r1')
    expect(wrapper.find('[data-testid="open-issues"]').exists()).toBe(false)
    await wrapper.get('[data-testid="pick-r1"]').trigger('click')
    expect(wrapper.find('[data-testid="inspector-warnings"]').exists()).toBe(false)
  })

  it('offers neither event sources nor start or stop nodes on the main blueprint, and keeps its event sources', async () => {
    const wrapper = await mountPage(MANAGE)
    for (const k of ['event_source', 'start', 'stop']) expect(wrapper.find(`[data-testid="palette-${k}"]`).exists()).toBe(false)
    expect(wrapper.get('[data-testid="palette-decision"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('[data-testid="pick-k1"]').trigger('click')
    expect(wrapper.find('[data-testid="delete-node"]').exists()).toBe(true)
    await wrapper.get('[data-testid="pick-message"]').trigger('click')
    expect(wrapper.find('[data-testid="delete-node"]').exists()).toBe(false)
  })

  it('offers the stop node on a sub blueprint and keeps its start node', async () => {
    const wrapper = await mountPage(MANAGE, { path: '/groups/12/blueprints/k3f9a2' })
    expect(wrapper.get('[data-testid="palette-stop"]').attributes('disabled')).toBeUndefined()
    expect(wrapper.find('[data-testid="palette-start"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="palette-event_source"]').exists()).toBe(false)
    await wrapper.get('[data-testid="pick-start"]').trigger('click')
    expect(wrapper.find('[data-testid="delete-node"]').exists()).toBe(false)
  })

  it('adds a decision node with the default blocks for the event kind and an empty question', async () => {
    accept()
    const wrapper = await mountPage(MANAGE)
    await wrapper.get('[data-testid="palette-decision"]').trigger('click')
    await commit(wrapper)
    const added = sent().blueprints.main.graph.nodes!.find((n) => n.kind === 'decision' && n.id !== 'k1')!
    expect(added.name).toBe('Decision node')
    expect(added.id).toMatch(/^[a-z0-9]{6}$/)
    expect(added.config).toEqual({ blocks: ['message', 'sender'], questions: [{ name: 'q1', type: 'yes_no', instructions: '', options: [] }] })
  })

  it('adds an add labels node before the record node in the palette and edits it in its own inspector', async () => {
    accept()
    const wrapper = await mountPage(MANAGE)
    const palette = wrapper.findAll('[data-testid^="palette-"]').map((b) => b.attributes('data-testid'))
    expect(palette.indexOf('palette-add_labels')).toBe(palette.indexOf('palette-record_sink') - 1)
    await wrapper.get('[data-testid="palette-add_labels"]').trigger('click')
    const pick = wrapper.findAll('[data-testid^="pick-"]').find((b) => b.text() === 'Add labels')!
    await pick.trigger('click')
    expect(wrapper.find('[data-testid="add-labels"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="inspector-warnings"]').exists()).toBe(false)
    await wrapper.get('[data-testid="add-labels-add"]').trigger('click')
    await flushPromises()
    const input = wrapper.get('[data-testid="add-labels-input"]')
    await input.setValue('广告')
    await input.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    await commit(wrapper)
    expect(sent().blueprints.main.graph.nodes!.find((n) => n.kind === 'add_labels')!.config).toEqual({ labels: ['广告'] })
  })

  it('shows the image storage options for the record node', async () => {
    const wrapper = await mountPage(MANAGE)
    await wrapper.get('[data-testid="pick-r1"]').trigger('click')
    expect(wrapper.get('[data-testid="record-storage-metadata"]').attributes('aria-checked')).toBe('true')
    expect(wrapper.find('[data-testid="record-label"]').exists()).toBe(false)
  })

  it('offers another record node', async () => {
    const wrapper = await mountPage(MANAGE)
    const item = wrapper.get('[data-testid="palette-record_sink"]')
    expect(item.attributes('disabled')).toBeUndefined()
    await item.trigger('click')
    expect(wrapper.findAll('[data-testid^="pick-"]')).toHaveLength(4)
  })

  describe('commit', () => {
    it('commits the workspace on top of its base and marks the blueprint as committed', async () => {
      accept()
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', 'ads')
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))
      expect(wrapper.get('[data-testid="commit"]').attributes('disabled')).toBeUndefined()
      await wrapper.get('[data-testid="commit"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="commit-changes"]').findAll('li').map((l) => l.attributes('data-testid'))).toEqual(['commit-change-main'])
      await wrapper.get('[data-testid="commit-message"]').setValue(' rename the record node ')
      await wrapper.get('[data-testid="commit-form"]').trigger('submit')
      await flushPromises()
      expect(api.commitBlueprints).toHaveBeenCalledTimes(1)
      const call = api.commitBlueprints.mock.calls[0][0]
      expect(call.path).toEqual({ group_id: 12 })
      expect(call.body.base).toBe(31)
      expect(call.body.message).toBe('rename the record node')
      expect(call.body.deleted).toEqual([])
      expect(call.body.folders).toEqual({})
      expect(Object.keys(call.body.blueprints)).toEqual(['main'])
      expect(call.body.blueprints.main.graph.edges).toEqual(GRAPH.edges)
      expect(sentNode('r1').name).toBe('ads')
      expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 32 } })
      expect(toast.success).toHaveBeenCalledWith(t('blueprintCommit.done'))
      expect(wrapper.find('[data-testid="commit-dialog"]').exists()).toBe(false)
      expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
      expect(names(wrapper)).toContain('ads')
      expect(wrapper.get('[data-testid="commit"]').attributes('disabled')).toBeDefined()
      expect(localStorage.getItem(storageKey(111, 12))).toBeNull()
    })

    it('says nothing new was committed when the workspace equals the head', async () => {
      accept(200)
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', 'ads')
      await commit(wrapper)
      expect(toast.info).toHaveBeenCalledWith(t('blueprintCommit.nothing'))
      expect(toast.success).not.toHaveBeenCalled()
      expect(api.listBlueprints).toHaveBeenCalledTimes(2)
      expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
    })

    it('keeps the uncommitted changes in the browser across a reload', async () => {
      let wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', 'ads')
      expect(localStorage.getItem(storageKey(111, 12, 'main'))).toContain('ads')
      wrapper.unmount()
      setActivePinia(createPinia())
      useAuthStore().me = { telegram_id: 111, display_name: 'Alice', is_root: false, scope: 'full' }
      wrapper = await mountPage(MANAGE)
      expect(names(wrapper)).toEqual(['消息源', 'money', 'ads'])
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))
    })

    it('says what the commit turned off', async () => {
      accept(201, { main: [{ node_id: 'message', field: 'images' }] })
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', 'ads')
      await commit(wrapper)
      expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
      expect(wrapper.get('[data-testid="editor-notice"]').text()).toContain('Images: no permission, turned off')
    })

    it('puts structural errors from a refused commit on the nodes and fields they belong to', async () => {
      refuse([
        { location: 'nodes/k1/config/questions/0/instructions', code: 'required' },
        { location: 'nodes/k1/inputs/material', code: 'required' },
        { location: 'graph', code: 'too_many_nodes' },
      ])
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', 'ads')
      await commit(wrapper)
      expect(wrapper.get('[data-testid="commit-error"]').text()).toBe(t('blueprintCommit.invalid', { n: 3 }))
      expect(wrapper.find('[data-testid="commit-problem-main"]').exists()).toBe(true)
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))
      expect(api.checkBlueprintSet).toHaveBeenCalled()
      expect(wrapper.find('[data-testid="editor-notice"]').exists()).toBe(true)

      await wrapper.get('[data-testid="commit-open-main"]').trigger('click')
      await flushPromises()
      expect(wrapper.find('[data-testid="commit-dialog"]').exists()).toBe(false)
      const k1 = wrapper.get('[data-testid="inspector-k1"]')
      expect(k1.get('[data-testid="question-0"]').text()).toContain('Required')
      expect(k1.get('[data-testid="question-0-instructions"]').attributes('aria-invalid')).toBe('true')
      expect(k1.get('[data-testid="node-input-material"] [data-issue-path="inputs/material"]').text()).toBe(t('graphError.required'))

      wrapper.getComponent(CanvasStub).vm.$emit('select', { node: null, edge: null })
      await flushPromises()
      expect(wrapper.find('[data-testid="inspector"]').exists()).toBe(false)
      await wrapper.get('[data-testid="open-issues"]').trigger('click')
      const all = wrapper.get('[data-testid="graph-issues"]')
      expect(all.text()).toContain('Too many nodes')
      expect(all.find('[data-testid="flagged-r1"]').exists()).toBe(false)
      await all.get('[data-testid="flagged-k1"]').trigger('click')
      expect(wrapper.find('[data-testid="graph-issues"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="inspector-k1"]').exists()).toBe(true)
    })

    it('opens the whole-graph problems when a refused commit names no node', async () => {
      refuse([{ location: 'graph', code: 'too_many_nodes' }])
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', 'ads')
      wrapper.getComponent(CanvasStub).vm.$emit('select', { node: null, edge: null })
      await commit(wrapper)
      await wrapper.get('[data-testid="commit-open-main"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="graph-issues"]').text()).toContain('Too many nodes')
    })

    it('lists the errors the check already found before committing', async () => {
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(checkResult({ errors: [{ location: 'nodes/r1/name', code: 'required' }] }))
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', '')
      await checked()
      await wrapper.get('[data-testid="commit"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="commit-problem-main"]').text()).toContain(t('blueprintCommit.invalidIn', { name: t('blueprintEditor.mainName'), n: 1 }))
    })

    it('says why a commit failed and keeps the changes', async () => {
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', 'ads')
      for (const [status, reason, text] of [
        [409, 'head_moved', t('blueprintCommit.headMoved')],
        [409, 'conflict', t('blueprintCommit.conflict')],
        [413, '', t('blueprintCommit.tooLarge')],
        [503, 'unavailable', t('common.unavailable')],
        [500, '', t('blueprintCommit.failed')],
      ] as const) {
        api.commitBlueprints.mockResolvedValue(failed(status, reason))
        if (!wrapper.find('[data-testid="commit-form"]').exists()) await wrapper.get('[data-testid="commit"]').trigger('click')
        await wrapper.get('[data-testid="commit-form"]').trigger('submit')
        await flushPromises()
        expect(wrapper.get('[data-testid="commit-error"]').text()).toBe(text)
      }
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))
      expect(names(wrapper)).toContain('ads')
    })

    it('lists a sub blueprint over the limit under its own name when the commit is refused', async () => {
      const wrapper = await mountPage(MANAGE)
      const key = useWorkspaceStore().createSub('新子蓝图')
      await flushPromises()
      api.commitBlueprints.mockResolvedValue({
        data: undefined,
        error: { status: 422, issues: { [key]: { errors: [{ location: 'graph', code: 'limit' }], warnings: [], node_events: {}, scope: {} } } },
        response: new Response(null, { status: 422, headers: { 'X-Madoumaki-Reason': 'graph_invalid' } }),
      })
      await commit(wrapper)
      expect(wrapper.get('[data-testid="commit-error"]').text()).toBe(t('blueprintCommit.invalid', { n: 1 }))
      expect(wrapper.findAll('[data-testid^="commit-problem-"]').map((li) => li.attributes('data-testid'))).toEqual([`commit-problem-${key}`])
      expect(wrapper.get(`[data-testid="commit-problem-${key}"] .cd-name`).text()).toBe(t('blueprintCommit.invalidIn', { name: '新子蓝图', n: 1 }))
      expect(useWorkspaceStore().changedKeys).toEqual([key])
    })

    it('does not commit while a typed label is not valid yet', async () => {
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="palette-add_labels"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="add-labels-add"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="add-labels-input"]').setValue(' spam')
      await flushPromises()
      await wrapper.get('[data-testid="commit"]').trigger('click')
      await flushPromises()
      expect(wrapper.find('[data-testid="commit-dialog"]').exists()).toBe(false)
      expect(api.commitBlueprints).not.toHaveBeenCalled()
      expect(wrapper.get('[data-testid="editor-notice"]').text()).toContain('nothing was saved')
    })

    it('lets the problems notice be closed and drops it once the problems are fixed', async () => {
      refuse([{ location: 'nodes/r1/name', code: 'required' }])
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', '')
      await commit(wrapper)
      expect(wrapper.find('[data-testid="editor-notice"]').exists()).toBe(true)
      await wrapper.get('[data-testid="notice-close"]').trigger('click')
      expect(wrapper.find('[data-testid="editor-notice"]').exists()).toBe(false)

      await wrapper.get('[data-testid="commit-form"]').trigger('submit')
      await flushPromises()
      expect(wrapper.find('[data-testid="editor-notice"]').exists()).toBe(true)
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(checkResult())
      await wrapper.get('[data-testid="commit-open-main"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="node-name"]').setValue('record')
      await checked()
      expect(wrapper.find('[data-testid="editor-notice"]').exists()).toBe(false)
    })
  })

  describe('in the real inspector drawer', () => {
    function drawer() {
      return document.querySelector<HTMLElement>('[data-testid="inspector"]')
    }

    it('opens beside the canvas without a mask, lets its fields be typed in and closes on Esc', async () => {
      const wrapper = await mountPage(MANAGE, { realDrawer: true })
      expect(drawer()).toBeNull()
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      await flushPromises()
      expect(drawer()!.closest('.bp-work')).not.toBeNull()
      expect(document.querySelector('.n-drawer-mask')).toBeNull()
      expect(wrapper.get('[data-testid="canvas"]').element.isConnected).toBe(true)

      const input = document.querySelector<HTMLInputElement>('[data-testid="node-name"]')!
      input.focus()
      await flushPromises()
      expect(document.activeElement).toBe(input)
      input.value = 'money check'
      input.dispatchEvent(new Event('input'))
      await flushPromises()
      expect(document.activeElement).toBe(input)
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))

      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }))
      await flushPromises()
      expect(document.querySelector('[data-testid="inspector-k1"]')).toBeNull()
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))
      expect(wrapper.get('[data-testid="pick-k1"]').text()).toBe('money check')
    })

    it('closes from its close button and deselects the node', async () => {
      const wrapper = await mountPage([], { realDrawer: true })
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      await flushPromises()
      expect(document.querySelector<HTMLInputElement>('[data-testid="node-name"]')!.disabled).toBe(true)
      drawer()!.querySelector<HTMLElement>('.n-base-close')!.click()
      await flushPromises()
      expect(document.querySelector('[data-testid="inspector-k1"]')).toBeNull()
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      await flushPromises()
      expect(document.querySelector('[data-testid="inspector-k1"]')).not.toBeNull()
    })

    it('opens on the node of the first error of a refused commit and focuses the field', async () => {
      refuse([{ location: 'nodes/k1/config/questions/0/instructions', code: 'required' }])
      const wrapper = await mountPage(MANAGE, { realDrawer: true })
      await rename(wrapper, 'r1', 'ads')
      wrapper.getComponent(CanvasStub).vm.$emit('select', { node: null, edge: null })
      await flushPromises()
      await commit(wrapper)
      await wrapper.get('[data-testid="commit-open-main"]').trigger('click')
      await flushPromises()
      expect(document.querySelector('[data-testid="inspector-k1"]')).not.toBeNull()
      expect(document.activeElement).toBe(document.querySelector('[data-testid="question-0-instructions"]'))
    })

    it('points each inspector field at its hint and error', async () => {
      const wrapper = await mountPage(MANAGE, { realDrawer: true })
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      await flushPromises()
      const input = document.querySelector('[data-testid="question-0-name"]')!
      const ids = input.getAttribute('aria-describedby')!.split(' ')
      expect(ids.map((id) => document.getElementById(id)!.textContent).join(' ')).toContain('d1.money.prob')
    })

    it('opens a folded question to reach the field of the first error', async () => {
      refuse([
        { location: 'nodes/k1/config/questions/0/name', code: 'required' },
        { location: 'nodes/r1/name', code: 'required' },
      ])
      const wrapper = await mountPage(MANAGE, { realDrawer: true })
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      await flushPromises()
      document.querySelector<HTMLElement>('[data-testid="question-0-toggle"]')!.click()
      await flushPromises()
      expect(document.querySelector('[data-testid="question-0-name"]')).toBeNull()
      await wrapper.get('[data-testid="pick-r1"]').trigger('click')
      await wrapper.get('[data-testid="node-name"]').setValue('ads')
      await commit(wrapper)
      await wrapper.get('[data-testid="commit-open-main"]').trigger('click')
      await flushPromises()
      expect(document.activeElement).toBe(document.querySelector('[data-testid="question-0-name"]'))
    })

    it('focuses the data input of a required input error, and selects the edge for an edge error', async () => {
      refuse([{ location: 'nodes/k1/inputs/material', code: 'required' }])
      const wrapper = await mountPage(MANAGE, { realDrawer: true })
      await rename(wrapper, 'r1', 'ads')
      await commit(wrapper)
      await wrapper.get('[data-testid="commit-open-main"]').trigger('click')
      await flushPromises()
      expect(document.activeElement!.closest('[data-testid="node-input-material"]')).not.toBeNull()
      expect(document.activeElement!.closest('[data-testid="ref-material"]')).not.toBeNull()

      refuse([{ location: 'edges/message/out', code: 'event_mixed' }])
      await wrapper.get('[data-testid="pick-r1"]').trigger('click')
      await wrapper.get('[data-testid="node-name"]').setValue('ads2')
      await commit(wrapper)
      await wrapper.get('[data-testid="commit-open-main"]').trigger('click')
      await flushPromises()
      expect(document.querySelector('[data-testid="inspector-edge"]')).not.toBeNull()
    })
  })

  describe('settings', () => {
    it('turns debug mode on without a commit', async () => {
      api.updateBlueprint.mockResolvedValue(res({ ...list().blueprints![0], debug_until: new Date(Date.now() + 24 * 3600_000).toISOString() }))
      const wrapper = await mountPage(MANAGE)
      expect(wrapper.find('[data-testid="debug-badge"]').exists()).toBe(false)
      await wrapper.get('[data-testid="open-settings"]').trigger('click')
      const debug = wrapper.get('[data-testid="toggle-debug"]')
      ;(debug.element as HTMLInputElement).checked = true
      await debug.trigger('change')
      await flushPromises()
      expect(api.updateBlueprint).toHaveBeenCalledWith({ path: { group_id: 12, blueprint_id: 5 }, body: { debug: true } })
      expect(wrapper.get('[data-testid="debug-left"]').text()).toMatch(/^2[34]h \d+m left$/)
      expect(wrapper.get('[data-testid="debug-badge"]').text()).toMatch(/^Debug mode · 2[34]h \d+m left$/)
      expect(api.commitBlueprints).not.toHaveBeenCalled()
      expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
      expect(wrapper.find('[data-testid="toggle-enabled"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="on-failure"]').exists()).toBe(false)
    })

    it('puts the debug switch back when the change fails', async () => {
      api.updateBlueprint.mockResolvedValue(failed(503, 'unavailable'))
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-settings"]').trigger('click')
      const el = wrapper.get('[data-testid="toggle-debug"]').element as HTMLInputElement
      el.checked = true
      await wrapper.get('[data-testid="toggle-debug"]').trigger('change')
      await flushPromises()
      expect(el.checked).toBe(false)
    })

    it('waits for the first commit before debug mode and temporary traces can be used', async () => {
      localStorage.setItem(storageKey(111, 12), JSON.stringify({ v: 1, base: 31, folders: null, deleted: [], conflicts: [] }))
      localStorage.setItem(storageKey(111, 12, 'knew'), JSON.stringify({ name: 'New one', folder: null, graph: SUB }))
      const wrapper = await mountPage(MANAGE, { path: '/groups/12/blueprints/knew' })
      expect(wrapper.get('[data-testid="editor-title"]').text()).toBe('New one')
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))
      expect(wrapper.get('[data-testid="open-traces"]').attributes('disabled')).toBeDefined()
      await wrapper.get('[data-testid="open-settings"]').trigger('click')
      expect(wrapper.get('[data-testid="toggle-debug"]').attributes('disabled')).toBeDefined()
      expect(wrapper.get('[data-testid="settings"]').text()).toContain(t('blueprintEditor.needsCommit'))
    })

    it('refreshes the debug time left every minute', async () => {
      vi.useFakeTimers({ toFake: ['setInterval', 'Date'] })
      vi.setSystemTime(Date.parse('2026-12-19T10:00:00Z'))
      api.listBlueprints.mockResolvedValue(res(list({ blueprints: [{ ...list().blueprints![0], debug_until: '2026-12-19T12:00:00Z' }] })))
      const wrapper = await mountPage(MANAGE)
      expect(wrapper.get('[data-testid="debug-badge"]').text()).toBe('Debug mode · 2h 0m left')
      await wrapper.get('[data-testid="open-settings"]').trigger('click')
      expect(wrapper.get('[data-testid="debug-left"]').text()).toBe('2h 0m left')
      vi.advanceTimersByTime(61_000)
      await flushPromises()
      expect(wrapper.get('[data-testid="debug-left"]').text()).toBe('1h 59m left')
    })
  })

  describe('description', () => {
    it('shows the description under the title', async () => {
      const wrapper = await mountPage([])
      const desc = wrapper.get('[data-testid="editor-description"]')
      expect(desc.text()).toBe('Deletes ads')
      expect(desc.attributes('title')).toBe('Deletes ads')
      wrapper.unmount()

      api.listBlueprints.mockResolvedValue(res(list({ blueprints: [{ ...list().blueprints![0], description: '' }] })))
      const bare = await mountPage([])
      expect(bare.find('[data-testid="editor-description"]').exists()).toBe(false)
    })

    it('edits the description of a committed blueprint in the settings without a commit', async () => {
      api.updateBlueprint.mockResolvedValue(res({ ...list().blueprints![0], description: 'Deletes ads with outside links' }))
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-settings"]').trigger('click')
      const input = wrapper.get('[data-testid="description-input"]')
      expect((input.element as HTMLInputElement).value).toBe('Deletes ads')
      expect(input.attributes('maxlength')).toBe('200')
      expect(wrapper.get('[data-testid="description-count"]').text()).toBe('11 / 200')
      expect(wrapper.get('[data-testid="description-save"]').attributes('disabled')).toBeDefined()

      await input.setValue('  Deletes ads with outside links ')
      expect(wrapper.get('[data-testid="description-save"]').attributes('disabled')).toBeUndefined()
      await wrapper.get('[data-testid="description-form"]').trigger('submit')
      await flushPromises()
      expect(api.updateBlueprint).toHaveBeenCalledWith({ path: { group_id: 12, blueprint_id: 5 }, body: { description: 'Deletes ads with outside links' } })
      expect(api.commitBlueprints).not.toHaveBeenCalled()
      expect(wrapper.get('[data-testid="editor-description"]').text()).toBe('Deletes ads with outside links')
      expect((wrapper.get('[data-testid="description-input"]').element as HTMLInputElement).value).toBe('Deletes ads with outside links')
      expect(state(wrapper)).toBe(t('blueprintEditor.committed'))

      api.updateBlueprint.mockResolvedValue(res({ ...list().blueprints![0], description: '' }))
      await wrapper.get('[data-testid="description-input"]').setValue('')
      await wrapper.get('[data-testid="description-form"]').trigger('submit')
      await flushPromises()
      expect(api.updateBlueprint).toHaveBeenLastCalledWith({ path: { group_id: 12, blueprint_id: 5 }, body: { description: '' } })
      expect(wrapper.find('[data-testid="editor-description"]').exists()).toBe(false)
    })

    it('keeps the description of a blueprint that was never committed in the workspace and commits it with the blueprint', async () => {
      localStorage.setItem(storageKey(111, 12), JSON.stringify({ v: 1, base: 31, folders: null, deleted: [], conflicts: [] }))
      localStorage.setItem(storageKey(111, 12, 'knew'), JSON.stringify({ name: 'New one', folder: null, graph: SUB }))
      accept()
      const wrapper = await mountPage(MANAGE, { path: '/groups/12/blueprints/knew' })
      await wrapper.get('[data-testid="open-settings"]').trigger('click')
      await wrapper.get('[data-testid="description-input"]').setValue('Counts records')
      await wrapper.get('[data-testid="description-form"]').trigger('submit')
      await flushPromises()
      expect(api.updateBlueprint).not.toHaveBeenCalled()
      expect(wrapper.get('[data-testid="editor-description"]').text()).toBe('Counts records')
      await commit(wrapper)
      expect(sent().blueprints.knew).toEqual({ name: 'New one', folder: null, graph: SUB, description: 'Counts records' })
    })

    it('says why a description was refused and can revert it', async () => {
      api.updateBlueprint.mockResolvedValue(failed(422, 'invalid_input', [{ location: 'body.description', message: 'invalid_chars' }]))
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-settings"]').trigger('click')
      await wrapper.get('[data-testid="description-input"]').setValue('bad\u0007')
      await wrapper.get('[data-testid="description-form"]').trigger('submit')
      await flushPromises()
      expect(wrapper.get('[data-testid="description-error"]').text()).toContain('single line')
      expect(wrapper.get('[data-testid="description-input"]').attributes('aria-invalid')).toBe('true')
      expect(wrapper.find('[data-testid="editor-notice"]').exists()).toBe(false)

      api.updateBlueprint.mockResolvedValue(failed(422, 'invalid_input', [{ location: 'body.description', message: 'too_long' }]))
      await wrapper.get('[data-testid="description-form"]').trigger('submit')
      await flushPromises()
      expect(wrapper.get('[data-testid="description-error"]').text()).toBe('The description can be at most 200 characters')

      await wrapper.get('[data-testid="description-revert"]').trigger('click')
      expect((wrapper.get('[data-testid="description-input"]').element as HTMLInputElement).value).toBe('Deletes ads')
      expect(wrapper.find('[data-testid="description-error"]').exists()).toBe(false)
    })

    it('keeps an unsent description draft when the drawer closes, without counting it as uncommitted', async () => {
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-settings"]').trigger('click')
      await wrapper.get('[data-testid="description-input"]').setValue('Deletes ads and links')
      expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
      wrapper.findAllComponents(Show).find((c) => c.find('[data-testid="settings"]').exists())!.vm.$emit('update:show', false)
      await flushPromises()
      await wrapper.get('[data-testid="open-settings"]').trigger('click')
      expect((wrapper.get('[data-testid="description-input"]').element as HTMLInputElement).value).toBe('Deletes ads and links')
      expect(wrapper.find('[data-testid="description-unsaved"]').exists()).toBe(true)
    })
  })

  describe('temporary traces', () => {
    const row = (id: string, over: Record<string, unknown> = {}) => ({
      id,
      task: `task-${id}`,
      event: 'message',
      started_at: '2026-12-19T10:01:00Z',
      outcome: 'ok',
      recorded: false,
      kept_for: 'debug',
      edited: false,
      failed_node: null,
      failed_blueprint: null,
      ...over,
    })
    const trace = (id: string, commit: number | null = 31) => ({ id, task: `task-${id}`, commit, main: { blueprint: { key: 'main' }, steps: [] } })

    it('turns debug mode on from the temporary traces drawer', async () => {
      api.listBlueprintTraces.mockResolvedValue(res({ items: [], total: 0 }))
      api.updateBlueprint.mockResolvedValue(res({ ...list().blueprints![0], debug_until: new Date(Date.now() + 24 * 3600_000).toISOString() }))
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      const debug = wrapper.get('[data-testid="traces-toggle-debug"]')
      expect((debug.element as HTMLInputElement).checked).toBe(false)
      ;(debug.element as HTMLInputElement).checked = true
      await debug.trigger('change')
      await flushPromises()
      expect(api.updateBlueprint).toHaveBeenCalledWith({ path: { group_id: 12, blueprint_id: 5 }, body: { debug: true } })
      expect((wrapper.get('[data-testid="traces-toggle-debug"]').element as HTMLInputElement).checked).toBe(true)
      wrapper.unmount()

      const viewer = await mountPage([])
      await viewer.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      expect(viewer.get('[data-testid="traces-toggle-debug"]').attributes('disabled')).toBeDefined()
    })

    it('opens the temporary traces drawer when the link asks for it, then drops the query', async () => {
      api.listBlueprintTraces.mockResolvedValue(res({ items: [], total: 0 }))
      const wrapper = await mountPage([], { path: '/groups/12/blueprints/k3f9a2?traces=1' })
      expect(api.listBlueprintTraces).toHaveBeenCalledWith({ path: { group_id: 12, blueprint_id: 9 }, query: { page: 1, limit: 50 } })
      expect(wrapper.find('[data-testid="traces-empty"]').exists()).toBe(true)
      expect(wrapper.vm.$router.currentRoute.value.fullPath).toBe('/groups/12/blueprints/k3f9a2')
    })

    it('clears the temporary traces after confirming, only for managers', async () => {
      api.listBlueprintTraces.mockResolvedValueOnce(res({ items: [row('t2-5', { outcome: 'failed', kept_for: 'failed' })], total: 1 })).mockResolvedValue(res({ items: [], total: 0 }))
      api.clearBlueprintTraces.mockResolvedValue({ data: undefined, response: new Response(null, { status: 204 }) })
      dialog.error.mockReturnValue({ loading: false })
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="traces-clear"]').trigger('click')
      const ask = dialog.error.mock.calls[0][0]
      expect(ask.title).toBe('Clear the temporary traces?')
      expect(ask.positiveText).toBe('Clear')
      expect(api.clearBlueprintTraces).not.toHaveBeenCalled()
      await ask.onPositiveClick()
      await flushPromises()
      expect(api.clearBlueprintTraces).toHaveBeenCalledWith({ path: { group_id: 12, blueprint_id: 5 } })
      expect(toast.success).toHaveBeenCalledWith('Temporary traces cleared')
      expect(wrapper.find('[data-testid="traces-empty"]').exists()).toBe(true)
      expect(wrapper.get('[data-testid="traces-clear"]').attributes('disabled')).toBeDefined()
      wrapper.unmount()

      api.listBlueprintTraces.mockResolvedValue(res({ items: [row('t2-5')], total: 1 }))
      const viewer = await mountPage([])
      await viewer.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      expect(viewer.find('[data-testid="traces-clear"]').exists()).toBe(false)
    })

    it('says so when clearing the temporary traces fails', async () => {
      api.listBlueprintTraces.mockResolvedValue(res({ items: [row('t2-5', { outcome: 'failed', kept_for: 'failed' })], total: 1 }))
      api.clearBlueprintTraces.mockResolvedValue({ data: undefined, error: {}, response: new Response(null, { status: 503 }) })
      dialog.error.mockReturnValue({})
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="traces-clear"]').trigger('click')
      await dialog.error.mock.calls[0][0].onPositiveClick()
      await flushPromises()
      expect(wrapper.get('[data-testid="trace-notice"]').text()).toBe(t('common.unavailable'))
      expect(toast.success).not.toHaveBeenCalled()
    })

    it('lists the temporary traces and opens one on the graph of the commit it ran on', async () => {
      api.listBlueprintTraces.mockResolvedValue(
        res({
          items: [
            row('t2-5', { outcome: 'failed', kept_for: 'failed', failed_node: 'k1', error: { category: 'upstream', reason: 'invalid_key' } }),
            row('t1-5', { recorded: true, edited: true }),
            row('t0-5', { outcome: 'failed', recorded: true, kept_for: 'failed', error: { category: 'internal', reason: 'record_write' } }),
          ],
          total: 3,
        }),
      )
      api.getBlueprintTrace.mockResolvedValue(res({ trace: trace('t2-5') }))
      const wrapper = await mountPage([])
      await wrapper.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledWith({ path: { group_id: 12, blueprint_id: 5 }, query: { page: 1, limit: 50 } })
      expect(wrapper.get('[data-testid="pager-total"]').text()).toBe('3 in total')
      expect(wrapper.find('[data-testid="pager-next"]').exists()).toBe(false)
      const failedRow = wrapper.get('[data-testid="trace-t2-5"]')
      expect(failedRow.text()).toContain('Failed')
      expect(failedRow.text()).toContain('Execution failed')
      expect(wrapper.get('[data-testid="trace-error-t2-5"]').text()).toBe('money · LLM upstream error · Invalid key')
      const debugRow = wrapper.get('[data-testid="trace-t1-5"]')
      expect(debugRow.text()).toContain('Debug mode')
      expect(debugRow.text()).toContain('Edited message')
      expect(wrapper.get('[data-testid="trace-recorded-t1-5"]').text()).toBe('Recorded')
      expect(wrapper.find('[data-testid="trace-recorded-t2-5"]').exists()).toBe(false)
      expect(wrapper.get('[data-testid="trace-error-t0-5"]').text()).toBe(`${t('failure.category.internal')} · The execution record could not be written`)

      await failedRow.trigger('click')
      await flushPromises()
      expect(api.getBlueprintTrace).toHaveBeenCalledWith({ path: { group_id: 12, blueprint_id: 5, trace_id: 't2-5' } })
      const view = wrapper.get('[data-testid="trace-view"]')
      expect(view.attributes('data-trace')).toBe('t2-5')
      expect(view.attributes('data-graph')).toBe('yes')
      expect(view.attributes('data-kinds')).toBe(String(OPTIONS.node_kinds!.length))
      expect(wrapper.find('[data-testid="trace-notice"]').exists()).toBe(false)

      await wrapper.get('[data-testid="traces-back"]').trigger('click')
      expect(wrapper.find('[data-testid="trace-view"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="traces"]').exists()).toBe(true)
    })

    it('opens a trace without a graph and says so once its commit has been cleaned up', async () => {
      api.listBlueprintTraces.mockResolvedValue(res({ items: [row('t1-5')], total: 1 }))
      api.getBlueprintTrace.mockResolvedValue(res({ trace: trace('t1-5', 7) }))
      const wrapper = await mountPage([])
      await wrapper.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="trace-t1-5"]').trigger('click')
      await flushPromises()
      expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 7 } })
      expect(wrapper.get('[data-testid="trace-view"]').attributes('data-graph')).toBe('none')
      expect(wrapper.get('[data-testid="trace-notice"]').text()).toBe(t('blueprintEditor.versionGone'))
    })

    describe('in more than one blueprint (US6)', () => {
      const failedIn = (id: string, blueprint: string | null, node: string) =>
        row(id, { outcome: 'failed', kept_for: 'failed', failed_node: node, failed_blueprint: blueprint, error: { category: 'upstream', reason: 'invalid_key' } })

      it('names the blueprint of a failed node that is in another blueprint, and only the node in this one', async () => {
        api.listBlueprintTraces.mockResolvedValue(res({ items: [failedIn('t1-5', 'k3f9a2', 's1'), failedIn('t2-5', 'main', 'k1'), failedIn('t3-5', null, 'k1')], total: 3 }))
        const w = await mountPage([])
        await w.get('[data-testid="open-traces"]').trigger('click')
        await flushPromises()
        expect(['t1-5', 't2-5', 't3-5'].map((id) => w.get(`[data-testid="trace-error-${id}"] b`).text())).toEqual([
          t('trace.inBlueprint', { blueprint: 'Ad check', node: 'record' }),
          'money',
          'money',
        ])
      })

      it('names the main blueprint by its display name from a sub blueprint', async () => {
        api.listBlueprintTraces.mockResolvedValue(res({ items: [failedIn('t1-9', 'main', 'k1')], total: 1 }))
        const w = await mountPage([], { path: '/groups/12/blueprints/k3f9a2' })
        await w.get('[data-testid="open-traces"]').trigger('click')
        await flushPromises()
        expect(api.listBlueprintTraces).toHaveBeenCalledWith({ path: { group_id: 12, blueprint_id: 9 }, query: { page: 1, limit: 50 } })
        expect(w.get('[data-testid="trace-error-t1-9"] b').text()).toBe(t('trace.inBlueprint', { blueprint: t('blueprintEditor.mainName'), node: 'money' }))
      })

      async function openOne(w: Wrapper) {
        await w.get('[data-testid="open-traces"]').trigger('click')
        await flushPromises()
        await w.get('[data-testid="trace-t1-5"]').trigger('click')
        await flushPromises()
      }

      it('says the graphs are cleaned up when the commit of the trace answers 404', async () => {
        api.listBlueprintTraces.mockResolvedValue(res({ items: [row('t1-5')], total: 1 }))
        api.getBlueprintTrace.mockResolvedValue(res({ trace: trace('t1-5', 7) }))
        const w = await mountPage([])
        await openOne(w)
        expect(w.get('[data-testid="trace-notice"]').text()).toBe(t('blueprintEditor.versionGone'))
        expect([w.get('[data-testid="trace-view"]').attributes('data-graph'), w.get('[data-testid="trace-view"]').attributes('data-graph-state')]).toEqual(['none', 'gone'])
      })

      it('says the graphs did not load when the commit answers 503, and loads them on retry', async () => {
        api.listBlueprintTraces.mockResolvedValue(res({ items: [row('t1-5')], total: 1 }))
        api.getBlueprintTrace.mockResolvedValue(res({ trace: trace('t1-5', 31) }))
        const w = await mountPage([])
        api.getBlueprintCommit.mockResolvedValueOnce(failed(503, 'unavailable'))
        await openOne(w)
        expect(w.get('[data-testid="trace-notice"]').text()).toBe(t('common.loadFailed'))
        expect([w.get('[data-testid="trace-view"]').attributes('data-graph'), w.get('[data-testid="trace-view"]').attributes('data-graph-state')]).toEqual(['none', 'failed'])
        await w.get('[data-testid="trace-retry-graph"]').trigger('click')
        await flushPromises()
        expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 31 } })
        expect([w.get('[data-testid="trace-view"]').attributes('data-graph'), w.get('[data-testid="trace-view"]').attributes('data-graph-state')]).toEqual(['yes', ''])
        expect(w.find('[data-testid="trace-notice"]').exists()).toBe(false)
      })
    })

    it('lists an expired trace with a neutral label and how long it queued', async () => {
      api.listBlueprintTraces.mockResolvedValue(res({ items: [row('t3-5', { outcome: 'expired', kept_for: 'expired', queued_ms: 61000 })], total: 1 }))
      const wrapper = await mountPage([])
      await wrapper.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      const r = wrapper.get('[data-testid="trace-t3-5"]')
      expect(r.classes()).not.toContain('failed')
      const badge = r.get('[data-testid="trace-kept-expired"]')
      expect(badge.text()).toBe('Expired · queued 1 m 1 s')
      expect(badge.classes()).not.toContain('tone-red')
      expect(badge.classes()).not.toContain('tone-warning')
      expect(r.find('.tone-red').exists()).toBe(false)
      i18n.global.locale.value = 'zh-CN'
      await flushPromises()
      expect(r.get('[data-testid="trace-kept-expired"]').text()).toBe('过期放弃 · 排了 1 m 1 s')
      i18n.global.locale.value = 'en'
    })

    it('pages the temporary traces and refreshes the page it is on', async () => {
      vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
      api.listBlueprintTraces.mockResolvedValue(res({ items: Array.from({ length: 50 }, (_, i) => row(`a${i}`)), total: 60 }))
      const wrapper = await mountPage([])
      await wrapper.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="pager-total"]').text()).toBe('60 in total')
      api.listBlueprintTraces.mockResolvedValue(res({ items: Array.from({ length: 10 }, (_, i) => row(`b${i}`)), total: 60 }))
      await wrapper.get('[data-testid="pager-page-2"]').trigger('click')
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenLastCalledWith({ path: { group_id: 12, blueprint_id: 5 }, query: { page: 2, limit: 50 } })
      expect(wrapper.findAll('[data-testid^="trace-b"]')).toHaveLength(10)
      vi.advanceTimersByTime(5000)
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenLastCalledWith({ path: { group_id: 12, blueprint_id: 5 }, query: { page: 2, limit: 50 } })

      api.listBlueprintTraces.mockResolvedValueOnce(res({ items: [], total: 40 })).mockResolvedValue(res({ items: [row('c0')], total: 40 }))
      vi.advanceTimersByTime(5000)
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenLastCalledWith({ path: { group_id: 12, blueprint_id: 5 }, query: { page: 1, limit: 50 } })
      expect(wrapper.find('[data-testid="trace-c0"]').exists()).toBe(true)
    })

    it('refreshes the temporary trace list every 5 seconds while it is shown', async () => {
      vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
      api.listBlueprintTraces.mockResolvedValue(res({ items: [row('t1-5')], total: 1 }))
      api.getBlueprintTrace.mockResolvedValue(res({ trace: trace('t1-5') }))
      const wrapper = await mountPage([])
      vi.advanceTimersByTime(5000)
      await flushPromises()
      expect(api.listBlueprintTraces).not.toHaveBeenCalled()

      await wrapper.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(1)
      vi.advanceTimersByTime(5000)
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(2)
      const button = wrapper.get('[data-testid="traces-refresh"]')
      expect(button.attributes('disabled')).toBeUndefined()
      const fill = button.get('.bp-traces-auto-fill').element
      vi.advanceTimersByTime(5000)
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(3)
      expect(wrapper.get('.bp-traces-auto-fill').element).not.toBe(fill)

      vi.advanceTimersByTime(3000)
      const beforeClick = wrapper.get('.bp-traces-auto-fill').element
      await wrapper.get('[data-testid="traces-refresh"]').trigger('click')
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(4)
      expect(wrapper.get('.bp-traces-auto-fill').element).not.toBe(beforeClick)
      vi.advanceTimersByTime(4000)
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(4)
      vi.advanceTimersByTime(1000)
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(5)

      await wrapper.get('[data-testid="trace-t1-5"]').trigger('click')
      await flushPromises()
      vi.advanceTimersByTime(15000)
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(5)

      await wrapper.get('[data-testid="traces-back"]').trigger('click')
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(6)
      vi.advanceTimersByTime(5000)
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(7)

      wrapper.unmount()
      vi.advanceTimersByTime(5000)
      await flushPromises()
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(7)
    })

    it('says when there are no temporary traces and when one has expired', async () => {
      vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
      api.listBlueprintTraces.mockResolvedValueOnce(res({ items: [], total: 0 }))
      const wrapper = await mountPage([])
      await wrapper.get('[data-testid="open-traces"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="traces-empty"]').text()).toContain('No temporary traces in the last 24 hours')

      api.listBlueprintTraces.mockResolvedValue(res({ items: [row('t1-5')], total: 1 }))
      vi.advanceTimersByTime(5000)
      await flushPromises()
      api.getBlueprintTrace.mockResolvedValue(failed(404, ''))
      await wrapper.get('[data-testid="trace-t1-5"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="trace-notice"]').text()).toContain('expired')
      expect(api.listBlueprintTraces).toHaveBeenCalledTimes(3)
    })
  })

  describe('with a condition node', () => {
    const WITH_CONDITION: Graph = {
      schema: 4,
      nodes: [...GRAPH.nodes!, { id: 'c1', kind: 'condition', name: 'money?', ref: 'c1', pos: [480, 160], config: { expr: 'true' } }],
      edges: [...GRAPH.edges!, { from: 'k1', port: 'out', to: 'c1' }],
    }

    beforeEach(() => {
      fakeCheckTimers()
      commits.set(31, commitDetail(WITH_CONDITION))
    })

    it('puts the check errors of an expression that does not parse on the node', async () => {
      api.checkBlueprintSet.mockResolvedValue(checkResult({ errors: [{ location: 'nodes/c1/config/expr', code: 'expr_syntax', from: 0, to: 15 }] }))
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-c1"]').trigger('click')
      await wrapper.get('[data-testid="condition-expr"]').setValue('d1.money.prob >=')
      await checked()
      const body = api.checkBlueprintSet.mock.calls.at(-1)![0].body as WorkspaceBody
      expect(body.blueprints.main.graph.nodes!.find((n) => n.id === 'c1')!.config).toEqual({ expr: 'd1.money.prob >=' })
      expect(wrapper.get('[data-testid="condition-expr"]').attributes('aria-invalid')).toBe('true')
      expect(wrapper.find('[data-testid="open-issues"]').exists()).toBe(true)
    })

    it('adds a condition node after the decision node with the expression true', async () => {
      const wrapper = await mountPage(MANAGE)
      const palette = wrapper.findAll('[data-testid^="palette-"]').map((b) => b.attributes('data-testid'))
      expect(palette.indexOf('palette-condition')).toBe(palette.indexOf('palette-decision') + 1)
      await wrapper.get('[data-testid="palette-condition"]').trigger('click')
      const added = wrapper.findAll('[data-testid^="pick-"]').at(-1)!
      expect(added.text()).toBe('Condition node')
      expect((wrapper.get('[data-testid="condition-expr"]').element as HTMLTextAreaElement).value).toBe('true')
    })

    it('lists the problems of the live check where they belong, warnings on edges included', async () => {
      api.checkBlueprintSet.mockResolvedValue(
        checkResult({
          errors: [
            { location: 'nodes/k1/inputs/material', code: 'required' },
            { location: 'nodes/c1/ref', code: 'ref_reserved' },
            { location: 'edges/k1/out', code: 'event_mixed' },
          ],
          warnings: [{ location: 'edges/message/out', code: 'maybe_nil' }],
        }),
      )
      const wrapper = await mountPage(MANAGE)
      await checked()
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      expect(wrapper.get('[data-testid="node-input-material"] [data-issue-path="inputs/material"]').text()).toBe(t('graphError.required'))
      expect(wrapper.find('[data-testid="port-issues"]').exists()).toBe(false)
      await wrapper.get('[data-testid="pick-c1"]').trigger('click')
      expect((wrapper.get('[data-testid="node-ref"]').element as HTMLInputElement).value).toBe('c1')
      expect(wrapper.get('[data-testid="node-ref"]').attributes('aria-invalid')).toBe('true')
      expect(wrapper.get('[data-testid="node-ref-issues"]').text()).not.toBe('')
      wrapper.getComponent(CanvasStub).vm.$emit('select', { node: null, edge: null })
      await flushPromises()
      await wrapper.get('[data-testid="open-issues"]').trigger('click')
      expect(wrapper.find('[data-testid="flagged-edge-k1/out"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="flagged-edge-warning-message/out"]').exists()).toBe(true)
    })

    it('draws a maybe_nil warning on its edge with the hint as hover text', async () => {
      api.checkBlueprintSet.mockResolvedValue(checkResult({ warnings: [{ location: 'edges/message/out', code: 'maybe_nil' }] }))
      const wrapper = await mountPage(MANAGE)
      expect(wrapper.find('[data-testid^="edge-warning-"]').exists()).toBe(false)
      await checked()
      expect(wrapper.findAll('[data-testid^="edge-warning-"]').map((w) => w.attributes('data-testid'))).toEqual(['edge-warning-message/out'])
      // 和组件引用的同一个文案键比；换语言后要跟着换成另一份文案
      const en = t('graphWarning.maybe_nil')
      expect(wrapper.get('[data-testid="edge-warning-message/out"]').text()).toBe(en)
      i18n.global.locale.value = 'zh-CN'
      await flushPromises()
      expect(t('graphWarning.maybe_nil')).not.toBe(en)
      expect(wrapper.get('[data-testid="edge-warning-message/out"]').text()).toBe(t('graphWarning.maybe_nil'))
    })

    it('shows expression errors and warnings under the expression with the part they are about', async () => {
      commits.set(31, commitDetail({ ...WITH_CONDITION, nodes: WITH_CONDITION.nodes!.map((n) => (n.id === 'c1' ? ({ ...n, config: { expr: 'd1.mony.prob >= 50' } } as typeof n) : n)) }))
      api.checkBlueprintSet.mockResolvedValue(
        checkResult({
          errors: [{ location: 'nodes/c1/config/expr', code: 'expr_unknown_field', from: 3, to: 7, param: 'mony' }],
          warnings: [{ location: 'nodes/c1/config/expr', code: 'expr_out_of_range', from: 16, to: 18 }],
        }),
      )
      const wrapper = await mountPage(MANAGE)
      await checked()
      await wrapper.get('[data-testid="pick-c1"]').trigger('click')
      const errors = wrapper.get('[data-testid="condition-expr-issues"]')
      expect(errors.text()).toContain('There is no field mony')
      expect(errors.get('[data-testid="issue-slice"]').text()).toBe('mony')
      expect(wrapper.get('[data-testid="condition-expr-warnings"]').text()).toContain('outside that range')
      expect(wrapper.get('[data-testid="condition-expr-warnings"]').text()).toContain('50')
      expect(wrapper.find('[data-testid="inspector-warnings"]').exists()).toBe(false)
    })

    it('hands the scope of the live check to the expression input', async () => {
      const scope = { d1: { kind: 'struct', fields: { money: { kind: 'struct', fields: { prob: { kind: 'number' } } } } } }
      api.checkBlueprintSet.mockResolvedValue(checkResult({ scope }))
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-c1"]').trigger('click')
      expect(JSON.parse(wrapper.get('[data-testid="condition-expr"]').attributes('data-scope')!)).toEqual({})
      await checked()
      expect(JSON.parse(wrapper.get('[data-testid="condition-expr"]').attributes('data-scope')!)).toEqual(scope)
    })

    it('renames d1 used by two condition nodes and commits the renamed graph', async () => {
      commits.set(
        31,
        commitDetail({
          schema: 4,
          nodes: [
            ...GRAPH.nodes!,
            { id: 'c1', kind: 'condition', name: 'money?', ref: 'c1', pos: [480, 160], config: { expr: 'd1.money.prob >= 0.5' } },
            { id: 'c2', kind: 'condition', name: 'sure?', ref: 'c2', pos: [480, 320], config: { expr: 'd1 != nil and d1.d1x.answer == "d1"' } },
          ],
          edges: [...GRAPH.edges!, { from: 'k1', port: 'out', to: 'c1' }, { from: 'c1', port: 'yes', to: 'c2' }],
        }),
      )
      accept()
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      const ref = wrapper.get('[data-testid="node-ref"]')
      expect(ref.attributes('maxlength')).toBe('32')
      for (const typed of ['', 'j', 'je', 'jev']) {
        ;(ref.element as HTMLInputElement).value = typed
        await ref.trigger('input')
      }
      await ref.trigger('change')
      await commit(wrapper)
      expect(sentNode('k1').ref).toBe('jev')
      expect(sentNode('c1').config).toEqual({ expr: 'jev.money.prob >= 0.5' })
      expect(sentNode('c2').config).toEqual({ expr: 'jev != nil and jev.d1x.answer == "d1"' })
      expect(sent().blueprints.main.graph.edges).toEqual([
        { from: 'message', port: 'out', to: 'k1' },
        { from: 'k1', port: 'out', to: 'c1' },
        { from: 'c1', port: 'yes', to: 'c2' },
      ])
    })

    it('commits the graph as it is right after the expression changed, without waiting for the check', async () => {
      accept()
      const wrapper = await mountPage(MANAGE)
      await checked()
      const calls = api.checkBlueprintSet.mock.calls.length
      await wrapper.get('[data-testid="pick-c1"]').trigger('click')
      await wrapper.get('[data-testid="condition-expr"]').setValue('d1.money.prob >= 0.7')
      await commit(wrapper)
      expect(api.checkBlueprintSet.mock.calls.length).toBe(calls)
      expect(api.commitBlueprints).toHaveBeenCalledTimes(1)
      expect(sentNode('c1').config).toEqual({ expr: 'd1.money.prob >= 0.7' })
    })

    it('does not check a read-only blueprint', async () => {
      await mountPage([])
      await checked()
      expect(api.checkBlueprintSet).not.toHaveBeenCalled()
    })
  })

  describe('with KV nodes', () => {
    const KEY = 'warn:{{ message.sender.name }}'
    const WITH_KV: Graph = {
      schema: 4,
      nodes: [...GRAPH.nodes!, { id: 'w1', kind: 'kv_write', name: 'count', ref: 'kvdb1', pos: [480, 160], config: { op: 'incr', key: KEY, amount: '1', max_wait: 10 } }],
      edges: [...GRAPH.edges!, { from: 'k1', port: 'out', to: 'w1' }],
    }

    it('lists both KV nodes under Data and adds them as kvdb1 and kvdb2 with an empty key and a 10 second wait', async () => {
      accept()
      const wrapper = await mountPage(MANAGE)
      const groups = wrapper.findAll('.bp-palette-group')
      expect(groups.map((g) => g.get('h3').text())).toContain('Data')
      const data = groups.find((g) => g.get('h3').text() === 'Data')!
      expect(data.findAll('[data-testid^="palette-"]').map((b) => b.attributes('data-testid'))).toEqual(['palette-kv_read', 'palette-kv_write'])
      expect(data.get('[data-testid="palette-kv_read"]').classes()).toContain('cat-data')
      await wrapper.get('[data-testid="palette-kv_read"]').trigger('click')
      await wrapper.get('[data-testid="palette-kv_write"]').trigger('click')
      await commit(wrapper)
      const added = sent().blueprints.main.graph.nodes!.filter((n) => n.kind === 'kv_read' || n.kind === 'kv_write')
      expect(added.map((n) => [n.kind, n.ref, n.name])).toEqual([
        ['kv_read', 'kvdb1', 'Read KV'],
        ['kv_write', 'kvdb2', 'Write KV'],
      ])
      expect(added[0].config).toEqual({ op: 'get', key: '', max_wait: 10 })
      expect(added[1].config).toEqual({ op: 'set', key: '', value: '', if: 'always', expiry: 'clear', max_wait: 10 })
    })

    it('opens the KV inspector and puts the key errors and warnings in the form, not in the summary', async () => {
      fakeCheckTimers()
      commits.set(31, commitDetail(WITH_KV))
      api.checkBlueprintSet.mockResolvedValue(
        checkResult({
          errors: [{ location: 'nodes/w1/config/key', code: 'kv_key_invalid', from: 0, to: KEY.length }],
          warnings: [
            { location: 'nodes/w1/config/op', code: 'group_kv_disabled' },
            { location: 'nodes/w1/config/key', code: 'kv_key_free_text' },
          ],
        }),
      )
      const wrapper = await mountPage(MANAGE)
      await checked()
      await wrapper.get('[data-testid="pick-w1"]').trigger('click')
      expect((wrapper.get('[data-testid="kv-op"]').element as HTMLSelectElement).value).toBe('incr')
      expect(wrapper.get('[data-testid="kv-key-issues"]').text()).toContain('Invalid key name')
      expect(wrapper.get('[data-testid="kv-key-warnings"]').text()).toContain('free text')
      expect(wrapper.get('[data-testid="kv-warnings"]').text()).toContain('group KV store is not available')
      expect(wrapper.find('[data-testid="inspector-warnings"]').exists()).toBe(false)
    })
  })

  describe('dry run', () => {
    const DRY_TRACE = {
      v: 4,
      task: 'dry-ab12',
      commit: null,
      workspace: true,
      dry_run: true,
      group_id: 12,
      event: 'message',
      trigger: 'dry_run',
      started_at: '2026-12-19T10:00:00Z',
      duration_ms: 120,
      outcome: 'ok',
      main: {
        blueprint: { key: 'main' },
        steps: [
          { node_id: 'message', kind: 'event_source', name: '消息源', started_at: '', duration_ms: 0, status: 'ok', port: 'out' },
          { node_id: 'k1', kind: 'decision', name: 'money', started_at: '', duration_ms: 100, status: 'failed', port: null, error: { category: 'upstream', reason: 'timeout' } },
        ],
      },
    }

    function deferred<T>() {
      let resolve!: (v: T) => void
      const promise = new Promise<T>((r) => (resolve = r))
      return { promise, resolve }
    }

    async function dryRun(wrapper: Wrapper) {
      await wrapper.get('[data-testid="open-dry-run"]').trigger('click')
      await wrapper.get('[data-testid="dry-dialog-run"]').trigger('click')
      await flushPromises()
    }

    // US6：子蓝图上也能试跑（子蓝图试跑的完整测试在别处）
    it('is not offered without group.blueprints.manage, and is offered on a sub blueprint', async () => {
      const viewer = await mountPage([])
      expect(viewer.find('[data-testid="open-dry-run"]').exists()).toBe(false)
      viewer.unmount()
      const sub = await mountPage(MANAGE, { path: '/groups/12/blueprints/k3f9a2' })
      expect(sub.get('[data-testid="open-dry-run"]').attributes('disabled')).toBeUndefined()
    })

    it('dry runs the uncommitted workspace and marks the walked nodes and lines on the canvas', async () => {
      api.runBlueprintDryRun.mockResolvedValue(res({ trace: DRY_TRACE }))
      const wrapper = await mountPage(MANAGE)
      expect(wrapper.get('[data-testid="open-dry-run"]').text()).toBe('Dry run')
      expect(wrapper.get('[data-testid="canvas"]').attributes('data-walked-nodes')).toBeUndefined()
      await rename(wrapper, 'r1', 'ads')
      await wrapper.get('[data-testid="open-dry-run"]').trigger('click')
      expect(wrapper.get('[data-testid="dry-dialog"]').attributes('data-event')).toBe('message')
      await wrapper.get('[data-testid="dry-dialog-run"]').trigger('click')
      await flushPromises()
      const call = api.runBlueprintDryRun.mock.calls[0][0]
      expect(call.path).toEqual({ group_id: 12 })
      expect(call.body.base).toBe(31)
      expect(call.body.target).toBe('main')
      expect(call.body.sample).toEqual({ record_id: 77 })
      expect(call.body.images).toBeUndefined()
      expect(call.body.blueprints.main.graph.nodes.find((n: { id: string }) => n.id === 'r1').name).toBe('ads')
      const canvas = wrapper.get('[data-testid="canvas"]')
      expect(canvas.attributes('data-walked-nodes')).toBe('message:1,k1:2!')
      expect(canvas.attributes('data-walked-edges')).toBe('message/out')
      expect(wrapper.find('[data-testid="dry-dialog"]').exists()).toBe(false)
      expect(wrapper.get('[data-testid="dry-run-drawer"]').attributes('data-trace')).toBe('dry-ab12')
      expect(toast.success).toHaveBeenCalled()
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))
    })

    it('finds the node of a step on the canvas', async () => {
      api.runBlueprintDryRun.mockResolvedValue(res({ trace: DRY_TRACE }))
      const wrapper = await mountPage(MANAGE)
      await dryRun(wrapper)
      canvasApi.keepVisible.mockReset()
      await wrapper.get('[data-testid="dry-run-locate"]').trigger('click')
      expect(canvasApi.keepVisible).toHaveBeenCalledWith('k1', expect.any(Number))
    })

    it('keeps the marks when a node is only moved', async () => {
      api.runBlueprintDryRun.mockResolvedValue(res({ trace: DRY_TRACE }))
      const wrapper = await mountPage(MANAGE)
      await dryRun(wrapper)
      await move(wrapper, 'k1', { x: 300, y: 40 })
      expect(wrapper.get('[data-testid="canvas"]').attributes('data-walked-nodes')).toBe('message:1,k1:2!')
      expect(wrapper.find('[data-testid="dry-run-stale"]').exists()).toBe(false)
    })

    it('keeps the result once the graph changes, takes the marks off the canvas and says it is out of date', async () => {
      api.runBlueprintDryRun.mockResolvedValue(res({ trace: DRY_TRACE }))
      const wrapper = await mountPage(MANAGE)
      await dryRun(wrapper)
      expect(wrapper.find('[data-testid="dry-run-drawer"]').exists()).toBe(true)
      await rename(wrapper, 'k1', 'money2')
      expect(wrapper.get('[data-testid="canvas"]').attributes('data-walked-nodes')).toBeUndefined()
      expect(wrapper.get('[data-testid="canvas"]').attributes('data-walked-edges')).toBeUndefined()
      expect(wrapper.find('[data-testid="dry-run-drawer"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="dry-run-stale"]').exists()).toBe(true)
    })

    it('reopens the result and clears the marks from the toolbar', async () => {
      api.runBlueprintDryRun.mockResolvedValue(res({ trace: DRY_TRACE }))
      const wrapper = await mountPage(MANAGE)
      expect(wrapper.find('[data-testid="dry-run-result"]').exists()).toBe(false)
      await dryRun(wrapper)
      await wrapper.get('[data-testid="dry-run-clear"]').trigger('click')
      expect(wrapper.find('[data-testid="dry-run-result"]').exists()).toBe(false)

      await dryRun(wrapper)
      wrapper.getComponent(DryDrawerStub).vm.$emit('update:show', false)
      await flushPromises()
      expect(wrapper.find('[data-testid="dry-run-drawer"]').exists()).toBe(false)
      await wrapper.get('[data-testid="dry-run-result"]').trigger('click')
      expect(wrapper.find('[data-testid="dry-run-drawer"]').exists()).toBe(true)
      await wrapper.get('[data-testid="dry-run-clear-marks"]').trigger('click')
      expect(wrapper.get('[data-testid="canvas"]').attributes('data-walked-nodes')).toBeUndefined()
      expect(wrapper.find('[data-testid="dry-run-result"]').exists()).toBe(false)
    })

    it('shows it is running, lets the dialog close without cancelling, and drops a result for a graph that has changed since', async () => {
      const pending = deferred<ReturnType<typeof res>>()
      api.runBlueprintDryRun.mockReturnValue(pending.promise)
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-dry-run"]').trigger('click')
      await wrapper.get('[data-testid="dry-dialog-run"]').trigger('click')
      expect(wrapper.get('[data-testid="open-dry-run"]').text()).toBe('Dry run in progress')
      expect(wrapper.get('[data-testid="dry-dialog"]').attributes('data-running')).toBe('true')
      await wrapper.get('[data-testid="dry-dialog-close"]').trigger('click')
      expect(wrapper.find('[data-testid="dry-dialog"]').exists()).toBe(false)
      await rename(wrapper, 'r1', 'ads')
      pending.resolve(res({ trace: DRY_TRACE }))
      await flushPromises()
      expect(api.runBlueprintDryRun).toHaveBeenCalledTimes(1)
      expect(wrapper.get('[data-testid="canvas"]').attributes('data-walked-nodes')).toBeUndefined()
      expect(wrapper.find('[data-testid="dry-run-drawer"]').exists()).toBe(false)
      expect(wrapper.get('[data-testid="editor-notice"]').text()).toContain('The graph changed during the dry run')
      expect(wrapper.get('[data-testid="open-dry-run"]').text()).toBe('Dry run')
    })

    it('keeps a result that comes back after the dialog was closed', async () => {
      const pending = deferred<ReturnType<typeof res>>()
      api.runBlueprintDryRun.mockReturnValue(pending.promise)
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-dry-run"]').trigger('click')
      await wrapper.get('[data-testid="dry-dialog-run"]').trigger('click')
      await wrapper.get('[data-testid="dry-dialog-close"]').trigger('click')
      pending.resolve(res({ trace: DRY_TRACE }))
      await flushPromises()
      expect(wrapper.get('[data-testid="canvas"]').attributes('data-walked-nodes')).toBe('message:1,k1:2!')
    })

    it('checks again and locates graph errors when the dry run is refused for them', async () => {
      api.runBlueprintDryRun.mockResolvedValue(failed(422, 'graph_invalid'))
      api.checkBlueprintSet.mockResolvedValue(checkResult({ errors: [{ location: 'nodes/k1/config/questions/0/instructions', code: 'required' }] }))
      const wrapper = await mountPage(MANAGE)
      await dryRun(wrapper)
      expect(wrapper.find('[data-testid="dry-dialog"]').exists()).toBe(false)
      expect(api.checkBlueprintSet).toHaveBeenCalled()
      expect(wrapper.get('[data-testid="editor-notice"]').text()).toContain('1 error')
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      expect(wrapper.get('[data-testid="inspector-k1"]').get('[data-testid="question-0"]').text()).toContain('Required')
    })

    it('says when the sample is gone and refreshes the lists', async () => {
      api.runBlueprintDryRun.mockResolvedValue(failed(404, 'sample_not_found'))
      const wrapper = await mountPage(MANAGE)
      await dryRun(wrapper)
      expect(wrapper.get('[data-testid="dry-dialog-error"]').text()).toBe('This sample is gone; the list has been refreshed.')
      expect(dryDialogApi.refresh).toHaveBeenCalled()
    })

    it('puts a refused form on its fields', async () => {
      api.runBlueprintDryRun.mockResolvedValue(failed(422, 'sample_invalid', [{ location: 'body.sample.form.sender.name', message: 'required' }]))
      const wrapper = await mountPage(MANAGE)
      await dryRun(wrapper)
      expect(wrapper.get('[data-testid="dry-dialog-error"]').text()).toContain('not valid')
      expect(JSON.parse(wrapper.get('[data-testid="dry-dialog-fields"]').text())).toEqual([{ location: 'body.sample.form.sender.name', message: 'required' }])
    })

    it('says how long to wait when dry runs are too frequent', async () => {
      api.runBlueprintDryRun.mockResolvedValue({
        data: undefined,
        error: { status: 429 },
        response: new Response(null, { status: 429, headers: { 'X-Madoumaki-Reason': 'dry_run_rate_limited', 'Retry-After': '37' } }),
      })
      const wrapper = await mountPage(MANAGE)
      await dryRun(wrapper)
      expect(wrapper.get('[data-testid="dry-dialog-error"]').text()).toBe('Too many dry runs. Try again in 37 s.')
    })

    it('says in Chinese how long to wait when the dialog was closed meanwhile', async () => {
      i18n.global.locale.value = 'zh-CN'
      const pending = deferred<unknown>()
      api.runBlueprintDryRun.mockReturnValue(pending.promise)
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="open-dry-run"]').trigger('click')
      await wrapper.get('[data-testid="dry-dialog-run"]').trigger('click')
      await wrapper.get('[data-testid="dry-dialog-close"]').trigger('click')
      pending.resolve({
        data: undefined,
        error: { status: 429 },
        response: new Response(null, { status: 429, headers: { 'X-Madoumaki-Reason': 'dry_run_rate_limited', 'Retry-After': '5' } }),
      })
      await flushPromises()
      expect(wrapper.get('[data-testid="editor-notice"]').text()).toContain('试跑太频繁，5 秒后再试。')
    })

    describe('on a sub blueprint (US6)', () => {
      const PLAIN = [
        { id: 'i_who', name: '谁', type: 'participant', required: true, help: '' },
        { id: 'i_n', name: '次数', type: 'number', required: false, help: '' },
      ]
      const subWith = (event: string, inputs: unknown[]): Graph => ({
        schema: 4,
        nodes: [
          { id: 'start', kind: 'start', name: 'Start', pos: [0, 0], config: { event, inputs, enrich: {} } },
          { id: 's1', kind: 'record_sink', name: 'record', ref: 'r1', pos: [240, 0], config: { image_storage: 'metadata' } },
        ] as unknown as GraphNode[],
        edges: [{ from: 'start', port: 'out', to: 's1' }],
      })
      const SUB_MJ = subWith('member_join', PLAIN)
      const STORE = storageKey(111, 12)
      const SUB_PATH = '/groups/12/blueprints/k3f9a2'
      const dialogProps = (w: Wrapper) => {
        const d = w.getComponent(DryDialogStub)
        return { blueprintId: d.props('blueprintId'), event: d.props('event'), vars: d.props('vars'), blueprintName: d.props('blueprintName'), plainInputs: d.props('plainInputs') }
      }
      const varsOf = (event: string) => OPTIONS.events!.find((e) => e.event === event)!.vars

      beforeEach(() => {
        commits.set(31, {
          commit: HEAD,
          folders: [],
          blueprints: [
            { id: 5, key: 'main', name: 'main', folder: null, graph: GRAPH, is_main: true, version: 3 },
            { id: 9, key: 'k3f9a2', name: 'Ad check', folder: null, graph: SUB_MJ, is_main: false, version: 1 },
          ],
        })
      })

      async function runWithInputs(w: Wrapper) {
        await w.get('[data-testid="open-dry-run"]').trigger('click')
        await w.get('[data-testid="dry-dialog-run-inputs"]').trigger('click')
        await flushPromises()
      }

      it('targets the sub blueprint and passes on the plain inputs the dialog gave, by input ID', async () => {
        api.runBlueprintDryRun.mockResolvedValue(res({ trace: DRY_TRACE }))
        const w = await mountPage(MANAGE, { path: SUB_PATH })
        await runWithInputs(w)
        expect(api.runBlueprintDryRun).toHaveBeenCalledTimes(1)
        const call = api.runBlueprintDryRun.mock.calls[0][0] as { path: unknown; body: Record<string, unknown> }
        expect(call.path).toEqual({ group_id: 12 })
        expect(call.body).toEqual({ base: 31, blueprints: {}, deleted: [], folders: {}, target: 'k3f9a2', sample: { record_id: 77 }, inputs: { i_who: { ref: 'evt.member_join.member' }, i_n: { const: 3 } } })
      })

      it('sends no inputs key from the main blueprint, even when the dialog hands some over', async () => {
        api.runBlueprintDryRun.mockResolvedValue(res({ trace: DRY_TRACE }))
        const w = await mountPage(MANAGE)
        await runWithInputs(w)
        const body = (api.runBlueprintDryRun.mock.calls[0][0] as { body: Record<string, unknown> }).body
        expect(body.target).toBe('main')
        expect(Object.keys(body).sort()).toEqual(['base', 'blueprints', 'deleted', 'folders', 'sample', 'target'])
      })

      it('hands the dialog the ID, name, event, variables and plain inputs of the sub blueprint', async () => {
        const w = await mountPage(MANAGE, { path: SUB_PATH })
        expect(dialogProps(w)).toEqual({ blueprintId: 9, event: 'member_join', vars: varsOf('member_join'), blueprintName: 'Ad check', plainInputs: PLAIN })
      })

      it('hands the dialog no plain inputs and no name on the main blueprint', async () => {
        const w = await mountPage(MANAGE)
        expect(dialogProps(w)).toEqual({ blueprintId: 5, event: 'message', vars: varsOf('message'), blueprintName: undefined, plainInputs: undefined })
      })

      it('takes the plain inputs and the event from the start node as changed in the workspace', async () => {
        const changed = [{ id: 'i_who', name: '成员', type: 'participant', required: true, help: '' }]
        localStorage.setItem(STORE, JSON.stringify({ v: 1, base: 31, folders: null, deleted: [], conflicts: [] }))
        localStorage.setItem(`${STORE}.k3f9a2`, JSON.stringify({ name: 'Ad check', folder: null, graph: subWith('join_request', changed) }))
        const w = await mountPage(MANAGE, { path: SUB_PATH })
        expect(dialogProps(w)).toEqual({ blueprintId: 9, event: 'join_request', vars: varsOf('join_request'), blueprintName: 'Ad check', plainInputs: changed })
      })

      it('gives ID 0 for a sub blueprint that was never committed', async () => {
        localStorage.setItem(STORE, JSON.stringify({ v: 1, base: 31, folders: null, deleted: [], conflicts: [] }))
        localStorage.setItem(`${STORE}.knew0001`, JSON.stringify({ name: '新的', folder: null, graph: SUB_MJ }))
        const w = await mountPage(MANAGE, { path: '/groups/12/blueprints/knew0001' })
        expect(dialogProps(w)).toEqual({ blueprintId: 0, event: 'member_join', vars: varsOf('member_join'), blueprintName: '新的', plainInputs: PLAIN })
      })

      it('hands a refused plain input back to the dialog, which stays open', async () => {
        const errors = [{ location: 'body.inputs/i_n', message: 'expected_number' }]
        api.runBlueprintDryRun.mockResolvedValue(failed(422, 'invalid_input', errors))
        const w = await mountPage(MANAGE, { path: SUB_PATH })
        await runWithInputs(w)
        expect(w.find('[data-testid="dry-dialog"]').exists()).toBe(true)
        expect(JSON.parse(w.get('[data-testid="dry-dialog-fields"]').text())).toEqual(errors)
        expect(w.get('[data-testid="dry-dialog-error"]').text()).toBe(t('blueprintEditor.dryRun.error.invalid'))
      })

      it('says the sample is another event than the start node on 422 sample_invalid', async () => {
        api.runBlueprintDryRun.mockResolvedValue(failed(422, 'sample_invalid'))
        const w = await mountPage(MANAGE, { path: SUB_PATH })
        await runWithInputs(w)
        expect(w.get('[data-testid="dry-dialog-error"]').text()).toBe(t('blueprintEditor.dryRun.error.sampleEvent'))
      })

      it('keeps the general wording for 422 sample_invalid on the main blueprint', async () => {
        api.runBlueprintDryRun.mockResolvedValue(failed(422, 'sample_invalid'))
        const w = await mountPage(MANAGE)
        await dryRun(w)
        expect(w.get('[data-testid="dry-dialog-error"]').text()).toBe(t('blueprintEditor.dryRun.error.invalid'))
      })

      it('hands the result drawer the graphs of the workspace, uncommitted changes included', async () => {
        const mainEdited: Graph = { ...GRAPH, nodes: GRAPH.nodes!.map((n) => (n.id === 'r1' ? { ...n, name: 'ads' } : n)) }
        localStorage.setItem(STORE, JSON.stringify({ v: 1, base: 31, folders: null, deleted: [], conflicts: [] }))
        localStorage.setItem(`${STORE}.main`, JSON.stringify({ name: 'main', folder: null, graph: mainEdited }))
        api.runBlueprintDryRun.mockResolvedValue(res({ trace: DRY_TRACE }))
        const w = await mountPage(MANAGE, { path: SUB_PATH })
        await runWithInputs(w)
        expect(w.getComponent(DryDrawerStub).props('graphs')).toEqual({ main: mainEdited, k3f9a2: SUB_MJ })
      })
    })

    it('says when dry runs are not available right now', async () => {
      api.runBlueprintDryRun.mockResolvedValue(failed(503, 'dry_run_unavailable'))
      const wrapper = await mountPage(MANAGE)
      await dryRun(wrapper)
      expect(wrapper.get('[data-testid="dry-dialog-error"]').text()).toBe('Dry runs are not available right now. Try again later.')
    })

    it('says when the uploaded images are too large', async () => {
      api.runBlueprintDryRun.mockResolvedValue(failed(413, ''))
      const wrapper = await mountPage(MANAGE)
      await dryRun(wrapper)
      expect(wrapper.get('[data-testid="dry-dialog-error"]').text()).toBe('The uploaded images are too large.')
    })
  })

  describe('node description', () => {
    const DESCRIBED: Graph = { ...GRAPH, nodes: GRAPH.nodes!.map((n) => (n.id === 'k1' ? { ...n, description: '看有没有谈钱' } : n)) }

    it('edits the description right after the name, counted against the limit from the options', async () => {
      api.getBlueprintOptions.mockResolvedValue(res({ ...OPTIONS, limits: { ...OPTIONS.limits, node_description: 64 } }))
      accept()
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      const fields = wrapper.get('[data-testid="inspector-k1"]').findAll('input').map((i) => i.attributes('data-testid'))
      expect(fields.indexOf('node-description')).toBe(fields.indexOf('node-name') + 1)
      const input = wrapper.get('[data-testid="node-description"]')
      expect(input.attributes('maxlength')).toBe('64')
      expect((input.element as HTMLInputElement).value).toBe('')
      expect(wrapper.get('[data-testid="node-description-count"]').text()).toBe('0 / 64')
      await input.setValue('看有没有谈钱')
      expect(wrapper.get('[data-testid="node-description-count"]').text()).toBe('6 / 64')
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))
      await commit(wrapper)
      expect(sentNode('k1').description).toBe('看有没有谈钱')
      expect(sent().blueprints.main.graph.nodes!.filter((n) => 'description' in n).map((n) => n.id)).toEqual(['k1'])
    })

    it('leaves the key out once the description is cleared', async () => {
      commits.set(31, commitDetail(DESCRIBED))
      accept()
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      expect((wrapper.get('[data-testid="node-description"]').element as HTMLInputElement).value).toBe('看有没有谈钱')
      await wrapper.get('[data-testid="node-description"]').setValue('')
      await commit(wrapper)
      expect(sent().blueprints.main.graph.nodes!.some((n) => 'description' in n)).toBe(false)
    })

    it('puts the structural errors at nodes/<id>/description on the description field', async () => {
      refuse([{ location: 'nodes/k1/description', code: 'too_long' }])
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'k1', 'money2')
      await commit(wrapper)
      expect(wrapper.get('[data-testid="node-description"]').attributes('aria-invalid')).toBe('true')
      expect(wrapper.get('[data-testid="node-name"]').attributes('aria-invalid')).toBe('false')
      expect(wrapper.get('[data-testid="node-description-issues"]').text()).toBe('Longer than 120 characters')

      refuse([{ location: 'nodes/k1/description', code: 'invalid_chars' }])
      await wrapper.get('[data-testid="commit-form"]').trigger('submit')
      await flushPromises()
      expect(wrapper.get('[data-testid="node-description-issues"]').text()).toBe('No line breaks, tabs or other control characters')
    })

    it('shows the description but does not let it change without group.blueprints.manage', async () => {
      commits.set(31, commitDetail(DESCRIBED))
      const wrapper = await mountPage([])
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      const input = wrapper.get('[data-testid="node-description"]')
      expect((input.element as HTMLInputElement).value).toBe('看有没有谈钱')
      expect(input.attributes('disabled')).toBeDefined()
    })

    it('does not count an opened graph as uncommitted, with or without descriptions', async () => {
      for (const graph of [GRAPH, DESCRIBED]) {
        commits.set(31, commitDetail(graph))
        const wrapper = await mountPage(MANAGE)
        expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
        expect(wrapper.get('[data-testid="commit"]').attributes('disabled')).toBeDefined()
        expect(localStorage.getItem(storageKey(111, 12, 'main'))).toBeNull()
        wrapper.unmount()
      }
    })
  })

  describe('undo and redo', () => {
    it('undoes and redoes a change of the graph with the keyboard and the toolbar', async () => {
      const wrapper = await mountPage(MANAGE)
      expect(wrapper.get('[data-testid="undo"]').attributes('disabled')).toBeDefined()
      expect(wrapper.get('[data-testid="undo"]').attributes('aria-label')).toBe('Undo')
      expect(wrapper.get('[data-testid="redo"]').attributes('aria-label')).toBe('Redo')
      await rename(wrapper, 'r1', 'ads')
      expect(wrapper.get('[data-testid="undo"]').attributes('disabled')).toBeUndefined()
      expect(press('z', { ctrl: true }).defaultPrevented).toBe(true)
      await flushPromises()
      expect(names(wrapper)).toEqual(['消息源', 'money', 'record'])
      expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
      press('z', { ctrl: true, shift: true })
      await flushPromises()
      expect(names(wrapper)).toContain('ads')
      press('z', { meta: true })
      await flushPromises()
      press('y', { ctrl: true })
      await flushPromises()
      expect(names(wrapper)).toContain('ads')
      await wrapper.get('[data-testid="undo"]').trigger('click')
      expect(names(wrapper)).toContain('record')
      await wrapper.get('[data-testid="redo"]').trigger('click')
      expect(names(wrapper)).toContain('ads')
      expect(wrapper.get('[data-testid="redo"]').attributes('disabled')).toBeDefined()
    })

    it('takes back typing in one field as one step, and a new step after the field lost focus', async () => {
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-r1"]').trigger('click')
      const input = wrapper.get('[data-testid="node-name"]')
      for (const v of ['r', 'ra', 'rad']) await input.setValue(v)
      await input.trigger('focusout')
      await input.setValue('rads')
      press('z', { ctrl: true })
      await flushPromises()
      expect(names(wrapper)).toContain('rad')
      press('z', { ctrl: true })
      await flushPromises()
      expect(names(wrapper)).toContain('record')
    })

    it('takes back one drag as one step', async () => {
      const wrapper = await mountPage(MANAGE)
      const at = () => wrapper.getComponent(CanvasStub).props('nodes').find((n) => n.id === 'k1')!.position
      await move(wrapper, 'k1', { x: 250, y: 4 })
      await move(wrapper, 'k1', { x: 260, y: 8 })
      wrapper.getComponent(CanvasStub).vm.$emit('drag-end')
      await move(wrapper, 'k1', { x: 300, y: 8 })
      press('z', { ctrl: true })
      await flushPromises()
      expect(at()).toEqual({ x: 260, y: 8 })
      press('z', { ctrl: true })
      await flushPromises()
      expect(at()).toEqual({ x: 240, y: 0 })
    })

    it('brings back a deleted node with its edges', async () => {
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      await wrapper.get('[data-testid="delete-node"]').trigger('click')
      expect(names(wrapper)).toEqual(['消息源', 'record'])
      press('z', { ctrl: true })
      await flushPromises()
      expect(names(wrapper)).toEqual(['消息源', 'money', 'record'])
      expect(wrapper.get('[data-testid="commit"]').attributes('disabled')).toBeDefined()
    })

    it('leaves the keys to a text field that has focus', async () => {
      const wrapper = await mountPage(MANAGE, { attach: true })
      await rename(wrapper, 'r1', 'ads')
      const e = press('z', { ctrl: true }, wrapper.get('[data-testid="node-name"]').element)
      await flushPromises()
      expect(e.defaultPrevented).toBe(false)
      expect(names(wrapper)).toContain('ads')
    })

    it('forgets the steps once the workspace is committed', async () => {
      accept()
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', 'ads')
      await commit(wrapper)
      expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
      expect(wrapper.get('[data-testid="undo"]').attributes('disabled')).toBeDefined()
      press('z', { ctrl: true })
      await flushPromises()
      expect(names(wrapper)).toContain('ads')
    })

    it('is not there for a read-only user', async () => {
      const viewer = await mountPage([])
      expect(viewer.find('[data-testid="undo"]').exists()).toBe(false)
      press('z', { ctrl: true })
      await flushPromises()
      expect(names(viewer)).toEqual(['消息源', 'money', 'record'])
    })
  })

  describe('keyboard', () => {
    it('opens the commit dialog with Ctrl+S, also from a text field, and not when there is nothing to commit', async () => {
      const wrapper = await mountPage(MANAGE, { attach: true })
      expect(press('s', { ctrl: true }).defaultPrevented).toBe(true)
      await flushPromises()
      expect(wrapper.find('[data-testid="commit-dialog"]').exists()).toBe(false)
      await rename(wrapper, 'r1', 'ads')
      const e = press('s', { ctrl: true }, wrapper.get('[data-testid="node-name"]').element)
      await flushPromises()
      expect(e.defaultPrevented).toBe(true)
      expect(wrapper.find('[data-testid="commit-dialog"]').exists()).toBe(true)
      expect(api.commitBlueprints).not.toHaveBeenCalled()
    })

    it('lists the shortcuts from the toolbar and with ?', async () => {
      const wrapper = await mountPage(MANAGE, { attach: true })
      const panel = () => document.querySelector('[data-testid="shortcuts"]')
      expect(panel()).toBeNull()
      await wrapper.get('[data-testid="open-shortcuts"]').trigger('click')
      await flushPromises()
      const text = panel()!.textContent
      for (const s of ['Undo', 'Redo', t('blueprintEditor.keys.save.does'), 'Delete', 'Right mouse button', 'Shift', 'Arrow keys']) expect(text).toContain(s)
      wrapper.unmount()
      await flushPromises()
      await mountPage(MANAGE, { attach: true })
      expect(panel()).toBeNull()
      press('?', { shift: true })
      await flushPromises()
      expect(panel()).not.toBeNull()
    })
  })

  describe('editing details', () => {
    it('replaces the edge of a taken execution output and says so', async () => {
      const wrapper = await mountPage(MANAGE)
      wrapper.getComponent(CanvasStub).vm.$emit('connect', { source: 'message', sourceHandle: 'out', target: 'r1', targetHandle: 'in' })
      await flushPromises()
      expect(toast.info).toHaveBeenCalledWith('Replaced the edge 消息源 → money: an execution output has only one edge')
      expect(state(wrapper)).toBe(t('blueprintEditor.uncommitted'))
    })

    it('folds the node palette away when read-only', async () => {
      const wrapper = await mountPage([])
      expect(wrapper.find('.bp-palette').exists()).toBe(false)
      expect(wrapper.get('.bp-work').classes()).toContain('no-palette')
    })

    it('says what is wrong with each edge, names both ends and finds the edge on click', async () => {
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(checkResult({ errors: [{ location: 'edges/message/out', code: 'type_mismatch' }] }))
      const wrapper = await mountPage(MANAGE)
      await checked()
      await wrapper.get('[data-testid="open-issues"]').trigger('click')
      const row = wrapper.get('[data-testid="flagged-edge-message/out"]')
      expect(row.text()).toContain('消息源')
      expect(row.text()).toContain('money')
      await row.trigger('click')
      expect(wrapper.get('[data-testid="inspector-edge"]').text()).toContain('消息源')
    })
  })

  describe('when the browser cannot keep the workspace', () => {
    let spies: { mockRestore: () => void }[] = []

    afterEach(() => {
      for (const s of spies) s.mockRestore()
      spies = []
    })

    function storageFails(...methods: ('setItem' | 'removeItem')[]) {
      for (const m of methods)
        spies.push(
          vi.spyOn(Storage.prototype, m).mockImplementation(() => {
            throw new DOMException('full', 'QuotaExceededError')
          }),
        )
    }

    // 离开的拦截挂在路由记录上，页面得放在 RouterView 里才拦得到
    async function mountRouted() {
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: '/groups/:groupId/blueprints', component: BlueprintEditorPage },
          { path: '/groups/:groupId/records', component: { render: () => h('div', { 'data-testid': 'records' }) } },
        ],
      })
      await router.push('/groups/12/blueprints')
      const wrapper = mount(
        { render: () => h(RouterView) },
        {
          global: {
            plugins: [i18n, router],
            stubs: { BlueprintCanvas: CanvasStub, TraceView: TraceStub, ExprInput: ExprStub, DryRunDialog: DryDialogStub, DryRunDrawer: DryDrawerStub, NModal: ModalStub, Modal: ModalStub, NDrawer: Show, Drawer: Show, NDrawerContent: Pass, DrawerContent: Pass },
            provide: { [groupKey as symbol]: { group: ref(group(MANAGE)), setGroup: vi.fn(), reload: vi.fn() } },
          },
        },
      )
      await flushPromises()
      return { wrapper, router }
    }

    type Routed = Awaited<ReturnType<typeof mountRouted>>['wrapper']

    async function renameIn(w: Routed, id: string, name: string) {
      await w.get(`[data-testid="pick-${id}"]`).trigger('click')
      await w.get('[data-testid="node-name"]').setValue(name)
    }

    function unload() {
      const e = new Event('beforeunload', { cancelable: true })
      window.dispatchEvent(e)
      return e.defaultPrevented
    }

    it('asks before leaving while the changes could not be written to the browser, and stays when told to', async () => {
      storageFails('setItem')
      const { wrapper, router } = await mountRouted()
      await renameIn(wrapper, 'r1', 'ads')
      const ws = useWorkspaceStore()
      expect([ws.dirty, ws.persistFailed]).toEqual([true, true])
      expect(unload()).toBe(true)

      const stay = router.push('/groups/12/records')
      await flushPromises()
      expect(dialog.warning).toHaveBeenCalledTimes(1)
      expect(dialog.warning.mock.calls[0][0].title).toBe(t('unsaved.title'))
      dialog.warning.mock.calls[0][0].onNegativeClick()
      await stay
      expect(router.currentRoute.value.path).toBe('/groups/12/blueprints')
      expect(wrapper.findAll('[data-testid^="pick-"]').map((b) => b.text())).toEqual(['消息源', 'money', 'ads'])

      const leave = router.push('/groups/12/records')
      await flushPromises()
      expect(dialog.warning).toHaveBeenCalledTimes(2)
      dialog.warning.mock.calls[1][0].onPositiveClick()
      await leave
      expect(router.currentRoute.value.path).toBe('/groups/12/records')
    })

    it('lets the page go without asking when the changes are in the browser', async () => {
      const { wrapper, router } = await mountRouted()
      await renameIn(wrapper, 'r1', 'ads')
      const ws = useWorkspaceStore()
      expect([ws.dirty, ws.persistFailed]).toEqual([true, false])
      expect(unload()).toBe(false)
      await router.push('/groups/12/records')
      expect(dialog.warning).not.toHaveBeenCalled()
      expect(router.currentRoute.value.path).toBe('/groups/12/records')
    })

    it('lets the page go when writing failed but nothing is left uncommitted', async () => {
      storageFails('setItem', 'removeItem')
      const { wrapper, router } = await mountRouted()
      await renameIn(wrapper, 'r1', 'ads')
      await renameIn(wrapper, 'r1', 'record')
      const ws = useWorkspaceStore()
      expect([ws.dirty, ws.persistFailed]).toEqual([false, true])
      expect(unload()).toBe(false)
      await router.push('/groups/12/records')
      expect(dialog.warning).not.toHaveBeenCalled()
      expect(router.currentRoute.value.path).toBe('/groups/12/records')
    })
  })

  describe('loading the base commit', () => {
    it.each([
      ['answers 500', () => api.getBlueprintCommit.mockResolvedValueOnce(failed(500, 'internal'))],
      ['cannot be reached', () => api.getBlueprintCommit.mockRejectedValueOnce(new TypeError('Failed to fetch'))],
    ])('says loading failed when the commit %s, and fetches it again on retry', async (_, breakIt) => {
      breakIt()
      const wrapper = await mountPage(MANAGE)
      expect(api.getBlueprintCommit).toHaveBeenCalledWith({ path: { group_id: 12, commit_id: 31 } })
      const error = wrapper.get('[data-testid="editor-load-error"]')
      expect(error.get('h2').text()).toBe(t('blueprintEditor.loadFailed'))
      expect(error.get('button').text()).toBe(t('common.retry'))
      expect(wrapper.find('[data-testid="editor-not-found"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="canvas"]').exists()).toBe(false)

      await error.get('button').trigger('click')
      await flushPromises()
      expect(api.getBlueprintCommit).toHaveBeenCalledTimes(2)
      expect(wrapper.find('[data-testid="editor-load-error"]').exists()).toBe(false)
      expect(names(wrapper)).toEqual(['消息源', 'money', 'record'])
    })
  })

  describe('a numeric key that is also an old blueprint ID', () => {
    // 键 "9" 合规（^[A-Za-z0-9_-]{1,16}$），又正好是另一张蓝图的旧 ID
    const NINE: Graph = { ...SUB, nodes: [SUB.nodes![0], { ...SUB.nodes![1], name: 'nine record' }] }

    beforeEach(() => {
      const base = commitDetail()
      commits.set(31, { ...base, blueprints: [...base.blueprints!, { id: 12, key: '9', name: 'Nine', folder: null, graph: NINE, is_main: false, version: 1 }] })
      const l = list()
      api.listBlueprints.mockImplementation(() =>
        Promise.resolve(
          res({
            ...l,
            blueprint_count: 2,
            blueprints: [...l.blueprints!, { id: 12, key: '9', name: 'Nine', is_main: false, folder: null, description: '', debug_until: null, signature: { event: 'message', inputs: [] }, version: 1 }],
          }),
        ),
      )
    })

    it('opens the blueprint with that key rather than the one with that ID', async () => {
      const wrapper = await mountPage(MANAGE, { path: '/groups/12/blueprints/9' })
      expect(wrapper.get('[data-testid="editor-title"]').text()).toBe('Nine')
      expect(names(wrapper)).toEqual(['Start', 'nine record'])
    })

    it('still opens a blueprint by an old ID that no key takes', async () => {
      const byId = await mountPage(MANAGE, { path: '/groups/12/blueprints/12' })
      expect(byId.get('[data-testid="editor-title"]').text()).toBe('Nine')
      byId.unmount()
      const byKey = await mountPage(MANAGE, { path: '/groups/12/blueprints/k3f9a2' })
      expect(byKey.get('[data-testid="editor-title"]').text()).toBe('Ad check')
    })
  })

  describe('main blueprint disabled', () => {
    beforeEach(() => {
      api.listBlueprints.mockImplementation(() => Promise.resolve(res(list({ main_disabled: true }))))
    })

    it('says so above the canvas and marks the stage as halted', async () => {
      const wrapper = await mountPage(MANAGE)
      expect(wrapper.get('[data-testid="main-disabled-banner"]').text()).toContain(t('blueprintEditor.mainDisabledBanner'))
      expect(wrapper.get('.bp-stage').classes()).toContain('halted')
    })

    it('does not show the notice while the main blueprint runs', async () => {
      api.listBlueprints.mockImplementation(() => Promise.resolve(res(list())))
      const wrapper = await mountPage(MANAGE)
      expect(wrapper.find('[data-testid="main-disabled-banner"]').exists()).toBe(false)
      expect(wrapper.get('.bp-stage').classes()).not.toContain('halted')
    })

    it('opens the settings from the notice with the focus on the switch, and drops the notice once enabled again', async () => {
      api.setMainBlueprintDisabled.mockResolvedValue(res({ disabled: false }))
      const wrapper = await mountPage(MANAGE, { attach: true })
      expect(wrapper.find('[data-testid="settings"]').exists()).toBe(false)
      await wrapper.get('[data-testid="main-disabled-open"]').trigger('click')
      await flushPromises()
      const toggle = wrapper.get('[data-testid="toggle-main-disabled"]')
      expect(document.activeElement).toBe(toggle.element)
      expect((toggle.element as HTMLInputElement).checked).toBe(true)

      await toggle.setValue(false)
      await flushPromises()
      expect(api.setMainBlueprintDisabled.mock.calls).toEqual([[{ path: { group_id: 12 }, body: { disabled: false } }]])
      expect(wrapper.find('[data-testid="main-disabled-banner"]').exists()).toBe(false)
      expect(wrapper.get('.bp-stage').classes()).not.toContain('halted')
      expect(state(wrapper)).toBe(t('blueprintEditor.committed'))
    })

    it('shows the notice to a read-only user without the button', async () => {
      const wrapper = await mountPage([])
      expect(wrapper.get('[data-testid="main-disabled-banner"]').text()).toContain(t('blueprintEditor.mainDisabledBanner'))
      expect(wrapper.find('[data-testid="main-disabled-open"]').exists()).toBe(false)
    })

    it('still lets the main blueprint be edited and committed', async () => {
      accept()
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'r1', 'ads')
      expect(wrapper.get('[data-testid="commit"]').attributes('disabled')).toBeUndefined()
      await commit(wrapper)
      expect(api.commitBlueprints).toHaveBeenCalledTimes(1)
      expect(sentNode('r1').name).toBe('ads')
    })
  })

  describe('execution lines by event', () => {
    const SOURCES: GraphNode[] = [
      { id: 'message', kind: 'event_source', name: 'msg', pos: [0, 0], config: { enrich: {} } },
      { id: 'member_join', kind: 'event_source', name: 'join', pos: [0, 160], config: { enrich: {} } },
      { id: 'join_request', kind: 'event_source', name: 'request', pos: [0, 320], config: { enrich: {} } },
    ]
    const THREE: Graph = { schema: 4, nodes: SOURCES, edges: [] }

    function nodeEventsCheck(nodeEvents: Record<string, string>, errors: BlueprintProblem[] = []) {
      return res({ blueprints: { main: { errors, warnings: [], node_events: nodeEvents, scope: {} } }, head: HEAD })
    }

    const canvasNodes = (w: Wrapper) => w.getComponent(CanvasStub).props('nodes')
    const inputsOf = (w: Wrapper, id: string) => canvasNodes(w).find((n) => n.id === id)!.data.inputs ?? {}

    async function place(w: Wrapper, kind: string) {
      const before = new Set(canvasNodes(w).map((n) => n.id))
      await w.get(`[data-testid="palette-${kind}"]`).trigger('click')
      await flushPromises()
      return canvasNodes(w).find((n) => !before.has(n.id))!.id
    }

    async function connect(w: Wrapper, from: string, to: string, port = 'out') {
      await w.get(`[data-testid="pick-${from}"]`).trigger('click')
      await w.get('[data-testid="connect-to"]').setValue(JSON.stringify({ source: from, sourceHandle: port, target: to, targetHandle: 'in' }))
      await flushPromises()
    }

    async function disconnect(w: Wrapper, edge: string) {
      const canvas = w.getComponent(CanvasStub)
      const edges = canvas.vm.$attrs.edges as { id: string }[]
      canvas.vm.$emit('update:edges', edges.filter((e) => e.id !== edge))
      await flushPromises()
    }

    async function typeRef(w: Wrapper, node: string, port: string, value: string) {
      await w.get(`[data-testid="pick-${node}"]`).trigger('click')
      await w.get(`[data-testid="ref-${port}"] textarea`).setValue(value)
      await flushPromises()
    }

    const targetsFrom = (w: Wrapper) =>
      w.findAll('[data-testid="connect-to"] option').map((o) => o.attributes('value')).filter((v): v is string => !!v).map((v) => (JSON.parse(v) as { target: string }).target)

    describe('macro nodes', () => {
      beforeEach(() => {
        commits.set(31, commitDetail(THREE))
      })

      const configOf = (w: Wrapper, id: string) => canvasNodes(w).find((n) => n.id === id)!.data.config

      it('lists the macro kinds of the kind table in their own palette group, right after the sub blueprints, and in no other group', async () => {
        const wrapper = await mountPage(MANAGE)
        const macro = STATIC.blueprint_options.node_kinds.filter((k) => k.macro).map((k) => `palette-${k.kind}`)
        expect(macro).toEqual(['palette-switch', 'palette-quick_condition'])
        const groups = wrapper.findAll('.bp-palette-group')
        expect(groups.map((g) => g.get('h3').text())).toEqual(['Sub blueprints', 'Macro nodes', 'Condition', 'Action', 'Data'])
        expect(groups[1].findAll('[data-testid^="palette-"]').map((b) => b.attributes('data-testid'))).toEqual(['palette-quick_condition', 'palette-switch'])
        const elsewhere = [groups[0], ...groups.slice(2)].flatMap((g) => g.findAll('[data-testid^="palette-"]').map((b) => b.attributes('data-testid')))
        expect(elsewhere.filter((id) => macro.includes(id!))).toEqual([])
        expect(elsewhere).toContain('palette-condition')
      })

      describe('quick condition', () => {
        it('starts empty and ticks the defaults of the first event line it is put on', async () => {
          const wrapper = await mountPage(MANAGE)
          const id = await place(wrapper, 'quick_condition')
          expect(configOf(wrapper, id)).toEqual({})
          await connect(wrapper, 'member_join', id)
          expect(configOf(wrapper, id)).toEqual({ not_bot: true, not_added_by_admin: true })
        })

        it('ticks the message defaults on a message line', async () => {
          const wrapper = await mountPage(MANAGE)
          const id = await place(wrapper, 'quick_condition')
          await connect(wrapper, 'message', id)
          expect(configOf(wrapper, id)).toEqual({ not_admin: true, not_bot: true, not_auto_forward: true, not_edited: true })
        })

        it('ticks nothing on a join request line', async () => {
          const wrapper = await mountPage(MANAGE)
          const id = await place(wrapper, 'quick_condition')
          await connect(wrapper, 'join_request', id)
          expect(configOf(wrapper, id)).toEqual({})
        })

        it('keeps what the user changed when the line is changed or connected again', async () => {
          const wrapper = await mountPage(MANAGE)
          const id = await place(wrapper, 'quick_condition')
          await connect(wrapper, 'message', id)
          await wrapper.get(`[data-testid="pick-${id}"]`).trigger('click')
          await wrapper.get('[data-testid="quick-item-not_bot-check"]').setValue(false)
          const changed = { ...(configOf(wrapper, id) as Record<string, boolean>) }
          expect(Object.entries(changed).filter(([, v]) => v).map(([k]) => k)).toEqual(['not_admin', 'not_auto_forward', 'not_edited'])
          await disconnect(wrapper, 'message/out')
          await connect(wrapper, 'member_join', id)
          expect(configOf(wrapper, id)).toEqual(changed)
          await disconnect(wrapper, 'member_join/out')
          await connect(wrapper, 'message', id)
          expect(configOf(wrapper, id)).toEqual(changed)
        })

        it('does not tick again after the user unticked everything', async () => {
          const wrapper = await mountPage(MANAGE)
          const id = await place(wrapper, 'quick_condition')
          await connect(wrapper, 'member_join', id)
          await wrapper.get(`[data-testid="pick-${id}"]`).trigger('click')
          await wrapper.get('[data-testid="quick-item-not_bot-check"]').setValue(false)
          await wrapper.get('[data-testid="quick-item-not_added_by_admin-check"]').setValue(false)
          const cleared = configOf(wrapper, id) as Record<string, boolean>
          expect(Object.values(cleared).filter(Boolean)).toEqual([])
          await disconnect(wrapper, 'member_join/out')
          await connect(wrapper, 'member_join', id)
          expect(configOf(wrapper, id)).toEqual(cleared)
        })
      })

      it('puts a new switch node down with one branch with an empty condition', async () => {
        const wrapper = await mountPage(MANAGE)
        const id = await place(wrapper, 'switch')
        const branches = (configOf(wrapper, id) as { branches: { id: string }[] }).branches
        // ID 是随机的，只能比形状
        expect(branches.map((b) => Object.keys(b).sort())).toEqual([['expr', 'id', 'name']])
        expect(branches[0]).toEqual({ id: branches[0].id, name: '', expr: '' })
        expect(branches[0].id).toMatch(/^b[a-z0-9]{4}$/)
        expect(wrapper.get('[data-testid="switch-branch-0-title"]').text()).toBe(t('blueprintEditor.switch.untitled', { n: 1 }))
      })
    })

    describe('prefill', () => {
      beforeEach(() => {
        commits.set(31, commitDetail(THREE))
      })

      it.each([
        ['ban', 'message', { participant: { ref: 'evt.sender' } }],
        ['ban', 'member_join', { participant: { ref: 'evt.member' } }],
        ['ban', 'join_request', { participant: { ref: 'evt.applicant' } }],
        ['kick', 'member_join', { participant: { ref: 'evt.member' } }],
        ['delete_message', 'message', { message: { ref: 'evt.message' } }],
        ['delete_message', 'member_join', {}],
        ['decision', 'join_request', { material: { ref: 'evt.join_request' } }],
        ['record_sink', 'message', {}],
      ])('fills the inputs of a %s node first put on the %s line', async (kind, event, want) => {
        const wrapper = await mountPage(MANAGE)
        const id = await place(wrapper, kind)
        expect(inputsOf(wrapper, id)).toEqual({})
        await connect(wrapper, event, id)
        expect(inputsOf(wrapper, id)).toEqual(want)
      })

      it('commits the prefilled input', async () => {
        accept()
        const wrapper = await mountPage(MANAGE)
        const id = await place(wrapper, 'ban')
        await connect(wrapper, 'message', id)
        await commit(wrapper)
        expect(sentNode(id).inputs).toEqual({ participant: { ref: 'evt.sender' } })
        expect(sent().blueprints.main.graph.edges).toEqual([{ from: 'message', port: 'out', to: id }])
      })

      it('does not overwrite an input the user filled before connecting', async () => {
        const wrapper = await mountPage(MANAGE)
        const id = await place(wrapper, 'ban')
        await typeRef(wrapper, id, 'participant', 'evt.reply_sender')
        expect(inputsOf(wrapper, id)).toEqual({ participant: { ref: 'evt.reply_sender' } })
        await connect(wrapper, 'message', id)
        expect(inputsOf(wrapper, id)).toEqual({ participant: { ref: 'evt.reply_sender' } })
      })

      it('does not change the input when the node is moved to a line of another event', async () => {
        const wrapper = await mountPage(MANAGE)
        const id = await place(wrapper, 'ban')
        await connect(wrapper, 'message', id)
        await disconnect(wrapper, 'message/out')
        await connect(wrapper, 'member_join', id)
        expect(inputsOf(wrapper, id)).toEqual({ participant: { ref: 'evt.sender' } })
      })

      it('does not fill an input the user emptied when a second line of the same event joins', async () => {
        fakeCheckTimers()
        api.checkBlueprintSet.mockImplementation(({ body }: { body: WorkspaceBody }) =>
          Promise.resolve(nodeEventsCheck(Object.fromEntries((body.blueprints.main?.graph.nodes ?? []).map((n) => [n.id!, n.id === 'member_join' || n.id === 'join_request' ? n.id : 'message'])))),
        )
        const wrapper = await mountPage(MANAGE)
        const c = await place(wrapper, 'condition')
        const id = await place(wrapper, 'ban')
        await connect(wrapper, 'message', c)
        await checked()
        await connect(wrapper, c, id, 'yes')
        expect(inputsOf(wrapper, id)).toEqual({ participant: { ref: 'evt.sender' } })
        await typeRef(wrapper, id, 'participant', '')
        await checked()
        expect(inputsOf(wrapper, id)).toEqual({})
        await connect(wrapper, c, id, 'no')
        expect(wrapper.getComponent(CanvasStub).vm.$attrs.edges).toHaveLength(3)
        expect(inputsOf(wrapper, id)).toEqual({})
      })

      // 事件种类要等检查回来（800 毫秒防抖 + 请求）；检查前接到下游，这次没补上，之后有入线也不会再补
      it('fills the input of a node put behind a condition on the message line before the check comes back', async () => {
        fakeCheckTimers()
        const wrapper = await mountPage(MANAGE)
        const c = await place(wrapper, 'condition')
        const id = await place(wrapper, 'ban')
        await connect(wrapper, 'message', c)
        await connect(wrapper, c, id, 'yes')
        expect(inputsOf(wrapper, id)).toEqual({ participant: { ref: 'evt.sender' } })
      })

      // graph.md §3.2 只给「新放节点」预填，withPrefill 的注释也说只在第一次接上执行线时补；接过线的节点不再是新放的
      it('does not fill an input the user emptied once the node was disconnected and connected again', async () => {
        const wrapper = await mountPage(MANAGE)
        const id = await place(wrapper, 'ban')
        await connect(wrapper, 'message', id)
        await typeRef(wrapper, id, 'participant', '')
        await disconnect(wrapper, 'message/out')
        await connect(wrapper, 'member_join', id)
        expect(inputsOf(wrapper, id)).toEqual({})
      })
    })

    describe('with a checked graph', () => {
      const LINES: Graph = {
        schema: 4,
        nodes: [
          ...SOURCES,
          { id: 'b1', kind: 'add_labels', name: 'b1', ref: 'l1', pos: [240, 0], config: { labels: ['x'] } },
          { id: 'b2', kind: 'add_labels', name: 'b2', ref: 'l2', pos: [480, 0], config: { labels: ['y'] } },
          { id: 'n1', kind: 'add_labels', name: 'n1', ref: 'l3', pos: [240, 480], config: { labels: ['z'] } },
          { id: 'c1', kind: 'condition', name: 'c1', ref: 'c1', pos: [240, 160], config: { expr: 'true' } },
          { id: 'w1', kind: 'kv_write', name: 'w1', ref: 'kvdb1', pos: [240, 320], config: { op: 'set', key: 'k', value: 'v', if: 'always', expiry: 'clear', max_wait: 10 } },
        ],
        edges: [
          { from: 'message', port: 'out', to: 'b1' },
          { from: 'b1', port: 'out', to: 'b2' },
          { from: 'member_join', port: 'out', to: 'c1' },
          { from: 'join_request', port: 'out', to: 'w1' },
        ],
      }
      const EVENTS = { message: 'message', member_join: 'member_join', join_request: 'join_request', b1: 'message', b2: 'message', c1: 'member_join', w1: 'join_request' }

      beforeEach(() => {
        fakeCheckTimers()
        commits.set(31, commitDetail(LINES))
        api.checkBlueprintSet.mockResolvedValue(nodeEventsCheck(EVENTS))
      })

      it('hands the canvas the event of each node from the check', async () => {
        const wrapper = await mountPage(MANAGE)
        await checked()
        const attrs = wrapper.getComponent(CanvasStub).vm.$attrs
        expect(attrs['node-events'] ?? attrs.nodeEvents).toEqual(EVENTS)
      })

      it('offers in the inspector only the targets that would not mix events', async () => {
        const wrapper = await mountPage(MANAGE)
        await checked()
        await wrapper.get('[data-testid="pick-member_join"]').trigger('click')
        expect(targetsFrom(wrapper)).toEqual(['n1'])
        await wrapper.get('[data-testid="pick-message"]').trigger('click')
        expect(targetsFrom(wrapper)).toEqual(['b2', 'n1'])
      })

      it('marks the line the check says mixes events as an error', async () => {
        api.checkBlueprintSet.mockResolvedValue(nodeEventsCheck(EVENTS, [{ location: 'edges/b1/out', code: 'event_mixed' }]))
        const wrapper = await mountPage(MANAGE)
        await checked()
        const errors = wrapper.getComponent(CanvasStub).vm.$attrs
        expect([...((errors['edge-errors'] ?? errors.edgeErrors) as Set<string>)]).toEqual(['b1/out'])
        await wrapper.get('[data-testid="open-issues"]').trigger('click')
        expect(wrapper.find('[data-testid="flagged-edge-b1/out"]').exists()).toBe(true)
      })

      it('hands a selected condition node the event of its line, with evt in its scope', async () => {
        const wrapper = await mountPage(MANAGE)
        await checked()
        await wrapper.get('[data-testid="pick-c1"]').trigger('click')
        expect(wrapper.getComponent(ConditionInspector).props('event')).toBe('member_join')
        const scope = JSON.parse(wrapper.get('[data-testid="condition-expr"]').attributes('data-scope')!) as { evt: { fields: Record<string, unknown> } }
        expect(Object.keys(scope.evt.fields)).toEqual(Object.keys(EVT_FIELDS.member_join))
      })

      it('hands a selected KV node the event of its line', async () => {
        const wrapper = await mountPage(MANAGE)
        await checked()
        await wrapper.get('[data-testid="pick-w1"]').trigger('click')
        expect(wrapper.getComponent(KVInspector).props('event')).toBe('join_request')
      })
    })
  })

  describe('sub blueprints', () => {
    const WITH_CALL: Graph = {
      ...GRAPH,
      nodes: [...GRAPH.nodes!, { id: 'c9', kind: 'call_blueprint', name: 'Ad check', ref: 'call1', pos: [480, 160], config: { blueprint: 'k3f9a2' } }],
    }
    const START_SUB: Graph = {
      schema: 4,
      nodes: [{ id: 'start', kind: 'start', name: 'Start', pos: [0, 0], config: { event: 'message', inputs: [], enrich: { references: false, public_pages: false, images: true, personal_channel: false } } }],
      edges: [],
    }
    const canvasNodes = (w: Wrapper) => w.getComponent(CanvasStub).props('nodes')
    const calls = (w: Wrapper) => canvasNodes(w).filter((n) => n.type === 'call_blueprint').map((n) => [n.data.name, n.data.ref, n.data.config])
    const search = (w: Wrapper) => w.get(`.bp-palette-search input`)

    function withSubs(main: Graph, subs: { key: string; name: string; graph: Graph }[]) {
      commits.set(31, {
        commit: HEAD,
        folders: [],
        blueprints: [
          { id: 5, key: 'main', name: 'main', folder: null, graph: main, is_main: true, version: 3 },
          ...subs.map((b, i) => ({ id: 9 + i, key: b.key, name: b.name, folder: null, graph: b.graph, is_main: false, version: 1 })),
        ],
      })
    }

    it('mounts the start node inspector on a start node and the call node inspector on a call node', async () => {
      withSubs(WITH_CALL, [{ key: 'k3f9a2', name: 'Ad check', graph: START_SUB }])
      const main = await mountPage(MANAGE)
      await main.get('[data-testid="pick-c9"]').trigger('click')
      expect((main.get('[data-testid="call-blueprint"]').element as HTMLSelectElement).value).toBe('k3f9a2')
      expect(main.find('[data-testid="start-inputs"]').exists()).toBe(false)
      main.unmount()
      const sub = await mountPage(MANAGE, { path: '/groups/12/blueprints/k3f9a2' })
      await sub.get('[data-testid="pick-start"]').trigger('click')
      expect(sub.find('[data-testid="start-inputs"]').exists()).toBe(true)
      expect(sub.find('[data-testid="call-blueprint"]').exists()).toBe(false)
    })

    it('opens the sub blueprint a call node calls', async () => {
      withSubs(WITH_CALL, [{ key: 'k3f9a2', name: 'Ad check', graph: START_SUB }])
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-c9"]').trigger('click')
      await wrapper.get('[data-testid="call-open"]').trigger('click')
      await flushPromises()
      expect(wrapper.vm.$router.currentRoute.value.fullPath).toBe('/groups/12/blueprints/k3f9a2')
    })

    it('offers the sub blueprint reference alone in its own group at the top of the palette, not one item per sub blueprint', async () => {
      withSubs(GRAPH, [
        { key: 'k3f9a2', name: 'Ad check', graph: START_SUB },
        { key: 'k77xq1', name: 'Welcome', graph: START_SUB },
      ])
      const wrapper = await mountPage(MANAGE)
      const item = wrapper.get('[data-testid="palette-call_blueprint"]')
      expect(item.get('.bp-palette-name').text()).toBe('Sub blueprint reference')
      expect(item.classes()).toEqual(['bp-palette-item', 'cat-call'])
      expect(item.attributes('disabled')).toBeUndefined()
      const groups = wrapper.findAll('.bp-palette-group')
      expect(groups[0].get('h3').text()).toBe('Sub blueprints')
      expect(groups[0].findAll('.bp-palette-item').map((b) => b.attributes('data-testid'))).toEqual(['palette-call_blueprint'])
      expect(groups.map((g) => g.findAll('[data-testid="palette-call_blueprint"]').length)).toEqual([1, 0, 0, 0, 0])
      expect(wrapper.findAll('[data-testid^="palette-sub"], [data-testid^="palette-folder-"], [data-testid="palette-unfiled"], [data-testid="palette-new-sub"]')).toHaveLength(0)
    })

    it('offers no sub blueprint reference on a sub blueprint canvas', async () => {
      withSubs(GRAPH, [{ key: 'k3f9a2', name: 'Ad check', graph: START_SUB }])
      const wrapper = await mountPage(MANAGE, { path: '/groups/12/blueprints/k3f9a2' })
      expect(wrapper.find('[data-testid="palette-call_blueprint"]').exists()).toBe(false)
      expect(wrapper.findAll('.bp-palette-group h3').map((h) => h.text())).toEqual(['Macro nodes', 'Condition', 'Action', 'Data'])
      expect(wrapper.find('[data-testid="palette-stop"]').exists()).toBe(true)
    })

    it('finds the sub blueprint reference in the palette search by its name or kind, and no sub blueprint by its name', async () => {
      withSubs(GRAPH, [{ key: 'k3f9a2', name: 'Ad check', graph: START_SUB }])
      const items = (w: Wrapper) => w.findAll('.bp-palette-item').map((b) => b.attributes('data-testid'))
      const wrapper = await mountPage(MANAGE)
      await search(wrapper).setValue('call_blueprint')
      expect(items(wrapper)).toEqual(['palette-call_blueprint'])
      await search(wrapper).setValue('Ad check')
      expect(items(wrapper)).toEqual([])
      expect(wrapper.get('.bp-palette-groups .bp-hint').text()).toBe(t('blueprintEditor.paletteNoMatch'))
      i18n.global.locale.value = 'zh-CN'
      await search(wrapper).setValue('子蓝图')
      expect(items(wrapper)).toEqual(['palette-call_blueprint'])
      i18n.global.locale.value = 'en'
    })

    it('adds a sub blueprint reference that calls nothing yet and focuses the sub blueprint choice', async () => {
      withSubs(GRAPH, [{ key: 'k3f9a2', name: 'Ad check', graph: START_SUB }])
      const wrapper = await mountPage(MANAGE, { attach: true })
      await wrapper.get('[data-testid="palette-call_blueprint"]').trigger('click')
      await flushPromises()
      expect(calls(wrapper)).toEqual([['Sub blueprint reference', 'call1', {}]])
      const select = document.querySelector<HTMLSelectElement>('[data-testid="call-blueprint"]')!
      expect(document.activeElement).toBe(select)
      expect(select.value).toBe('')
      expect([...select.options].map((o) => [o.text.trim(), o.disabled])).toEqual([
        [t('blueprintNode.call.none'), true],
        ['Ad check', false],
      ])
    })

    it('names a reference after the sub blueprint picked for it, and after the next one picked', async () => {
      withSubs(GRAPH, [
        { key: 'k3f9a2', name: 'Ad check', graph: START_SUB },
        { key: 'k77xq1', name: 'Welcome', graph: START_SUB },
      ])
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="palette-call_blueprint"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="call-blueprint"]').setValue('k3f9a2')
      expect(calls(wrapper)).toEqual([['Ad check', 'call1', { blueprint: 'k3f9a2' }]])
      expect((wrapper.get('[data-testid="node-name"]').element as HTMLInputElement).value).toBe('Ad check')
      await wrapper.get('[data-testid="call-blueprint"]').setValue('k77xq1')
      expect(calls(wrapper)).toEqual([['Welcome', 'call1', { blueprint: 'k77xq1' }]])
    })

    it('renames a loaded reference still named after its sub blueprint, and one undo brings back both name and choice', async () => {
      withSubs(WITH_CALL, [
        { key: 'k3f9a2', name: 'Ad check', graph: START_SUB },
        { key: 'k77xq1', name: 'Welcome', graph: START_SUB },
      ])
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-c9"]').trigger('click')
      expect(wrapper.get('[data-testid="inspector-c9"] .bp-kind').classes()).toEqual(['bp-kind', 'cat-call'])
      await wrapper.get('[data-testid="call-blueprint"]').setValue('k77xq1')
      expect(calls(wrapper)).toEqual([['Welcome', 'call1', { blueprint: 'k77xq1' }]])
      await wrapper.get('[data-testid="undo"]').trigger('click')
      await flushPromises()
      expect(calls(wrapper)).toEqual([['Ad check', 'call1', { blueprint: 'k3f9a2' }]])
    })

    it.each(['Spam gate', 'Sub blueprint reference2', 'Sub blueprint reference 2b', 'Ad check v2'])('keeps the name %s the user gave a reference when a sub blueprint is picked', async (name) => {
      withSubs(WITH_CALL, [
        { key: 'k3f9a2', name: 'Ad check', graph: START_SUB },
        { key: 'k77xq1', name: 'Welcome', graph: START_SUB },
      ])
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'c9', name)
      await wrapper.get('[data-testid="call-blueprint"]').setValue('k77xq1')
      expect(calls(wrapper)).toEqual([[name, 'call1', { blueprint: 'k77xq1' }]])
    })

    it('names a reference whose name was cleared after the sub blueprint picked', async () => {
      withSubs(WITH_CALL, [
        { key: 'k3f9a2', name: 'Ad check', graph: START_SUB },
        { key: 'k77xq1', name: 'Welcome', graph: START_SUB },
      ])
      const wrapper = await mountPage(MANAGE)
      await rename(wrapper, 'c9', '')
      await wrapper.get('[data-testid="call-blueprint"]').setValue('k77xq1')
      expect(calls(wrapper)).toEqual([['Welcome', 'call1', { blueprint: 'k77xq1' }]])
    })

    it('numbers two references to the same sub blueprint, and the numbered one still follows the next pick', async () => {
      withSubs(GRAPH, [
        { key: 'k3f9a2', name: 'Ad check', graph: START_SUB },
        { key: 'k77xq1', name: 'Welcome', graph: START_SUB },
      ])
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="palette-call_blueprint"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="palette-call_blueprint"]').trigger('click')
      await flushPromises()
      expect(calls(wrapper)).toEqual([
        ['Sub blueprint reference', 'call1', {}],
        ['Sub blueprint reference 2', 'call2', {}],
      ])
      const pick = async (ref: string, key: string) => {
        await wrapper.get(`[data-testid="pick-${canvasNodes(wrapper).find((n) => n.data.ref === ref)!.id}"]`).trigger('click')
        await wrapper.get('[data-testid="call-blueprint"]').setValue(key)
      }
      await pick('call1', 'k3f9a2')
      await pick('call2', 'k3f9a2')
      expect(calls(wrapper)).toEqual([
        ['Ad check', 'call1', { blueprint: 'k3f9a2' }],
        ['Ad check 2', 'call2', { blueprint: 'k3f9a2' }],
      ])
      await pick('call2', 'k77xq1')
      expect(calls(wrapper)).toEqual([
        ['Ad check', 'call1', { blueprint: 'k3f9a2' }],
        ['Welcome', 'call2', { blueprint: 'k77xq1' }],
      ])
    })

    it('shows a start node grant_off warning once, on its switch and not again in the notice list', async () => {
      fakeCheckTimers()
      withSubs(GRAPH, [{ key: 'k3f9a2', name: 'Ad check', graph: START_SUB }])
      api.checkBlueprintSet.mockResolvedValue(
        res({
          blueprints: {
            main: { errors: [], warnings: [], node_events: {}, scope: {} },
            k3f9a2: {
              errors: [],
              warnings: [
                { location: 'nodes/start/config/enrich/images', code: 'grant_off', param: 'images' },
                { location: 'nodes/start', code: 'no_key' },
              ],
              node_events: { start: 'message' },
              scope: {},
            },
          },
          head: HEAD,
        }),
      )
      const wrapper = await mountPage(MANAGE, { path: '/groups/12/blueprints/k3f9a2' })
      await checked()
      await wrapper.get('[data-testid="pick-start"]').trigger('click')
      expect(wrapper.findAll('[data-testid="not-granted-images"]')).toHaveLength(1)
      expect(wrapper.get('[data-testid="inspector-warnings"]').findAll('li').map((li) => li.text())).toEqual([t('graphWarning.no_key')])
    })
  })

  describe('switch node', () => {
    const SWITCHED: Graph = {
      schema: 4,
      nodes: [
        ...GRAPH.nodes!,
        {
          id: 'sw',
          kind: 'switch',
          name: '命令',
          ref: 'sw1',
          pos: [480, 160],
          config: { branches: [{ id: 'b1', name: '/help', expr: 'evt.message.text == "/help"' }, { id: 'b2', name: '', expr: 'true' }] },
        },
      ],
      edges: [
        ...GRAPH.edges!,
        { from: 'k1', port: 'out', to: 'sw' },
        { from: 'sw', port: 'b1', to: 'r1' },
        { from: 'sw', port: 'else', to: 'r1' },
      ],
    }
    const edgeIds = (w: Wrapper) => (w.getComponent(CanvasStub).vm.$attrs.edges as { id: string }[]).map((e) => e.id).sort()
    const branchIds = (w: Wrapper) => ((w.getComponent(CanvasStub).props('nodes').find((n) => n.id === 'sw')!.data.config as { branches: { id: string }[] }).branches).map((b) => b.id)

    beforeEach(() => {
      commits.set(31, commitDetail(SWITCHED))
    })

    it('gives the canvas the branch ports of the node, then else', async () => {
      const wrapper = await mountPage(MANAGE)
      expect(wrapper.getComponent(CanvasStub).props('ports')('sw')!.outputs.map((p) => [p.name, p.label])).toEqual([
        ['b1', '/help'],
        ['b2', 'true'],
        ['else', undefined],
      ])
    })

    it('removes the line on a deleted branch with it, and one undo brings both back', async () => {
      const wrapper = await mountPage(MANAGE)
      expect(edgeIds(wrapper)).toEqual(['k1/out', 'message/out', 'sw/b1', 'sw/else'])
      await wrapper.get('[data-testid="pick-sw"]').trigger('click')
      await wrapper.get('[data-testid="switch-branch-0-remove"]').trigger('click')
      await flushPromises()
      expect(branchIds(wrapper)).toEqual(['b2'])
      expect(edgeIds(wrapper)).toEqual(['k1/out', 'message/out', 'sw/else'])
      await wrapper.get('[data-testid="undo"]').trigger('click')
      await flushPromises()
      expect(branchIds(wrapper)).toEqual(['b1', 'b2'])
      expect(edgeIds(wrapper)).toEqual(['k1/out', 'message/out', 'sw/b1', 'sw/else'])
    })

    it('keeps the lines when a branch is renamed or moved', async () => {
      const wrapper = await mountPage(MANAGE)
      await wrapper.get('[data-testid="pick-sw"]').trigger('click')
      await wrapper.get('[data-testid="switch-branch-0-name"]').setValue('help')
      await wrapper.get('[data-testid="switch-branch-0-down"]').trigger('click')
      await flushPromises()
      expect(branchIds(wrapper)).toEqual(['b2', 'b1'])
      expect(edgeIds(wrapper)).toEqual(['k1/out', 'message/out', 'sw/b1', 'sw/else'])
    })

    it('shows the warning on a branch condition on that branch, not again in the notice list', async () => {
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(
        checkResult({
          warnings: [
            { location: 'nodes/sw/config/branches/1/expr', code: 'maybe_nil', from: 0, to: 4 },
            { location: 'nodes/sw', code: 'no_key' },
          ],
        }),
      )
      const wrapper = await mountPage(MANAGE)
      await checked()
      await wrapper.get('[data-testid="pick-sw"]').trigger('click')
      expect(wrapper.get('[data-testid="switch-branch-1-warnings"]').findAll('li').map((li) => li.text())).toEqual([`${t('graphWarning.maybe_nil')}true`])
      expect(wrapper.find('[data-testid="switch-branch-0-warnings"]').exists()).toBe(false)
      expect(wrapper.get('[data-testid="inspector-warnings"]').findAll('li').map((li) => li.text())).toEqual([t('graphWarning.no_key')])
    })

    it('puts a maybe_nil warning on an input onto that input', async () => {
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(checkResult({ warnings: [{ location: 'nodes/k1/inputs/material', code: 'maybe_nil' }] }))
      const wrapper = await mountPage(MANAGE)
      await checked()
      await wrapper.get('[data-testid="pick-k1"]').trigger('click')
      const refs = wrapper.findAllComponents(RefInput)
      expect(refs.map((r) => r.props('warnings'))).toEqual([[{ path: 'inputs/material', code: 'maybe_nil' }]])
    })
  })

  describe('undo history by blueprint (US4)', () => {
    const at = (w: Wrapper, id: string) => w.getComponent(CanvasStub).props('nodes').find((n) => n.id === id)!.position
    const canUndo = (w: Wrapper) => w.get('[data-testid="undo"]').attributes('disabled') === undefined

    async function drag(w: Wrapper, id: string, position: { x: number; y: number }) {
      await move(w, id, position)
      w.getComponent(CanvasStub).vm.$emit('drag-end')
      await flushPromises()
    }

    async function open(w: Wrapper, path: string) {
      await w.vm.$router.push(path)
      await flushPromises()
    }

    it('does not count opening a blueprint as a step', async () => {
      const w = await mountPage(MANAGE)
      expect(canUndo(w)).toBe(false)
      await open(w, '/groups/12/blueprints/k3f9a2')
      expect(names(w)).toEqual(['Start', 'record'])
      expect(canUndo(w)).toBe(false)
    })

    it('keeps the steps of each blueprint when switching between them', async () => {
      const w = await mountPage(MANAGE)
      await drag(w, 'k1', { x: 250, y: 0 })
      await drag(w, 'k1', { x: 260, y: 0 })
      await open(w, '/groups/12/blueprints/k3f9a2')
      expect(canUndo(w)).toBe(false)
      await drag(w, 's1', { x: 300, y: 40 })
      await open(w, '/groups/12/blueprints')
      expect(at(w, 'k1')).toEqual({ x: 260, y: 0 })
      expect(canUndo(w)).toBe(true)
      press('z', { ctrl: true })
      await flushPromises()
      expect(at(w, 'k1')).toEqual({ x: 250, y: 0 })
      press('z', { ctrl: true })
      await flushPromises()
      expect(at(w, 'k1')).toEqual({ x: 240, y: 0 })
      expect(canUndo(w)).toBe(false)
      await open(w, '/groups/12/blueprints/k3f9a2')
      expect(at(w, 's1')).toEqual({ x: 300, y: 40 })
      press('z', { ctrl: true })
      await flushPromises()
      expect(at(w, 's1')).toEqual({ x: 240, y: 0 })
      expect(canUndo(w)).toBe(false)
    })
  })

  describe('base commit cleaned up (US4)', () => {
    const HEAD_STORE = storageKey(111, 12)
    const EDITED: Graph = { ...GRAPH, nodes: GRAPH.nodes!.map((n) => (n.id === 'r1' ? { ...n, name: 'ads' } : n)) }

    // 浏览器里存着从提交 29 开始的改动；29 已被清理，取它答 404
    function storedOn29(changed = true) {
      localStorage.setItem(HEAD_STORE, JSON.stringify({ v: 1, base: 29, folders: null, deleted: [], conflicts: [] }))
      if (changed) localStorage.setItem(`${HEAD_STORE}.main`, JSON.stringify({ name: 'main', folder: null, graph: EDITED }))
    }

    it('offers only download and discard, with nothing to edit', async () => {
      storedOn29()
      const w = await mountPage(MANAGE)
      const gone = w.get('[data-testid="editor-base-gone"]')
      expect(gone.get('h2').text()).toBe(t('blueprintEditor.baseGone.title'))
      expect(gone.get('p').text()).toBe(t('blueprintEditor.baseGone.desc', { n: 1 }))
      expect(w.get('[data-testid="base-gone-download"]').text()).toBe(t('blueprintEditor.baseGone.download'))
      expect(w.get('[data-testid="base-gone-discard"]').text()).toBe(t('blueprintEditor.baseGone.discard'))
      for (const id of ['canvas', 'commit', 'undo', 'redo', 'editor-not-found', 'editor-load-error']) expect([id, w.find(`[data-testid="${id}"]`).exists()]).toEqual([id, false])
      const ws = useWorkspaceStore()
      expect(ws.status).toBe('base_gone')
      expect(ws.view.main.graph).toEqual(EDITED)
    })

    it('hands the stored changes to the download', async () => {
      storedOn29()
      const w = await mountPage(MANAGE)
      const ws = useWorkspaceStore()
      const spy = vi.spyOn(ws, 'downloadChanges').mockImplementation(() => undefined)
      await w.get('[data-testid="base-gone-download"]').trigger('click')
      expect(spy).toHaveBeenCalledTimes(1)
    })

    it('drops the changes onto the server head only after a confirmation', async () => {
      storedOn29()
      dialog.error.mockReturnValue({})
      const w = await mountPage(MANAGE)
      expect(api.listBlueprints).toHaveBeenCalledTimes(1)
      await w.get('[data-testid="base-gone-discard"]').trigger('click')
      await flushPromises()
      expect(dialog.error).toHaveBeenCalledTimes(1)
      const opts = dialog.error.mock.calls[0][0] as { title: string; content: string; onPositiveClick: () => Promise<unknown> }
      expect([opts.title, opts.content]).toEqual([t('blueprintEditor.baseGone.discardTitle'), t('blueprintEditor.baseGone.discardConfirm', { n: 1 })])
      expect(api.listBlueprints).toHaveBeenCalledTimes(1)
      expect(useWorkspaceStore().status).toBe('base_gone')

      await opts.onPositiveClick()
      await flushPromises()
      const ws = useWorkspaceStore()
      expect(api.listBlueprints).toHaveBeenCalledTimes(2)
      expect([ws.status, ws.base, ws.dirty]).toEqual(['ready', 31, false])
      expect(localStorage.getItem(HEAD_STORE)).toBe(null)
      expect(localStorage.getItem(`${HEAD_STORE}.main`)).toBe(null)
      expect(w.find('[data-testid="editor-base-gone"]').exists()).toBe(false)
      expect(names(w)).toEqual(['消息源', 'money', 'record'])
    })

    it('keeps the changes when the confirmation is turned down', async () => {
      storedOn29()
      dialog.error.mockReturnValue({})
      const w = await mountPage(MANAGE)
      await w.get('[data-testid="base-gone-discard"]').trigger('click')
      ;(dialog.error.mock.calls[0][0] as { onNegativeClick: () => void }).onNegativeClick()
      await flushPromises()
      expect(api.listBlueprints).toHaveBeenCalledTimes(1)
      expect(useWorkspaceStore().status).toBe('base_gone')
      expect(w.find('[data-testid="editor-base-gone"]').exists()).toBe(true)
    })

    it('says why when the head cannot be loaded, and stays', async () => {
      storedOn29()
      dialog.error.mockReturnValue({})
      const w = await mountPage(MANAGE)
      api.listBlueprints.mockResolvedValue(failed(500, 'internal'))
      await w.get('[data-testid="base-gone-discard"]').trigger('click')
      await (dialog.error.mock.calls[0][0] as { onPositiveClick: () => Promise<unknown> }).onPositiveClick()
      await flushPromises()
      expect(w.get('[data-testid="base-gone-error"]').text()).toBe(t('blueprintEditor.baseGone.failed'))
      expect(useWorkspaceStore().status).toBe('base_gone')
    })

    it('reloads without asking when nothing is uncommitted', async () => {
      storedOn29(false)
      const w = await mountPage(MANAGE)
      expect(w.get('[data-testid="editor-base-gone"] p').text()).toBe(t('blueprintEditor.baseGone.descClean'))
      expect(w.find('[data-testid="base-gone-download"]').exists()).toBe(false)
      expect(w.get('[data-testid="base-gone-discard"]').text()).toBe(t('blueprintEditor.baseGone.reload'))
      await w.get('[data-testid="base-gone-discard"]').trigger('click')
      await flushPromises()
      expect(dialog.error).not.toHaveBeenCalled()
      expect(useWorkspaceStore().status).toBe('ready')
      expect(names(w)).toEqual(['消息源', 'money', 'record'])
    })

    it('switches to it when the check answers 410', async () => {
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(failed(410, 'base_gone'))
      const w = await mountPage(MANAGE)
      await checked()
      expect(w.find('[data-testid="editor-base-gone"]').exists()).toBe(true)
      expect(w.find('[data-testid="canvas"]').exists()).toBe(false)
    })

    it('switches to it when the commit answers 410, keeping the change', async () => {
      api.commitBlueprints.mockResolvedValue(failed(410, 'base_gone'))
      const w = await mountPage(MANAGE)
      await rename(w, 'r1', 'ads')
      await commit(w)
      expect(w.find('[data-testid="commit-dialog"]').exists()).toBe(false)
      expect(w.get('[data-testid="editor-base-gone"] p').text()).toBe(t('blueprintEditor.baseGone.desc', { n: 1 }))
      expect(useWorkspaceStore().view.main.graph.nodes!.find((n) => n.id === 'r1')!.name).toBe('ads')
    })
  })

  describe('check refused as too large (US4)', () => {
    it('says the check did not run and why, apart from a failed check', async () => {
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(failed(422, 'invalid_input', [{ location: 'body.blueprints', message: 'too_many' }]))
      const w = await mountPage(MANAGE)
      await checked()
      expect(w.get('[data-testid="check-refused"]').text()).toBe(t('blueprintEditor.checkRefused', { reason: t('blueprintCommit.refusal.tooMany') }))
      expect(w.find('[data-testid="check-failed"]').exists()).toBe(false)
    })

    it('names the blueprint with too many nodes', async () => {
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(failed(422, 'invalid_input', [{ location: 'body.blueprints.k3f9a2.graph.nodes', message: 'too_many_nodes' }]))
      const w = await mountPage(MANAGE)
      await checked()
      expect(w.get('[data-testid="check-refused"]').text()).toBe(
        t('blueprintEditor.checkRefused', { reason: t('blueprintCommit.refusal.tooManyNodes', { name: 'Ad check', n: OPTIONS.limits.nodes }) }),
      )
    })
  })

  describe('a warning on a data input without a range (US4)', () => {
    it('is listed under the input box, with its path, and not again in the notice list', async () => {
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(
        checkResult({ warnings: [{ location: 'nodes/k1/inputs/material', code: 'maybe_nil' }, { location: 'nodes/k1', code: 'no_key' }] }),
      )
      const w = await mountPage(MANAGE)
      await checked()
      await w.get('[data-testid="pick-k1"]').trigger('click')
      const under = w.get('[data-testid="ref-material-warnings"]').findAll('li')
      expect(under.map((li) => [li.attributes('data-issue-path'), li.text()])).toEqual([['inputs/material', t('graphWarning.maybe_nil')]])
      expect(w.get('[data-testid="inspector-warnings"]').findAll('li').map((li) => li.text())).toEqual([t('graphWarning.no_key')])
    })

    it('stays in the notice list when it has a range the input box marks', async () => {
      fakeCheckTimers()
      api.checkBlueprintSet.mockResolvedValue(checkResult({ warnings: [{ location: 'nodes/k1/inputs/material', code: 'maybe_nil', from: 0, to: 3 }] }))
      const w = await mountPage(MANAGE)
      await checked()
      await w.get('[data-testid="pick-k1"]').trigger('click')
      expect(w.find('[data-testid="ref-material-warnings"]').exists()).toBe(false)
    })
  })

  describe('locating a commit problem on another blueprint (US4)', () => {
    it('opens that blueprint and selects the node of the problem', async () => {
      api.commitBlueprints.mockResolvedValue({
        data: undefined,
        error: { status: 422, issues: { k3f9a2: { errors: [{ code: 'ref_unknown', location: 'nodes/s1/inputs/subject', param: 'evt.x' }], warnings: [], node_events: {}, scope: {} } } },
        response: new Response(null, { status: 422, headers: { 'X-Madoumaki-Reason': 'graph_invalid' } }),
      })
      const w = await mountPage(MANAGE)
      await rename(w, 'r1', 'ads')
      await commit(w)
      expect(w.get('[data-testid="commit-issue-k3f9a2-0-open"]').text()).toBe(t('blueprintCommit.whereNode', { name: 'record' }))
      await w.get('[data-testid="commit-issue-k3f9a2-0-open"]').trigger('click')
      await flushPromises()
      expect(w.vm.$router.currentRoute.value.fullPath).toBe('/groups/12/blueprints/k3f9a2')
      expect(names(w)).toEqual(['Start', 'record'])
      expect(w.getComponent(CanvasStub).props('nodes').filter((n) => n.selected).map((n) => n.id)).toEqual(['s1'])
    })
  })

  // ---- T120（US5）：合到一半时的编辑器：面板、检查器、节点和连线上的标记、提交被拦 ----
  describe('a merge with conflicts (T120)', () => {
    const BOB = { id: 222, name: 'Bob' }
    const MERGE = { head: { id: 31, by: BOB, at: '2026-12-19T10:05:00Z' }, renamed: [] }
    const STORE = storageKey(111, 12)
    const c = (id: string, over: Record<string, unknown>, resolved = false) => ({ id, kind: 'value', base: null, theirs: null, mine: null, by: BOB, ...over, resolved })
    // 主蓝图的决策 k1 有两处（名字、模型），r1 的一处已处理；子蓝图 s1 一处；message 的出线一处
    const CONFLICTS = [
      c('p1', { blueprint: 'main', node: 'k1', path: 'name', base: 'm0', theirs: 'cash', mine: 'money' }),
      c('p2', { blueprint: 'main', node: 'k1', path: 'config.model', base: null, theirs: { preset_id: 12 }, mine: { preset_id: 11 } }),
      c('p3', { blueprint: 'main', node: 'r1', path: 'name', base: 'r', theirs: 'rec', mine: 'record' }, true),
      c('p4', { blueprint: 'k3f9a2', node: 's1', path: 'name', base: 'r', theirs: 'rec', mine: 'record' }),
      c('p5', { blueprint: 'main', node: 'message', port: 'out', base: 'k1', theirs: 'r1', mine: 'k1' }),
    ]

    // 画布换成真的节点外壳：节点上的冲突数从页面提供的 canvasHost 来
    const HandleStub = defineComponent({ name: 'Handle', setup: () => () => h('i') })
    const ShellCanvas = defineComponent({
      props: {
        nodes: { type: Array as PropType<CanvasNode[]>, required: true },
        readonly: Boolean,
        edgeWarnings: { type: Map as PropType<Map<string, string>>, default: undefined },
      },
      emits: ['select'],
      setup(props, { emit, expose }) {
        expose(canvasApi)
        const host: CanvasHost = inject(canvasHostKey)!
        provide(canvasKey, { ...host, ports: () => ({ inputs: [], outputs: [] }), isValidConnection: () => false, dragState: () => null, link: () => undefined, readonly: () => true, walk: () => null })
        return () =>
          h('div', { 'data-testid': 'canvas' }, [
            ...[...(props.edgeWarnings ?? [])].map(([id, text]) => h('i', { 'data-testid': `edge-warning-${id}` }, text)),
            ...props.nodes.map((n) => h('button', { 'data-testid': `pick-${n.id}`, onClick: () => { emit('select', { node: n.id, edge: null }); } }, n.data.name)),
            ...props.nodes.map((n) => h(NodeShell, { id: n.id, kind: n.type, name: n.data.name })),
          ])
      },
    })

    async function mountMerge(actions: string[], path = '/groups/12/blueprints') {
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: '/groups/:groupId/blueprints', component: BlueprintEditorPage },
          { path: '/groups/:groupId/blueprints/:blueprintId', component: BlueprintEditorPage },
        ],
      })
      await router.push(path)
      const wrapper = mount(defineComponent({ setup: () => () => h(RouterView) }), {
        global: {
          plugins: [i18n, router],
          stubs: { BlueprintCanvas: ShellCanvas, Handle: HandleStub, TraceView: TraceStub, ExprInput: ExprStub, DryRunDialog: DryDialogStub, DryRunDrawer: DryDrawerStub, NModal: ModalStub, Modal: ModalStub, NDrawer: Show, Drawer: Show, NDrawerContent: Pass, DrawerContent: Pass },
          provide: { [groupKey as symbol]: { group: ref(group(actions)), setGroup: vi.fn(), reload: vi.fn() } },
        },
      })
      await flushPromises()
      return { wrapper, router }
    }

    function stored(conflicts = CONFLICTS, merge: unknown = MERGE) {
      localStorage.setItem(STORE, JSON.stringify({ v: 1, base: 31, folders: null, deleted: [], conflicts, ...(merge ? { merge } : {}) }))
    }

    const selected = (w: ReturnType<typeof mount>) => w.getComponent(ShellCanvas).props('nodes').filter((n) => n.selected).map((n) => n.id)
    const has = (w: ReturnType<typeof mount>, testid: string) => w.find(`[data-testid="${testid}"]`).exists()
    const norm = (s: string) => s.replace(/\s+/g, ' ').trim()

    beforeEach(() => {
      conflictPlaceholders()
    })

    it('shows the conflict panel to a manager during a merge', async () => {
      stored()
      const { wrapper } = await mountMerge(MANAGE)
      expect(has(wrapper, 'conflict-panel')).toBe(true)
      expect(wrapper.get('[data-testid="conflict-summary"]').text()).toBe(t('blueprintConflict.left', { n: 4 }))
      expect(wrapper.get('[data-testid="conflict-item-p3"]').attributes('data-state')).toBe('resolved')
    })

    it('shows no panel read-only, nor outside a merge', async () => {
      stored()
      const ro = await mountMerge([])
      expect(has(ro.wrapper, 'conflict-panel')).toBe(false)
      ro.wrapper.unmount()
      localStorage.clear()
      stored([], null)
      const plain = await mountMerge(MANAGE)
      expect(has(plain.wrapper, 'canvas')).toBe(true)
      expect(has(plain.wrapper, 'conflict-panel')).toBe(false)
    })

    it('counts on each node the conflicts left there, not the handled ones nor those of its edges', async () => {
      stored()
      const { wrapper } = await mountMerge(MANAGE)
      expect(norm(wrapper.get('[data-testid="node-conflict-k1"]').text())).toBe(`2 ${t('blueprintConflict.nodeMark', { n: 2 })}`)
      expect(wrapper.get('[data-testid="node-k1"]').classes()).toContain('has-conflict')
      expect(has(wrapper, 'node-conflict-r1')).toBe(false)
      expect(has(wrapper, 'node-conflict-message')).toBe(false)
      expect(wrapper.get('[data-testid="node-r1"]').classes().includes('has-conflict')).toBe(false)
      await wrapper.get('[data-testid="conflict-item-p1-resolve"]').trigger('click')
      expect(norm(wrapper.get('[data-testid="node-conflict-k1"]').text())).toBe(`1 ${t('blueprintConflict.nodeMark', { n: 1 })}`)
    })

    it('marks the conflicting edge like a warning, saying where theirs and mine go', async () => {
      stored()
      const { wrapper } = await mountMerge(MANAGE)
      expect(wrapper.get('[data-testid="edge-warning-message/out"]').text()).toBe(t('blueprintConflict.edgeMark', { name: 'Bob', theirs: 'record', mine: 'money' }))
      await wrapper.get('[data-testid="conflict-item-p5-resolve"]').trigger('click')
      expect(has(wrapper, 'edge-warning-message/out')).toBe(false)
    })

    it('selects the node of a conflict on this blueprint', async () => {
      stored()
      const { wrapper } = await mountMerge(MANAGE)
      await wrapper.get('[data-testid="conflict-item-p2-open"]').trigger('click')
      await flushPromises()
      expect(selected(wrapper)).toEqual(['k1'])
      expect(wrapper.findAll('[data-testid^="conflict-here-"][data-state]').map((e) => e.attributes('data-testid'))).toEqual(['conflict-here-p1', 'conflict-here-p2'])
    })

    it('opens the blueprint of a conflict elsewhere and selects its node', async () => {
      stored()
      const { wrapper, router } = await mountMerge(MANAGE)
      await wrapper.get('[data-testid="conflict-item-p4-open"]').trigger('click')
      await flushPromises()
      await flushPromises()
      expect(router.currentRoute.value.fullPath).toBe('/groups/12/blueprints/k3f9a2')
      expect(selected(wrapper)).toEqual(['s1'])
    })

    it('blocks the commit until every conflict is handled', async () => {
      stored()
      // 合到一半的工作区里还有我的改动（没有改动时本来就没什么可提交）
      localStorage.setItem(`${STORE}.main`, JSON.stringify({ name: 'main', folder: null, graph: { ...GRAPH, nodes: GRAPH.nodes!.map((n) => (n.id === 'r1' ? { ...n, name: 'ads' } : n)) } }))
      const { wrapper } = await mountMerge(MANAGE)
      await wrapper.get('[data-testid="commit"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="commit-blocked"]').text()).toBe(t('blueprintConflict.blockedLeft', { n: 4 }))
      expect(wrapper.get('[data-testid="commit-submit"]').attributes('disabled')).toBeDefined()
      await wrapper.get('[data-testid="commit-form"]').trigger('submit')
      await flushPromises()
      expect(api.commitBlueprints).not.toHaveBeenCalled()
      for (const id of ['p1', 'p2', 'p4', 'p5']) useWorkspaceStore().resolveConflict(id)
      await flushPromises()
      expect(has(wrapper, 'commit-blocked')).toBe(false)
      expect(wrapper.get('[data-testid="commit-submit"]').attributes('disabled')).toBeUndefined()
    })

    it('enters the merge when a commit comes back 409 with it', async () => {
      const { wrapper } = await mountMerge(MANAGE)
      expect(has(wrapper, 'conflict-panel')).toBe(false)
      commits.set(32, { ...commitDetail(), commit: { ...HEAD, id: 32 } })
      api.commitBlueprints.mockResolvedValue({
        data: undefined,
        error: {
          title: 'Conflict',
          status: 409,
          detail: 'conflict',
          head: { id: 32, by: BOB, at: '2026-12-19T11:00:00Z' },
          workspace: { base: 32, blueprints: { main: { name: 'main', folder: null, graph: GRAPH } }, deleted: [], folders: {} },
          conflicts: [{ id: 'q1', kind: 'value', blueprint: 'main', node: 'k1', path: 'name', base: 'm0', theirs: 'cash', mine: 'money', by: BOB }],
          issues: {},
          renamed: [],
        },
        response: new Response(null, { status: 409, headers: { 'X-Madoumaki-Reason': 'conflict' } }),
      })
      await wrapper.get('[data-testid="pick-r1"]').trigger('click')
      await wrapper.get('[data-testid="node-name"]').setValue('ads')
      await wrapper.get('[data-testid="commit"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="commit-form"]').trigger('submit')
      await flushPromises()
      expect(has(wrapper, 'commit-dialog')).toBe(false)
      expect(toast.warning.mock.calls).toEqual([[t('blueprintConflict.mergedLeft', { name: 'Bob', n: 1 })]])
      expect(wrapper.get('[data-testid="conflict-summary"]').text()).toBe(t('blueprintConflict.left', { n: 1 }))
      expect(useWorkspaceStore().base).toBe(32)
    })
  })
  // ---- T146 / T147（US8）：导入模式、导出入口 ----
  describe('importing and exporting bundles (US8)', () => {
    const ID = 'Q6RZ3WJ7KDN2XYMBTAHLVFPSGE'
    // 片段：n1（快捷判断 c1）→ n2（打标签 l1）；n1 的「否」和 n2 的出口空着
    const FRAG: Bundle = {
      format: 'madoumaki.blueprints',
      version: 2,
      id: ID,
      kind: 'fragment',
      blueprints: [],
      fragment: {
        event: 'message',
        graph: {
          schema: 4,
          nodes: [
            { id: 'n1', kind: 'condition', name: '有链接', ref: 'c1', pos: [100, 40], config: { expr: 'true' } },
            { id: 'n2', kind: 'add_labels', name: '标广告', ref: 'l1', pos: [340, 80], config: { labels: ['ad'] } },
          ],
          edges: [{ from: 'n1', port: 'yes', to: 'n2' }],
        },
      },
    }
    // 带一个 jev 协议的决策节点：引用名 d1 和主蓝图的 k1 撞了
    const FRAG_DECISION: Bundle = {
      ...FRAG,
      fragment: { event: 'message', graph: { schema: 4, nodes: [{ id: 'n3', kind: 'decision', name: '再判断', ref: 'd1', pos: [0, 0], config: { questions: [], protocol: 'jev' } }], edges: [] } },
    }

    // 节点 ID 用 Math.random 抽：每个字符连抽 6 次拼成一个 ID
    function drawIds(chars: string[]) {
      const queue = chars.flatMap((c) => Array.from({ length: 6 }, () => ('abcdefghijklmnopqrstuvwxyz0123456789'.indexOf(c) + 0.5) / 36))
      return vi.spyOn(Math, 'random').mockImplementation(() => {
        const r = queue.shift()
        if (r === undefined) throw new Error('random drawn more often than expected')
        return r
      })
    }

    const HandleStub = defineComponent({ name: 'Handle', setup: () => () => h('i') })
    const PlaceCanvas = defineComponent({
      props: {
        nodes: { type: Array as PropType<CanvasNode[]>, required: true },
        readonly: Boolean,
        placing: { type: String as PropType<string | null>, default: null },
      },
      emits: ['select'],
      setup(props, { expose }) {
        expose(canvasApi)
        const host: CanvasHost = inject(canvasHostKey)!
        provide(canvasKey, { ...host, ports: () => ({ inputs: [], outputs: [] }), isValidConnection: () => false, dragState: () => null, link: () => undefined, readonly: () => true, walk: () => null })
        return () => h('div', { 'data-testid': 'canvas' }, props.nodes.map((n) => h(NodeShell, { id: n.id, kind: n.type, name: n.data.name })))
      },
    })

    async function mountEditor(actions: string[], path = '/groups/12/blueprints') {
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: '/groups/:groupId/blueprints', component: BlueprintEditorPage },
          { path: '/groups/:groupId/blueprints/:blueprintId', component: BlueprintEditorPage },
        ],
      })
      await router.push(path)
      const wrapper = mount(defineComponent({ setup: () => () => h(RouterView) }), {
        global: {
          plugins: [i18n, router],
          stubs: { BlueprintCanvas: PlaceCanvas, Handle: HandleStub, TraceView: TraceStub, ExprInput: ExprStub, DryRunDialog: DryDialogStub, DryRunDrawer: DryDrawerStub, NModal: ModalStub, Modal: ModalStub, NDrawer: Show, Drawer: Show, NDrawerContent: Pass, DrawerContent: Pass },
          provide: { [groupKey as symbol]: { group: ref(group(actions)), setGroup: vi.fn(), reload: vi.fn() } },
        },
      })
      await flushPromises()
      return { wrapper, router }
    }
    type Mounted = Awaited<ReturnType<typeof mountEditor>>['wrapper']

    const has = (w: Mounted, id: string) => w.find(`[data-testid="${id}"]`).exists()
    const canvas = (w: Mounted) => w.getComponent(PlaceCanvas)
    const mainIds = () => (useWorkspaceStore().view.main.graph.nodes ?? []).map((n) => n.id)

    async function startImport(bundle: Bundle = FRAG) {
      const r = importBundle(useWorkspaceStore(), bundle, { folder: { kind: 'none' } })
      expect('result' in r && r.result.placing).toBe(true)
      await flushPromises()
    }

    async function place(w: Mounted, at: { x: number; y: number }, ids = ['p', 'q']) {
      const random = drawIds(ids)
      canvas(w).vm.$emit('place', at)
      await flushPromises()
      random.mockRestore()
    }

    async function select(w: Mounted, ids: string[]) {
      canvas(w).vm.$emit('update:nodes', canvas(w).props('nodes').map((n) => ({ ...n, selected: ids.includes(n.id) })))
      await flushPromises()
    }

    beforeEach(() => {
      api.previewBlueprintImport.mockResolvedValue(res({ kv_collisions: [], imported: [] }))
      api.exportBlueprints.mockResolvedValue(res({ ...FRAG }))
    })

    afterEach(() => {
      abandonImport()
    })

    describe('toolbar', () => {
      it('offers import and whole group export to a manager', async () => {
        const { wrapper } = await mountEditor(MANAGE)
        expect([has(wrapper, 'open-import'), wrapper.get('[data-testid="open-export-group"]').attributes('disabled')]).toEqual([true, undefined])
      })

      it('offers no import read-only, but still the whole group export', async () => {
        const { wrapper } = await mountEditor([])
        expect([has(wrapper, 'open-import'), has(wrapper, 'open-export-group')]).toEqual([false, true])
        await wrapper.get('[data-testid="open-export-group"]').trigger('click')
        await flushPromises()
        expect(wrapper.get('[data-testid="export-bundle-what"]').text()).toBe(t('blueprintExport.what.group', { n: 1, folders: 0 }))
        await wrapper.get('#export-bundle-form').trigger('submit')
        await flushPromises()
        expect(api.exportBlueprints.mock.calls[0][0]).toEqual({ path: { group_id: 12 }, body: { commit: 31, kind: 'group' } })
      })

      it('cannot export a group that never committed', async () => {
        api.listBlueprints.mockResolvedValue(res(list({ head: undefined, blueprints: [{ ...list().blueprints![0], id: 0, version: 0 }] })))
        const { wrapper } = await mountEditor(MANAGE)
        expect(wrapper.get('[data-testid="open-export-group"]').attributes('disabled')).toBe('')
      })
    })

    describe('exporting the selected nodes', () => {
      it('offers it on the main blueprint for the selected nodes, the event source left out', async () => {
        const { wrapper } = await mountEditor(MANAGE)
        await select(wrapper, ['message', 'k1', 'r1'])
        await wrapper.get('[data-testid="export-picked"]').trigger('click')
        await flushPromises()
        expect(wrapper.get('[data-testid="export-bundle-what"]').text()).toBe(t('blueprintExport.what.fragment', { n: 2 }))
        await wrapper.get('#export-bundle-form').trigger('submit')
        await flushPromises()
        expect(api.exportBlueprints.mock.calls[0][0]).toEqual({ path: { group_id: 12 }, body: { commit: 31, kind: 'fragment', nodes: ['k1', 'r1'] } })
      })

      it('offers it for a single selected node too', async () => {
        const { wrapper } = await mountEditor(MANAGE)
        expect(has(wrapper, 'export-picked')).toBe(false)
        await select(wrapper, ['k1'])
        expect(has(wrapper, 'export-picked')).toBe(true)
      })

      it('does not offer it for the event source alone', async () => {
        const { wrapper } = await mountEditor(MANAGE)
        await select(wrapper, ['message'])
        expect(has(wrapper, 'export-picked')).toBe(false)
      })

      it('does not offer it on a sub blueprint', async () => {
        const { wrapper } = await mountEditor(MANAGE, '/groups/12/blueprints/k3f9a2')
        await select(wrapper, ['s1'])
        expect(has(wrapper, 'export-picked')).toBe(false)
      })

      it('offers it read-only too', async () => {
        const { wrapper } = await mountEditor([])
        await select(wrapper, ['k1'])
        expect(has(wrapper, 'export-picked')).toBe(true)
      })
    })

    describe('import mode', () => {
      it('places the fragment where the blank canvas is clicked, marking the entries and exits', async () => {
        const { wrapper } = await mountEditor(MANAGE)
        expect(canvas(wrapper).props('placing')).toBeNull()
        await startImport()
        expect(canvas(wrapper).props('placing')).toBe(t('blueprintImport.placeHint', { n: 2 }))
        await place(wrapper, { x: 600.4, y: 299.6 })
        expect(mainIds()).toEqual(['message', 'k1', 'r1', 'pppppp', 'qqqqqq'])
        expect((useWorkspaceStore().view.main.graph.nodes ?? []).slice(3).map((n) => n.pos)).toEqual([[600, 300], [840, 340]])
        expect(canvas(wrapper).props('placing')).toBeNull()
        expect(wrapper.get('[data-testid="placed-notice"] span').text()).toBe(t('blueprintImport.placed', { n: 2, entries: 1, exits: 2 }))
        expect(wrapper.findAll('[data-testid^="node-entry-"], [data-testid^="node-exit-"]').map((e) => [e.attributes('data-testid'), e.text()])).toEqual([
          ['node-entry-pppppp', t('blueprintImport.entry')],
          ['node-exit-pppppp', t('blueprintImport.exit', { ports: t('blueprintTerms.port.no') })],
          ['node-exit-qqqqqq', t('blueprintImport.exit', { ports: t('blueprintTerms.port.out') })],
        ])
        expect(activeImport(12)).toBeNull()
      })

      it('takes the notice and the marks away when closed', async () => {
        const { wrapper } = await mountEditor(MANAGE)
        await startImport()
        await place(wrapper, { x: 0, y: 0 })
        await wrapper.get('[data-testid="placed-close"]').trigger('click')
        expect([has(wrapper, 'placed-notice'), wrapper.findAll('[data-testid^="node-entry-"], [data-testid^="node-exit-"]').length]).toEqual([false, 0])
      })

      it('gives the import up from the canvas, leaving the main blueprint alone', async () => {
        const { wrapper } = await mountEditor(MANAGE)
        await startImport()
        canvas(wrapper).vm.$emit('cancelPlace')
        await flushPromises()
        expect([canvas(wrapper).props('placing'), activeImport(12), mainIds()]).toEqual([null, null, ['message', 'k1', 'r1']])
      })

      it('asks for the LLM upstreams of placed decision nodes, picking none, and writes the picked one when done', async () => {
        const { wrapper } = await mountEditor(MANAGE)
        await startImport(FRAG_DECISION)
        await place(wrapper, { x: 0, y: 0 }, ['p'])
        const select = wrapper.get('[data-testid="placed-upstreams"] [data-testid="import-upstream-main-pppppp-select"]')
        expect((select.element as HTMLSelectElement).value).toBe('')
        await select.setValue('platform:3')
        expect((wrapper.get('[data-testid="import-upstream-main-pppppp-preset"]').element as HTMLSelectElement).value).toBe('11')
        await wrapper.get('[data-testid="placed-upstreams-done"]').trigger('click')
        await flushPromises()
        const node = useWorkspaceStore().view.main.graph.nodes?.find((n) => n.id === 'pppppp')
        const config = node?.config as { llm_upstream?: unknown; model?: unknown }
        expect([node?.ref, config.llm_upstream, config.model]).toEqual(['d2', { kind: 'platform', id: 3 }, { preset_id: 11 }])
        expect(has(wrapper, 'placed-upstreams')).toBe(false)
      })

      it('leaves the LLM upstreams empty when skipped', async () => {
        const { wrapper } = await mountEditor(MANAGE)
        await startImport(FRAG_DECISION)
        await place(wrapper, { x: 0, y: 0 }, ['p'])
        await wrapper.get('[data-testid="import-upstream-main-pppppp-select"]').setValue('platform:3')
        await wrapper.get('[data-testid="placed-upstreams-skip"]').trigger('click')
        await flushPromises()
        const node = useWorkspaceStore().view.main.graph.nodes?.find((n) => n.id === 'pppppp')
        const config = node?.config as { llm_upstream?: unknown; model?: unknown }
        expect([config.llm_upstream, config.model, has(wrapper, 'placed-upstreams')]).toEqual([undefined, undefined, false])
      })

      it('says the fragment goes on the main blueprint while on a sub blueprint, and goes there', async () => {
        const { wrapper, router } = await mountEditor(MANAGE, '/groups/12/blueprints/k3f9a2')
        await startImport()
        expect(wrapper.get('[data-testid="placing-elsewhere"] span').text()).toBe(t('blueprintImport.placeOnMain'))
        expect(canvas(wrapper).props('placing')).toBeNull()
        await wrapper.get('[data-testid="placing-go-main"]').trigger('click')
        await flushPromises()
        expect(router.currentRoute.value.fullPath).toBe('/groups/12/blueprints')
        expect([has(wrapper, 'placing-elsewhere'), canvas(wrapper).props('placing')]).toEqual([false, t('blueprintImport.placeHint', { n: 2 })])
      })

      it('gives the import up from a sub blueprint', async () => {
        const { wrapper } = await mountEditor(MANAGE, '/groups/12/blueprints/k3f9a2')
        await startImport()
        await wrapper.get('[data-testid="placing-abandon"]').trigger('click')
        await flushPromises()
        expect([has(wrapper, 'placing-elsewhere'), activeImport(12)]).toEqual([false, null])
      })

      it('shows no import mode to a read-only user', async () => {
        const { wrapper } = await mountEditor([])
        await startImport()
        expect([canvas(wrapper).props('placing'), has(wrapper, 'placing-elsewhere')]).toEqual([null, false])
      })

      it('goes to the main blueprint after importing a fragment from a sub blueprint', async () => {
        const { wrapper, router } = await mountEditor(MANAGE, '/groups/12/blueprints/k3f9a2')
        await wrapper.get('[data-testid="open-import"]').trigger('click')
        await flushPromises()
        const input = wrapper.get('[data-testid="import-file"]')
        Object.defineProperty(input.element, 'files', { value: [new File([JSON.stringify(FRAG)], 'frag.madoumaki.json', { type: 'application/json' })], configurable: true })
        await input.trigger('change')
        await vi.waitFor(() => {
          expect(wrapper.find('[data-testid="import-submit"]').exists()).toBe(true)
        })
        await wrapper.get('[data-testid="import-submit"]').trigger('click')
        await flushPromises()
        expect(router.currentRoute.value.fullPath).toBe('/groups/12/blueprints')
        expect(canvas(wrapper).props('placing')).toBe(t('blueprintImport.placeHint', { n: 2 }))
      })
    })
  })
})
