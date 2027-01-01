import type {
  AccessModeBody,
  InstanceBotGrantBody,
  PreviewAccessModeOutputBody,
  ServiceBotBody,
  ActionLogItem,
  BlueprintSettings,
  GrantSet,
  GroupGrants,
  GroupLookupBudget,
  LookupBudget,
  KvReadNode,
  KvWriteNode,
  ProfileCache,
  RecordExportSettingsBody,
  RetentionSettings,
  BlueprintCommitRef,
  BlueprintEditor,
  BlueprintFolderItem,
  BlueprintHistoryEntry,
  BlueprintItem,
  BlueprintList,
  CommittedBlueprint,
  BlueprintOptions,
  BlueprintPlainInput,
  StartNode,
  BlueprintTraceList,
  BlueprintTraceSummary,
  BotStatus,
  GroupKvBusyFailure,
  GroupKvEntry,
  GroupKvEntryDetail,
  GroupKvLimits,
  GroupKvLimitsRequest,
  GroupKvMember,
  GroupKvSettings,
  GroupKvStatus,
  Step,
  ExecBot,
  ExecutionRecordDetail,
  ExecutionRecordItem,
  Graph,
  GroupBody,
  GroupLlmUpstream,
  GroupLlmUpstreamsBody,
  GroupRetention,
  ListLlmUpstreamsOutputBody,
  ListTemplatesOutputBody,
  LlmUpstreamSettingsBody,
  LoginRequestBody,
  MeBody,
  MyGroupItem,
  PageAdmissionRequestItem,
  PageAllowlistItem,
  PageRootGroupItem,
  PlatformLlmUpstream,
  PlatformLlmUpstreamDetail,
  RecordExportBody,
  RecordExportListBody,
  RootGroupItem,
  RootRef,
  SessionItem,
  Trace,
  UsageBody,
  UsageRow,
  BotLeaderOutputBody,
  BotRegistrantBody,
  BotSettingsBody,
  ListUserBotsOutputBody,
  MyBotDetail,
  MyBotImpactOutputBody,
  MyBotItem,
  MyBotsBody,
} from '../api/gen/types.gen'
import { STATIC } from './static'
import { newMainGraph } from '../blueprint/workspace'

export const GROUP_ID = 12
export const BLUEPRINT_ID = 5
export const RECORD_ID = 1001
export const TRACE_ID = 'task1-5'
export const KV_RECORD_ID = 1002
export const KV_TRACE_ID = 'task7-5'

const NOW = new Date('2026-12-22T10:00:00Z')
const ago = (minutes: number) => new Date(NOW.getTime() - minutes * 60_000).toISOString()
const day = (offset: number) => new Date(NOW.getTime() - offset * 86_400_000).toISOString().slice(0, 10)

const ROOT: RootRef = { telegram_id: 999, display_name: 'Root' }
const ALICE = { telegram_id: 111, display_name: 'Alice' } satisfies RootRef

export const ME: MeBody = { telegram_id: 999, display_name: 'Root', username: 'root', is_root: true, scope: 'full' }
export const ME_REF: RootRef = { telegram_id: ME.telegram_id, display_name: ME.display_name }

export const LOGIN_REQUEST: LoginRequestBody = {
  deep_link: 'https://t.me/',
  digits: 38,
  expires_at: new Date(Date.now() + 5 * 60_000).toISOString(),
}

export const BOT_STATUS: BotStatus = { username: 'madoumaki_bot', can_read_all_group_messages: true }

export const SESSIONS: SessionItem[] = [
  { id: 'cur', browser: 'Chrome · Windows', ip: '203.0.113.7', created_at: ago(600), last_used_at: ago(1), current: true },
  { id: 'old', browser: 'Firefox · Linux', ip: '198.51.100.2', created_at: ago(9000), last_used_at: ago(180), current: false },
  { id: 'phone', browser: 'Safari · iOS', ip: '192.0.2.44', created_at: ago(20000), last_used_at: ago(3000), current: false },
]

export const MY_GROUPS: MyGroupItem[] = [
  { id: GROUP_ID, chat_id: -1001234567890, title: 'Example group', type: 'supergroup', admin_type: 'owner', serving: true, bot_status: 'present', left_at: null },
  { id: 13, chat_id: -1009876543210, title: 'Other group', type: 'supergroup', admin_type: 'admin', serving: true, bot_status: 'present', left_at: null },
  { id: 14, chat_id: -555, title: 'Blocked group', type: 'group', admin_type: 'admin', serving: false, bot_status: 'present', left_at: null },
  { id: 15, chat_id: -1005789628539, title: 'Kicked group', type: 'supergroup', admin_type: 'owner', serving: false, bot_status: 'left', left_at: '2026-12-22T18:13:00Z' },
  { id: 16, chat_id: -1004455667788, title: 'New group', type: 'supergroup', admin_type: 'owner', serving: true, bot_status: 'present', left_at: null },
]

export const ALL_ACTIONS = STATIC.group_actions

export function group(id: number): GroupBody {
  const known = MY_GROUPS.find((g) => g.id === id) ?? MY_GROUPS[0]
  return {
    id,
    chat_id: known.chat_id,
    title: known.title,
    type: known.type,
    bot_status: known.bot_status,
    serving: known.serving,
    added_by: ALICE,
    joined_at: ago(6000),
    left_at: known.left_at,
    admins_synced_at: ago(5),
    admins_stale: false,
    admin_type: known.admin_type,
    allowed_actions: ALL_ACTIONS,
    admins: [
      { telegram_id: 111, display_name: 'Alice', username: 'alice', admin_type: 'owner' },
      { telegram_id: 222, display_name: 'Bob', username: null, admin_type: 'admin' },
    ],
    settings: { delete_service_messages: ['join', 'pin'], mute_channel_as_ban: false },
    record_exports: { available: true, delegation: true },
    not_serving_reason: null,
    service_bot: { kind: 'instance', bot_id: null, username: 'madoumaki_bot', implicit: false, delegation: false },
  }
}

// 主蓝图里三个消息源的节点 ID 就是事件种类，和 workspace.ts 的 newMainGraph 同一份来源
function sources(enrich: Partial<Record<string, Record<string, boolean>>> = {}, pos: Record<string, [number, number]> = {}): GraphNode[] {
  return (newMainGraph(STATIC.blueprint_options).nodes ?? []).map((n) => {
    const id = n.id ?? ''
    const base = (n.config as { enrich?: Record<string, boolean> } | undefined)?.enrich ?? {}
    return { ...n, pos: pos[id] ?? n.pos, config: { enrich: { ...base, ...enrich[id] } } } as GraphNode
  })
}

type GraphNode = NonNullable<Graph['nodes']>[number]

const ref = (path: string) => ({ ref: path })

const KV_NODES = [
  { id: 'n2', kind: 'kv_read', name: '读警告次数', ref: 'kvdb1', pos: [780, 160], config: { op: 'get', key: 'warn:{{ evt.sender.id }}', max_wait: 10 } },
  { id: 'n3', kind: 'kv_write', name: '警告加一', ref: 'kvdb2', pos: [1040, 160], config: { op: 'incr', key: 'warn:{{ evt.sender.id }}', amount: '1', max_wait: 10 } },
  { id: 'n4', kind: 'kv_write', name: '记下见过', ref: 'kvdb3', pos: [1300, 160], config: { op: 'set_add', key: 'seen', member: '{{ evt.sender.id }}', max_wait: 10 } },
  {
    id: 'n5',
    kind: 'kv_write',
    name: '留言',
    ref: 'kvdb4',
    pos: [1560, 160],
    config: { op: 'set', key: 'note:{{ evt.sender.id }}', value: '{{ evt.message.text }}', if: 'always', expiry: 'seconds', expires_in: '600', max_wait: 30 },
  },
  { id: 'n6', kind: 'kv_write', name: '今日计数', ref: 'kvdb5', pos: [1820, 160], config: { op: 'incr', key: 'daily:{{ evt.sender.id }}', amount: '1', max_wait: 30 } },
] satisfies (KvReadNode | KvWriteNode)[]

