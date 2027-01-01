import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { i18n } from '../../i18n'
import type { BlueprintImportPreview, BlueprintList, BlueprintLlmUpstreamOptions, Bundle, Graph } from '../../api/gen/types.gen'
import { STATIC } from '../../mock/static'
import { placeholders } from '../../testing/i18n'
import { useWorkspaceStore } from '../workspace'
import ImportDialog from './ImportDialog.vue'
import CommitDialog from '../commit/CommitDialog.vue'
import { abandonImport, activeImport } from './session'

const api = vi.hoisted(() => ({ previewBlueprintImport: vi.fn(), commitBlueprints: vi.fn(), listBlueprints: vi.fn(), getBlueprintCommit: vi.fn(), getBlueprintOptions: vi.fn() }))
vi.mock('../../api/gen/sdk.gen', () => api)

const toast = vi.hoisted(() => ({ success: vi.fn(), info: vi.fn(), error: vi.fn(), warning: vi.fn() }))
const dialog = vi.hoisted(() => ({ warning: vi.fn(), error: vi.fn() }))
vi.mock('naive-ui', async (orig) => ({ ...(await orig<typeof import('naive-ui')>()), useMessage: () => toast, useDialog: () => dialog }))

const Show = defineComponent({
  props: { show: Boolean },
  setup(props, { slots }) {
    return () => (props.show ? h('div', slots.default?.()) : null)
  },
})

const t = (key: string, named: Record<string, unknown> = {}) => i18n.global.t(key, named)

const GATE = ['name', 'nodes']
const CROWD = ['n', 'room', 'limit', 'folders', 'folderLimit']
placeholders({
  'blueprintImport.title': [],
  'blueprintImport.desc': [],
  'blueprintImport.pick': [],
  'blueprintImport.pickHint': [],
  'blueprintImport.readFailed': [],
  'blueprintImport.fragment': [],
  ...Object.fromEntries(['too_large', 'not_json', 'bad_format', 'old_format', 'file_newer', 'schema_newer', 'too_many_nodes'].map((c) => [`blueprintImport.gate.${c}`, GATE])),
  ...Object.fromEntries(['too_many_blueprints', 'folders_full', 'picked'].map((c) => [`blueprintImport.crowd.${c}`, CROWD])),
  'blueprintImport.modeTitle': [],
  'blueprintImport.modeWhole': [],
  'blueprintImport.modeWholeHint': [],
  'blueprintImport.modePick': [],
  'blueprintImport.modePickHint': [],
  'blueprintImport.pickTitle': [],
  'blueprintImport.pickFragment': ['n'],
  'blueprintImport.pulledBy': ['name'],
  'blueprintImport.pulledByFragment': [],
  'blueprintImport.pickNothing': [],
  ...Object.fromEntries(['confirm_needed', 'again_needed', 'folder_gone', 'folders_full', 'base_gone'].map((c) => [`blueprintImport.error.${c}`, ['limit']])),
  ...Object.fromEntries(['subs', 'fragment', 'group'].map((k) => [`blueprintImport.kind.${k}`, ['n', 'nodes', 'folders']])),
  ...Object.fromEntries(['subs', 'fragment', 'group'].map((k) => [`blueprintImport.kindName.${k}`, []])),
  'blueprintImport.groupWarning': ['n'],
  'blueprintImport.kvTitle': [],
  'blueprintImport.kvCollide': ['n'],
  'blueprintImport.kvCollideOne': [],
  'blueprintImport.previewFailed': [],
  'blueprintImport.againTitle': ['names'],
  'blueprintImport.replace': [],
  'blueprintImport.replaceHint': [],
  'blueprintImport.copy': [],
  'blueprintImport.copyHint': [],
  'blueprintImport.folderTitle': [],
  'blueprintImport.folderExisting': [],
  'blueprintImport.folderNew': [],
  'blueprintImport.fragmentKept': [],
  'blueprintImport.fragmentPlace': ['n'],
  'blueprintImport.confirmReplace': [],
  'blueprintImport.replaceAll': [],
  'blueprintImport.submit': [],
  'blueprintImport.upstream.skip': [],
  'blueprintImport.upstream.done': [],
  'blueprintImport.upstream.desc': ['n'],
  'blueprintImport.upstream.platform': ['name'],
  'blueprintImport.upstream.own': ['name'],
  'blueprintImport.upstream.protocol': ['protocol'],
  'blueprintImport.upstream.anyProtocol': [],
  'blueprintImport.upstream.pick': ['name'],
  'blueprintImport.upstream.later': [],
  'blueprintImport.upstream.none': [],
  'blueprintImport.upstream.pickPreset': ['name'],
  'blueprintImport.upstream.pickModel': ['name'],
  'blueprintImport.upstream.noPresets': [],
  'blueprintEditor.decision.choosePreset': [],
  'blueprintEditor.decision.modelId': [],
  'blueprintTree.foldersFull': ['n'],
})

const SCHEMA = STATIC.blueprint_options.schema_version
const ID = 'Q6RZ3WJ7KDN2XYMBTAHLVFPSGE'

function g(nodes: unknown[], edges: Graph['edges'] = [], schema = SCHEMA): Graph {
  return { schema, nodes: nodes as Graph['nodes'], edges }
}
const START = { id: 'start', kind: 'start', ref: '', pos: [0, 0], config: { event: 'message', inputs: [], enrich: {} } }
const stops = (n: number) => Array.from({ length: n }, (_, i) => ({ id: `x${String(i)}`, kind: 'stop', ref: `s${String(i + 1)}`, pos: [240 * i, 0] }))

const UPSTREAMS: BlueprintLlmUpstreamOptions = {
  platform: [
    { id: 3, name: 'Jev', protocol: 'jev', allow_images: false, usable: true, reason: null, presets: [{ id: 31, display_name: 'Jev Large' }] },
    {
      id: 4,
      name: 'GPT',
      protocol: 'openai-compatible',
      allow_images: false,
      usable: true,
      reason: null,
      presets: [
        { id: 41, display_name: 'GPT-4o' },
        { id: 42, display_name: 'GPT-4o mini' },
      ],
    },
  ],
  group: [{ id: 8, name: 'Own GPT', protocol: 'openai-compatible', allow_images: false, usable: true, reason: null }],
}

const LOCAL = g([START])
const MAIN = g([{ id: 'message', kind: 'event_source', pos: [0, 0], config: { enrich: {} } }])
const COMMITTED = {
  main: { name: '主蓝图', folder: null, graph: MAIN },
  k3f9a2: { name: '广告检测', folder: 'f1', graph: LOCAL },
  k77xq1: { name: '关键词回复', folder: null, graph: LOCAL },
}

// 广告检测：两个决策节点（openai 协议有两个上游可选，jev 只有一个）、一个 KV 字面键和一个 KV 模板
const G_AD = g([
  START,
  { id: 'd1x', kind: 'decision', ref: 'd1', pos: [240, 0], config: { questions: [], protocol: 'openai-compatible' } },
  { id: 'd2x', kind: 'decision', ref: 'd2', pos: [480, 0], config: { questions: [], protocol: 'jev' } },
  { id: 'kv1', kind: 'kv_write', ref: 'kvdb1', pos: [720, 0], config: { op: 'incr', key: 'antispam:ad:hits', amount: '1' } },
  { id: 'kv2', kind: 'kv_read', ref: 'kvdb2', pos: [960, 0], config: { op: 'get', key: 'antispam:user:{{ evt.user.id }}' } },
])
const G_WELCOME = g([START, { id: 'w1', kind: 'decision', ref: 'd1', pos: [240, 0], config: { questions: [], protocol: 'anthropic-compatible' } }])
const G_PLAIN = g([START, { id: 'x1', kind: 'stop', ref: 's1', pos: [240, 0] }])

