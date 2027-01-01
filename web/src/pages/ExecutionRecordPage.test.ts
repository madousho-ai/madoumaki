import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, ref, type PropType } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { i18n } from '../i18n'
import { groupKey } from '../composables/useGroup'
import type { BlueprintCommitDetail, BlueprintEvent, BlueprintNodeKind, CommittedBlueprint, ExecutionRecordDetail, Graph, GroupBody, Trace } from '../api/gen/types.gen'
import ExecutionRecordPage from './ExecutionRecordPage.vue'
import { STATIC } from '../mock/static'
import { callStep, recordedAt, sourceStep, startStep, subFrame, v4Trace } from '../testing/trace.fixture'

const api = vi.hoisted(() => ({ getExecutionRecord: vi.fn(), getBlueprintOptions: vi.fn(), getBlueprintCommit: vi.fn() }))
vi.mock('../api/gen/sdk.gen', () => api)

const TraceStub = defineComponent({
  name: 'TraceView',
  props: {
    trace: { type: Object as PropType<Trace>, required: true },
    graph: { type: Object as PropType<Graph>, default: null },
    nodeKinds: { type: Array as PropType<BlueprintNodeKind[]>, default: null },
    events: { type: Array as PropType<BlueprintEvent[]>, default: null },
    graphs: { type: Object as PropType<Record<string, Graph>>, default: undefined },
    graphState: { type: String, default: null },
  },
  // eslint-disable-next-line vue/no-unused-emit-declarations -- the stub mirrors the real view's emits so the page's listener does not fall through as an attr
  emits: ['retryGraph'],
  setup(props) {
    return () =>
      h('div', {
        'data-testid': 'trace-view',
        'data-trace': props.trace.task,
        'data-graph': String(props.graph?.nodes?.length ?? 'none'),
        'data-kinds': (props.nodeKinds ?? []).map((k) => k.kind).join(','),
        'data-vars': (props.events ?? []).flatMap((e) => (e.vars ?? []).map((v) => `${e.event}.${v.name}`)).join(','),
        'data-graphs': Object.entries(props.graphs ?? {})
          .map(([k, g]) => `${k}:${g.nodes?.length ?? 0}`)
          .sort()
          .join(','),
        'data-state': props.graphState ?? 'none',
      })
  },
})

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
    allowed_actions: ['group.view', 'group.records.view', ...actions],
    admins: [],
    settings: { delete_service_messages: [], mute_channel_as_ban: false },
    record_exports: { available: false, delegation: false },
    not_serving_reason: null,
    service_bot: { kind: 'instance', bot_id: null, username: 'madoumaki_bot', implicit: false, delegation: false },
  }
}

const GRAPH: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', name: '消息源', ref: '', pos: [0, 0], config: { enrich: {} } },
    { id: 'r1', kind: 'record_sink', name: '记录', ref: 'r1', pos: [240, 0], config: { image_storage: 'metadata' } },
  ],
  edges: [{ from: 'message', port: 'out', to: 'r1' }],
}

const OTHER: Graph = { schema: 4, nodes: [GRAPH.nodes![0]], edges: [] }

function committed(key: string, graph: Graph, over: Partial<CommittedBlueprint> = {}): CommittedBlueprint {
  return { id: 7, key, name: key, version: 3, folder: null, is_main: key === 'main', graph, ...over }
}

function commit(blueprints: CommittedBlueprint[]): BlueprintCommitDetail {
  return {
    commit: { id: 42, changed: ['main'], committed_by: { telegram_id: 1, display_name: 'Root' }, created_at: '2026-12-19T09:00:00Z' },
    blueprints,
    folders: [],
  }
}