// 示例群提交过的子蓝图：广告检测被主蓝图调用；入群欢迎没人调用；旧的举报处理缺了必填的数据输入，检查时报 required
export const AD_SUB_KEY = 'kad0001'
export const AD_BLUEPRINT_ID = 6
export const UNCALLED_SUB_KEY = 'kwel001'
export const BROKEN_SUB_KEY = 'kbrk001'
export const CALL_NODE_ID = 'cl1'
export const QUICK_NODE_ID = 'q1'
export const SWITCH_NODE_ID = 'sw1'

export function quickDefaults(event: string): Record<string, boolean> {
  const items = STATIC.blueprint_options.events?.find((e) => e.event === event)?.quick_items ?? []
  return Object.fromEntries(items.filter((i) => i.default).map((i) => [i.key, true]))
}
export const SUB_FOLDER = { key: 'f1', name: '反垃圾' }
export const WELCOME_FOLDER = { key: 'f2', name: '欢迎' }
// 后端的 MaxFolders，是全局常量，listBlueprints 的 folder_limit 照它给；生成物里没有，只能抄
export const FOLDER_LIMIT = 20

function start(event: string, inputs: BlueprintPlainInput[]): GraphNode {
  const fields = STATIC.blueprint_options.events?.find((e) => e.event === event)?.config_fields ?? []
  const node: StartNode = { id: 'start', kind: 'start', ref: '', pos: [0, 0], config: { event: event as 'message', inputs, enrich: Object.fromEntries(fields.map((f) => [f, false])) } }
  return node
}

const AD_INPUTS: BlueprintPlainInput[] = [
  { id: 'i_msg', name: '消息', type: 'message', required: true, help: '要检测的消息' },
  { id: 'i_who', name: '发送者', type: 'participant', required: true, help: '' },
  { id: 'i_thr', name: '阈值', type: 'number', required: false, default: 0.8, help: '广告概率到这个值就停下' },
  { id: 'i_note', name: '备注', type: 'text', required: false, help: '' },
]

export const AD_SUB_GRAPH: Graph = {
  schema: STATIC.blueprint_options.schema_version,
  nodes: [
    start('message', AD_INPUTS),
    {
      id: 'k1',
      kind: 'decision',
      name: '像广告吗',
      ref: 'd1',
      pos: [260, 0],
      inputs: { material: ref('input.消息') },
      config: { llm_upstream: { kind: 'platform', id: 3 }, model: { preset_id: 11 }, blocks: ['message'], questions: [{ name: 'ad', type: 'yes_no', instructions: '这条消息是不是广告？', options: [] }] },
    },
    { id: 'c1', kind: 'condition', name: '够格了吗', ref: 'c1', pos: [520, 0], config: { expr: 'd1.ad.prob >= input.阈值' } },
    { id: 'r1', kind: 'record_sink', name: '记录被回复的那条', ref: 'r1', pos: [780, -60], inputs: { subject: ref('evt.reply_message') }, config: { image_storage: 'metadata' } },
    { id: 'a1', kind: 'delete_message', name: '删掉', ref: 'a1', pos: [1040, -60], inputs: { message: ref('input.消息') }, config: {} },
    { id: 's1', kind: 'stop', name: '到此为止', ref: 's1', pos: [1300, -60], config: {} },
  ],
  edges: [
    { from: 'start', port: 'out', to: 'k1' },
    { from: 'k1', port: 'out', to: 'c1' },
    { from: 'c1', port: 'yes', to: 'r1' },
    { from: 'r1', port: 'out', to: 'a1' },
    { from: 'a1', port: 'out', to: 's1' },
  ],
}

export const UNCALLED_SUB_GRAPH: Graph = {
  schema: STATIC.blueprint_options.schema_version,
  nodes: [
    start('member_join', [{ id: 'i_who', name: '新人', type: 'participant', required: true, help: '' }]),
    { id: 'w1', kind: 'send_message', name: '欢迎', ref: 'w1', pos: [260, 0], inputs: { '@mention': ref('input.新人') }, config: { text: '欢迎！', mentions: [], mention_admins: false, delete_after: 60 } },
  ],
  edges: [{ from: 'start', port: 'out', to: 'w1' }],
}

export const BROKEN_SUB_GRAPH: Graph = {
  schema: STATIC.blueprint_options.schema_version,
  nodes: [start('message', []), { id: 'a1', kind: 'delete_message', name: '删掉被举报的', ref: 'a1', pos: [260, 0], config: {} }],
  edges: [{ from: 'start', port: 'out', to: 'a1' }],
}