const PLAIN: Bundle = { format: 'madoumaki.blueprints', version: 2, id: ID, kind: 'subs', blueprints: [{ key: 'kb00003c', name: '新的', description: '', graph: G_PLAIN }] }

const SUBS: Bundle = {
  format: 'madoumaki.blueprints',
  version: 2,
  id: ID,
  kind: 'subs',
  blueprints: [
    { key: 'kb00001a', name: '广告检测', description: '拦广告', graph: G_AD },
    { key: 'kb00002b', name: 'Welcome', description: '', graph: G_WELCOME },
  ],
}

const FRAGMENT: Bundle = {
  format: 'madoumaki.blueprints',
  version: 2,
  id: ID,
  kind: 'fragment',
  blueprints: [{ key: 'kb00003c', name: '新的', description: '', graph: G_PLAIN }],
  fragment: {
    event: 'message',
    graph: g(
      [
        { id: 'n1', kind: 'condition', ref: 'c1', pos: [0, 0], config: { expr: 'true' } },
        { id: 'n2', kind: 'call_blueprint', ref: 'call1', pos: [240, 0], config: { blueprint: 'kb00003c' } },
      ],
      [{ from: 'n1', port: 'yes', to: 'n2' }],
    ),
  },
}

const GROUP: Bundle = {
  format: 'madoumaki.blueprints',
  version: 2,
  id: 'H2MZ7QKDW3RNXA5YBTCLVFPSGE',
  kind: 'group',
  main: { name: '备份主蓝图', description: '', graph: MAIN },
  folders: [{ key: 'fx01', name: '反垃圾' }],
  blueprints: [{ key: 'kb00001a', name: '广告检测', description: '', folder: 'fx01', graph: G_PLAIN }],
}

// 入口调用「被调用」
const CALLS: Bundle = {
  format: 'madoumaki.blueprints',
  version: 2,
  id: ID,
  kind: 'subs',
  blueprints: [
    { key: 'kb00001a', name: '入口', description: '', graph: g([START, { id: 'c1', kind: 'call_blueprint', ref: 'call1', pos: [240, 0], config: { blueprint: 'kb00002b' } }]) },
    { key: 'kb00002b', name: '被调用', description: '', graph: G_PLAIN },
  ],
}

const many = (n: number) => Array.from({ length: n }, (_, i) => ({ key: `k${String(i)}`, name: `sub-k${String(i)}`, description: '', graph: G_PLAIN }))
const manyFolders = (n: number) => Array.from({ length: n }, (_, i) => ({ key: `f${String(i)}`, name: `f${String(i)}` }))

function list(over: Partial<BlueprintList> = {}): BlueprintList {
  return { blueprint_count: 2, blueprint_limit: 20, blueprint_limit_custom: false, blueprints: [], bypasses: [], folder_limit: 20, folders: [{ key: 'f1', name: '反垃圾' }], main_disabled: false, ...over }
}

let pinia: Pinia

// 基础提交 41：主蓝图、广告检测（在 f1）、关键词回复；节点上限 5
function workspace(over: Partial<BlueprintList> = {}) {
  const ws = useWorkspaceStore()
  ws.groupId = 12
  ws.userId = 7
  ws.status = 'ready'
  ws.base = 41
  ws.options = { ...STATIC.blueprint_options, llm_upstreams: UPSTREAMS, limits: { ...STATIC.blueprint_options.limits, nodes: 5 } }
  ws.list = list(over)
  ws.committed = structuredClone(COMMITTED)
  ws.committedFolders = { f1: '反垃圾' }
  ws.folders = { f1: '反垃圾' }
  return ws
}

