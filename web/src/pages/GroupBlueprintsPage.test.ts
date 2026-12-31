import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, ref } from 'vue'
import { createMemoryHistory, createRouter, RouterView, type Router } from 'vue-router'
import { i18n } from '../i18n'
import { groupKey } from '../composables/useGroup'
import type { BlueprintIssues, BlueprintList, GroupBody } from '../api/gen/types.gen'
import { useWorkspaceStore } from '../blueprint/workspace'
import GroupBlueprintsPage from './GroupBlueprintsPage.vue'
import { PRESENCE_SOON_MS, usePresenceStore } from '../blueprint/presence'
import { router as appRouter } from '../router'
import { useAuthStore } from '../stores/auth'
import type { MeBody } from '../api/gen/types.gen'

const api = vi.hoisted(() => ({
  listActionFailures: vi.fn(),
  listQuotaFailures: vi.fn(),
  listFailedTraces: vi.fn(),
  listGroupKvBusyFailures: vi.fn(),
  reportBlueprintPresence: vi.fn(),
  listBlueprintCommits: vi.fn(),
  previewBlueprintGc: vi.fn(),
}))
vi.mock('../api/gen/sdk.gen', () => api)
// 文件夹树删除时要确认，用到 useDialog；这里只看页面挂不挂它
vi.mock('naive-ui', async (orig) => ({
  ...(await orig<typeof import('naive-ui')>()),
  useDialog: () => ({ warning: vi.fn(), error: vi.fn() }),
  useMessage: () => ({ success: vi.fn(), info: vi.fn(), error: vi.fn(), warning: vi.fn() }),
}))

const EditorStub = defineComponent({
  name: 'BlueprintEditorPage',
  props: { blueprintKey: { type: String, default: undefined } },
  setup(props) {
    return () => h('div', { 'data-testid': 'editor', 'data-key': props.blueprintKey })
  },
})

let invalidIssues: Record<string, BlueprintIssues> = {}

// 提交历史抽屉在 HistoryPanel.test.ts 里测；这里只看页面什么时候挂它、怎么接它的 invalid
const HistoryStub = defineComponent({
  name: 'HistoryPanel',
  props: { show: Boolean, groupId: { type: Number, required: true }, canManage: Boolean },
  emits: ['update:show', 'invalid'],
  setup(props, { emit }) {
    return () =>
      h('div', { 'data-testid': 'history-panel', 'data-show': String(props.show), 'data-group': String(props.groupId), 'data-manage': String(props.canManage) }, [
        h('button', { 'data-testid': 'history-close', onClick: () => { emit('update:show', false) } }),
        h('button', { 'data-testid': 'history-invalid', onClick: () => { emit('invalid', invalidIssues) } }),
      ])
  },
})

function group(actions: string[], view = true): GroupBody {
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
    allowed_actions: ['group.view', ...(view ? ['group.blueprints.view'] : []), ...actions],
    admins: [],
    settings: { delete_service_messages: [], mute_channel_as_ban: false },
    record_exports: { available: false, delegation: false },
    not_serving_reason: null,
    service_bot: { kind: 'instance', bot_id: null, username: 'madoumaki_bot', implicit: false, delegation: false },
  }
}

const NOW = Date.parse('2026-12-19T10:00:00Z')

const SIGNATURE = { event: '', inputs: [] }

const LIST: BlueprintList = {
  blueprint_count: 1,
  blueprint_limit: 10,
  blueprint_limit_custom: false,
  folder_limit: 20,
  folders: [],
  bypasses: [],
  main_disabled: false,
  blueprints: [
    { id: 5, key: 'main', name: 'main', is_main: true, folder: null, description: '', debug_until: null, signature: SIGNATURE, version: 3 },
    { id: 9, key: 'k3f9a2', name: 'Ad check', is_main: false, folder: null, description: '', debug_until: null, signature: { event: 'message', inputs: [] }, version: 1 },
  ],
}