// 示例群提交过的主蓝图：消息事件判广告、删封，不是广告的记警告次数；入群事件发欢迎；入群申请先看一眼再批准
export const MAIN_GRAPH: Graph = {
  schema: STATIC.blueprint_options.schema_version,
  nodes: [
    ...sources({ join_request: { references: true, personal_channel: true } }, { message: [0, 0], member_join: [0, 420], join_request: [0, 640] }),
    {
      id: 'k1',
      kind: 'decision',
      name: '广告判断',
      ref: 'd1',
      pos: [260, 0],
      inputs: { material: ref('evt.message') },
      config: {
        llm_upstream: { kind: 'platform', id: 3 },
        model: { preset_id: 11 },
        blocks: ['message'],
        questions: [{ name: 'ad', type: 'yes_no', instructions: '这条消息是不是广告？', options: [] }],
      },
    },
    { id: 'c0', kind: 'condition', name: '是广告吗', ref: 'c0', pos: [520, 0], config: { expr: 'd1.ad.prob >= 0.8' } },
    { id: 'a3', kind: 'delete_message', name: '删除消息', ref: 'a3', pos: [780, -60], inputs: { message: ref('evt.message') }, config: {} },
    { id: 'a6', kind: 'ban', name: '封禁', ref: 'a6', pos: [1040, -60], inputs: { participant: ref('evt.sender') }, config: {} },
    { id: 'r1', kind: 'record_sink', name: '记录', ref: 'r1', pos: [1300, -60], inputs: { subject: ref('evt') }, config: { image_storage: 'metadata' } },
    ...KV_NODES,
    { id: 'r2', kind: 'record_sink', name: '记录警告', ref: 'r2', pos: [2080, 160], inputs: { subject: ref('evt') }, config: { image_storage: 'metadata' } },
    {
      id: 'w1',
      kind: 'send_message',
      name: '欢迎',
      ref: 'w1',
      pos: [260, 420],
      inputs: { '@mention': ref('evt.member') },
      config: { text: '欢迎新朋友！', mentions: [], mention_admins: false, delete_after: 60 },
    },
    {
      id: 'd2',
      kind: 'decision',
      name: '看看申请人',
      ref: 'd2',
      pos: [260, 640],
      inputs: { material: ref('evt.join_request') },
      config: {
        llm_upstream: { kind: 'platform', id: 4 },
        model: { preset_id: 12 },
        blocks: ['member', 'join_request'],
        questions: [
          { name: 'human', type: 'yes_no', instructions: '申请看着像真人吗？', options: [] },
          {
            name: 'reason',
            type: 'choice',
            instructions: '申请人大概为什么想进群？',
            options: [
              { name: 'topic', description: '对群里聊的话题感兴趣' },
              { name: 'friend', description: '朋友介绍来的' },
              { name: 'unclear', description: '看不出来' },
            ],
          },
        ],
      },
    },
    { id: 'c1', kind: 'condition', name: '要请管理员看吗', ref: 'c1', pos: [520, 640], config: { expr: 'd2.human.prob < 0.8' } },
    {
      id: 'a1',
      kind: 'dm_admins',
      name: '请管理员看看',
      ref: 'a1',
      pos: [780, 560],
      inputs: { '@about': ref('evt.join_request') },
      config: { to: 'admins', selected: [], text: '有一条入群申请拿不准，请看一下' },
    },
    { id: 'a2', kind: 'approve_join_request', name: '批准入群', ref: 'a2', pos: [780, 740], inputs: { join_request: ref('evt.join_request') }, config: {} },
    { id: 'r3', kind: 'record_sink', name: '记录申请', ref: 'r3', pos: [1040, 740], inputs: { subject: ref('evt') }, config: { image_storage: 'metadata' } },
    { id: 'l1', kind: 'add_labels', name: '添加标签', ref: 'l1', pos: [1300, 420], config: { labels: ['新人'] } },
    {
      id: CALL_NODE_ID,
      kind: 'call_blueprint',
      name: '先过一遍广告检测',
      ref: 'call1',
      pos: [260, -260],
      inputs: { i_msg: ref('evt.message'), i_who: ref('evt.sender'), i_thr: { const: 0.9 } },
      config: { blueprint: AD_SUB_KEY },
    },
    { id: QUICK_NODE_ID, kind: 'quick_condition', name: '常规排除', ref: 'q1', pos: [130, -560], config: quickDefaults('message') },
    {
      id: SWITCH_NODE_ID,
      kind: 'switch',
      name: '看是不是命令',
      ref: 'sw1',
      pos: [390, -560],
      config: {
        branches: [
          { id: 'b_help', name: '/help', expr: 'evt.message.text == "/help"' },
          { id: 'b_report', name: '/report', expr: 'evt.message.text == "/report" && evt.reply_message != nil' },
          { id: 'b_reply', name: '', expr: 'evt.reply_sender != nil && evt.reply_sender.is_bot' },
        ],
      },
    },
    { id: 'h1', kind: 'send_message', name: '回帮助', ref: 'h1', pos: [650, -700], inputs: { '@reply': ref('evt.message') }, config: { text: '可用命令：/help、/report', mentions: [], mention_admins: false, delete_after: 60 } },
    { id: 'rp1', kind: 'dm_admins', name: '转给管理员', ref: 'rp1', pos: [650, -560], inputs: { '@about': ref('evt.reply_message') }, config: { to: 'admins', selected: [], text: '有人举报了一条消息' } },
    { id: 'r4', kind: 'record_sink', name: '记录检测失败', ref: 'r4', pos: [520, -260], inputs: { subject: ref('evt') }, config: { image_storage: 'metadata' } },
  ],
  edges: [
    { from: 'message', port: 'out', to: QUICK_NODE_ID },
    { from: QUICK_NODE_ID, port: 'yes', to: SWITCH_NODE_ID },
    { from: SWITCH_NODE_ID, port: 'b_help', to: 'h1' },
    { from: SWITCH_NODE_ID, port: 'b_report', to: 'rp1' },
    { from: SWITCH_NODE_ID, port: 'else', to: CALL_NODE_ID },
    { from: CALL_NODE_ID, port: 'out', to: 'k1' },
    { from: CALL_NODE_ID, port: 'failed', to: 'r4' },
    { from: 'k1', port: 'out', to: 'c0' },
    { from: 'c0', port: 'yes', to: 'a3' },
    { from: 'a3', port: 'out', to: 'a6' },
    { from: 'a6', port: 'out', to: 'r1' },
    { from: 'c0', port: 'no', to: 'n2' },
    { from: 'n2', port: 'out', to: 'n3' },
    { from: 'n3', port: 'out', to: 'n4' },
    { from: 'n4', port: 'out', to: 'n5' },
    { from: 'n5', port: 'out', to: 'n6' },
    { from: 'n6', port: 'out', to: 'r2' },
    { from: 'member_join', port: 'out', to: 'w1' },
    { from: 'join_request', port: 'out', to: 'd2' },
    { from: 'd2', port: 'out', to: 'c1' },
    { from: 'c1', port: 'yes', to: 'a1' },
    { from: 'c1', port: 'no', to: 'a2' },
    { from: 'a2', port: 'out', to: 'r3' },
  ],
}

export const BLUEPRINT_OPTIONS: BlueprintOptions = {
  ...STATIC.blueprint_options,
  llm_upstreams: {
    platform: [
      { id: 3, name: 'DeepSeek', protocol: 'openai-compatible', allow_images: true, usable: true, reason: null, presets: [{ id: 11, display_name: 'DeepSeek low' }] },
      { id: 4, name: 'Jev', protocol: 'jev', allow_images: false, usable: true, reason: null, presets: [{ id: 12, display_name: 'Jev 1' }] },
    ],
    group: [],
  },
  grants: { references: true, public_pages: false, images: true, personal_channel: true, image_storage: true },
}

// 没提交过的群：蓝图页打开就是只有三个消息源的空主蓝图
export const EMPTY_GROUP_ID = 16
export const MAIN_KEY_NAME = '主蓝图'
export const HEAD_COMMIT_ID = 41

export interface MockCommit {
  ref: BlueprintCommitRef
  blueprints: CommittedBlueprint[]
  folders: BlueprintFolderItem[]
  parent?: number | null
  kind?: BlueprintHistoryEntry['kind']
  message?: string
  restored_from?: number | null
  mine?: BlueprintHistoryEntry
}

export function firstCommit(): MockCommit {
  return {
    ref: { id: HEAD_COMMIT_ID, changed: ['main'], committed_by: ALICE, created_at: ago(60) },
    blueprints: [
      { id: BLUEPRINT_ID, key: 'main', is_main: true, name: MAIN_KEY_NAME, folder: null, version: 3, graph: MAIN_GRAPH },
      { id: AD_BLUEPRINT_ID, key: AD_SUB_KEY, is_main: false, name: '广告检测', folder: SUB_FOLDER.key, version: 1, graph: AD_SUB_GRAPH },
      { id: 7, key: UNCALLED_SUB_KEY, is_main: false, name: '入群欢迎词', folder: WELCOME_FOLDER.key, version: 1, graph: UNCALLED_SUB_GRAPH },
      { id: 8, key: BROKEN_SUB_KEY, is_main: false, name: '旧的举报处理', folder: null, version: 1, graph: BROKEN_SUB_GRAPH },
    ],
    folders: [SUB_FOLDER, WELCOME_FOLDER],
  }
}

// 演示「主蓝图停用」的群；主演示群保持启用
export const MAIN_DISABLED_GROUP_ID = 13

export const SUB_LIMIT = 5

// 群 12 的正在编辑名单：Bob 开着广告检测、它和主蓝图都没提交；我的另一个标签页只开着主蓝图；Alice 在建一张本地没有的子蓝图
export const PRESENCE_NEW_SUB_KEY = 'knew042'
export const PRESENCE_SELF_TAB = 'demo-self-tab'

export function presenceEditors(now: number): BlueprintEditor[] {
  const at = (s: number) => new Date(now - s * 1000).toISOString()
  return [
    { user: { telegram_id: 222, display_name: 'Bob' }, tab: 'demo-bob-tab', open: AD_SUB_KEY, dirty: [AD_SUB_KEY, 'main'], at: at(4) },
    { user: ME_REF, tab: PRESENCE_SELF_TAB, open: 'main', dirty: [], at: at(9) },
    { user: ALICE, tab: 'demo-alice-tab', open: PRESENCE_NEW_SUB_KEY, dirty: [PRESENCE_NEW_SUB_KEY], at: at(15) },
  ]
}

// 演示 Valkey 不可用：名单空、head 照给
export const PRESENCE_UNAVAILABLE_GROUP_ID = 13

// 导入预览里演示「没有查看群KV库的权限」：撞键列表恒空
export const KV_HIDDEN_GROUP_ID = 13

// 开关直通时演示 503
export const BYPASS_UNAVAILABLE_GROUP_ID = 14

export function signature(graph: Graph): BlueprintItem['signature'] {
  const s = (graph.nodes ?? []).find((n) => n.kind === 'start')
  if (!s) return { event: '', inputs: [] }
  const cfg = s.config as { event: string; inputs?: BlueprintPlainInput[] }
  return { event: cfg.event, inputs: cfg.inputs ?? [] }
}

// 广告检测开着调试模式，演示树上的「调试中」；页面拿 Date.now() 比，所以要跟着真实时间走
const debugUntil = () => new Date(Date.now() + 45 * 60_000).toISOString()

export const MAIN_DESCRIPTION = '本群唯一的主蓝图'

