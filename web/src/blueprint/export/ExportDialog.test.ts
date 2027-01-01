import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { i18n } from '../../i18n'
import type { BlueprintCommitRef, BlueprintList, Bundle, Graph } from '../../api/gen/types.gen'
import { STATIC } from '../../mock/static'
import { placeholders } from '../../testing/i18n'
import { useWorkspaceStore } from '../workspace'
import ExportDialog from './ExportDialog.vue'

const api = vi.hoisted(() => ({ exportBlueprints: vi.fn(), commitBlueprints: vi.fn(), listBlueprints: vi.fn(), getBlueprintCommit: vi.fn(), getBlueprintOptions: vi.fn() }))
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

placeholders({
  'blueprintExport.title.subs': [],
  'blueprintExport.title.fragment': [],
  'blueprintExport.title.group': [],
  'blueprintExport.desc': [],
  'blueprintExport.what.subs': ['names', 'n'],
  'blueprintExport.what.fragment': ['n'],
  'blueprintExport.what.group': ['n', 'folders'],
  'blueprintExport.commit': ['id'],
  'blueprintExport.never': [],
  'blueprintExport.dirty': ['id'],
  'blueprintExport.commitFirst': [],
  'blueprintExport.skippedSubs': ['names'],
  'blueprintExport.skippedNodes': ['n'],
  'blueprintExport.prefix': [],
  'blueprintExport.prefixPlaceholder': [],
  'blueprintExport.prefixBad': [],
  'blueprintExport.prefixHint': [],
  'blueprintExport.submit': [],
  'blueprintExport.error.eventMixed': ['name'],
  'blueprintExport.error.outsideVar': ['field', 'name', 'refs'],
  'blueprintExport.error.outsideVarBare': ['field', 'name'],
  'blueprintExport.error.kvKey': ['blueprint', 'field', 'name', 'problem'],
  'blueprintExport.error.prefix': ['problem'],
  'blueprintExport.error.gone': ['id'],
  'blueprintExport.error.failed': [],
  'blueprintExport.reason.invalid_input': ['n'],
  'blueprintExport.reason.fragment_events': ['n'],
  'blueprintExport.reason.fragment_outside_vars': ['n'],
  'blueprintExport.reason.kv_prefix_invalid': ['n'],
})

const SEP = t('blueprintTerms.listSep')

// 提交 41 的主蓝图：消息 → n1（快捷判断 c1）→ n2（决策 d1）→ n3（发消息 a1，读 c1、d1、call1）；m2（调用 call1）
const MAIN: Graph = {
  schema: 4,
  nodes: ([
    { id: 'message', kind: 'event_source', pos: [0, 0], config: { enrich: {} } },
    { id: 'n1', kind: 'condition', name: '有链接', ref: 'c1', pos: [240, 0], config: { expr: 'evt.message.text != ""' } },
    { id: 'n2', kind: 'decision', name: '判断广告', ref: 'd1', pos: [480, 0], config: { questions: [] } },
    { id: 'n3', kind: 'send_message', name: '发提醒', ref: 'a1', pos: [720, 0], config: { text: '{{ d1.answer }} {{ c1 }} {{ call1.out }} {{ d1.reason }}' } },
    { id: 'm2', kind: 'call_blueprint', name: '调广告检测', ref: 'call1', pos: [720, 200], config: { blueprint: 'k3f9a2' } },
    { id: 'kvm', kind: 'kv_read', name: '读计数', ref: 'kvdb1', pos: [960, 0], config: { op: 'get', key: 'hits' } },
  ] as unknown[]) as Graph['nodes'],
  edges: [],
}
const AD: Graph = { schema: 4, nodes: ([{ id: 'kv1', kind: 'kv_write', name: '记次数', ref: 'kvdb1', pos: [0, 0], config: { op: 'incr', key: 'ad:hits', amount: '1' } }] as unknown[]) as Graph['nodes'], edges: [] }
const PLAIN: Graph = { schema: 4, nodes: [], edges: [] }

const BUNDLE: Bundle = { format: 'madoumaki.blueprints', version: 2, id: 'Q6RZ3WJ7KDN2XYMBTAHLVFPSGE', kind: 'subs', blueprints: [{ key: 'k3f9a2', name: '广告检测', description: '', graph: AD }] }

function ref(id: number): BlueprintCommitRef {
  return { id, changed: ['k3f9a2'], committed_by: { telegram_id: 1, display_name: 'Alice' }, created_at: '2026-12-30T10:00:00Z' }
}

function list(): BlueprintList {
  return { head: ref(45), blueprint_count: 2, blueprint_limit: 20, blueprint_limit_custom: false, blueprints: [], bypasses: [], folder_limit: 20, folders: [{ key: 'f1', name: '反垃圾' }], main_disabled: false }
}