function ok(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

function fail(status: number) {
  return { data: undefined, error: { status }, response: new Response(null, { status }) }
}

const preview = (over: Partial<BlueprintImportPreview> = {}): BlueprintImportPreview => ({ kv_collisions: [], imported: [], ...over })

let text = ''
let readFile = (_f: File): Promise<string> => Promise.resolve(text)

async function mountDialog() {
  const w = mount(ImportDialog, {
    props: { show: false, readFile: (f: File) => readFile(f), 'onUpdate:show': (v: boolean) => w.setProps({ show: v }) },
    global: { plugins: [i18n, pinia], stubs: { NModal: Show, Modal: Show } },
  })
  await w.setProps({ show: true })
  return w
}
type Wrapper = Awaited<ReturnType<typeof mountDialog>>

async function choose(w: Wrapper, content: string | Bundle) {
  text = typeof content === 'string' ? content : JSON.stringify(content)
  const input = w.get('[data-testid="import-file"]')
  Object.defineProperty(input.element, 'files', { value: [new File(['ignored'], 'antispam.madoumaki.json')], configurable: true })
  await input.trigger('change')
  await flushPromises()
}

async function opened(content: string | Bundle) {
  const w = await mountDialog()
  await choose(w, content)
  return w
}

const has = (w: Wrapper, id: string) => w.find(`[data-testid="${id}"]`).exists()
const submitButton = (w: Wrapper) => w.get('[data-testid="import-submit"]')
const canSubmit = (w: Wrapper) => submitButton(w).attributes('disabled') === undefined
const subKeys = (ws: ReturnType<typeof useWorkspaceStore>) => Object.keys(ws.blueprints).sort()
// 勾选框：[testid, 勾着, 锁着]
const checklist = (w: Wrapper) =>
  w
    .get('[data-testid="import-pick"]')
    .findAll('input')
    .map((i) => [i.attributes('data-testid'), (i.element as HTMLInputElement).checked, (i.element as HTMLInputElement).disabled])
const tick = (w: Wrapper, key: string, on: boolean) => w.get(`[data-testid="import-pick-${key}"]`).setValue(on)
// [testid, 锁着]
const locks = (w: Wrapper) =>
  w
    .get('[data-testid="import-pick"]')
    .findAll('input')
    .map((i) => [i.attributes('data-testid'), (i.element as HTMLInputElement).disabled])
const pulledTexts = (w: Wrapper) => w.findAll('[data-testid^="import-pulled-"]').map((s) => [s.attributes('data-testid'), s.text()])
const emittedResult = (w: Wrapper) => w.emitted('imported')?.[0]?.[0] as { keys: Record<string, string>; placing: boolean } | undefined

async function submit(w: Wrapper) {
  await submitButton(w).trigger('click')
  await flushPromises()
}

enableAutoUnmount(afterEach)

beforeEach(() => {
  pinia = createPinia()
  setActivePinia(pinia)
  localStorage.clear()
  api.previewBlueprintImport.mockReset().mockResolvedValue(ok(preview()))
  readFile = () => Promise.resolve(text)
})

afterEach(() => {
  abandonImport()
})

describe('refusing a file', () => {
  beforeEach(() => {
    workspace()
  })

  // 解析失败时还没有 bundle：名字落到主蓝图
  const params = (over: Record<string, unknown> = {}) => ({ name: t('blueprintEditor.mainName'), nodes: 5, ...over })
  const sub = (key: string, graph: Graph = G_PLAIN, name = `sub-${key}`) => ({ key, name, description: '', graph })
  const subs = (n: number) => Array.from({ length: n }, (_, i) => sub(`k${String(i)}`))

  const rows: { name: string; content: string | Bundle; code: string; params: Record<string, unknown> }[] = [
    { name: 'a file over 10 MB', content: 'x'.repeat(10 * 1024 * 1024 + 1), code: 'too_large', params: params() },
    { name: 'text that is not JSON', content: '{"format":', code: 'not_json', params: params() },
    { name: 'JSON of another format', content: '{"format":"other"}', code: 'bad_format', params: params() },
    { name: 'a broken sub blueprint, by its position', content: { ...PLAIN, blueprints: [sub('k1'), { ...sub('k2'), name: '' }] }, code: 'bad_format', params: params({ name: '2' }) },
    { name: 'a version 1 file', content: JSON.stringify({ format: 'madoumaki.blueprints', version: 1, blueprints: [] }), code: 'old_format', params: params() },
    { name: 'a bundle version newer than 2', content: { ...PLAIN, version: 3 }, code: 'file_newer', params: params() },
    { name: 'a sub blueprint of a newer graph format, by name', content: { ...PLAIN, blueprints: [sub('k1'), sub('k2', g([START], [], SCHEMA + 1), '新格式')] }, code: 'schema_newer', params: params({ name: '新格式' }) },
    { name: 'a fragment of a newer graph format', content: { ...FRAGMENT, fragment: { event: 'message', graph: g([], [], SCHEMA + 1) } }, code: 'schema_newer', params: params({ name: t('blueprintImport.fragment') }) },
    { name: 'a group main blueprint of a newer graph format', content: { ...GROUP, main: { ...GROUP.main!, graph: g([], [], SCHEMA + 1) } }, code: 'schema_newer', params: params() },
    { name: 'a sub blueprint with too many nodes, by name', content: { ...PLAIN, blueprints: [sub('k1', g([START, ...stops(5)]), '太大')] }, code: 'too_many_nodes', params: params({ name: '太大' }) },
    { name: 'a fragment with too many nodes', content: { ...FRAGMENT, fragment: { event: 'message', graph: g(stops(6)) } }, code: 'too_many_nodes', params: params({ name: t('blueprintImport.fragment') }) },
  ]

  it.each(rows)('refuses $name with its code text, asking no preview', async ({ content, code, params: p }) => {
    const w = await opened(content)
    expect(w.get('[data-testid="import-refusal"]').text()).toBe(t(`blueprintImport.gate.${code}`, p))
    expect([has(w, 'import-summary'), has(w, 'import-submit')]).toEqual([false, false])
    expect(api.previewBlueprintImport).not.toHaveBeenCalled()
  })

  it('lets an exact fit through to the options', async () => {
    const w = await opened({ ...PLAIN, blueprints: subs(18) })
    expect([has(w, 'import-refusal'), has(w, 'import-summary'), has(w, 'import-crowd'), canSubmit(w)]).toEqual([false, true, false, true])
  })

  it('says so when the file cannot be read', async () => {
    readFile = () => Promise.reject(new Error('gone'))
    const w = await opened(PLAIN)
    expect(w.get('[data-testid="import-refusal"]').text()).toBe(t('blueprintImport.readFailed'))
  })

  it('takes another file after a refusal', async () => {
    const w = await opened('{')
    await choose(w, PLAIN)
    expect([has(w, 'import-refusal'), w.get('[data-testid="import-pick"]').findAll('label').map((l) => l.text())]).toEqual([false, ['新的']])
  })
})

describe('the import preview', () => {
  it('asks it with the bundle ID, the sub blueprint keys and the KV keys and templates', async () => {
    workspace()
    await opened(SUBS)
    expect(api.previewBlueprintImport.mock.calls).toEqual([
      [{ path: { group_id: 12 }, body: { bundle_id: ID, keys: ['kb00001a', 'kb00002b'], kv_keys: ['antispam:ad:hits'], kv_templates: ['antispam:user:{{ evt.user.id }}'] } }],
    ])
  })

  it('marks the KV keys that collide and leaves every key as it is', async () => {
    const ws = workspace()
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ kv_collisions: ['antispam:user:{{ evt.user.id }}'] })))
    const w = await opened(SUBS)
    const kv = w.get('[data-testid="import-kv"]')
    expect(kv.findAll('li').map((li) => [li.attributes('data-testid'), li.text()])).toEqual([
      ['import-kv-antispam:ad:hits', 'antispam:ad:hits'],
      ['import-kv-collide-antispam:user:{{ evt.user.id }}', 'antispam:user:{{ evt.user.id }}'],
    ])
    expect(kv.get('p').text()).toBe(t('blueprintImport.kvCollide', { n: 1 }))
    expect(has(w, 'import-preview-failed')).toBe(false)
    await submit(w)
    await w.get('[data-testid="import-cancel"]').trigger('click')
    const key = Object.keys(ws.blueprints).find((k) => ws.blueprints[k].name.startsWith('广告检测')) ?? ''
    expect((ws.view[key].graph.nodes ?? []).filter((n) => n.kind.startsWith('kv_')).map((n) => (n.config as { key: string }).key)).toEqual(['antispam:ad:hits', 'antispam:user:{{ evt.user.id }}'])
  })

  it('still imports when the preview fails, saying the collisions are unknown', async () => {
    const ws = workspace()
    api.previewBlueprintImport.mockResolvedValue(fail(500))
    const w = await opened(SUBS)
    expect(w.get('[data-testid="import-preview-failed"]').text()).toBe(t('blueprintImport.previewFailed'))
    expect(canSubmit(w)).toBe(true)
    await submit(w)
    await w.get('[data-testid="import-cancel"]').trigger('click')
    expect(Object.values(ws.blueprints).map((b) => b.name).sort()).toEqual(['Welcome', '广告检测(2)'])
  })

  it('still imports when the preview request does not get through', async () => {
    const ws = workspace()
    api.previewBlueprintImport.mockRejectedValue(new TypeError('Failed to fetch'))
    const w = await opened(PLAIN)
    expect(canSubmit(w)).toBe(true)
    await submit(w)
    expect(Object.values(ws.blueprints).map((b) => b.name)).toEqual(['新的'])
  })
})

describe('the summary', () => {
  it('lists the sub blueprints of a bundle of sub blueprints to pick from, every one picked', async () => {
    workspace()
    const w = await opened(SUBS)
    expect(checklist(w)).toEqual([
      ['import-pick-kb00001a', true, false],
      ['import-pick-kb00002b', true, false],
    ])
    expect(w.get('[data-testid="import-pick"]').findAll('label').map((l) => l.text())).toEqual(['广告检测', 'Welcome'])
    expect([has(w, 'import-mode'), w.findAll('[data-testid^="import-sub-"]').length]).toEqual([false, 0])
    expect(w.get('[data-testid="import-summary"] > span:nth-of-type(2)').text()).toBe(t('blueprintImport.kind.subs', { n: 2, nodes: 0, folders: 0 }))
  })

  it('names the sub blueprints a whole-group replace brings', async () => {
    workspace()
    const w = await opened(GROUP)
    expect(w.findAll('[data-testid^="import-sub-"]').map((li) => [li.attributes('data-testid'), li.text()])).toEqual([['import-sub-kb00001a', '广告检测']])
  })
})