export function blueprintList(head: MockCommit | null, mainDisabled = false, bypasses: string[] = []): BlueprintList {
  const items: BlueprintItem[] = head
    ? head.blueprints.map((b) => ({
        id: b.id,
        key: b.key,
        is_main: b.is_main,
        name: b.name,
        folder: b.folder,
        version: b.version,
        description: b.is_main ? MAIN_DESCRIPTION : '',
        debug_until: b.key === AD_SUB_KEY ? debugUntil() : null,
        signature: signature(b.graph),
      }))
    : [{ id: 0, key: 'main', is_main: true, name: MAIN_KEY_NAME, folder: null, version: 0, description: '', debug_until: null, signature: { event: '', inputs: [] } }]
  return {
    ...(head ? { head: head.ref } : {}),
    blueprints: items,
    blueprint_count: items.filter((b) => !b.is_main).length,
    blueprint_limit: SUB_LIMIT,
    blueprint_limit_custom: false,
    folders: head?.folders ?? [],
    folder_limit: FOLDER_LIMIT,
    bypasses: [...bypasses].sort(),
    main_disabled: mainDisabled,
  }
}

export const INSTANCE_EXEC_BOT: ExecBot = { id: 1000000001, username: 'madoumaki_bot', is_instance: true }
export const USER_EXEC_BOT: ExecBot = { id: 7001, username: 'alice_guard_bot', is_instance: false, owner: { telegram_id: 111, display_name: 'Alice' } }

export function recordItem(id: number, i: number): ExecutionRecordItem {
  return {
    id,
    created_at: ago(i * 37),
    commit_id: HEAD_COMMIT_ID,
    bot: i % 4 === 3 ? INSTANCE_EXEC_BOT : USER_EXEC_BOT,
    event: 'message',
    trigger: 'auto',
    edited: i % 5 === 0,
    labels: i % 2 === 0 ? ['疑似广告'] : ['疑似广告', '链接'],
    summary: {
      excerpt: ['看看 这个', '加我领福利', '今天天气不错', '低价出售账号'][i % 4],
      subject: { name: ['Alice', 'Bob', 'Carol'][i % 3], username: i % 3 === 2 ? null : `user${i}` },
      answers: [{ node: '广告判断', question: 'ad', answer: i % 3 === 0 ? 'no' : 'yes', probability: 0.6 + (i % 4) / 10 }],
      link: `https://t.me/c/1234567890/${40 + i}`,
    },
  }
}

const KV_RECORD_ITEM: ExecutionRecordItem = {
  ...recordItem(KV_RECORD_ID, 0),
  created_at: ago(2),
  labels: [],
  summary: { excerpt: '加我领福利', subject: { name: 'Alice', username: 'alice' }, answers: [], link: 'https://t.me/c/1234567890/52' },
}

export const MAIN_FRAME_BLUEPRINT = { id: BLUEPRINT_ID, key: 'main', name: MAIN_KEY_NAME, version: 3 }

export function trace(steps: Step[], over: Partial<Trace> = {}): Trace {
  return {
    v: 4,
    task: 'task1',
    group_id: GROUP_ID,
    commit: HEAD_COMMIT_ID,
    workspace: false,
    dry_run: false,
    event: 'message',
    trigger: 'auto',
    outcome: 'ok',
    recorded: [{ blueprint: 'main', node: 'r1' }],
    labels: ['疑似广告', '链接'],
    edited: false,
    edit_date: null,
    started_at: ago(5),
    duration_ms: 1240,
    profiles: [],
    main: { blueprint: MAIN_FRAME_BLUEPRINT, steps },
    snapshot: {} as Trace['snapshot'],
    ...over,
  }
}

function kvStep(i: number, kv: NonNullable<Step['kv']>, over: Partial<Step> = {}): Step {
  const node = KV_NODES[i]
  return { node_id: node.id, kind: node.kind, name: node.name, started_at: ago(2), duration_ms: 6 + kv.waited_ms, status: 'ok', port: 'out', kv, ...over }
}

export const SOURCE_STEP: Step = { node_id: 'message', kind: 'event_source', name: '消息事件', started_at: ago(2), duration_ms: 0, status: 'ok', port: 'out' }

const BUSY = { category: 'group_kv', reason: 'group_kv_busy' } as const

const BRANCHES = ['b_help', 'b_report', 'b_reply']
const textRead = (text: string) => ({ path: 'evt.message.text', nil: false, value: text })

export function quickStep(over: Partial<Step>): Step {
  return { node_id: QUICK_NODE_ID, kind: 'quick_condition', name: '常规排除', started_at: ago(2), duration_ms: 0, status: 'ok', port: 'yes', result: 'yes', unmet: [], ...over }
}

function switchStep(over: Partial<Step>): Step {
  return { node_id: SWITCH_NODE_ID, kind: 'switch', name: '看是不是命令', started_at: ago(2), duration_ms: 0, status: 'ok', port: 'else', ...over }
}

export const SWITCH_ELSE = switchStep({
  branch: 'else',
  evals: [
    { branch: 'b_help', value: false, reads: [textRead('加我领福利 速来')] },
    { branch: 'b_report', value: false, reads: [textRead('加我领福利 速来')] },
    { branch: 'b_reply', value: false, reads: [{ path: 'evt.reply_sender', nil: true }] },
  ],
})

// 群 12 默认开着 cl1 的直通：没有帧、没有输入，直接走 out
export const CALL_BYPASSED: Step = { node_id: CALL_NODE_ID, kind: 'call_blueprint', name: '先过一遍广告检测', started_at: ago(2), duration_ms: 0, status: 'ok', port: 'out', call: { end: 'bypassed' } }

const KV_STEPS: Step[] = [
  SOURCE_STEP,
  quickStep({}),
  SWITCH_ELSE,
  CALL_BYPASSED,
  kvStep(0, { op: 'get', args: { key: 'warn:111' }, write: false, waited_ms: 0, result: { exists: true, value: '2', number: 2, full: false } }),
  kvStep(1, { op: 'incr', args: { key: 'warn:111', amount: '1' }, write: true, waited_ms: 0, result: { value: 3, full: false } }),
  kvStep(2, { op: 'set_add', args: { key: 'seen', member: '111' }, write: true, waited_ms: 0, result: { value: 0, full: true } }),
  kvStep(3, { op: 'set', args: { key: 'note:111', value: '加我领福利 速来', expires_in: '600' }, write: true, waited_ms: 1200, result: { ok: true, full: false } }),
  kvStep(4, { op: 'incr', args: { key: 'daily:111', amount: '1' }, write: true, waited_ms: 30000 }, { status: 'failed', port: null, error: BUSY }),
]

function kvTrace(over: Partial<Trace>): Trace {
  return trace(KV_STEPS, { task: 'task7', outcome: 'failed', recorded: [], labels: [], started_at: ago(2), duration_ms: 31_260, ...over })
}

export const KV_TRACE = kvTrace({})

const KV_RECORD_STEP: Step = {
  node_id: 'r2',
  kind: 'record_sink',
  name: '记录警告',
  started_at: ago(2),
  duration_ms: 4,
  status: 'ok',
  port: 'out',
  inputs: { subject: { ref: 'evt', got: { snapshot: 'message' } } },
  record: { downgraded: false, image_storage: 'metadata', labels: [] },
}

export const KV_RECORD: ExecutionRecordDetail = {
  ...KV_RECORD_ITEM,
  trace: kvTrace({
    outcome: 'ok',
    recorded: [{ blueprint: 'main', node: 'r2' }],
    duration_ms: 1260,
    main: {
      blueprint: MAIN_FRAME_BLUEPRINT,
      steps: [
        ...KV_STEPS.slice(0, 6),
        kvStep(2, { op: 'set_add', args: { key: 'seen', member: '111' }, write: true, waited_ms: 0, result: { value: 0, full: false } }),
        KV_STEPS[7],
        kvStep(4, { op: 'incr', args: { key: 'daily:111', amount: '1' }, write: true, waited_ms: 0, result: { value: 17, full: false } }),
        KV_RECORD_STEP,
      ],
    },
  }),
}

