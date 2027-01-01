import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { i18n } from '../../i18n'
import type { BlueprintCommitDetail, BlueprintCommitDiff, BlueprintCommitRef, Graph } from '../../api/gen/types.gen'
import { placeholders } from '../../testing/i18n'
import CommitDiff from './CommitDiff.vue'

const api = vi.hoisted(() => ({ diffBlueprintCommit: vi.fn(), getBlueprintCommit: vi.fn() }))
vi.mock('../../api/gen/sdk.gen', () => api)

const t = (key: string, named: Record<string, unknown> = {}) => i18n.global.t(key, named)

placeholders({
  'blueprintHistory.diff.gone': [],
  'blueprintHistory.diff.failed': [],
  'blueprintHistory.diff.empty': [],
  'blueprintHistory.diff.parentGone': [],
  'blueprintHistory.diff.first': [],
  'blueprintHistory.diff.against': ['id'],
  'blueprintHistory.diff.none': [],
  'blueprintHistory.diff.folders': [],
  'blueprintHistory.diff.moved': [],
  'blueprintHistory.diff.reordered': [],
  'blueprintHistory.diff.edgeFrom': ['name', 'port'],
  'blueprintHistory.diff.change.added': [],
  'blueprintHistory.diff.change.removed': [],
  'blueprintHistory.diff.change.changed': [],
  'blueprintHistory.diff.field.name': [],
  'blueprintHistory.diff.field.description': [],
  'blueprintHistory.diff.field.folder': [],
  'blueprintHistory.diff.field.pos': [],
  'blueprintHistory.diff.field.ref': [],
})

type GraphNode = NonNullable<Graph['nodes']>[number]

const SWITCH = {
  id: 'sw',
  kind: 'switch',
  name: '分流',
  ref: 'sw1',
  pos: [0, 320],
  config: { branches: [{ id: 'bhelp', name: '/help', expr: 'true' }] },
}

// 上一个提交 50 的主蓝图：k1 还叫 money，x1 还在
const MAIN_BEFORE: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', name: '消息源', pos: [0, 0], config: { enrich: {} } },
    { id: 'k1', kind: 'decision', name: 'money', ref: 'd1', pos: [240, 0], config: {} },
    { id: 'r1', kind: 'record_sink', name: 'record', ref: 'r1', pos: [480, 0], config: { image_storage: 'metadata' } },
    { id: 'x1', kind: 'kick', name: '踢人', ref: 'x1', pos: [480, 160], config: {} },
    SWITCH,
  ] as unknown as GraphNode[],
  edges: [
    { from: 'message', port: 'out', to: 'k1' },
    { from: 'k1', port: 'out', to: 'x1' },
  ],
}

// 这次提交 51：k1 改名 cash，r1 挪了位置，x1 删了，加了 n2
const MAIN_AFTER: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', name: '消息源', pos: [0, 0], config: { enrich: {} } },
    { id: 'k1', kind: 'decision', name: 'cash', ref: 'd1', pos: [260, 0], config: {} },
    { id: 'r1', kind: 'record_sink', name: 'record', ref: 'r1', pos: [500, 0], config: { image_storage: 'metadata' } },
    { id: 'n2', kind: 'send_message', name: '提醒', ref: 'n2', pos: [480, 320], config: {} },
    SWITCH,
  ] as unknown as GraphNode[],
  edges: [
    { from: 'message', port: 'out', to: 'r1' },
    { from: 'sw', port: 'bhelp', to: 'n2' },
  ],
}

const EMPTY: Graph = { schema: 4, nodes: [], edges: [] }

function ref(id: number): BlueprintCommitRef {
  return { id, changed: ['main'], committed_by: { telegram_id: 1, display_name: 'Alice' }, created_at: '2026-12-30T10:00:00Z' }
}

function detail(id: number): BlueprintCommitDetail {
  const after = id === 51
  return {
    commit: ref(id),
    folders: after ? [{ key: 'f1', name: '过滤器' }, { key: 'f2', name: '欢迎' }] : [{ key: 'f1', name: '过滤' }, { key: 'f3', name: '旧夹' }],
    blueprints: [
      { id: 1, key: 'main', name: '', folder: null, is_main: true, version: 1, graph: after ? MAIN_AFTER : MAIN_BEFORE },
      { id: 2, key: 'spam', name: after ? 'ad-check v2' : 'ad-check', folder: 'f1', is_main: false, version: 1, graph: EMPTY },
      ...(after
        ? [{ id: 4, key: 'new1', name: 'brand new', folder: null, is_main: false, version: 1, graph: EMPTY }]
        : [{ id: 3, key: 'old', name: 'old one', folder: null, is_main: false, version: 1, graph: EMPTY }]),
    ],
  }
}