function res(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

function failed(status: number, reason?: string, errors: unknown[] = []) {
  const headers = reason ? { 'X-Madoumaki-Reason': reason } : undefined
  return { data: undefined, error: { status, errors }, response: new Response(null, { status, headers }) }
}

// 真的提交历史抽屉：抽屉本身换成按 show 显示内容
const Show = defineComponent({
  props: { show: Boolean },
  setup(props, { slots }) {
    return () => (props.show ? h('div', slots.default?.()) : null)
  },
})
const Pass = defineComponent({ setup: (_, { slots }) => () => h('div', [slots.header?.(), slots.default?.()]) })

async function mountPage(actions: string[], { view = true, path = '/groups/12/blueprints', realHistory = false } = {}) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/groups/:groupId/blueprints', component: GroupBlueprintsPage },
      { path: '/groups/:groupId/blueprints/:blueprintId', component: GroupBlueprintsPage },
      { path: '/groups/:groupId/action-logs', component: { render: () => h('div', 'logs') } },
    ],
  })
  await router.push(path)
  const ws = useWorkspaceStore()
  ws.groupId = 12
  ws.list = LIST
  const wrapper = mount(GroupBlueprintsPage, {
    global: {
      plugins: [i18n, router],
      stubs: realHistory ? { BlueprintEditorPage: EditorStub, NDrawer: Show, Drawer: Show, NDrawerContent: Pass, DrawerContent: Pass } : { BlueprintEditorPage: EditorStub, HistoryPanel: HistoryStub },
      provide: { [groupKey as symbol]: { group: ref(group(actions, view)), setGroup: vi.fn(), reload: vi.fn() } },
    },
  })
  await flushPromises()
  return { wrapper, router }
}

enableAutoUnmount(afterEach)