export const KV_TRACES: BlueprintTraceList = {
  items: [
    { id: KV_TRACE_ID, task: 'task7', event: 'message', edited: false, started_at: ago(2), outcome: 'failed', kept_for: 'failed', failed_blueprint: 'main', failed_node: 'n6', recorded: false, error: BUSY, queued_ms: 40 },
  ],
  total: 1,
}

// 主蓝图试跑照直通的实际状态走：开着是 CALL_BYPASSED，关着由 handlers 换成进子蓝图的那一步
export const kvDryRun = (call: Step): Trace => kvTrace({
  task: 'dry1',
  trigger: 'dry_run',
  dry_run: true,
  workspace: true,
  outcome: 'ok',
  recorded: [{ blueprint: 'main', node: 'r2' }],
  duration_ms: 48,
  main: {
    blueprint: { ...MAIN_FRAME_BLUEPRINT, version: 0 },
    steps: [
      SOURCE_STEP,
      quickStep({}),
      SWITCH_ELSE,
      call,
      kvStep(0, { op: 'get', args: { key: 'warn:111' }, write: false, waited_ms: 0, result: { exists: false, value: null, number: null, full: false } }),
      kvStep(1, { op: 'incr', args: { key: 'warn:111', amount: '1' }, write: true, dry_run: true, waited_ms: 0, result: { value: 1, full: false } }),
      kvStep(2, { op: 'set_add', args: { key: 'seen', member: '111' }, write: true, dry_run: true, waited_ms: 0, result: { value: 1, full: false } }),
      kvStep(3, { op: 'set', args: { key: 'note:111', value: '加我领福利 速来', expires_in: '600' }, write: true, dry_run: true, waited_ms: 0, result: { ok: true, full: false } }),
      kvStep(4, { op: 'incr', args: { key: 'daily:111', amount: '1' }, write: true, dry_run: true, waited_ms: 0, result: { value: 1, full: false } }),
      { ...KV_RECORD_STEP, duration_ms: 1, record: { downgraded: false, image_storage: 'metadata', labels: [], would_record: true } },
    ],
  },
})

export const KV_DRY_RUN = kvDryRun(CALL_BYPASSED)

// 宏节点的几种走法，放在示例群主蓝图的执行日志里
export const MACRO_TRACE_IDS = { adminSkipped: 'task11-5', quickFailed: 'task12-5', report: 'task13-5', switchFailed: 'task14-5' } as const

function macroTrace(task: string, steps: Step[], outcome: Trace['outcome']): Trace {
  return trace([SOURCE_STEP, ...steps], { task, outcome, recorded: [], labels: [], duration_ms: 12 })
}

export const MACRO_TRACES: Record<string, Trace> = {
  [MACRO_TRACE_IDS.adminSkipped]: macroTrace('task11', [quickStep({ port: 'no', result: 'no', unmet: ['not_admin'] })], 'ok'),
  [MACRO_TRACE_IDS.quickFailed]: macroTrace('task12', [quickStep({ status: 'failed', port: null, result: undefined, unmet: undefined, error: { category: 'internal', reason: 'internal' } })], 'failed'),
  [MACRO_TRACE_IDS.report]: macroTrace(
    'task13',
    [
      quickStep({}),
      switchStep({
        port: 'b_report',
        branch: 'b_report',
        evals: [
          { branch: 'b_help', value: false, reads: [textRead('/report')] },
          { branch: 'b_report', value: true, reads: [textRead('/report'), { path: 'evt.reply_message', nil: false }] },
        ],
      }),
    ],
    'ok',
  ),
  [MACRO_TRACE_IDS.switchFailed]: macroTrace(
    'task14',
    [
      quickStep({}),
      switchStep({
        status: 'failed',
        port: null,
        error: { category: 'expression', reason: 'expr_other' },
        evals: [{ branch: BRANCHES[0], value: null, reads: [{ path: 'evt.message.text', nil: true }], error: { code: 'expr_other', detail: 'evt.message.text is nil', from: 0, to: 16, param: 'evt.message.text' } }],
      }),
    ],
    'failed',
  ),
}

export const MACRO_TRACE_LIST: BlueprintTraceList = {
  items: Object.entries(MACRO_TRACES).map(([id, t]): BlueprintTraceSummary => {
    const failed = t.main.steps?.find((st) => st.status === 'failed')
    return {
      id,
      task: t.task,
      event: 'message',
      edited: false,
      started_at: t.started_at,
      outcome: t.outcome as BlueprintTraceSummary['outcome'],
      kept_for: failed ? 'failed' : 'debug',
      failed_blueprint: failed ? 'main' : null,
      failed_node: failed?.node_id ?? null,
      recorded: false,
      error: failed?.error,
      queued_ms: 30,
    }
  }),
  total: Object.keys(MACRO_TRACES).length,
}

export const JOIN_RECORD_ID = 1003
export const JOIN_TRACE_ID = 'task9-5'

const APPLICANT = { id: 10001, name: '示例用户', username: 'example_user', is_bot: false, is_premium: false }
const APPLICANT_BIO = '周末画画，作品都放在 @example_channel'
const EXAMPLE_CHANNEL = { title: '示例画室', username: 'example_channel', subscribers: 100, description: '这是一个虚构的示例频道' }
const EXAMPLE_POST = { date: '2026-12-20T07:00:00Z', text: '这周画完了两张风景速写。' }
const JOIN_DM_TEXT = '有一条入群申请拿不准，请看一下'

const JOIN_RECORD_ITEM: ExecutionRecordItem = {
  id: JOIN_RECORD_ID,
  created_at: ago(1),
  commit_id: HEAD_COMMIT_ID,
  bot: INSTANCE_EXEC_BOT,
  event: 'join_request',
  trigger: 'auto',
  edited: false,
  labels: [],
  summary: {
    excerpt: APPLICANT_BIO,
    subject: { name: APPLICANT.name, username: APPLICANT.username },
    answers: [{ node: '看看申请人', question: 'human', answer: 'yes', probability: 0.62 }],
    link: null,
  },
}

const JOIN_STEPS: Step[] = [
  { node_id: 'join_request', kind: 'event_source', name: '入群申请', started_at: ago(1), duration_ms: 0, status: 'ok', port: 'out' },
  {
    node_id: 'd2',
    kind: 'decision',
    name: '看看申请人',
    started_at: ago(1),
    duration_ms: 1480,
    status: 'ok',
    port: 'out',
    decision: {
      llm_upstream: { kind: 'platform', id: 4, name: 'Jev' },
      model: 'jev-1',
      key_type: 'platform',
      requests: 1,
      input_tokens: 412,
      output_tokens: 38,
      images: { reason: '', sent: [] },
      missing: null,
      material: {
        member: {
          name: APPLICANT.name,
          username: APPLICANT.username,
          is_bot: false,
          is_premium: false,
          bio: APPLICANT_BIO,
          links: [{ text: '@example_channel', profile: { kind: 'channel', name: EXAMPLE_CHANNEL.title, description: EXAMPLE_CHANNEL.description, audience: '100 subscribers' } }],
          personal_channel: { ...EXAMPLE_CHANNEL, latest_post: EXAMPLE_POST },
        },
        join_request: { invite_link_name: '公开邀请' },
      },
      answers: {
        human: { yes: true, probability: 0.62 },
        reason: { choice: 'topic', confidence: 0.58, probabilities: { topic: 0.58, friend: 0.12, unclear: 0.3 } },
      },
      response: {
        answers: {
          q0: { type: 'noul', noul: 0.62 },
          q1: { type: 'choice', choice: 'topic', confidence: 0.58, probabilities: { topic: 0.58, friend: 0.12, unclear: 0.3 } },
        },
      },
      response_truncated: false,
    },
  },
  {
    node_id: 'c1',
    kind: 'condition',
    name: '要请管理员看吗',
    started_at: ago(1),
    duration_ms: 0,
    status: 'ok',
    port: 'yes',
    condition: { expr: 'd2.human.prob < 0.8', result: true, reads: [{ path: 'd2.human.prob', nil: false, value: 0.62 }] },
  },
  {
    node_id: 'a1',
    kind: 'dm_admins',
    name: '请管理员看看',
    started_at: ago(1),
    duration_ms: 226,
    status: 'ok',
    port: 'out',
    action: {
      action: 'dm_admins',
      result: 'ok',
      reason: '',
      raw: '',
      effective: '',
      target: null as never,
      message_id: null,
      seconds: null,
      text: JOIN_DM_TEXT,
      truncated: false,
      reads: [],
      error: null as never,
      mentions: [],
      reply_to: null,
      delete_after: null,
      recipients: [
        { id: 111, name: 'Alice', result: 'ok', reason: '', merged: 0 },
        { id: 222, name: 'Bob', result: 'ok', reason: '', merged: 0 },
      ],
    },
  },
]