describe('importing the same bundle again', () => {
  const BEFORE = [{ bundle_key: 'kb00001a', id: 2, key: 'k3f9a2', name: '广告检测' }]

  it('does not ask about a sub blueprint that is not in this bundle, or no longer in the workspace', async () => {
    const ws = workspace()
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ imported: BEFORE })))
    const w = await opened(PLAIN)
    expect([has(w, 'import-again'), canSubmit(w)]).toEqual([false, true])
    ws.remove('k3f9a2')
    const v = await opened(SUBS)
    expect([has(v, 'import-again'), canSubmit(v)]).toEqual([false, true])
  })

  it('cannot import until replace or copy is chosen', async () => {
    const ws = workspace()
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ imported: BEFORE })))
    const w = await opened(SUBS)
    expect([has(w, 'import-again'), canSubmit(w)]).toEqual([true, false])
    expect(w.get('[data-testid="import-again"] legend').text()).toBe(t('blueprintImport.againTitle', { names: '广告检测' }))
    await submit(w)
    expect(subKeys(ws)).toEqual([])
    await w.get('[data-testid="import-again-copy"]').setValue(true)
    expect(canSubmit(w)).toBe(true)
  })

  it('keeps a copy under a new key and a (2) name', async () => {
    const ws = workspace()
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ imported: BEFORE })))
    const w = await opened({ ...SUBS, blueprints: [SUBS.blueprints![0]] })
    await w.get('[data-testid="import-again-copy"]').setValue(true)
    await submit(w)
    expect(Object.values(ws.blueprints).map((b) => b.name)).toEqual(['广告检测(2)'])
    expect(ws.view.k3f9a2.graph).toEqual(LOCAL)
  })

  it('replaces the graph of the one imported before, asking no folder when every one is replaced', async () => {
    const ws = workspace()
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ imported: BEFORE })))
    const w = await opened({ ...SUBS, blueprints: [SUBS.blueprints![0]] })
    expect(has(w, 'import-folder')).toBe(true)
    await w.get('[data-testid="import-again-replace"]').setValue(true)
    expect(has(w, 'import-folder')).toBe(false)
    await submit(w)
    expect(subKeys(ws)).toEqual(['k3f9a2'])
    expect(ws.view.k3f9a2).toEqual({ ...COMMITTED.k3f9a2, graph: G_AD, bundle: { id: ID, key: SUBS.blueprints![0].key } })
  })
})

describe('the folder', () => {
  it('puts them into an existing folder', async () => {
    const ws = workspace()
    const w = await opened(PLAIN)
    await w.get('[data-testid="import-folder-existing"]').setValue(true)
    expect((w.get('[data-testid="import-folder-key"]').element as HTMLSelectElement).value).toBe('f1')
    await submit(w)
    expect(Object.values(ws.blueprints).map((b) => [b.name, b.folder])).toEqual([['新的', 'f1']])
  })

  it('puts them into no folder by default', async () => {
    const ws = workspace()
    const w = await opened(PLAIN)
    await submit(w)
    expect(Object.values(ws.blueprints).map((b) => [b.name, b.folder])).toEqual([['新的', null]])
  })

  it('cannot make a new folder with a blank name or one with whitespace, and makes one with a good name', async () => {
    const ws = workspace()
    const w = await opened(PLAIN)
    await w.get('[data-testid="import-folder-new"]').setValue(true)
    const name = w.get('[data-testid="import-folder-name"]')
    const states: boolean[] = []
    for (const v of ['', '   ', '反 垃圾', '反\t垃圾']) {
      await name.setValue(v)
      states.push(canSubmit(w))
    }
    expect(states).toEqual([false, false, false, false])
    await submit(w)
    expect(subKeys(ws)).toEqual([])
    await name.setValue(' 新文件夹 ')
    expect(canSubmit(w)).toBe(true)
    await submit(w)
    expect(Object.values(ws.folders).sort()).toEqual(['反垃圾', '新文件夹'])
    const folder = Object.keys(ws.folders).find((k) => ws.folders[k] === '新文件夹')
    expect(Object.values(ws.blueprints).map((b) => b.folder)).toEqual([folder])
  })

  it('offers no new folder once the folders are full', async () => {
    workspace({ folder_limit: 1 })
    const w = await opened(PLAIN)
    const radio = w.get('[data-testid="import-folder-new"]')
    expect(radio.attributes('disabled')).toBe('')
    expect(w.findAll('[data-testid="import-folder"] label')[2].text()).toBe(t('blueprintTree.foldersFull', { n: 1 }))
  })

  it('offers a new folder while there is room', async () => {
    workspace({ folder_limit: 2 })
    const w = await opened(PLAIN)
    expect(w.get('[data-testid="import-folder-new"]').attributes('disabled')).toBeUndefined()
  })

  it('cannot import into a new folder once the folders fill up meanwhile', async () => {
    const ws = workspace({ folder_limit: 2 })
    const w = await opened(PLAIN)
    await w.get('[data-testid="import-folder-new"]').setValue(true)
    await w.get('[data-testid="import-folder-name"]').setValue('新文件夹')
    expect(canSubmit(w)).toBe(true)
    ws.createFolder('别人建的')
    await flushPromises()
    expect(canSubmit(w)).toBe(false)
  })
})

describe('importing a whole group', () => {
  it('warns, asks no folder, and imports only on the second click', async () => {
    const ws = workspace()
    const w = await opened(GROUP)
    expect(w.get('[data-testid="import-group-warning"]').text()).toBe(t('blueprintImport.groupWarning', { n: 2 }))
    expect(has(w, 'import-folder')).toBe(false)
    expect(submitButton(w).text()).toBe(t('blueprintImport.replaceAll'))
    await submit(w)
    expect(submitButton(w).text()).toBe(t('blueprintImport.confirmReplace'))
    expect([subKeys(ws), ws.deleted, ws.folders, ws.view.main.name, w.emitted('imported')]).toEqual([[], [], { f1: '反垃圾' }, '主蓝图', undefined])
    await submit(w)
    expect([ws.deleted.sort(), ws.folders, ws.view.main.name]).toEqual([['k3f9a2', 'k77xq1'], { fx01: '反垃圾' }, '备份主蓝图'])
    expect([w.props('show'), w.emitted('imported')?.length]).toEqual([false, 1])
  })

  it('asks again after the button loses focus', async () => {
    const ws = workspace()
    const w = await opened(GROUP)
    await submit(w)
    await submitButton(w).trigger('blur')
    expect(submitButton(w).text()).toBe(t('blueprintImport.replaceAll'))
    await submit(w)
    expect(ws.deleted).toEqual([])
  })
})