let pinia: Pinia

// 工作区从提交 41 开始，服务器上的 head 已经是 45（别人后来又提交过）
function workspace(opts: { base?: number | null } = {}) {
  const ws = useWorkspaceStore()
  ws.groupId = 12
  ws.userId = 7
  ws.status = 'ready'
  ws.base = opts.base === undefined ? 41 : opts.base
  ws.head = ref(45)
  ws.options = STATIC.blueprint_options
  ws.list = list()
  ws.committed = {
    main: { name: '主蓝图', folder: null, graph: MAIN },
    k3f9a2: { name: '广告检测', folder: 'f1', graph: AD },
    k77xq1: { name: '关键词回复', folder: null, graph: PLAIN },
  }
  ws.committedFolders = { f1: '反垃圾' }
  ws.folders = { f1: '反垃圾' }
  return ws
}

// 没提交过的：子蓝图「草稿」和主蓝图上的节点 nnew
function uncommitted(ws: ReturnType<typeof useWorkspaceStore>) {
  ws.setBlueprint('knew0001', { name: '草稿', folder: null, graph: PLAIN })
  ws.setGraph('main', { ...MAIN, nodes: [...MAIN.nodes!, { id: 'nnew', kind: 'stop', ref: 's1', pos: [0, 400] }] })
}

function ok(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

function fail(status: number, reason: string | null, errors: { location: string; message: string }[] = []) {
  const headers: Record<string, string> = reason ? { 'X-Madoumaki-Reason': reason } : {}
  return { data: undefined, error: { status, errors }, response: new Response(null, { status, headers }) }
}

const save = vi.fn<(name: string, data: unknown) => void>()

type Props = { kind: 'subs' | 'fragment' | 'group'; blueprints?: string[]; nodes?: string[]; commitable?: boolean; save?: (name: string, data: unknown) => void }

async function mountDialog(props: Props) {
  const w = mount(ExportDialog, {
    props: { show: false, save, 'onUpdate:show': (v: boolean) => w.setProps({ show: v }), ...props },
    global: { plugins: [i18n, pinia], stubs: { NModal: Show, Modal: Show } },
  })
  await w.setProps({ show: true })
  return w
}
type Wrapper = Awaited<ReturnType<typeof mountDialog>>

const has = (w: Wrapper, id: string) => w.find(`[data-testid="${id}"]`).exists()
const text = (w: Wrapper, id: string) => w.get(`[data-testid="${id}"]`).text()
const canExport = (w: Wrapper) => w.get('[data-testid="export-bundle-submit"]').attributes('disabled') === undefined
const body = () => (api.exportBlueprints.mock.calls as unknown[][]).map((c) => c[0])

async function submit(w: Wrapper) {
  await w.get('form').trigger('submit')
  await flushPromises()
}

enableAutoUnmount(afterEach)

beforeEach(() => {
  pinia = createPinia()
  setActivePinia(pinia)
  localStorage.clear()
  api.exportBlueprints.mockReset().mockResolvedValue(ok(BUNDLE))
  save.mockReset()
})

describe('what is asked for', () => {
  it('exports the picked sub blueprints of the base commit, not the head, leaving out the uncommitted ones', async () => {
    const ws = workspace()
    uncommitted(ws)
    const w = await mountDialog({ kind: 'subs', blueprints: ['k3f9a2', 'knew0001', 'k77xq1'] })
    expect(text(w, 'export-bundle-what')).toBe(t('blueprintExport.what.subs', { names: `广告检测${SEP}关键词回复`, n: 2 }))
    expect(text(w, 'export-bundle-skipped')).toBe(t('blueprintExport.skippedSubs', { names: '草稿' }))
    await submit(w)
    expect(body()).toEqual([{ path: { group_id: 12 }, body: { commit: 41, kind: 'subs', blueprints: ['k3f9a2', 'k77xq1'] } }])
    expect(save.mock.calls).toEqual([['madoumaki-bundle-g12-c41-subs', BUNDLE]])
    expect([w.props('show'), w.emitted('exported')]).toEqual([false, [[]]])
  })

  it('exports the committed ones of the picked nodes as a fragment', async () => {
    const ws = workspace()
    uncommitted(ws)
    const w = await mountDialog({ kind: 'fragment', nodes: ['n1', 'nnew', 'n2'] })
    expect(text(w, 'export-bundle-what')).toBe(t('blueprintExport.what.fragment', { n: 2 }))
    expect(text(w, 'export-bundle-skipped')).toBe(t('blueprintExport.skippedNodes', { n: 1 }))
    await submit(w)
    expect(body()).toEqual([{ path: { group_id: 12 }, body: { commit: 41, kind: 'fragment', nodes: ['n1', 'n2'] } }])
    expect(save.mock.calls).toEqual([['madoumaki-bundle-g12-c41-fragment', BUNDLE]])
  })

  it('exports the whole group with nothing else in the body', async () => {
    workspace()
    const w = await mountDialog({ kind: 'group' })
    expect(text(w, 'export-bundle-what')).toBe(t('blueprintExport.what.group', { n: 2, folders: 1 }))
    expect(has(w, 'export-bundle-skipped')).toBe(false)
    await submit(w)
    expect(body()).toEqual([{ path: { group_id: 12 }, body: { commit: 41, kind: 'group' } }])
    expect(save.mock.calls).toEqual([['madoumaki-bundle-g12-c41-group', BUNDLE]])
  })

  it('downloads the bundle as madoumaki-bundle-g<group>-c<commit>-<kind>.madoumaki.json without a save given', async () => {
    workspace()
    const names: string[] = []
    Object.assign(URL, { createObjectURL: vi.fn(() => 'blob:bundle'), revokeObjectURL: vi.fn() })
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      names.push(this.download)
    })
    const w = await mountDialog({ kind: 'fragment', nodes: ['n1'], save: undefined })
    await submit(w)
    expect(names).toEqual(['madoumaki-bundle-g12-c41-fragment.madoumaki.json'])
    click.mockRestore()
  })

  it('cannot export sub blueprints or nodes none of which were ever committed', async () => {
    const ws = workspace()
    uncommitted(ws)
    expect(canExport(await mountDialog({ kind: 'subs', blueprints: ['knew0001'] }))).toBe(false)
    expect(canExport(await mountDialog({ kind: 'fragment', nodes: ['nnew'] }))).toBe(false)
    expect(canExport(await mountDialog({ kind: 'subs', blueprints: ['k77xq1'] }))).toBe(true)
  })
})