export const JOIN_TRACE: Trace = trace(JOIN_STEPS, {
  task: 'task9',
  event: 'join_request',
  bot: { id: INSTANCE_EXEC_BOT.id },
  recorded: [],
  labels: [],
  started_at: ago(1),
  duration_ms: 1712,
  queued_ms: 35,
  profiles: [
    { kind: 'sender', target: String(APPLICANT.id), source: 'cache', fetched_at: ago(40), status: 'ok' },
    { kind: 'reference', target: 'example_channel', source: 'fetched', fetched_at: ago(1), status: 'ok' },
    { kind: 'personal_channel', target: '-10002', source: 'fetched', fetched_at: ago(1), status: 'ok' },
  ],
  snapshot: {
    v: 1,
    event: 'join_request',
    chat: { id: -1001234567890, title: 'Example group', type: 'supergroup' },
    join_request: {
      applicant: APPLICANT,
      bio: APPLICANT_BIO,
      date: Math.floor(new Date(ago(1)).getTime() / 1000),
      invite_link: { creator: { id: 111, name: 'Alice', username: 'alice', is_bot: false, is_premium: false }, name: '公开邀请' },
    },
  },
})

export const JOIN_RECORD: ExecutionRecordDetail = { ...JOIN_RECORD_ITEM, trace: JOIN_TRACE }

export const JOIN_DRY_RUN: Trace = {
  ...JOIN_TRACE,
  task: 'dry1',
  trigger: 'dry_run',
  dry_run: true,
  workspace: true,
  queued_ms: 0,
  main: {
    blueprint: { ...MAIN_FRAME_BLUEPRINT, version: 0 },
    steps: JOIN_STEPS.map((st): Step => {
      if (st.action) return { ...st, duration_ms: 0, action: { ...st.action, result: 'dry_run', recipients: st.action.recipients?.map((r) => ({ ...r, result: 'dry_run' as const })) ?? null } }
      return st
    }),
  },
}

const inMinutes = (minutes: number) => new Date(Date.now() + minutes * 60_000).toISOString()

// 群KV库已满、最近因繁忙失败这些提示放在 Other group，Example group 保持平常的样子
export const KV_BUSY_GROUP_ID = 13

export function kvStatus(groupId: number): GroupKvStatus {
  const s: Record<number, GroupKvStatus> = {
    [GROUP_ID]: { used: KV_ENTRIES.reduce((n, e) => n + e.items, 0), limit: 2000, full: false, disabled: false },
    [KV_BUSY_GROUP_ID]: { used: 2000, limit: 2000, full: true, disabled: false },
    14: { used: 412, limit: 2000, full: false, disabled: true },
    15: { used: 0, limit: -1, full: false, disabled: false },
  }
  return s[groupId] ?? { used: 0, limit: 2000, full: false, disabled: false }
}

export function kvBusyFailures(groupId: number): GroupKvBusyFailure[] {
  if (groupId !== KV_BUSY_GROUP_ID) return []
  return [
    { blueprint_id: BLUEPRINT_ID, blueprint_name: MAIN_KEY_NAME, node_id: 'n6', node_name: '今日计数', at: inMinutes(-2) },
    { blueprint_id: BLUEPRINT_ID, blueprint_name: MAIN_KEY_NAME, node_id: 'n5', node_name: '留言', at: inMinutes(-95) },
  ]
}


const KV_MEMBERS: Record<string, GroupKvMember[]> = {
  'list:trusted': ['42', '111', '222', '9001'].map((member) => ({ member, value: null })),
  seen: Array.from({ length: 45 }, (_, i) => ({ member: String(100 + i * 7), value: null })),
  'profile:111': [
    { member: 'first_seen', value: '2026-11-02' },
    { member: 'nick', value: 'Alice' },
    { member: 'note', value: '老成员，别误伤' },
  ],
}

const KV_STRINGS: Record<string, string> = {
  'ad:hits': '42',
  'cd:111': '1',
  'daily:111': '17',
  'note:111': '加我领福利 速来',
  'warn:111': '3',
  'warn:222': '1',
  'warn:42': '5',
  motd: '欢迎来到 Example group，发广告直接移出。',
  'a/b?c#d%e': 'odd',
  '计数:今天': '128',
}

const KV_EXPIRY: Record<string, string> = {
  'cd:111': inMinutes(4),
  'daily:111': inMinutes(14 * 60),
  'note:111': inMinutes(8),
}

const KV_ENTRIES: GroupKvEntry[] = [
  ...Object.keys(KV_STRINGS).map((name): GroupKvEntry => ({ name, type: 'string', items: 1, expires_at: KV_EXPIRY[name] ?? null })),
  { name: 'list:trusted', type: 'set', items: KV_MEMBERS['list:trusted'].length, expires_at: null },
  { name: 'seen', type: 'set', items: KV_MEMBERS.seen.length, expires_at: null },
  { name: 'profile:111', type: 'hash', items: KV_MEMBERS['profile:111'].length, expires_at: inMinutes(30 * 24 * 60) },
]
KV_ENTRIES.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))

function pageOf<T>(all: T[], page: number, limit: number) {
  const p = Number.isSafeInteger(page) && page > 0 ? page : 1
  const l = Number.isSafeInteger(limit) && limit > 0 ? Math.min(limit, 100) : 50
  return { items: all.slice((p - 1) * l, p * l), total: all.length }
}

export function kvEntries(prefix: string, page: number, limit: number) {
  return pageOf(
    KV_ENTRIES.filter((e) => e.name.startsWith(prefix)),
    page,
    limit,
  )
}

export function kvEntry(name: string): GroupKvEntryDetail | null {
  const e = KV_ENTRIES.find((x) => x.name === name)
  if (!e) return null
  return e.type === 'string' ? { ...e, value: KV_STRINGS[name] } : { ...e }
}

export function kvMembers(name: string, page: number, limit: number) {
  const e = KV_ENTRIES.find((x) => x.name === name)
  if (!e) return null
  if (e.type === 'string') return 'wrong_type' as const
  return pageOf(KV_MEMBERS[name] ?? [], page, limit)
}

export const KV_SETTINGS: GroupKvSettings = { item_limit: 2000, rate: 10, burst: 30 }

const KV_CUSTOM: Record<number, GroupKvLimitsRequest> = {
  [KV_BUSY_GROUP_ID]: { item_limit: null, rate: 20, burst: 60, disabled: false },
  14: { item_limit: null, rate: null, burst: null, disabled: true },
  15: { item_limit: -1, rate: null, burst: null, disabled: false },
}

export function kvLimits(groupId: number, req?: GroupKvLimitsRequest): GroupKvLimits {
  const r = req ?? KV_CUSTOM[groupId] ?? { item_limit: null, rate: null, burst: null, disabled: false }
  const pick = (v: number | null, d: number) => ({ value: v ?? d, custom: v !== null })
  return {
    item_limit: pick(r.item_limit, KV_SETTINGS.item_limit),
    rate: pick(r.rate, KV_SETTINGS.rate),
    burst: pick(r.burst, KV_SETTINGS.burst),
    disabled: r.disabled,
    used: kvStatus(groupId).used,
  }
}