describe('a fragment', () => {
  it('says it will be placed on the main blueprint, and hands it over to be placed', async () => {
    const ws = workspace()
    const w = await opened(FRAGMENT)
    expect(w.get('[data-testid="import-fragment-hint"]').text()).toBe(t('blueprintImport.fragmentPlace', { n: 2 }))
    await submit(w)
    const key = Object.keys(ws.blueprints)[0]
    expect(w.emitted('imported')).toEqual([[{ keys: { kb00003c: key }, folder: null, replaced: [], needsUpstream: [], placing: true }]])
    expect(activeImport(12)?.graph.nodes?.map((n) => n.id)).toEqual(['n1', 'n2'])
    expect(w.props('show')).toBe(false)
  })

  it('says the fragment stays out when replacing', async () => {
    workspace()
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ imported: [{ bundle_key: 'kb00003c', id: 2, key: 'k3f9a2', name: '广告检测' }] })))
    const w = await opened(FRAGMENT)
    await w.get('[data-testid="import-again-replace"]').setValue(true)
    expect(w.get('[data-testid="import-fragment-hint"]').text()).toBe(t('blueprintImport.fragmentKept'))
  })
})

describe('LLM upstreams of the decision nodes', () => {
  async function upstreams(llm: BlueprintLlmUpstreamOptions = UPSTREAMS) {
    const ws = workspace()
    ws.options = { ...(ws.options ?? STATIC.blueprint_options), llm_upstreams: llm }
    const w = await opened(SUBS)
    await submit(w)
    const ad = Object.keys(ws.blueprints).find((k) => ws.blueprints[k].name === '广告检测(2)') ?? ''
    const welcome = Object.keys(ws.blueprints).find((k) => ws.blueprints[k].name === 'Welcome') ?? ''
    return { ws, w, ad, welcome }
  }
  const upstreamOf = (ws: ReturnType<typeof useWorkspaceStore>, key: string) =>
    Object.fromEntries((ws.view[key].graph.nodes ?? []).filter((n) => n.kind === 'decision').map((n) => [n.id, (n.config as { llm_upstream?: unknown }).llm_upstream ?? null]))

  const configOf = (ws: ReturnType<typeof useWorkspaceStore>, key: string) =>
    Object.fromEntries((ws.view[key].graph.nodes ?? []).filter((n) => n.kind === 'decision').map((n) => [n.id, n.config]))
  const D1 = { questions: [], protocol: 'openai-compatible' }
  const D2 = { questions: [], protocol: 'jev' }
  const W1 = { questions: [], protocol: 'anthropic-compatible' }
  const control = (w: Wrapper, id: string) => w.get(`[data-testid="${id}"]`).element as HTMLSelectElement | HTMLInputElement
  const modelControls = (w: Wrapper, bp: string, node: string) =>
    ['preset', 'no-presets', 'model'].filter((c) => has(w, `import-upstream-${bp}-${node}-${c}`))
  const done = (w: Wrapper) => w.get('[data-testid="import-upstreams-done"]').trigger('click')

  it('lists each decision node with the upstreams of its protocol, picking none, not even the only one', async () => {
    const { w, ad, welcome } = await upstreams()
    expect(has(w, 'import-upstreams')).toBe(true)
    const options = (id: string) => w.get(`[data-testid="${id}"]`).findAll('option').map((o) => [o.attributes('value'), o.text()])
    expect(options(`import-upstream-${ad}-d1x-select`)).toEqual([
      ['', t('blueprintImport.upstream.later')],
      ['platform:4', t('blueprintImport.upstream.platform', { name: 'GPT' })],
      ['group:8', t('blueprintImport.upstream.own', { name: 'Own GPT' })],
    ])
    expect(options(`import-upstream-${ad}-d2x-select`)).toEqual([
      ['', t('blueprintImport.upstream.later')],
      ['platform:3', t('blueprintImport.upstream.platform', { name: 'Jev' })],
    ])
    expect((w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).element as HTMLSelectElement).value).toBe('')
    expect((w.get(`[data-testid="import-upstream-${ad}-d2x-select"]`).element as HTMLSelectElement).value).toBe('')
    expect(w.get(`[data-testid="import-upstream-${welcome}-w1-none"]`).text()).toBe(t('blueprintImport.upstream.none'))
    expect(has(w, `import-upstream-${welcome}-w1-select`)).toBe(false)
  })

  it('writes the picked upstreams into llm_upstream when done, leaving the unpicked empty', async () => {
    const { ws, w, ad, welcome } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d2x-select"]`).setValue('platform:3')
    await w.get('[data-testid="import-upstreams-done"]').trigger('click')
    expect(upstreamOf(ws, ad)).toEqual({ d1x: null, d2x: { kind: 'platform', id: 3 } })
    expect(upstreamOf(ws, welcome)).toEqual({ w1: null })
    expect([w.props('show'), w.emitted('imported')?.length]).toEqual([false, 1])
  })

  it('leaves every one empty when skipped', async () => {
    const { ws, w, ad, welcome } = await upstreams()
    await w.get('[data-testid="import-cancel"]').trigger('click')
    expect([upstreamOf(ws, ad), upstreamOf(ws, welcome)]).toEqual([{ d1x: null, d2x: null }, { w1: null }])
    expect([w.props('show'), w.emitted('imported')?.length]).toEqual([false, 1])
  })

  it('shows no model control until an upstream is picked', async () => {
    const { w, ad, welcome } = await upstreams()
    expect([modelControls(w, ad, 'd1x'), modelControls(w, ad, 'd2x'), modelControls(w, welcome, 'w1')]).toEqual([[], [], []])
  })

  it('offers the presets of a picked platform upstream, choosing none when it has several', async () => {
    const { w, ad } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).setValue('platform:4')
    const preset = w.get(`[data-testid="import-upstream-${ad}-d1x-preset"]`)
    expect(preset.findAll('option').map((o) => [o.attributes('value'), o.text()])).toEqual([
      ['', t('blueprintEditor.decision.choosePreset')],
      ['41', 'GPT-4o'],
      ['42', 'GPT-4o mini'],
    ])
    expect([(preset.element as HTMLSelectElement).value, preset.attributes('aria-label')]).toEqual(['', t('blueprintImport.upstream.pickPreset', { name: '广告检测(2) · d1' })])
    expect([modelControls(w, ad, 'd1x'), modelControls(w, ad, 'd2x')]).toEqual([['preset'], []])
  })

  it('preselects the only preset of a picked platform upstream', async () => {
    const { w, ad } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d2x-select"]`).setValue('platform:3')
    expect(w.get(`[data-testid="import-upstream-${ad}-d2x-preset"]`).findAll('option').map((o) => o.attributes('value'))).toEqual(['', '31'])
    expect(control(w, `import-upstream-${ad}-d2x-preset`).value).toBe('31')
  })

  it.each([
    ['empty', []],
    ['null', null],
  ])('says a picked platform upstream has no presets when its preset list is %s, writing an empty model', async (_, presets) => {
    const { ws, w, ad } = await upstreams({ ...UPSTREAMS, platform: (UPSTREAMS.platform ?? []).map((p) => (p.id === 4 ? { ...p, presets } : p)) })
    await w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).setValue('platform:4')
    expect(modelControls(w, ad, 'd1x')).toEqual(['no-presets'])
    expect(w.get(`[data-testid="import-upstream-${ad}-d1x-no-presets"]`).text()).toBe(t('blueprintImport.upstream.noPresets'))
    await done(w)
    expect(configOf(ws, ad)).toEqual({ d1x: { ...D1, llm_upstream: { kind: 'platform', id: 4 }, model: {} }, d2x: D2 })
  })

  it('asks for a model ID after picking a group upstream', async () => {
    const { w, ad } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).setValue('group:8')
    const input = w.get(`[data-testid="import-upstream-${ad}-d1x-model"]`)
    expect([modelControls(w, ad, 'd1x'), (input.element as HTMLInputElement).value, input.attributes('placeholder'), input.attributes('aria-label')]).toEqual([
      ['model'],
      '',
      t('blueprintEditor.decision.modelId'),
      t('blueprintImport.upstream.pickModel', { name: '广告检测(2) · d1' }),
    ])
  })

  it('writes the upstream and the chosen preset of each picked node when done, leaving the unpicked untouched', async () => {
    const { ws, w, ad, welcome } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).setValue('platform:4')
    await w.get(`[data-testid="import-upstream-${ad}-d1x-preset"]`).setValue('42')
    await w.get(`[data-testid="import-upstream-${ad}-d2x-select"]`).setValue('platform:3')
    await done(w)
    expect(configOf(ws, ad)).toEqual({
      d1x: { ...D1, llm_upstream: { kind: 'platform', id: 4 }, model: { preset_id: 42 } },
      d2x: { ...D2, llm_upstream: { kind: 'platform', id: 3 }, model: { preset_id: 31 } },
    })
    expect(configOf(ws, welcome)).toEqual({ w1: W1 })
  })

  it('writes an empty model for a platform upstream whose preset was left unchosen', async () => {
    const { ws, w, ad } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).setValue('platform:4')
    await done(w)
    expect(configOf(ws, ad)).toEqual({ d1x: { ...D1, llm_upstream: { kind: 'platform', id: 4 }, model: {} }, d2x: D2 })
  })

  it('writes an empty model when the only preset is unchosen again', async () => {
    const { ws, w, ad } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d2x-select"]`).setValue('platform:3')
    await w.get(`[data-testid="import-upstream-${ad}-d2x-preset"]`).setValue('')
    await done(w)
    expect(configOf(ws, ad)).toEqual({ d1x: D1, d2x: { ...D2, llm_upstream: { kind: 'platform', id: 3 }, model: {} } })
  })

  it.each([
    ['  gpt-4.1\t', 'gpt-4.1'],
    ['gpt 4 turbo', 'gpt 4 turbo'],
    ['   ', ''],
    ['', ''],
  ])('writes the model ID %j of a group upstream trimmed as %j, with empty extra params', async (typed, written) => {
    const { ws, w, ad } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).setValue('group:8')
    await w.get(`[data-testid="import-upstream-${ad}-d1x-model"]`).setValue(typed)
    await done(w)
    expect(configOf(ws, ad)).toEqual({ d1x: { ...D1, llm_upstream: { kind: 'group', id: 8 }, model: { model_id: written, extra_params: '' } }, d2x: D2 })
  })

  it('writes an empty model ID for a group upstream whose model was never typed', async () => {
    const { ws, w, ad } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).setValue('group:8')
    await done(w)
    expect(configOf(ws, ad)).toEqual({ d1x: { ...D1, llm_upstream: { kind: 'group', id: 8 }, model: { model_id: '', extra_params: '' } }, d2x: D2 })
  })

  it('drops the chosen preset when the upstream is changed, and picks the only one again', async () => {
    const { ws, w, ad } = await upstreams()
    const d1 = w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`)
    await d1.setValue('platform:4')
    await w.get(`[data-testid="import-upstream-${ad}-d1x-preset"]`).setValue('41')
    await d1.setValue('group:8')
    expect(modelControls(w, ad, 'd1x')).toEqual(['model'])
    await d1.setValue('platform:4')
    expect(control(w, `import-upstream-${ad}-d1x-preset`).value).toBe('')
    const d2 = w.get(`[data-testid="import-upstream-${ad}-d2x-select"]`)
    await d2.setValue('platform:3')
    await w.get(`[data-testid="import-upstream-${ad}-d2x-preset"]`).setValue('')
    await d2.setValue('')
    expect(modelControls(w, ad, 'd2x')).toEqual([])
    await d2.setValue('platform:3')
    expect(control(w, `import-upstream-${ad}-d2x-preset`).value).toBe('31')
    await done(w)
    expect(configOf(ws, ad)).toEqual({
      d1x: { ...D1, llm_upstream: { kind: 'platform', id: 4 }, model: {} },
      d2x: { ...D2, llm_upstream: { kind: 'platform', id: 3 }, model: { preset_id: 31 } },
    })
  })

  it('writes nothing for a node whose upstream was picked and then put back to later', async () => {
    const { ws, w, ad } = await upstreams()
    const d1 = w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`)
    await d1.setValue('platform:4')
    await w.get(`[data-testid="import-upstream-${ad}-d1x-preset"]`).setValue('41')
    await d1.setValue('')
    expect(modelControls(w, ad, 'd1x')).toEqual([])
    await done(w)
    expect(configOf(ws, ad)).toEqual({ d1x: D1, d2x: D2 })
  })

  it('writes neither upstream nor model when skipped after choosing both', async () => {
    const { ws, w, ad, welcome } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).setValue('platform:4')
    await w.get(`[data-testid="import-upstream-${ad}-d1x-preset"]`).setValue('41')
    await w.get(`[data-testid="import-upstream-${ad}-d2x-select"]`).setValue('platform:3')
    await w.get('[data-testid="import-cancel"]').trigger('click')
    expect([configOf(ws, ad), configOf(ws, welcome)]).toEqual([{ d1x: D1, d2x: D2 }, { w1: W1 }])
  })

  // 疑似缺陷：「跳过」也走 finish()，把已经选了的写进去
  it('leaves every one empty when skipped, even after picking one', async () => {
    const { ws, w, ad } = await upstreams()
    await w.get(`[data-testid="import-upstream-${ad}-d1x-select"]`).setValue('group:8')
    expect(w.get('[data-testid="import-cancel"]').text()).toBe(t('blueprintImport.upstream.skip'))
    await w.get('[data-testid="import-cancel"]').trigger('click')
    expect(upstreamOf(ws, ad)).toEqual({ d1x: null, d2x: null })
    expect([w.props('show'), w.emitted('imported')?.length]).toEqual([false, 1])
  })
})