const DIFF: BlueprintCommitDiff = {
  commit: ref(51),
  parent: 50,
  parent_gone: false,
  folders: [
    { key: 'f1', change: 'changed', before: '过滤', after: '过滤器' },
    { key: 'f2', change: 'added', before: null, after: '欢迎' },
    { key: 'f3', change: 'removed', before: '旧夹', after: null },
  ],
  blueprints: [
    { key: 'spam', change: 'changed', fields: [{ field: 'name', before: 'ad-check', after: 'ad-check v2' }], nodes: null, edges: null },
    { key: 'old', change: 'removed', fields: null, nodes: null, edges: null },
    {
      key: 'main',
      change: 'changed',
      fields: [{ field: 'description', before: '', after: '删广告' }],
      nodes: [
        {
          id: 'k1',
          kind: 'decision',
          change: 'changed',
          fields: [
            { field: 'name', before: 'money', after: 'cash' },
            { field: 'pos', position: true, before: [240, 0], after: [260, 0] },
            { field: 'config/labels', before: ['广告'], after: ['广告', '引流'] },
          ],
        },
        { id: 'r1', kind: 'record_sink', change: 'changed', fields: [{ field: 'pos', position: true, before: [480, 0], after: [500, 0] }] },
        { id: 'x1', kind: 'kick', change: 'removed', fields: null },
        { id: 'n2', kind: 'send_message', change: 'added', fields: null },
        { id: 'sw', kind: 'switch', change: 'changed', fields: [{ field: 'config/branches', order: true }] },
      ],
      edges: [
        { from: 'message', port: 'out', change: 'changed', before: 'k1', after: 'r1' },
        { from: 'sw', port: 'bhelp', change: 'added', before: null, after: 'n2' },
        { from: 'k1', port: 'out', change: 'removed', before: 'x1', after: null },
      ],
    },
    { key: 'new1', change: 'added', fields: null, nodes: null, edges: null },
  ],
}