describe('the KV key prefix', () => {
  it('sends a prefix given', async () => {
    workspace()
    const w = await mountDialog({ kind: 'group' })
    await w.get('[data-testid="export-bundle-prefix"]').setValue('antispam:')
    await submit(w)
    expect(body()).toEqual([{ path: { group_id: 12 }, body: { commit: 41, kind: 'group', kv_prefix: 'antispam:' } }])
  })

  it('takes 64 characters and refuses 65', async () => {
    workspace()
    const w = await mountDialog({ kind: 'group' })
    const input = w.get('[data-testid="export-bundle-prefix"]')
    await input.setValue('字'.repeat(64))
    expect([canExport(w), input.attributes('aria-invalid')]).toEqual([true, undefined])
    await input.setValue('字'.repeat(65))
    expect([canExport(w), input.attributes('aria-invalid')]).toEqual([false, 'true'])
    expect(w.get('[role="alert"]').text()).toBe(t('blueprintExport.prefixBad'))
    await submit(w)
    expect(body()).toEqual([])
  })

  it('refuses whitespace anywhere in it', async () => {
    workspace()
    const w = await mountDialog({ kind: 'group' })
    const input = w.get('[data-testid="export-bundle-prefix"]')
    const states: boolean[] = []
    for (const v of ['anti spam:', 'antispam: ', '\tantispam:', 'anti\u3000spam']) {
      await input.setValue(v)
      states.push(canExport(w))
    }
    expect(states).toEqual([false, false, false, false])
  })
})

describe('which commit', () => {
  it('names the base commit it exports', async () => {
    workspace()
    const w = await mountDialog({ kind: 'group' })
    expect([text(w, 'export-bundle-commit'), has(w, 'export-bundle-never'), canExport(w)]).toEqual([t('blueprintExport.commit', { id: 41 }), false, true])
  })

  it('cannot export when nothing was ever committed', async () => {
    workspace({ base: null })
    const w = await mountDialog({ kind: 'group' })
    expect([text(w, 'export-bundle-never'), has(w, 'export-bundle-commit'), canExport(w)]).toEqual([t('blueprintExport.never'), false, false])
    await submit(w)
    expect(body()).toEqual([])
  })

  it('says uncommitted changes are left out, offering to commit first in the editor', async () => {
    const ws = workspace()
    uncommitted(ws)
    const w = await mountDialog({ kind: 'group', commitable: true })
    expect(w.get('[data-testid="export-bundle-dirty"] span').text()).toBe(t('blueprintExport.dirty', { id: 41 }))
    await w.get('[data-testid="export-bundle-commit-first"]').trigger('click')
    expect([w.emitted('commit'), w.props('show'), body()]).toEqual([[[]], false, []])
  })

  it('offers no commit button where the user cannot commit', async () => {
    const ws = workspace()
    uncommitted(ws)
    const w = await mountDialog({ kind: 'group' })
    expect([has(w, 'export-bundle-dirty'), has(w, 'export-bundle-commit-first')]).toEqual([true, false])
  })

  it('says nothing about changes when there are none', async () => {
    workspace()
    const w = await mountDialog({ kind: 'group', commitable: true })
    expect(has(w, 'export-bundle-dirty')).toBe(false)
  })
})