describe('when the import itself is refused', () => {
  it('says why, changing nothing', async () => {
    const ws = workspace()
    const w = await opened(PLAIN)
    expect(has(w, 'import-error')).toBe(false)
    ws.markBaseGone()
    await submit(w)
    expect(w.get('[data-testid="import-error"]').text()).toBe(t('blueprintImport.error.base_gone', { limit: 20 }))
    expect([subKeys(ws), w.props('show'), w.emitted('imported')]).toEqual([[], true, undefined])
  })
})

// 导入之后照常提交：新子蓝图带着它来自哪个 bundle，后端才记得、再导入时预览才认得出
describe('committing what was imported', () => {
  it('sends where each new sub blueprint came from in the commit request', async () => {
    const ws = workspace()
    const w = await opened(SUBS)
    await submit(w)
    await w.get('[data-testid="import-cancel"]').trigger('click')
    const keys = (w.emitted('imported')?.[0]?.[0] as { keys: Record<string, string> }).keys
    api.commitBlueprints.mockResolvedValue(fail(500))
    const c = mount(CommitDialog, { props: { show: true }, global: { plugins: [i18n, pinia], stubs: { NModal: Show, Modal: Show } } })
    await flushPromises()
    await c.get('[data-testid="commit-form"]').trigger('submit')
    await flushPromises()
    const body = (api.commitBlueprints.mock.calls[0][0] as { body: { blueprints: Record<string, { bundle?: unknown }> } }).body
    expect(Object.keys(body.blueprints).sort()).toEqual([keys.kb00001a, keys.kb00002b].sort())
    expect([body.blueprints[keys.kb00001a].bundle, body.blueprints[keys.kb00002b].bundle]).toEqual([
      { id: ID, key: 'kb00001a' },
      { id: ID, key: 'kb00002b' },
    ])
    expect(ws.view[keys.kb00001a].bundle).toEqual({ id: ID, key: 'kb00001a' })
  })
})