function detail(link: string | null): ExecutionRecordDetail {
  return {
    id: 1001,
    bot: { id: 1000000001, username: 'madoumaki_bot', is_instance: true },
    created_at: '2026-12-19T10:00:00Z',
    commit_id: 42,
    event: 'message',
    trigger: 'auto',
    edited: false,
    labels: ['疑似广告', '链接'],
    summary: { excerpt: 'hi', subject: { name: 'Alice', username: null }, answers: null, link },
    trace: v4Trace({ task: 'task1-5', commit: 42, recorded: recordedAt('r1'), labels: ['疑似广告', '链接'], blueprint: { name: 'ad-check' } }),
  }
}

function res(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

async function mountPage(actions: string[] = [], path = '/groups/12/records/1001?label=x&label=y') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/groups/:groupId/records/:recordId', component: ExecutionRecordPage },
      { path: '/groups/:groupId/records', component: { render: () => h('div') } },
      { path: '/groups/:groupId/action-logs', component: { render: () => h('div') } },
      { path: '/groups/:groupId/blueprints', component: { render: () => h('div') } },
    ],
  })
  await router.push(path)
  const wrapper = mount(ExecutionRecordPage, {
    global: {
      plugins: [i18n, router],
      stubs: { TraceView: TraceStub },
      provide: { [groupKey as symbol]: { group: ref(group(actions)), setGroup: vi.fn(), reload: vi.fn() } },
    },
  })
  await flushPromises()
  return wrapper
}

enableAutoUnmount(afterEach)