function ok(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

function fail(status: number) {
  return { data: undefined, error: { status }, response: new Response(null, { status }) }
}

async function mountDiff(commitId = 51) {
  const w = mount(CommitDiff, { props: { groupId: 12, commitId }, global: { plugins: [i18n] } })
  await flushPromises()
  return w
}

type Wrapper = Awaited<ReturnType<typeof mountDiff>>

const change = (w: Wrapper, testid: string) => {
  const row = w.get(`[data-testid="${testid}"]`)
  return [row.get('s').text(), row.get('b').text()]
}

enableAutoUnmount(afterEach)

describe('CommitDiff', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
    for (const fn of Object.values(api)) fn.mockReset()
    api.diffBlueprintCommit.mockResolvedValue(ok(DIFF))
    api.getBlueprintCommit.mockImplementation(({ path }: { path: { commit_id: number } }) => Promise.resolve(ok(detail(path.commit_id))))
  })

  describe('against what', () => {
    it('loads the diff of the commit and both commits for the names', async () => {
      const w = await mountDiff()
      expect(api.diffBlueprintCommit.mock.calls).toEqual([[{ path: { group_id: 12, commit_id: 51 } }]])
      expect(api.getBlueprintCommit.mock.calls.map((c) => (c[0] as { path: { commit_id: number } }).path.commit_id).sort()).toEqual([50, 51])
      expect(w.get('[data-testid="commit-diff-against"]').text()).toBe(t('blueprintHistory.diff.against', { id: 50 }))
    })

    it('says a first commit has nothing before it, and does not ask for a parent', async () => {
      api.diffBlueprintCommit.mockResolvedValue(ok({ ...DIFF, parent: null, folders: [], blueprints: [{ key: 'main', change: 'added', fields: null, nodes: null, edges: null }] }))
      const w = await mountDiff()
      expect(w.get('[data-testid="commit-diff-against"]').text()).toBe(t('blueprintHistory.diff.first'))
      expect(api.getBlueprintCommit.mock.calls).toEqual([[{ path: { group_id: 12, commit_id: 51 } }]])
    })

    it('says the parent was cleaned up, does not ask for it, and names a removed node by kind and ID', async () => {
      api.diffBlueprintCommit.mockResolvedValue(ok({ ...DIFF, parent_gone: true }))
      const w = await mountDiff()
      expect(w.get('[data-testid="commit-diff-against"]').text()).toBe(t('blueprintHistory.diff.parentGone'))
      expect(api.getBlueprintCommit.mock.calls).toEqual([[{ path: { group_id: 12, commit_id: 51 } }]])
      expect(w.get('[data-testid="commit-diff-node-main-x1"] .cdf-node-name').text()).toBe(`${t('blueprintTerms.kind.kick')} x1`)
    })

    it('says so when the commit has no change against its parent', async () => {
      api.diffBlueprintCommit.mockResolvedValue(ok({ ...DIFF, folders: [], blueprints: [] }))
      const w = await mountDiff()
      expect(w.get('[data-testid="commit-diff-empty"]').text()).toBe(t('blueprintHistory.diff.none'))
    })

    it('is not empty when only the folder tree changed', async () => {
      api.diffBlueprintCommit.mockResolvedValue(ok({ ...DIFF, blueprints: [] }))
      const w = await mountDiff()
      expect(w.find('[data-testid="commit-diff-empty"]').exists()).toBe(false)
      expect(w.find('[data-testid="commit-diff-folders"]').exists()).toBe(true)
    })

    it('loads again for another commit', async () => {
      const w = await mountDiff()
      await w.setProps({ commitId: 50 })
      await flushPromises()
      expect(api.diffBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 50 } })
    })
  })

  describe('failures', () => {
    it.each([
      [404, 'blueprintHistory.diff.gone'],
      [503, 'common.unavailable'],
      [500, 'blueprintHistory.diff.failed'],
    ])('says why on %i and shows no diff', async (status, key) => {
      api.diffBlueprintCommit.mockResolvedValue(fail(status))
      const w = await mountDiff()
      expect(w.get('[data-testid="commit-diff-error"]').text()).toBe(t(key))
      expect(w.find('[data-testid="commit-diff-against"]').exists()).toBe(false)
    })

    it('still shows the diff by IDs when the commits for the names cannot be loaded', async () => {
      api.getBlueprintCommit.mockResolvedValue(fail(500))
      const w = await mountDiff()
      expect(w.find('[data-testid="commit-diff-error"]').exists()).toBe(false)
      expect(w.get('[data-testid="commit-diff-node-main-k1"] .cdf-node-name').text()).toBe(`${t('blueprintTerms.kind.decision')} k1`)
      expect(w.get('[data-testid="commit-diff-bp-spam"] .cdf-bp-name').text()).toBe('spam')
    })
  })

  describe('folders', () => {
    it('shows renamed, added and removed folders', async () => {
      const w = await mountDiff()
      expect(change(w, 'commit-diff-folder-f1')).toEqual(['过滤', '过滤器'])
      expect(w.get('[data-testid="commit-diff-folder-f2"]').text()).toBe('欢迎')
      expect(w.get('[data-testid="commit-diff-folder-f2"]').classes()).toContain('added')
      expect(w.get('[data-testid="commit-diff-folder-f3"]').text()).toBe('旧夹')
      expect(w.get('[data-testid="commit-diff-folder-f3"]').classes()).toContain('removed')
    })
  })

  describe('blueprints', () => {
    it('lists the main blueprint first, then the rest by name, each with how it changed', async () => {
      const w = await mountDiff()
      expect(w.findAll('[data-testid^="commit-diff-bp-"].cdf-bp').map((s) => [s.attributes('data-testid'), s.get('.cdf-bp-name').text(), s.get('.cdf-bp-head .badge').text()])).toEqual([
        ['commit-diff-bp-main', t('blueprintEditor.mainName'), t('blueprintHistory.diff.change.changed')],
        ['commit-diff-bp-spam', 'ad-check v2', t('blueprintHistory.diff.change.changed')],
        ['commit-diff-bp-new1', 'brand new', t('blueprintHistory.diff.change.added')],
        ['commit-diff-bp-old', 'old one', t('blueprintHistory.diff.change.removed')],
      ])
    })

    it('shows a renamed blueprint with the old name struck out and the new one after', async () => {
      const w = await mountDiff()
      expect(change(w, 'commit-diff-bp-spam-field-name')).toEqual(['ad-check', 'ad-check v2'])
      expect(w.get('[data-testid="commit-diff-bp-spam-field-name"] .cdf-field').text()).toBe(t('blueprintHistory.diff.field.name'))
    })

    it('shows an empty value as empty', async () => {
      const w = await mountDiff()
      expect(change(w, 'commit-diff-bp-main-field-description')).toEqual([t('blueprintHistory.diff.empty'), '删广告'])
    })
  })

  describe('nodes', () => {
    it('marks added and removed nodes, naming a removed one from the commit before', async () => {
      const w = await mountDiff()
      const added = w.get('[data-testid="commit-diff-node-main-n2"]')
      expect([added.get('.cdf-node-name').text(), added.get('.badge').text()]).toEqual(['提醒', t('blueprintHistory.diff.change.added')])
      const removed = w.get('[data-testid="commit-diff-node-main-x1"]')
      expect([removed.get('.cdf-node-name').text(), removed.get('.badge').text()]).toEqual(['踢人', t('blueprintHistory.diff.change.removed')])
    })

    it('shows each changed field before and after, by its new name, leaving the move out', async () => {
      const w = await mountDiff()
      expect(w.get('[data-testid="commit-diff-node-main-k1"] .cdf-node-name').text()).toBe('cash')
      expect(w.findAll('[data-testid^="commit-diff-node-main-k1-field-"]').map((f) => f.attributes('data-testid'))).toEqual([
        'commit-diff-node-main-k1-field-name',
        'commit-diff-node-main-k1-field-config/labels',
      ])
      expect(change(w, 'commit-diff-node-main-k1-field-name')).toEqual(['money', 'cash'])
      expect(change(w, 'commit-diff-node-main-k1-field-config/labels')).toEqual(['["广告"]', '["广告","引流"]'])
      expect(w.get('[data-testid="commit-diff-node-main-k1-field-config/labels"] .cdf-field').text()).toBe('config/labels')
      expect(w.find('[data-testid="commit-diff-node-main-k1-moved"]').exists()).toBe(false)
    })

    it('says a node was only moved instead of listing its position', async () => {
      const w = await mountDiff()
      expect(w.get('[data-testid="commit-diff-node-main-r1-moved"]').text()).toBe(t('blueprintHistory.diff.moved'))
      expect(w.findAll('[data-testid^="commit-diff-node-main-r1-field-"]')).toEqual([])
      expect(w.get('[data-testid="commit-diff-node-main-r1"]').find('s').exists()).toBe(false)
    })

    it('says a list was only put in another order, without before and after', async () => {
      const w = await mountDiff()
      const row = w.get('[data-testid="commit-diff-node-main-sw-field-config/branches"]')
      expect(row.text()).toBe(`config/branches${t('blueprintHistory.diff.reordered')}`)
      expect(row.find('s').exists()).toBe(false)
    })

    it('cuts a long value short and keeps the whole of it on hover', async () => {
      const long = 'x'.repeat(81)
      api.diffBlueprintCommit.mockResolvedValue(
        ok({ ...DIFF, folders: [], blueprints: [{ key: 'main', change: 'changed', fields: null, edges: null, nodes: [{ id: 'k1', kind: 'decision', change: 'changed', fields: [{ field: 'description', before: 'x'.repeat(80), after: long }] }] }] }),
      )
      const w = await mountDiff()
      const row = w.get('[data-testid="commit-diff-node-main-k1-field-description"]')
      expect([row.get('s').text(), row.get('b').text()]).toEqual(['x'.repeat(80), `${'x'.repeat(80)}…`])
      expect(row.get('b').attributes('title')).toBe(long)
    })
  })

  describe('edges', () => {
    it('shows a line pointed elsewhere with the old target from the commit before and the new one from this commit', async () => {
      const w = await mountDiff()
      const row = w.get('[data-testid="commit-diff-edge-main-message-out"]')
      expect(row.get('.cdf-edge-from').text()).toBe(t('blueprintHistory.diff.edgeFrom', { name: '消息源', port: t('blueprintNode.execOut') }))
      expect([row.get('s').text(), row.get('b').text()]).toEqual(['money', 'record'])
    })

    it('names the branch of a switch the line leaves from, and marks an added line', async () => {
      const w = await mountDiff()
      const row = w.get('[data-testid="commit-diff-edge-main-sw-bhelp"]')
      expect(row.get('.cdf-edge-from').text()).toBe(t('blueprintHistory.diff.edgeFrom', { name: '分流', port: '/help' }))
      expect(row.get('.cdf-change').text()).toBe('→ 提醒')
      expect(row.find('s').exists()).toBe(false)
      expect(row.classes()).toContain('added')
    })

    it('strikes out a removed line to its old target', async () => {
      const w = await mountDiff()
      const row = w.get('[data-testid="commit-diff-edge-main-k1-out"]')
      expect(row.get('s').text()).toBe('→ 踢人')
      expect(row.find('b').exists()).toBe(false)
      expect(row.classes()).toContain('removed')
    })
  })
})