describe('when the export is refused', () => {
  async function refused(props: Props, reply: ReturnType<typeof fail>) {
    workspace()
    api.exportBlueprints.mockResolvedValue(reply)
    const w = await mountDialog(props)
    await submit(w)
    return w
  }
  const problems = (w: Wrapper) => w.findAll('[data-testid^="export-bundle-problem-"]').map((li) => [li.attributes('data-testid'), li.text()])

  it('names the node off the event of the others', async () => {
    const w = await refused({ kind: 'fragment', nodes: ['n1', 'n2'] }, fail(422, 'fragment_events', [{ location: 'nodes/n2', message: 'event_mixed' }]))
    expect(w.get('[data-testid="export-bundle-error"] > div > span').text()).toBe(t('blueprintExport.reason.fragment_events', { n: 1 }))
    expect(problems(w)).toEqual([['export-bundle-problem-0', t('blueprintExport.error.eventMixed', { name: '判断广告' })]])
    expect([save.mock.calls, w.props('show')]).toEqual([[], true])
  })

  it('names the node, the field and the variables of nodes outside the selection it reads', async () => {
    const w = await refused(
      { kind: 'fragment', nodes: ['n1', 'n3'] },
      fail(422, 'fragment_outside_vars', [
        { location: 'nodes/n3/config/text', message: 'outside_var' },
        { location: 'nodes/n1/config/expr', message: 'outside_var' },
      ]),
    )
    expect(w.get('[data-testid="export-bundle-error"] > div > span').text()).toBe(t('blueprintExport.reason.fragment_outside_vars', { n: 2 }))
    expect(problems(w)).toEqual([
      ['export-bundle-problem-0', t('blueprintExport.error.outsideVar', { name: '发提醒', field: 'text', refs: `d1${SEP}call1` })],
      ['export-bundle-problem-1', t('blueprintExport.error.outsideVarBare', { name: '有链接', field: 'expr' })],
    ])
  })

  it('names the blueprint, node, field and problem of a KV key the prefix breaks', async () => {
    const w = await refused(
      { kind: 'group' },
      fail(422, 'kv_prefix_invalid', [
        { location: 'blueprints/k3f9a2/nodes/kv1/config/key', message: 'kv_too_large' },
        { location: 'blueprints/main/nodes/kvm/config/key', message: 'kv_key_invalid' },
      ]),
    )
    expect(w.get('[data-testid="export-bundle-error"] > div > span').text()).toBe(t('blueprintExport.reason.kv_prefix_invalid', { n: 2 }))
    expect(problems(w)).toEqual([
      ['export-bundle-problem-0', t('blueprintExport.error.kvKey', { blueprint: '广告检测', name: '记次数', field: 'key', problem: t('graphError.kv_too_large') })],
      ['export-bundle-problem-1', t('blueprintExport.error.kvKey', { blueprint: t('blueprintEditor.mainName'), name: '读计数', field: 'key', problem: t('graphError.kv_key_invalid') })],
    ])
  })

  it('says what is wrong with the prefix', async () => {
    const w = await refused({ kind: 'group' }, fail(422, 'invalid_input', [{ location: 'body.kv_prefix', message: 'invalid_chars' }]))
    expect(w.get('[data-testid="export-bundle-error"] > div > span').text()).toBe(t('blueprintExport.reason.invalid_input', { n: 1 }))
    expect(problems(w)).toEqual([['export-bundle-problem-0', t('blueprintExport.error.prefix', { problem: t('graphError.invalid_chars') })]])
  })

  it.each([404, 410])('says the commit is gone on %i', async (status) => {
    const w = await refused({ kind: 'group' }, fail(status, null))
    expect(text(w, 'export-bundle-error')).toBe(t('blueprintExport.error.gone', { id: 41 }))
    expect([problems(w), save.mock.calls, w.props('show')]).toEqual([[], [], true])
  })

  it('says the export failed when the request does not get through', async () => {
    workspace()
    api.exportBlueprints.mockRejectedValue(new TypeError('Failed to fetch'))
    const w = await mountDialog({ kind: 'group' })
    await submit(w)
    expect(text(w, 'export-bundle-error')).toBe(t('blueprintExport.error.failed'))
  })

  it('clears the refusal when opened again', async () => {
    const w = await refused({ kind: 'group' }, fail(404, null))
    await w.setProps({ show: false })
    await w.setProps({ show: true })
    expect(has(w, 'export-bundle-error')).toBe(false)
  })
})