describe('ExecutionRecordPage', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    i18n.global.locale.value = 'en'
    api.getExecutionRecord.mockReset()
    api.getBlueprintOptions.mockReset()
    api.getBlueprintCommit.mockReset()
    api.getBlueprintCommit.mockResolvedValue(res(commit([committed('helper', OTHER), committed('main', GRAPH)])))
    api.getExecutionRecord.mockResolvedValue(res(detail('https://t.me/c/1234567890/42')))
    api.getBlueprintOptions.mockResolvedValue(
      res({
        node_kinds: STATIC.blueprint_options.node_kinds.filter((k) => k.kind === 'event_source'),
        events: STATIC.blueprint_options.events.filter((e) => e.event === 'message'),
      }),
    )
  })

  it('shows the trace with the main blueprint graph of the commit it ran', async () => {
    const w = await mountPage(['group.blueprints.view'])
    expect(api.getExecutionRecord).toHaveBeenCalledWith({ path: { group_id: 12, record_id: 1001 } })
    expect(api.getBlueprintCommit).toHaveBeenCalledWith({ path: { group_id: 12, commit_id: 42 } })
    expect(w.text()).toContain(i18n.global.t('records.detailTitle', { id: '1001' }))
    const view = w.get('[data-testid="trace-view"]')
    expect(view.attributes('data-trace')).toBe('task1-5')
    expect(view.attributes('data-graph')).toBe('2')
    expect(w.get('[data-testid="back"]').attributes('href')).toBe('/groups/12/records?label=x&label=y')
  })

  it('picks the graph by the key of the main blueprint, not by its place in the commit', async () => {
    api.getBlueprintCommit.mockResolvedValue(res(commit([committed('main', OTHER, { is_main: false }), committed('entry', GRAPH)])))
    api.getExecutionRecord.mockResolvedValue(res({ ...detail(null), trace: v4Trace({ task: 'task1-5', blueprint: { key: 'entry' } }) }))
    const w = await mountPage(['group.blueprints.view'])
    expect(w.get('[data-testid="trace-view"]').attributes('data-graph')).toBe('2')
  })

  it('hands the trace no graph when the commit has been cleaned up', async () => {
    api.getBlueprintCommit.mockResolvedValue({ data: undefined, error: { status: 404 }, response: new Response(null, { status: 404 }) })
    const w = await mountPage(['group.blueprints.view'])
    expect(api.getBlueprintCommit).toHaveBeenCalledTimes(1)
    const view = w.get('[data-testid="trace-view"]')
    expect(view.attributes('data-trace')).toBe('task1-5')
    expect(view.attributes('data-graph')).toBe('none')
    expect(w.find('[data-testid="record-not-found"]').exists()).toBe(false)
    expect(w.find('[data-testid="record-load-error"]').exists()).toBe(false)
  })

  it('hands the trace no graph when the commit no longer has that blueprint', async () => {
    api.getBlueprintCommit.mockResolvedValue(res(commit([committed('helper', OTHER)])))
    const w = await mountPage(['group.blueprints.view'])
    expect(w.get('[data-testid="trace-view"]').attributes('data-graph')).toBe('none')
  })

  it('does not fetch the commit without group.blueprints.view, and shows the trace without a graph', async () => {
    const w = await mountPage()
    expect(api.getBlueprintCommit).not.toHaveBeenCalled()
    expect(w.get('[data-testid="trace-view"]').attributes('data-graph')).toBe('none')
  })

  it('shows every label of the record in the head', async () => {
    const w = await mountPage()
    expect(w.findAll('[data-testid^="record-label-"]').map((l) => l.text())).toEqual(['疑似广告', '链接'])
  })

  it('says the instance bot ran it', async () => {
    const w = await mountPage()
    expect(w.get('[data-testid="record-bot-instance"]').text()).toBe('Instance bot')
    expect(w.find('[data-testid="record-bot-name"]').exists()).toBe(false)
  })

  it('names a user bot and its registrant', async () => {
    api.getExecutionRecord.mockResolvedValue(res({ ...detail(null), bot: { id: 7001, username: 'alice_guard_bot', is_instance: false, owner: { telegram_id: 111, display_name: 'Alice' } } }))
    const w = await mountPage()
    expect(w.text()).toContain('Run by bot')
    expect(w.get('[data-testid="record-bot-name"]').text()).toBe('@alice_guard_bot')
    expect(w.get('[data-testid="record-bot-owner"]').text()).toBe('Registered by Alice')
    expect(w.find('[data-testid="record-bot-instance"]').exists()).toBe(false)
  })

  it('shows the bot ID of a deleted user bot', async () => {
    i18n.global.locale.value = 'zh-CN'
    api.getExecutionRecord.mockResolvedValue(res({ ...detail(null), bot: { id: 7001, username: null, is_instance: false, owner: { telegram_id: 111, display_name: 'Alice' } } }))
    const w = await mountPage()
    expect(w.text()).toContain('执行的 Bot')
    expect(w.get('[data-testid="record-bot-name"]').text()).toBe('Bot ID 7001')
    expect(w.get('[data-testid="record-bot-owner"]').text()).toBe('登记人 Alice')
  })

  it('shows no labels when the record has none', async () => {
    api.getExecutionRecord.mockResolvedValue(res({ ...detail(null), labels: null }))
    const w = await mountPage()
    expect(w.find('[data-testid="record-labels"]').exists()).toBe(false)
  })

  it('goes back to the action logs it was opened from, with their filters', async () => {
    const w = await mountPage([], '/groups/12/records/1001?result=failed&page=2&from=actions')
    const back = w.get('[data-testid="back"]')
    expect(back.attributes('href')).toBe('/groups/12/action-logs?result=failed&page=2')
    expect(back.text()).toBe(i18n.global.t('records.backToActionLogs'))
  })

  it('links to the message in Telegram for a supergroup', async () => {
    const w = await mountPage()
    const a = w.get('[data-testid="open-in-telegram"]')
    expect(a.attributes('href')).toBe('https://t.me/c/1234567890/42')
    expect(a.attributes('target')).toBe('_blank')
    expect(a.attributes('rel')).toContain('noopener')
  })

  it('has no Telegram link when the record has none', async () => {
    api.getExecutionRecord.mockResolvedValue(res(detail(null)))
    const w = await mountPage()
    expect(w.find('[data-testid="open-in-telegram"]').exists()).toBe(false)
  })

  it('uses the current port table and links the blueprint with group.blueprints.view', async () => {
    const w = await mountPage(['group.blueprints.view'])
    expect(w.get('[data-testid="trace-view"]').attributes('data-kinds')).toBe('event_source')
    expect(w.get('[data-testid="trace-view"]').attributes('data-vars')).toBe(
      STATIC.blueprint_options.events.find((e) => e.event === 'message')!.vars!.map((v) => `message.${v.name}`).join(','),
    )
    const link = w.get('[data-testid="open-blueprint"]')
    expect(link.attributes('href')).toBe('/groups/12/blueprints')
    expect(link.text()).toBe('ad-check')
  })

  it('does not ask for blueprint options without group.blueprints.view', async () => {
    const w = await mountPage()
    expect(api.getBlueprintOptions).not.toHaveBeenCalled()
    expect(w.find('[data-testid="open-blueprint"]').exists()).toBe(false)
  })

  it('shows not found for a record of another group', async () => {
    api.getExecutionRecord.mockResolvedValue({ data: undefined, error: { status: 404 }, response: new Response(null, { status: 404 }) })
    const w = await mountPage()
    expect(w.find('[data-testid="record-not-found"]').exists()).toBe(true)
  })

  it('shows not found for an id that is not a number', async () => {
    const w = await mountPage([], '/groups/12/records/abc')
    expect(api.getExecutionRecord).not.toHaveBeenCalled()
    expect(w.find('[data-testid="record-not-found"]').exists()).toBe(true)
  })

  describe('the graph of the commit', () => {
    const fail = (status: number) => ({ data: undefined, error: { status }, response: new Response(null, { status }) })
    const view = (w: Awaited<ReturnType<typeof mountPage>>) => w.get('[data-testid="trace-view"]')

    it('hands the trace the graph of every blueprint in the commit, for the frames of the sub blueprints', async () => {
      const w = await mountPage(['group.blueprints.view'])
      expect(view(w).attributes('data-graphs')).toBe('helper:1,main:2')
      expect(view(w).attributes('data-state')).toBe('none')
    })

    it('says it is loading the graph until the commit comes', async () => {
      let resolve!: (v: unknown) => void
      api.getBlueprintCommit.mockReturnValueOnce(new Promise((r) => (resolve = r)))
      const w = await mountPage(['group.blueprints.view'])
      expect(view(w).attributes('data-state')).toBe('loading')
      resolve(res(commit([committed('main', GRAPH)])))
      await flushPromises()
      expect(view(w).attributes('data-state')).toBe('none')
      expect(view(w).attributes('data-graph')).toBe('2')
    })

    it.each([
      [404, 'gone'],
      [403, 'denied'],
      [503, 'failed'],
      [0, 'failed'],
    ])('tells the trace why there is no graph when the commit answers %i', async (status, state) => {
      api.getBlueprintCommit.mockResolvedValue(status === 0 ? { data: undefined, error: {}, response: undefined } : fail(status))
      const w = await mountPage(['group.blueprints.view'])
      expect(view(w).attributes('data-state')).toBe(state)
      expect(view(w).attributes('data-graph')).toBe('none')
      expect(view(w).attributes('data-graphs')).toBe('')
    })

    it('says the version is gone when the commit no longer has the main blueprint', async () => {
      api.getBlueprintCommit.mockResolvedValue(res(commit([committed('helper', OTHER)])))
      const w = await mountPage(['group.blueprints.view'])
      expect(view(w).attributes('data-state')).toBe('gone')
    })

    it('says the graph is not shown for lack of permission without asking for it', async () => {
      const w = await mountPage()
      expect(api.getBlueprintCommit).not.toHaveBeenCalled()
      expect(view(w).attributes('data-state')).toBe('denied')
    })

    it('asks for the commit again when the trace retries a failed load, and draws the graph it gets', async () => {
      api.getBlueprintCommit.mockResolvedValueOnce(fail(503)).mockResolvedValueOnce(res(commit([committed('main', GRAPH)])))
      const w = await mountPage(['group.blueprints.view'])
      expect(view(w).attributes('data-state')).toBe('failed')
      w.getComponent(TraceStub).vm.$emit('retryGraph')
      await flushPromises()
      expect(api.getBlueprintCommit).toHaveBeenCalledTimes(2)
      expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 42 } })
      expect(view(w).attributes('data-state')).toBe('none')
      expect(view(w).attributes('data-graph')).toBe('2')
    })
  })
  // 记录页没载入工作区：调用节点要按那次执行的提交判断子蓝图在不在，拿工作区判断会把在的也报成「不存在」
  describe('call nodes on the real canvas', () => {
    const CALLS: Graph = {
      schema: 4,
      nodes: [
        { id: 'message', kind: 'event_source', name: '消息源', ref: '', pos: [0, 0], config: { enrich: {} } },
        { id: 'cl1', kind: 'call_blueprint', name: '查广告', ref: 'call1', pos: [240, 0], config: { blueprint: 'k3f9a2' } },
        { id: 'cl2', kind: 'call_blueprint', name: '欢迎', ref: 'call2', pos: [240, 160], config: { blueprint: 'kwel001' } },
        { id: 'cl3', kind: 'call_blueprint', name: '旧的', ref: 'call3', pos: [240, 320], config: { blueprint: 'kgone01' } },
      ],
      edges: [{ from: 'message', port: 'out', to: 'cl1' }],
    }
    const SUB: Graph = { schema: 4, nodes: [{ id: 'start', kind: 'start', name: '开始', pos: [0, 0], config: { event: 'message', inputs: [] } } as unknown as NonNullable<Graph['nodes']>[number]], edges: [] }

    beforeEach(() => {
      vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
      // cl1 走过了子蓝图 k3f9a2；cl2 调的 kwel001 在提交里但这次没走；cl3 调的 kgone01 不在提交里
      api.getExecutionRecord.mockResolvedValue(
        res({ ...detail(null), trace: v4Trace({ commit: 42, steps: [sourceStep(), callStep('cl1', { end: 'returned', frame: subFrame([startStep()]) }, { name: '查广告' })] }) }),
      )
      api.getBlueprintCommit.mockResolvedValue(res(commit([committed('main', CALLS), committed('k3f9a2', SUB, { name: '广告检测' }), committed('kwel001', SUB, { name: '入群欢迎词' })])))
      api.getBlueprintOptions.mockResolvedValue(res({ node_kinds: STATIC.blueprint_options.node_kinds, events: STATIC.blueprint_options.events }))
    })
    afterEach(() => {
      vi.unstubAllGlobals()
    })

    it('names the called sub blueprints of the commit, and marks only the one not in it as missing', async () => {
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: '/groups/:groupId/records/:recordId', component: ExecutionRecordPage },
          { path: '/:rest(.*)', component: { render: () => h('div') } },
        ],
      })
      await router.push('/groups/12/records/1001')
      const w = mount(ExecutionRecordPage, {
        attachTo: document.body,
        global: { plugins: [i18n, router], provide: { [groupKey as symbol]: { group: ref(group(['group.blueprints.view'])), setGroup: vi.fn(), reload: vi.fn() } } },
      })
      await flushPromises()
      await vi.waitFor(() => {
        expect(w.find('[data-testid="node-cl3"]').exists()).toBe(true)
      })
      expect(w.findAll('[data-testid^="call-target-"], [data-testid^="call-missing-"]').map((e) => [e.attributes('data-testid'), e.text()])).toEqual([
        ['call-target-cl1', '广告检测'],
        ['call-target-cl2', '入群欢迎词'],
        ['call-missing-cl3', i18n.global.t('blueprintNode.call.missing', { key: 'kgone01' })],
      ])
    })
  })
})