describe('how a group bundle is imported', () => {
  const modeHint = (w: Wrapper, i: number) => w.get('[data-testid="import-mode"]').findAll('label')[i].get('.muted').text()
  const radio = (w: Wrapper, id: string) => w.get(`[data-testid="${id}"]`).element as HTMLInputElement

  it('replaces the whole group by default, with nothing to pick', async () => {
    workspace()
    const w = await opened(GROUP)
    expect([radio(w, 'import-mode-whole').checked, radio(w, 'import-mode-whole').disabled, radio(w, 'import-mode-pick').checked]).toEqual([true, false, false])
    expect([modeHint(w, 0), modeHint(w, 1)]).toEqual([t('blueprintImport.modeWholeHint'), t('blueprintImport.modePickHint')])
    expect([has(w, 'import-pick'), has(w, 'import-group-warning'), has(w, 'import-crowd')]).toEqual([false, true, false])
  })

  it('imports only the picked sub blueprints in one click once switched, leaving the main blueprint and folders alone', async () => {
    const ws = workspace()
    const w = await opened(GROUP)
    await w.get('[data-testid="import-mode-pick"]').setValue(true)
    expect([has(w, 'import-group-warning'), w.findAll('[data-testid^="import-sub-"]').length, has(w, 'import-folder')]).toEqual([false, 0, true])
    expect(checklist(w)).toEqual([['import-pick-kb00001a', true, false]])
    expect(submitButton(w).text()).toBe(t('blueprintImport.submit'))
    await w.get('[data-testid="import-folder-existing"]').setValue(true)
    await submit(w)
    expect([ws.view.main.name, ws.folders, ws.deleted, ws.view.k3f9a2, ws.view.k77xq1]).toEqual(['主蓝图', { f1: '反垃圾' }, [], COMMITTED.k3f9a2, COMMITTED.k77xq1])
    const key = emittedResult(w)?.keys.kb00001a ?? ''
    expect([subKeys(ws), ws.view[key].name, ws.view[key].folder, ws.view[key].bundle]).toEqual([[key], '广告检测(2)', 'f1', { id: GROUP.id, key: 'kb00001a' }])
    expect([w.props('show'), w.emitted('imported')?.length]).toEqual([false, 1])
  })

  it('drops a half-confirmed replace when switched to picking and back', async () => {
    const ws = workspace()
    const w = await opened(GROUP)
    await submit(w)
    expect(submitButton(w).text()).toBe(t('blueprintImport.confirmReplace'))
    await w.get('[data-testid="import-mode-pick"]').setValue(true)
    await w.get('[data-testid="import-mode-whole"]').setValue(true)
    expect(submitButton(w).text()).toBe(t('blueprintImport.replaceAll'))
    await submit(w)
    expect([ws.deleted, ws.view.main.name]).toEqual([[], '主蓝图'])
  })

  it('asks about an earlier import only once picking, as a whole-group replace takes everything anyway', async () => {
    workspace()
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ imported: [{ bundle_key: 'kb00001a', id: 2, key: 'k3f9a2', name: '广告检测' }] })))
    const w = await opened(GROUP)
    expect(has(w, 'import-again')).toBe(false)
    await w.get('[data-testid="import-mode-pick"]').setValue(true)
    expect([has(w, 'import-again'), canSubmit(w)]).toEqual([true, false])
  })

  it('offers only picking when the group cannot hold every sub blueprint of the file, saying why', async () => {
    workspace()
    const w = await opened({ ...GROUP, blueprints: many(21) })
    expect([has(w, 'import-refusal'), radio(w, 'import-mode-whole').disabled, radio(w, 'import-mode-pick').checked, has(w, 'import-pick')]).toEqual([false, true, true, true])
    expect(modeHint(w, 0)).toBe(t('blueprintImport.crowd.too_many_blueprints', { n: 21, room: 18, limit: 20, folders: 1, folderLimit: 20 }))
  })

  it('offers only picking when the group cannot hold every folder of the file', async () => {
    workspace()
    const w = await opened({ ...GROUP, folders: manyFolders(21) })
    expect([radio(w, 'import-mode-whole').disabled, radio(w, 'import-mode-pick').checked, canSubmit(w)]).toEqual([true, true, true])
    expect(modeHint(w, 0)).toBe(t('blueprintImport.crowd.folders_full', { n: 1, room: 18, limit: 20, folders: 21, folderLimit: 20 }))
  })

  it('keeps a whole group that fits exactly replaceable', async () => {
    workspace()
    const w = await opened({ ...GROUP, blueprints: many(20), folders: manyFolders(20) })
    expect([radio(w, 'import-mode-whole').disabled, radio(w, 'import-mode-whole').checked]).toEqual([false, true])
  })

  it('keeps counting every sub blueprint of the file in why the whole group does not fit, whatever is picked', async () => {
    workspace()
    const w = await opened({ ...GROUP, blueprints: many(21) })
    await tick(w, 'k0', false)
    expect(modeHint(w, 0)).toBe(t('blueprintImport.crowd.too_many_blueprints', { n: 21, room: 18, limit: 20, folders: 1, folderLimit: 20 }))
  })
})