describe('GroupBlueprintsPage', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    i18n.global.locale.value = 'en'
    vi.useFakeTimers({ now: NOW, toFake: ['Date'] })
    for (const fn of Object.values(api)) fn.mockReset()
    for (const fn of Object.values(api)) fn.mockResolvedValue(res({ items: [] }))
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('opens the editor on the main blueprint', async () => {
    const { wrapper } = await mountPage([])
    expect(wrapper.get('[data-testid="editor"]').attributes('data-key')).toBe('main')
    expect(wrapper.find('[data-testid="failure-notices"]').exists()).toBe(false)
  })

  it('opens the editor on the blueprint the route names', async () => {
    const { wrapper } = await mountPage([], { path: '/groups/12/blueprints/k3f9a2' })
    expect(wrapper.get('[data-testid="editor"]').attributes('data-key')).toBe('k3f9a2')
  })

  it('shows recent permission failures with a link to failed action logs', async () => {
    api.listActionFailures.mockResolvedValue(
      res({
        items: [
          { source: 'blueprint', blueprint_id: 5, blueprint_name: 'ad-check', reason: 'no_delete_right', count: 12, last_at: '2026-12-19T10:42:00Z' },
          { source: 'group_setting', blueprint_id: null, blueprint_name: null, reason: 'no_delete_right', count: 3, last_at: '2026-12-19T10:42:00Z' },
        ],
      }),
    )
    const { wrapper } = await mountPage(['group.actions.view'])
    expect(api.listActionFailures).toHaveBeenCalledWith({ path: { group_id: 12 } })
    const first = wrapper.get('[data-testid="failure-notice-0"]')
    expect(first.classes()).toContain('tone-warning')
    expect(first.text()).toContain('Blueprint “ad-check” failed 12 times in the last 24 hours because the bot lacks the “Delete messages” right')
    expect(wrapper.get('[data-testid="failure-notice-1"]').text()).toContain('Group settings (auto-delete service messages) failed 3 times')
    expect(first.get('[data-testid="failure-link"]').attributes('href')).toBe('/groups/12/action-logs?result=failed')
  })

  it('shows no failure notice when there are none or without group.actions.view', async () => {
    api.listActionFailures.mockResolvedValue(res({ items: [] }))
    let { wrapper } = await mountPage(['group.actions.view'])
    expect(wrapper.find('[data-testid="failure-notice-0"]').exists()).toBe(false)
    wrapper.unmount()
    api.listActionFailures.mockClear()
    ;({ wrapper } = await mountPage([]))
    expect(api.listActionFailures).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="failure-notice-0"]').exists()).toBe(false)
  })
  const QUOTA_FAILURE = {
    blueprint_id: 5,
    blueprint_name: 'ad-check',
    at: '2026-12-19T08:00:00Z',
    node_id: 'n3',
    node_name: 'Judge ads',
    llm_upstream: { id: 4, name: 'Platform GPT' },
    reset_at: '2026-12-21T00:00:00Z',
  }
  const PERMISSION_FAILURE = { source: 'blueprint', blueprint_id: 5, blueprint_name: 'ad-check', reason: 'no_delete_right', count: 12, last_at: '2026-12-19T09:42:00Z' }

  it('shows recent quota failures as warnings with relative times', async () => {
    api.listQuotaFailures.mockResolvedValue(res({ items: [QUOTA_FAILURE, { ...QUOTA_FAILURE, blueprint_id: 11, blueprint_name: 'spam', node_name: 'Judge spam' }] }))
    const { wrapper } = await mountPage([])
    expect(api.listQuotaFailures).toHaveBeenCalledWith({ path: { group_id: 12 } })
    const first = wrapper.get('[data-testid="quota-failure-0"]')
    expect(first.classes()).toContain('rg-notice')
    expect(first.classes()).toContain('tone-warning')
    expect(first.text()).toContain('“Judge ads” in blueprint “ad-check” failed 2 hours ago because the quota of “Platform GPT” ran out; it resets in 2 days')
    const times = first.findAll('time')
    expect(times[0].attributes('datetime')).toBe(QUOTA_FAILURE.at)
    expect(times[0].attributes('title')).toMatch(/^2026-12-19 \d\d:\d\d$/)
    expect(times[1].attributes('datetime')).toBe(QUOTA_FAILURE.reset_at)
    expect(times[1].attributes('title')).toMatch(/^2026-12-2[01] \d\d:\d\d$/)
    expect(wrapper.get('[data-testid="quota-failure-1"]').text()).toContain('“Judge spam” in blueprint “spam”')
  })

  it('says the shown blueprint has failed executions and links to its temporary traces', async () => {
    api.listFailedTraces.mockResolvedValue(res({ items: [{ blueprint_id: 5, count: 3 }, { blueprint_id: 9, count: 1 }] }))
    const { wrapper } = await mountPage([])
    expect(api.listFailedTraces).toHaveBeenCalledWith({ path: { group_id: 12 } })
    const notice = wrapper.get('[data-testid="failed-traces"]')
    expect(notice.classes()).toContain('tone-warning')
    expect(notice.text()).toContain('3 failed executions in the last 24 hours; click to see the temporary traces')
    expect(notice.get('[data-testid="failed-traces-link"]').attributes('href')).toBe('/groups/12/blueprints/main?traces=1')
  })

  it('shows no failed execution notice when the shown blueprint has none or they fail to load', async () => {
    api.listFailedTraces.mockResolvedValue(res({ items: [{ blueprint_id: 9, count: 1 }] }))
    let { wrapper } = await mountPage([])
    expect(wrapper.find('[data-testid="failed-traces"]').exists()).toBe(false)
    wrapper.unmount()
    api.listFailedTraces.mockResolvedValue(failed(500))
    ;({ wrapper } = await mountPage([]))
    expect(wrapper.find('[data-testid="failed-traces"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="editor"]').exists()).toBe(true)
  })

  it('shows no quota failure notice when there are none', async () => {
    api.listQuotaFailures.mockResolvedValue(res({ items: [] }))
    const { wrapper } = await mountPage([])
    expect(wrapper.find('[data-testid="quota-failure-0"]').exists()).toBe(false)
  })

  it('keeps permission failures when quota failures fail to load, and the other way round', async () => {
    api.listActionFailures.mockResolvedValue(res({ items: [PERMISSION_FAILURE] }))
    api.listQuotaFailures.mockResolvedValue(failed(500))
    let { wrapper } = await mountPage(['group.actions.view'])
    expect(wrapper.find('[data-testid="failure-notice-0"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="quota-failure-0"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="editor"]').exists()).toBe(true)
    wrapper.unmount()

    api.listActionFailures.mockResolvedValue(failed(500))
    api.listQuotaFailures.mockResolvedValue(res({ items: [QUOTA_FAILURE] }))
    ;({ wrapper } = await mountPage(['group.actions.view']))
    expect(wrapper.find('[data-testid="failure-notice-0"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="quota-failure-0"]').exists()).toBe(true)
  })

  it('puts quota failures right after the permission failures', async () => {
    api.listActionFailures.mockResolvedValue(res({ items: [PERMISSION_FAILURE] }))
    api.listQuotaFailures.mockResolvedValue(res({ items: [QUOTA_FAILURE] }))
    const { wrapper } = await mountPage(['group.actions.view'])
    const notices = wrapper.get('[data-testid="failure-notices"]').findAll('.rg-notice').map((n) => n.attributes('data-testid'))
    expect(notices).toEqual(['failure-notice-0', 'quota-failure-0'])
  })

  const BUSY_FAILURE = { blueprint_id: 5, blueprint_name: 'ad-check', node_id: 'kvdb1', node_name: 'Count warnings', at: '2026-12-19T08:00:00Z' }

  it('shows recent group KV store busy failures with the blueprint name linking to that blueprint', async () => {
    api.listGroupKvBusyFailures.mockResolvedValue(res({ items: [BUSY_FAILURE, { ...BUSY_FAILURE, blueprint_id: 11, blueprint_name: 'spam', node_name: '' }] }))
    const { wrapper } = await mountPage([])
    expect(api.listGroupKvBusyFailures).toHaveBeenCalledWith({ path: { group_id: 12 } })
    const first = wrapper.get('[data-testid="kv-busy-failure-0"]')
    expect(first.classes()).toContain('rg-notice')
    expect(first.classes()).toContain('tone-warning')
    expect(first.text()).toContain('“Count warnings” in blueprint “ad-check” failed 2 hours ago because the group KV store was busy')
    const link = first.get('[data-testid="kv-busy-blueprint"]')
    expect(link.text()).toBe('ad-check')
    expect(link.classes()).toEqual(expect.arrayContaining(['rg-link', 'rg-link-inline']))
    expect(link.attributes('href')).toBe('/groups/12/blueprints/5')
    const time = first.get('time')
    expect(time.attributes('datetime')).toBe(BUSY_FAILURE.at)
    expect(time.attributes('title')).toMatch(/^2026-12-19 \d\d:\d\d$/)
    expect(wrapper.get('[data-testid="kv-busy-failure-1"]').text()).toContain('“kvdb1” in blueprint “spam”')
  })

  it('says the same in Chinese', async () => {
    i18n.global.locale.value = 'zh-CN'
    api.listGroupKvBusyFailures.mockResolvedValue(res({ items: [BUSY_FAILURE] }))
    const { wrapper } = await mountPage([])
    expect(wrapper.get('[data-testid="kv-busy-failure-0"]').text()).toContain('蓝图「ad-check」的「Count warnings」2小时前因群KV库繁忙失败')
  })

  it('shows no busy notice when there are none or the request fails, and keeps the other notices', async () => {
    api.listGroupKvBusyFailures.mockResolvedValue(res({ items: [] }))
    let { wrapper } = await mountPage([])
    expect(wrapper.find('[data-testid="kv-busy-failure-0"]').exists()).toBe(false)
    wrapper.unmount()

    api.listQuotaFailures.mockResolvedValue(res({ items: [QUOTA_FAILURE] }))
    api.listGroupKvBusyFailures.mockResolvedValue(failed(500))
    ;({ wrapper } = await mountPage([]))
    expect(wrapper.find('[data-testid="kv-busy-failure-0"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="quota-failure-0"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="editor"]').exists()).toBe(true)
  })

  it('puts busy failures after the permission and quota failures', async () => {
    api.listActionFailures.mockResolvedValue(res({ items: [PERMISSION_FAILURE] }))
    api.listQuotaFailures.mockResolvedValue(res({ items: [QUOTA_FAILURE] }))
    api.listGroupKvBusyFailures.mockResolvedValue(res({ items: [BUSY_FAILURE] }))
    const { wrapper } = await mountPage(['group.actions.view'])
    const notices = wrapper.get('[data-testid="failure-notices"]').findAll('.rg-notice').map((n) => n.attributes('data-testid'))
    expect(notices).toEqual(['failure-notice-0', 'quota-failure-0', 'kv-busy-failure-0'])
  })

  it('does not ask for busy failures without group.blueprints.view', async () => {
    api.listGroupKvBusyFailures.mockResolvedValue(res({ items: [BUSY_FAILURE] }))
    const { wrapper } = await mountPage([], { view: false })
    expect(api.listGroupKvBusyFailures).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="kv-busy-failure-0"]').exists()).toBe(false)
  })

  describe('folder tree', () => {
    function ready() {
      const ws = useWorkspaceStore()
      ws.committed = { main: { name: 'main', folder: null, graph: { schema: 4, nodes: [], edges: [] } }, k3f9a2: { name: 'Ad check', folder: null, graph: { schema: 4, nodes: [], edges: [] } } }
      ws.status = 'ready'
      return ws
    }

    it('shows the folder tree once the workspace of this group is ready, on the blueprint the route names', async () => {
      const { wrapper } = await mountPage(['group.blueprints.manage'], { path: '/groups/12/blueprints/k3f9a2' })
      expect(wrapper.find('[data-testid="folder-tree"]').exists()).toBe(false)
      ready()
      await flushPromises()
      expect(wrapper.find('[data-testid="folder-tree"]').exists()).toBe(true)
      expect(wrapper.get('[data-testid="tree-link-k3f9a2"]').attributes('aria-current')).toBe('page')
      expect(wrapper.find('[data-testid="tree-new"]').exists()).toBe(true)
    })

    it('does not show the tree of a workspace loaded for another group', async () => {
      const { wrapper } = await mountPage(['group.blueprints.manage'])
      const ws = ready()
      ws.groupId = 13
      await flushPromises()
      expect(wrapper.find('[data-testid="folder-tree"]').exists()).toBe(false)
    })

    it('shows the tree read-only without group.blueprints.manage', async () => {
      const { wrapper } = await mountPage([])
      ready()
      await flushPromises()
      expect(wrapper.find('[data-testid="folder-tree"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="tree-new"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="tree-delete-k3f9a2"]').exists()).toBe(false)
    })
  })

  describe('workspace bar and history (US4)', () => {
    const HEAD = { id: 31, changed: ['main'], committed_by: { telegram_id: 111, display_name: 'Alice' }, created_at: '2026-12-19T09:00:00Z' }

    function ready(status: 'ready' | 'base_gone' = 'ready') {
      const ws = useWorkspaceStore()
      ws.committed = { main: { name: 'main', folder: null, graph: { schema: 4, nodes: [], edges: [] } }, k3f9a2: { name: 'Ad check', folder: null, graph: { schema: 4, nodes: [], edges: [] } } }
      ws.head = HEAD
      ws.base = 31
      ws.status = status
      return ws
    }

    const errors = (n: number): BlueprintIssues => ({ errors: Array.from({ length: n }, (_, i) => ({ code: 'ref_unknown', location: `nodes/c${String(i)}` })), warnings: [], node_events: {}, scope: {} })

    it('shows the workspace bar once the workspace of this group is ready, also when its base is gone', async () => {
      const { wrapper } = await mountPage(['group.blueprints.manage'])
      expect(wrapper.find('[data-testid="workspace-bar"]').exists()).toBe(false)
      const ws = ready()
      await flushPromises()
      expect(wrapper.find('[data-testid="workspace-bar"]').exists()).toBe(true)
      ws.status = 'base_gone'
      await flushPromises()
      expect(wrapper.find('[data-testid="workspace-bar"]').exists()).toBe(true)
      ws.groupId = 13
      await flushPromises()
      expect(wrapper.find('[data-testid="workspace-bar"]').exists()).toBe(false)
    })

    it('mounts the history only once it is asked for, open, for this group', async () => {
      const { wrapper } = await mountPage(['group.blueprints.manage'])
      ready()
      await flushPromises()
      expect(wrapper.find('[data-testid="history-panel"]').exists()).toBe(false)
      await wrapper.get('[data-testid="open-history"]').trigger('click')
      const panel = wrapper.get('[data-testid="history-panel"]')
      expect([panel.attributes('data-show'), panel.attributes('data-group'), panel.attributes('data-manage')]).toEqual(['true', '12', 'true'])
    })

    // 页面第一次打开时才挂上抽屉，挂上时 show 已经是 true：上面那条用了 HistoryPanel 的替身，抓不到它不发请求
    it('lists the commits the first time the history is opened', async () => {
      api.listBlueprintCommits.mockResolvedValue(res({ items: [{ id: 31, kind: 'normal', message: '第一次', changed: ['main'], committed_by: HEAD.committed_by, created_at: HEAD.created_at, restored_from: null }], next_cursor: null }))
      api.previewBlueprintGc.mockResolvedValue(res({ commits: 0, versions: 0 }))
      const { wrapper } = await mountPage(['group.blueprints.manage'], { realHistory: true })
      ready()
      await flushPromises()
      await wrapper.get('[data-testid="open-history"]').trigger('click')
      await flushPromises()
      expect(api.listBlueprintCommits).toHaveBeenCalledTimes(1)
      expect(wrapper.findAll('.hp-item').map((li) => li.attributes('data-testid'))).toEqual(['history-31'])
      expect(wrapper.find('[data-testid="history-empty"]').exists()).toBe(false)
    })

    it('keeps the history mounted but closed after it closes', async () => {
      const { wrapper } = await mountPage(['group.blueprints.manage'])
      ready()
      await flushPromises()
      await wrapper.get('[data-testid="open-history"]').trigger('click')
      await wrapper.get('[data-testid="history-close"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="history-panel"]').attributes('data-show')).toBe('false')
    })

    it('hands a read-only user a read-only history and bar', async () => {
      const { wrapper } = await mountPage([])
      const ws = ready()
      ws.blueprints = { k3f9a2: { name: 'Ad check 2', folder: null, graph: { schema: 4, nodes: [], edges: [] } } }
      await flushPromises()
      expect(wrapper.find('[data-testid="workspace-discard"]').exists()).toBe(false)
      await wrapper.get('[data-testid="open-history"]').trigger('click')
      expect(wrapper.get('[data-testid="history-panel"]').attributes('data-manage')).toBe('false')
    })

    async function restoredInvalid(path: string, issues: Record<string, BlueprintIssues>) {
      const { wrapper, router } = await mountPage(['group.blueprints.manage'], { path })
      ready()
      await flushPromises()
      await wrapper.get('[data-testid="open-history"]').trigger('click')
      invalidIssues = issues
      await wrapper.get('[data-testid="history-invalid"]').trigger('click')
      await flushPromises()
      return router.currentRoute.value.fullPath
    }

    it('opens the main blueprint first when going back fails the check there too', async () => {
      expect(await restoredInvalid('/groups/12/blueprints/k3f9a2', { k3f9a2: errors(2), main: errors(1) })).toBe('/groups/12/blueprints')
    })

    it('opens the first sub blueprint with errors when the main blueprint has none', async () => {
      expect(await restoredInvalid('/groups/12/blueprints', { main: errors(0), kfresh1: { ...errors(0), warnings: [{ code: 'no_key', location: 'nodes/a' }] }, k3f9a2: errors(1) })).toBe(
        '/groups/12/blueprints/k3f9a2',
      )
    })

    it.each([
      ['the shown blueprint is the one to open', { k3f9a2: errors(1) }],
      ['no blueprint has errors', { main: errors(0) }],
    ])('stays where it is when %s', async (_, issues) => {
      expect(await restoredInvalid('/groups/12/blueprints/k3f9a2', issues)).toBe('/groups/12/blueprints/k3f9a2')
    })
  })
})