export const ACTION_LOGS: ActionLogItem[] = Array.from({ length: 8 }, (_, i) => ({
  id: 100 - i,
  action: (['delete_message', 'mute', 'kick', 'ban'] as const)[i % 4],
  blueprint_id: BLUEPRINT_ID,
  blueprint_name: MAIN_KEY_NAME,
  bot: i % 4 === 3 ? INSTANCE_EXEC_BOT : USER_EXEC_BOT,
  created_at: ago(i * 45),
  delete_after: null,
  effective: null,
  merged: null,
  message_id: 42 + i,
  node_id: 'k1',
  node_name: '广告判断',
  permission: false,
  raw: null,
  reason: null,
  record_id: i % 2 === 0 ? RECORD_ID - i : null,
  result: i === 3 ? 'failed' : 'ok',
  seconds: null,
  service_kind: 'join',
  source: 'blueprint',
  target: { id: 777 + i, name: ['Alice', 'Bob', 'Carol'][i % 3] },
  version: 3,
}))

export const RETENTION: GroupRetention = {
  cap: { records: 10000, days: 90 },
  cap_custom: false,
  own: { records: null, days: null },
  effective: { records: 10000, days: 90 },
  capped: { records: false, days: false },
}

function usageRows(groupIds: number[]): UsageRow[] {
  const rows: UsageRow[] = []
  for (let d = 6; d >= 0; d--) {
    for (const gid of groupIds) {
      const n = 20 + ((d * 7 + gid) % 13) * 4
      rows.push({ day: day(d), group_id: gid, llm_upstream: { kind: 'platform', id: 3 }, quota_unit: 'tokens', source: 'blueprint', requests: n, ok: n - 1, input_tokens: n * 820, output_tokens: n * 35, cache_tokens: n * 300, no_token_requests: 0 })
      rows.push({ day: day(d), group_id: gid, llm_upstream: { kind: 'group', id: 7 }, quota_unit: 'calls', source: 'dry_run', requests: 3, ok: 3, input_tokens: 2100, output_tokens: 90, cache_tokens: 0, no_token_requests: 0 })
    }
  }
  return rows
}

export function usage(groupIds: number[]): UsageBody {
  return {
    timezone: 'Asia/Shanghai',
    rows: usageRows(groupIds),
    groups: MY_GROUPS.filter((g) => groupIds.includes(g.id)).map((g) => ({ id: g.id, title: g.title })),
    llm_upstreams: [
      { kind: 'platform', id: 3, name: 'DeepSeek' },
      { kind: 'group', id: 7, name: 'Our DeepSeek' },
    ],
    retention_days: 92,
    retained_from: day(91),
  }
}

const OWN_UPSTREAM: GroupLlmUpstream = {
  id: 7,
  name: 'Our DeepSeek',
  template: { id: 2, name: 'DeepSeek BYOK' },
  protocol: 'openai-compatible',
  host: 'https://api.deepseek.com',
  key_last4: 'a1b2',
  allow_images: true,
  usable: true,
  unusable_reason: null,
  created_by: ALICE,
  created_at: ago(4000),
  updated_at: ago(4000),
  retry: { timeout_ms: null, max_retries: 1, retry_backoff_ms: null },
  effective: { timeout_ms: 30000, max_retries: 1, retry_backoff_ms: 1000 },
  warnings: [],
}

const OWN_CUSTOM_UPSTREAM: GroupLlmUpstream = {
  ...OWN_UPSTREAM,
  id: 8,
  name: 'Our gateway',
  template: undefined,
  base_url: 'https://llm.example.com/v1',
  host: 'https://llm.example.com',
  key_last4: 'c3d4',
  allow_images: false,
}

export const GROUP_UPSTREAMS: GroupLlmUpstreamsBody = {
  platform_llm_upstreams: [
    { id: 3, name: 'DeepSeek', protocol: 'openai-compatible', allow_images: true, usable: true, unusable_reason: null, presets: [{ id: 11, display_name: 'DeepSeek low', model_id: 'deepseek-chat' }] },
    { id: 4, name: 'Jev', protocol: 'jev', allow_images: false, usable: false, unusable_reason: 'no_key', presets: [] },
  ],
  templates: [{ id: 2, name: 'DeepSeek BYOK', protocol: 'openai-compatible', host: 'https://api.deepseek.com' }],
  group_llm_upstreams: [OWN_UPSTREAM, OWN_CUSTOM_UPSTREAM],
  group_llm_upstream_count: 2,
  group_llm_upstream_limit: 10,
  custom_base_url: true,
  delegation: false,
}

const STAMP: Pick<PlatformLlmUpstream, 'created_by' | 'updated_by' | 'created_at' | 'updated_at'> = { created_by: ROOT, updated_by: ROOT, created_at: ago(5000), updated_at: ago(300) }

const PLATFORM_DEEPSEEK: PlatformLlmUpstream = {
  id: 3,
  name: 'DeepSeek',
  protocol: 'openai-compatible',
  base_url: 'https://api.deepseek.com',
  enabled: true,
  has_key: true,
  key_last4: '9f2c',
  allow_images: true,
  preset_count: 1,
  retry: { timeout_ms: null, max_retries: null, retry_backoff_ms: null },
  effective: { timeout_ms: 30000, max_retries: 2, retry_backoff_ms: 1000 },
  limits: { max_concurrency: null, per_minute: null },
  quota: { unit: null, period: null, limit: null, input_tokens: null, output_tokens: null, cache_tokens: null },
  warnings: [],
  ...STAMP,
}

export const PLATFORM_UPSTREAMS: ListLlmUpstreamsOutputBody = {
  items: [PLATFORM_DEEPSEEK, { ...PLATFORM_DEEPSEEK, id: 4, name: 'Jev', protocol: 'jev', base_url: 'https://api.typesafe.ai', has_key: false, key_last4: null, allow_images: false, preset_count: 0, enabled: false }],
}

export const PLATFORM_UPSTREAM_DETAIL: PlatformLlmUpstreamDetail = {
  ...PLATFORM_DEEPSEEK,
  presets: [{ id: 11, display_name: 'DeepSeek low', model_id: 'deepseek-chat', extra_params: '{"reasoning_effort":"low"}', created_at: STAMP.created_at, updated_at: STAMP.updated_at }],
}

export const TEMPLATES: ListTemplatesOutputBody = {
  items: [{ id: 2, name: 'DeepSeek BYOK', protocol: 'openai-compatible', base_url: 'https://api.deepseek.com', enabled: true, group_count: 3, ...STAMP }],
}

export const UPSTREAM_SETTINGS: LlmUpstreamSettingsBody = {
  group_llm_upstream_limit: 10,
  group_custom_base_url: true,
  group_proxy: 'socks5://byok:xxxxx@127.0.0.1:1080',
  program_identity: { enabled: true, referer: 'https://github.com/madousho-ai/madoumaki', title: 'Madoumaki', default_referer: 'https://github.com/madousho-ai/madoumaki', default_title: 'Madoumaki' },
  updated_at: null,
}

function exportItem(id: number, over: Partial<RecordExportBody>): RecordExportBody {
  return {
    id,
    submitted_at: ago(id * 300),
    submitted_by: { id: 111, name: 'Alice' },
    filter: {},
    limit: { mode: 'all', n: 0 },
    with_images: false,
    redaction: ['group'],
    status: 'ready',
    fail_reason: null,
    counts_toward_limit: true,
    ahead: null,
    matched: 1200,
    progress: 0,
    records: 1200,
    skipped_records: 0,
    images: 0,
    skipped_images: 0,
    size_bytes: 5 * 1024 * 1024,
    expires_at: new Date(NOW.getTime() + 6 * 86_400_000).toISOString(),
    ...over,
  }
}

export const RECORD_EXPORTS: RecordExportListBody = {
  items: [
    exportItem(4, { status: 'running', progress: 340, records: null, skipped_records: null, images: null, skipped_images: null, size_bytes: null, expires_at: null }),
    exportItem(3, { status: 'ready' }),
    exportItem(2, { status: 'failed', fail_reason: 'too_large', records: null, size_bytes: null, expires_at: null }),
    exportItem(1, { status: 'expired' }),
  ],
  total: 4,
  page: 1,
  limit: 20,
  quota: { limit: 3, period: 'day', used: 1, resets_at: new Date(NOW.getTime() + 86_400_000).toISOString() },
  window: { start: '03:00', end: '06:00', timezone: 'Asia/Shanghai', open: false, next_open_at: new Date(NOW.getTime() + 17 * 3600_000).toISOString() },
  max_bytes: 2147483648,
}