describe('picking what to import', () => {
  it('imports only the checked sub blueprints', async () => {
    const ws = workspace()
    const w = await opened(SUBS)
    await tick(w, 'kb00002b', false)
    expect(checklist(w)).toEqual([
      ['import-pick-kb00001a', true, false],
      ['import-pick-kb00002b', false, false],
    ])
    await submit(w)
    await w.get('[data-testid="import-cancel"]').trigger('click')
    const keys = emittedResult(w)?.keys ?? {}
    expect([Object.keys(keys), subKeys(ws), ws.view[keys.kb00001a].name]).toEqual([['kb00001a'], [keys.kb00001a], '广告检测(2)'])
  })

  it('locks a sub blueprint a checked one calls, saying which one calls it, and imports the two wired together', async () => {
    const ws = workspace()
    const w = await opened(CALLS)
    expect(pulledTexts(w)).toEqual([])
    await tick(w, 'kb00002b', false)
    expect(locks(w)).toEqual([
      ['import-pick-kb00001a', false],
      ['import-pick-kb00002b', true],
    ])
    expect(pulledTexts(w)).toEqual([['import-pulled-kb00002b', t('blueprintImport.pulledBy', { name: '入口' })]])
    await submit(w)
    const keys = emittedResult(w)?.keys ?? {}
    expect(Object.keys(keys).sort()).toEqual(['kb00001a', 'kb00002b'])
    expect((ws.view[keys.kb00001a].graph.nodes ?? []).find((n) => n.id === 'c1')?.config).toEqual({ blueprint: keys.kb00002b })
  })

  it('shows a locked sub blueprint checked, even right after the user unchecked it', async () => {
    workspace()
    const w = await opened(CALLS)
    await tick(w, 'kb00002b', false)
    expect(checklist(w)).toEqual([
      ['import-pick-kb00001a', true, false],
      ['import-pick-kb00002b', true, true],
    ])
  })

  it('lets the called one go once its caller is unchecked', async () => {
    workspace()
    const w = await opened(CALLS)
    await tick(w, 'kb00002b', false)
    await tick(w, 'kb00001a', false)
    expect(checklist(w)).toEqual([
      ['import-pick-kb00001a', false, false],
      ['import-pick-kb00002b', false, false],
    ])
    expect(pulledTexts(w)).toEqual([])
  })

  it('offers the fragment as an item, locking what it calls while it is checked', async () => {
    workspace()
    const w = await opened(FRAGMENT)
    expect(w.get('[data-testid="import-pick"]').findAll('label')[0].text()).toBe(t('blueprintImport.pickFragment', { n: 2 }))
    await tick(w, 'kb00003c', false)
    expect(locks(w)).toEqual([
      ['import-pick-fragment', false],
      ['import-pick-kb00003c', true],
    ])
    expect(pulledTexts(w)).toEqual([['import-pulled-kb00003c', t('blueprintImport.pulledByFragment')]])
    await tick(w, 'fragment', false)
    expect(checklist(w)).toEqual([
      ['import-pick-fragment', false, false],
      ['import-pick-kb00003c', false, false],
    ])
  })

  it('leaves the fragment out when unchecked: no hint and nothing to place', async () => {
    workspace()
    const w = await opened(FRAGMENT)
    await tick(w, 'fragment', false)
    expect(has(w, 'import-fragment-hint')).toBe(false)
    await submit(w)
    expect(emittedResult(w)).toEqual({ keys: { kb00003c: emittedResult(w)?.keys.kb00003c }, folder: null, replaced: [], needsUpstream: [], placing: false })
    expect(activeImport(12)).toBeNull()
  })

  it('cannot import with nothing checked', async () => {
    const ws = workspace()
    const w = await opened(SUBS)
    expect(has(w, 'import-pick-nothing')).toBe(false)
    await tick(w, 'kb00001a', false)
    await tick(w, 'kb00002b', false)
    expect([w.get('[data-testid="import-pick-nothing"]').text(), canSubmit(w)]).toEqual([t('blueprintImport.pickNothing'), false])
    await submit(w)
    expect([subKeys(ws), w.emitted('imported')]).toEqual([[], undefined])
    await tick(w, 'kb00002b', true)
    expect([has(w, 'import-pick-nothing'), canSubmit(w)]).toEqual([false, true])
  })

  it('counts the fragment alone as something to import', async () => {
    workspace()
    const w = await opened({ ...FRAGMENT, blueprints: [], fragment: { event: 'message', graph: g([{ id: 'n1', kind: 'condition', ref: 'c1', pos: [0, 0], config: { expr: 'true' } }]) } })
    expect([checklist(w), has(w, 'import-pick-nothing'), canSubmit(w)]).toEqual([[['import-pick-fragment', true, false]], false, true])
    await tick(w, 'fragment', false)
    expect([has(w, 'import-pick-nothing'), canSubmit(w)]).toEqual([true, false])
  })

  it('lists only the KV keys of what is checked', async () => {
    workspace()
    const w = await opened(SUBS)
    expect(w.get('[data-testid="import-kv"]').findAll('li').length).toBe(2)
    await tick(w, 'kb00001a', false)
    expect(has(w, 'import-kv')).toBe(false)
  })

  it('asks about an earlier import only while that sub blueprint is checked', async () => {
    workspace()
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ imported: [{ bundle_key: 'kb00001a', id: 2, key: 'k3f9a2', name: '广告检测' }] })))
    const w = await opened(SUBS)
    expect([has(w, 'import-again'), canSubmit(w)]).toEqual([true, false])
    await tick(w, 'kb00001a', false)
    expect([has(w, 'import-again'), canSubmit(w)]).toEqual([false, true])
  })

  it('forgets replace once the one imported before is unchecked, still placing the fragment', async () => {
    const ws = workspace()
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ imported: [{ bundle_key: 'kb00005e', id: 3, key: 'k77xq1', name: '关键词回复' }] })))
    const w = await opened({ ...FRAGMENT, blueprints: [...FRAGMENT.blueprints!, { key: 'kb00005e', name: '另一张', description: '', graph: G_PLAIN }] })
    await w.get('[data-testid="import-again-replace"]').setValue(true)
    expect(w.get('[data-testid="import-fragment-hint"]').text()).toBe(t('blueprintImport.fragmentKept'))
    await tick(w, 'kb00005e', false)
    expect(w.get('[data-testid="import-fragment-hint"]').text()).toBe(t('blueprintImport.fragmentPlace', { n: 2 }))
    await submit(w)
    expect([Object.keys(emittedResult(w)?.keys ?? {}), emittedResult(w)?.placing, activeImport(12)?.bundle]).toEqual([['kb00003c'], true, ID])
    expect(ws.view.k77xq1).toEqual(COMMITTED.k77xq1)
  })
})

describe('room for the new sub blueprints', () => {
  it('says when the checked ones do not fit, refusing nothing until some are unchecked', async () => {
    workspace()
    const w = await opened({ ...PLAIN, blueprints: many(19) })
    expect([has(w, 'import-refusal'), canSubmit(w)]).toEqual([false, false])
    expect(w.get('[data-testid="import-crowd"]').text()).toBe(t('blueprintImport.crowd.picked', { n: 19, room: 18, limit: 20, folders: 0, folderLimit: 20 }))
    await tick(w, 'k0', false)
    expect([has(w, 'import-crowd'), canSubmit(w)]).toEqual([false, true])
  })

  it('counts the picked sub blueprints of a group bundle the same way', async () => {
    workspace()
    const w = await opened({ ...GROUP, blueprints: many(21) })
    expect([w.get('[data-testid="import-crowd"]').text(), canSubmit(w)]).toEqual([t('blueprintImport.crowd.picked', { n: 21, room: 18, limit: 20, folders: 1, folderLimit: 20 }), false])
    await tick(w, 'k0', false)
    await tick(w, 'k1', false)
    await tick(w, 'k2', false)
    expect([has(w, 'import-crowd'), canSubmit(w)]).toEqual([false, true])
  })

  it('does not count the ones that replace a sub blueprint imported before', async () => {
    workspace({ blueprint_limit: 3 })
    api.previewBlueprintImport.mockResolvedValue(ok(preview({ imported: [{ bundle_key: 'kb00001a', id: 2, key: 'k3f9a2', name: '广告检测' }] })))
    const w = await opened(SUBS)
    const crowded = t('blueprintImport.crowd.picked', { n: 2, room: 1, limit: 3, folders: 0, folderLimit: 20 })
    expect(w.get('[data-testid="import-crowd"]').text()).toBe(crowded)
    await w.get('[data-testid="import-again-replace"]').setValue(true)
    expect([has(w, 'import-crowd'), canSubmit(w)]).toEqual([false, true])
    await w.get('[data-testid="import-again-copy"]').setValue(true)
    expect([w.get('[data-testid="import-crowd"]').text(), canSubmit(w)]).toEqual([crowded, false])
  })
})