// T121（US5）：有「管」、工作区是这个群的、已载入，才上报正在编辑并显示那一栏；只读的人后端回 404，不该发
describe('GroupBlueprintsPage: who is editing (US5)', () => {
  const BOB = { user: { telegram_id: 2, display_name: 'Bob' }, tab: 'tb1', open: 'k3f9a2', dirty: [], at: '2026-12-19T10:00:00Z' }
  const GRAPH = { schema: 4, nodes: [], edges: [] }

  function ready() {
    const ws = useWorkspaceStore()
    ws.committed = { main: { name: 'main', folder: null, graph: GRAPH }, k3f9a2: { name: 'Ad check', folder: null, graph: GRAPH } }
    ws.status = 'ready'
    return ws
  }

  const sent = () => api.reportBlueprintPresence.mock.calls.map((c) => c[0] as unknown)

  beforeEach(() => {
    setActivePinia(createPinia())
    i18n.global.locale.value = 'en'
    for (const fn of Object.values(api)) fn.mockReset()
    for (const fn of Object.values(api)) fn.mockResolvedValue(res({ items: [] }))
    api.reportBlueprintPresence.mockResolvedValue(res({ editors: [BOB] }))
    useAuthStore().me = { telegram_id: 7 } as MeBody
  })

  it('reports the main blueprint open and nothing uncommitted once the workspace is ready, and shows who else is editing', async () => {
    const { wrapper } = await mountPage(['group.blueprints.manage'])
    expect(sent()).toEqual([])
    ready()
    await flushPromises()
    const p = usePresenceStore()
    expect(sent()).toEqual([{ path: { group_id: 12 }, body: { tab: p.tab, open: 'main', dirty: [] } }])
    expect([p.groupId, p.me]).toEqual([12, 7])
    expect(wrapper.find('[data-testid="presence-bar"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-testid^="presence-editor-"]').map((e) => e.attributes('data-testid'))).toEqual(['presence-editor-2'])
  })

  it('reports the sub blueprint the route names and only the blueprints changed', async () => {
    await mountPage(['group.blueprints.manage'], { path: '/groups/12/blueprints/k3f9a2' })
    const ws = ready()
    ws.blueprints = { k3f9a2: { name: 'Ad check 2', folder: null, graph: GRAPH } }
    await flushPromises()
    expect(sent()).toEqual([{ path: { group_id: 12 }, body: { tab: usePresenceStore().tab, open: 'k3f9a2', dirty: ['k3f9a2'] } }])
  })

  it('neither reports nor shows the bar without group.blueprints.manage', async () => {
    const { wrapper } = await mountPage([])
    ready()
    const p = usePresenceStore()
    p.enter(12, 7)
    p.received(12, { editors: [BOB] }, Date.now())
    await flushPromises()
    expect(sent()).toEqual([])
    expect(p.lines.length).toBe(1)
    expect(wrapper.find('[data-testid="folder-tree"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="presence-bar"]').exists()).toBe(false)
  })

  it('does not report for a workspace loaded for another group', async () => {
    const { wrapper } = await mountPage(['group.blueprints.manage'])
    const ws = ready()
    ws.groupId = 13
    await flushPromises()
    expect(sent()).toEqual([])
    expect(wrapper.find('[data-testid="presence-bar"]').exists()).toBe(false)
  })
})