const kvRootRow = (id: number): RootGroupItem['kv'] => {
  const s = kvStatus(id)
  return { used: s.used, limit: s.limit, busy_24h: id === KV_BUSY_GROUP_ID ? 12 : 0, disabled: s.disabled }
}

export const ALL_GROUPS: PageRootGroupItem = {
  items: MY_GROUPS.map((g): RootGroupItem => ({
    id: g.id,
    chat_id: g.chat_id,
    title: g.title,
    type: g.type,
    bot_status: g.bot_status,
    serving: g.serving,
    added_by: ALICE,
    joined_at: ago(6000),
    left_at: g.left_at,
    blueprints: { count: 3, limit: 10, custom: false },
    group_llm_upstreams: { count: 1, limit: 3, custom: g.id === 13 },
    grants_custom: false,
    kv: kvRootRow(g.id),
    service_bot: { kind: 'instance', bot_id: null, username: 'madoumaki_bot' },
    instance_bot_granted: true,
  })),
  next_cursor: null,
}

export const ALLOWLIST: PageAllowlistItem = {
  items: [
    { chat_id: -1001234567890, title: 'Example group', source: 'mode_switch', created_by: ROOT, created_at: ago(7000), group: { id: GROUP_ID, bot_status: 'present' } },
    { chat_id: -1002, title: null, source: 'manual', created_by: { telegram_id: 998, display_name: null }, created_at: ago(3000) },
  ],
  next_cursor: null,
}

export const ADMISSION_REQUESTS: PageAdmissionRequestItem = {
  items: [
    { chat_id: -1003, title: 'Request -1003', added_by: ALICE, first_seen_at: ago(900), last_seen_at: ago(60), count: 2, status: 'pending' },
    { chat_id: -1004, title: 'Request -1004', added_by: ALICE, first_seen_at: ago(1900), last_seen_at: ago(600), count: 1, status: 'pending' },
  ],
  next_cursor: null,
}

export const ACCESS_MODE: AccessModeBody = { mode: 'allowlist', updated_at: ago(2000), updated_by: ROOT }

export const BLUEPRINT_SETTINGS: BlueprintSettings = { group_limit: 10, dry_run_per_minute: 6, send_per_minute: 20 }

export const GRANT_DEFAULTS: GrantSet = { references: true, public_pages: false, images: true, personal_channel: false, image_storage: false }

export const GROUP_GRANTS: GroupGrants = {
  custom: true,
  defaults: GRANT_DEFAULTS,
  exceptions: { references: null, public_pages: true, images: null, personal_channel: null, image_storage: true },
  effective: { ...GRANT_DEFAULTS, public_pages: true, image_storage: true },
}

export const LOOKUP_BUDGET: LookupBudget = { lookups: 12, window_seconds: 10 }

export const GROUP_LOOKUP_BUDGET: GroupLookupBudget = {
  custom: true,
  defaults: LOOKUP_BUDGET,
  override: { lookups: 4, window_seconds: null },
  effective: { lookups: 4, window_seconds: 10 },
}

export const RETENTION_SETTINGS: RetentionSettings = { records: 10000, days: 90, usage_days: 92 }

export const RECORD_EXPORT_SETTINGS: RecordExportSettingsBody = {
  window_start: '03:00',
  window_end: '06:00',
  concurrency: 1,
  batch_gap_minutes: 5,
  limit_count: 3,
  limit_period: 'day',
  ttl_days: 7,
  max_bytes: 2147483648,
  timezone: 'Asia/Shanghai',
  backend: { id: 'main', type: 'local' },
}

export const PROFILE_CACHE: ProfileCache = { kinds: [{ kind: 'sender', ttl_seconds: 1800, default_seconds: 1800, max_seconds: 3600 }] }

export const SERVICE_BOT: ServiceBotBody = {
  current: {
    kind: 'instance',
    bot_id: null,
    username: 'madoumaki_bot',
    name: null,
    status: 'present',
    is_admin: null,
    reads_all_messages: true,
    dm_link: 'https://t.me/',
  },
  implicit: false,
  serving: true,
  not_serving_reason: null,
  unbound_reason: null,
  unbound_at: null,
  main_bot: { status: 'present' },
  candidates: [
    { kind: 'instance', bot_id: null, username: 'madoumaki_bot', name: null, selectable: true, why: null },
    { kind: 'user', bot_id: 7001, username: 'my_guard_bot', name: 'Guard', selectable: true, why: null },
    { kind: 'user', bot_id: 7002, username: 'night_watch_bot', name: '夜巡', selectable: false, why: 'not_allowed' },
    { kind: 'user', bot_id: 7003, username: 'old_helper_bot', name: null, selectable: false, why: 'token_invalid' },
  ],
}

export const SERVICE_BOT_UNBOUND: ServiceBotBody = {
  implicit: false,
  main_bot: SERVICE_BOT.main_bot,
  candidates: SERVICE_BOT.candidates,
  serving: false,
  not_serving_reason: 'unbound',
  unbound_reason: 'manual',
  unbound_at: ago(30),
}

export const INSTANCE_BOT_GRANT: InstanceBotGrantBody = { exception: true, default: false, effective: true }

export const ACCESS_MODE_PREVIEW: PreviewAccessModeOutputBody = { added_to_allowlist: 3, instance_bot_groups: 2 }

export const MY_BOT_ID = 7001

const MY_BOT_ITEMS: MyBotItem[] = [
  { bot_id: MY_BOT_ID, username: 'guard_bot', name: 'Guard', state: 'ok', reads_all_messages: false, registered_at: ago(8000), groups_in_use: 1, idle_since: null },
  { bot_id: 7002, username: 'helper_bot', name: 'Helper', state: 'occupied', reads_all_messages: true, registered_at: ago(3000), groups_in_use: 0, idle_since: ago(3000) },
]

export const MY_BOTS: MyBotsBody = { items: MY_BOT_ITEMS, used: 2, limit: -1, can_register: true, cannot_register: null, add_link: 'https://t.me/' }

export function myBot(id: number): MyBotDetail {
  const item = MY_BOT_ITEMS.find((b) => b.bot_id === id) ?? { ...MY_BOT_ITEMS[0], bot_id: id }
  return {
    ...item,
    chats: [
      { chat_id: -100123, title: MY_GROUPS[0].title, group_id: GROUP_ID, status: 'present', is_admin: true, my_admin_type: 'owner', in_use: true, allowed: true, auto_off_reason: null, unavailable: null },
      { chat_id: -100456, title: 'Elsewhere', group_id: null, status: 'present', is_admin: false, my_admin_type: null, in_use: false, allowed: false, auto_off_reason: null, unavailable: 'main_bot_absent' },
    ],
  }
}

export const MY_BOT_IMPACT: MyBotImpactOutputBody = { groups: [{ group_id: GROUP_ID, title: MY_GROUPS[0].title }] }

export const USER_BOTS: ListUserBotsOutputBody = {
  items: MY_BOT_ITEMS.map((b, i) => ({
    ...b,
    owner: ROOT,
    disabled: false,
    last_update_at: i === 0 ? ago(2) : null,
    groups: i === 0 ? [{ group_id: GROUP_ID, title: MY_GROUPS[0].title }] : [],
  })),
  total: 2,
  limit_total: 200,
}

export const BOT_LEADER: BotLeaderOutputBody = { held: true, id: 'a1b2c3', host: 'madoumaki-1', since: ago(600) }

export function botRegistrant(tgId: number): BotRegistrantBody {
  return { telegram_id: tgId, display_name: 'Root', banned: false, bot_limit: null, bots: MY_BOT_ITEMS, registered_today: 1 }
}

export const BOT_SETTINGS: BotSettingsBody = { register_per_minute: 2, register_per_day: 10, total_limit: 200, per_user_limit: 2, recycle_days: 30 }