// 子蓝图的地址曾经指向光秃秃的编辑器：没有树、状态条、正在编辑和历史。这里走 router.ts 里真的路由表，
// 只把要请求群资料的两层布局换成直接渲染 RouterView 的替身
describe('GroupBlueprintsPage under the app routes', () => {
  const GRAPH = { schema: 4, nodes: [], edges: [] }
  const WELCOME = { id: 11, key: 'kwel001', name: 'Welcome', is_main: false, folder: null, description: '', debug_until: null, signature: { event: 'member_join', inputs: [] }, version: 2 }
  const Outlet = defineComponent({ setup: () => () => h(RouterView) })

  const sent = () => api.reportBlueprintPresence.mock.calls.map((c) => (c[0] as { body: { open: string; dirty: string[] } }).body)

  beforeEach(() => {
    setActivePinia(createPinia())
    i18n.global.locale.value = 'en'
    vi.useFakeTimers({ now: NOW, toFake: ['Date', 'setTimeout', 'clearTimeout'] })
    for (const fn of Object.values(api)) fn.mockReset()
    for (const fn of Object.values(api)) fn.mockResolvedValue(res({ items: [] }))
    api.reportBlueprintPresence.mockResolvedValue(res({ editors: [{ user: { telegram_id: 2, display_name: 'Bob' }, tab: 'tb1', open: 'main', dirty: [], at: '2026-12-19T10:00:00Z' }] }))
    useAuthStore().me = { telegram_id: 7 } as MeBody
    const ws = useWorkspaceStore()
    ws.groupId = 12
    ws.list = { ...LIST, blueprints: [...(LIST.blueprints ?? []), WELCOME] }
    ws.committed = { main: { name: 'main', folder: null, graph: GRAPH }, k3f9a2: { name: 'Ad check', folder: null, graph: GRAPH }, kwel001: { name: 'Welcome', folder: null, graph: GRAPH } }
    ws.head = { id: 31, changed: ['main'], committed_by: { telegram_id: 111, display_name: 'Alice' }, created_at: '2026-12-19T09:00:00Z' }
    ws.base = 31
    ws.status = 'ready'
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  async function mountApp(path: string) {
    const router = createRouter({ history: createMemoryHistory(), routes: appRouter.options.routes })
    await router.push(path)
    const wrapper = mount(Outlet, {
      global: {
        plugins: [i18n, router],
        stubs: { AdminLayout: Outlet, GroupLayout: Outlet, BlueprintEditorPage: EditorStub, HistoryPanel: HistoryStub },
        provide: { [groupKey as symbol]: { group: ref(group(['group.blueprints.manage'])), setGroup: vi.fn(), reload: vi.fn() } },
      },
    })
    await flushPromises()
    return { wrapper, router }
  }

  async function go(router: Router, path: string) {
    await router.push(path)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(PRESENCE_SOON_MS)
  }

  it('shows the folder tree, the workspace bar, who is editing and the history around a sub blueprint', async () => {
    const { wrapper } = await mountApp('/groups/12/blueprints/k3f9a2')
    expect(wrapper.get('[data-testid="editor"]').attributes('data-key')).toBe('k3f9a2')
    expect(wrapper.get('[data-testid="tree-link-k3f9a2"]').attributes('aria-current')).toBe('page')
    expect(wrapper.find('[data-testid="workspace-bar"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-testid^="presence-editor-"]').map((e) => e.attributes('data-testid'))).toEqual(['presence-editor-2'])
    await wrapper.get('[data-testid="open-history"]').trigger('click')
    expect(wrapper.get('[data-testid="history-panel"]').attributes('data-show')).toBe('true')
  })

  it('keeps one shell while going from the main blueprint to two sub blueprints and back, and reports the one open', async () => {
    const { wrapper, router } = await mountApp('/groups/12/blueprints')
    await wrapper.get('[data-testid="open-history"]').trigger('click')
    const tree = wrapper.get('[data-testid="folder-tree"]').element
    const opened: string[] = []
    for (const [path, key] of [
      ['/groups/12/blueprints/k3f9a2', 'k3f9a2'],
      ['/groups/12/blueprints/kwel001', 'kwel001'],
      ['/groups/12/blueprints', 'main'],
    ]) {
      await go(router, path)
      opened.push(wrapper.get('[data-testid="editor"]').attributes('data-key')!)
      expect(wrapper.get(`[data-testid="tree-link-${key}"]`).attributes('aria-current')).toBe('page')
    }
    expect(opened).toEqual(['k3f9a2', 'kwel001', 'main'])
    expect(sent().map((b) => b.open)).toEqual(['main', 'k3f9a2', 'kwel001', 'main'])
    expect(wrapper.get('[data-testid="folder-tree"]').element).toBe(tree)
    expect(wrapper.get('[data-testid="history-panel"]').attributes('data-show')).toBe('true')
    expect(api.listFailedTraces).toHaveBeenCalledTimes(1)
  })

  it('turns a blueprint ID in the address into its key for the tree, the editor and the report', async () => {
    const { wrapper } = await mountApp('/groups/12/blueprints/9')
    expect(wrapper.get('[data-testid="tree-link-k3f9a2"]').attributes('aria-current')).toBe('page')
    expect(wrapper.get('[data-testid="tree-link-main"]').attributes('aria-current')).toBeUndefined()
    expect(wrapper.get('[data-testid="editor"]').attributes('data-key')).toBe('k3f9a2')
    expect(sent()).toEqual([{ tab: usePresenceStore().tab, open: 'k3f9a2', dirty: [] }])
  })

  it('says two blueprints are uncommitted on a sub blueprint page too', async () => {
    const ws = useWorkspaceStore()
    ws.blueprints = { main: { name: 'main', folder: null, graph: { ...GRAPH, nodes: [] } }, k3f9a2: { name: 'Ad check 2', folder: null, graph: GRAPH } }
    const { wrapper } = await mountApp('/groups/12/blueprints/kwel001')
    expect(wrapper.get('[data-testid="workspace-pending"] strong').text()).toBe('2 blueprints have uncommitted changes')
  })
})
