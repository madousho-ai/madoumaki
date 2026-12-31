import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { i18n } from '../../i18n'
import type {
  BlueprintCommitDetail,
  BlueprintCommitRef,
  BlueprintCommitResult,
  BlueprintIssues,
  BlueprintList,
  BlueprintProblem,
  Graph,
} from '../../api/gen/types.gen'
import { STATIC } from '../../mock/static'
import { placeholders } from '../../testing/i18n'
import { conflictPlaceholders } from '../../testing/conflict'
import type { MergeConflictError } from '../../api/gen/types.gen'
import { useWorkspaceStore } from '../workspace'
import CommitDialog from './CommitDialog.vue'

const api = vi.hoisted(() => ({ commitBlueprints: vi.fn(), listBlueprints: vi.fn(), getBlueprintCommit: vi.fn(), getBlueprintOptions: vi.fn() }))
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
  'blueprintCommit.whereNode': ['name'],
  'blueprintCommit.whereEdge': ['name', 'port'],
  'blueprintCommit.whereSep': [],
  'blueprintCommit.rateLimited': [],
  'blueprintCommit.refusal.tooMany': [],
  'blueprintCommit.refusal.tooManyNodes': ['name', 'n'],
})

// 用户 7 在群 12 的工作区（data-model §3 的键）
const HEAD_KEY = 'rg.ws.7.12'

const MAIN_GRAPH: Graph = { schema: 4, nodes: [{ id: 'message', kind: 'event_source', name: '消息源', ref: '', pos: [0, 0], config: { enrich: {} } }], edges: [] }
const MAIN_EDITED: Graph = { ...MAIN_GRAPH, nodes: [{ ...MAIN_GRAPH.nodes![0], pos: [40, 0] }] }
const SPAM_GRAPH: Graph = { schema: 4, nodes: [{ id: 'l1', kind: 'add_labels', name: '标记', ref: 'l1', pos: [0, 0], config: { labels: ['广告'] } }], edges: [] }
const SPAM_EDITED: Graph = { schema: 4, nodes: [{ id: 'l1', kind: 'add_labels', name: '标记', ref: 'l1', pos: [0, 0], config: { labels: ['广告', '引流'] } }], edges: [] }

function ref(id: number): BlueprintCommitRef {
  return { id, changed: ['spam'], committed_by: { telegram_id: 1, display_name: 'Alice' }, created_at: '2026-12-30T10:00:00Z' }
}

function list(head: number): BlueprintList {
  return {
    head: ref(head),
    blueprint_count: 2,
    blueprint_limit: 20,
    blueprint_limit_custom: false,
    folder_limit: 20,
    folders: [{ key: 'f1', name: '过滤' }],
    bypasses: [],
    main_disabled: false,
    blueprints: [],
  }
}

function detail(id: number, spamName = 'ad-check'): BlueprintCommitDetail {
  return {
    commit: ref(id),
    folders: [{ key: 'f1', name: '过滤' }],
    blueprints: [
      { id: 1, key: 'main', name: '', folder: null, is_main: true, version: 1, graph: MAIN_GRAPH },
      { id: 2, key: 'spam', name: spamName, folder: 'f1', is_main: false, version: 1, graph: SPAM_GRAPH },
      { id: 3, key: 'hello', name: 'welcome', folder: null, is_main: false, version: 1, graph: MAIN_GRAPH },
    ],
  }
}

function ok(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

function fail(status: number, reason: string | null, body: unknown = { status }) {
  const headers: Record<string, string> = reason ? { 'X-Madoumaki-Reason': reason } : {}
  return { data: undefined, error: body, response: new Response(null, { status, headers }) }
}

function result(commit?: BlueprintCommitRef, turnedOff: BlueprintCommitResult['turned_off'] = {}): BlueprintCommitResult {
  return { ...(commit ? { commit } : {}), issues: {}, turned_off: turnedOff }
}

function issues(errors: BlueprintProblem[]): BlueprintIssues {
  return { errors, warnings: [], node_events: {}, scope: {} }
}

const problem = (n: number): BlueprintProblem => ({ code: 'ref_unknown', location: `nodes/c${n}/inputs/x`, param: `evt.p${n}` })
const problemText = (n: number) => t('graphError.ref_unknown', { param: `evt.p${n}` })
// 图里没有 c<n> 这个节点：位置退回写节点 ID
const problemLine = (n: number) => `${t('blueprintCommit.whereNode', { name: `c${String(n)}` })}${t('blueprintCommit.whereSep')}${problemText(n)}`

let pinia: Pinia

// 浏览器里存着：从提交 42 开始，改了 spam、删了 hello；载入后再改主蓝图
async function workspace(opts: { changes?: boolean } = {}) {
  if (opts.changes !== false) {
    localStorage.setItem(HEAD_KEY, JSON.stringify({ v: 1, base: 42, folders: null, deleted: ['hello'], conflicts: [] }))
    localStorage.setItem(`${HEAD_KEY}.spam`, JSON.stringify({ name: 'ad-check', folder: 'f1', graph: SPAM_EDITED }))
  }
  const ws = useWorkspaceStore()
  await ws.load(12, 7)
  if (opts.changes !== false) ws.setGraph('main', MAIN_EDITED)
  return ws
}

function mountDialog(props: { errors?: Record<string, BlueprintProblem[]> } = {}) {
  const w = mount(CommitDialog, {
    props: { show: true, 'onUpdate:show': (v: boolean) => w.setProps({ show: v }), ...props },
    global: { plugins: [i18n, pinia], stubs: { NModal: Show, Modal: Show } },
  })
  return w
}

type Wrapper = ReturnType<typeof mountDialog>

const submitButton = (w: Wrapper) => w.get('[data-testid="commit-submit"]')
const disabled = (w: Wrapper) => submitButton(w).attributes('disabled') !== undefined

async function submit(w: Wrapper) {
  await w.get('[data-testid="commit-form"]').trigger('submit')
  await flushPromises()
}

function deferred<T>() {
  let resolve!: (v: T) => void
  const promise = new Promise<T>((r) => {
    resolve = r
  })
  return { promise, resolve }
}

enableAutoUnmount(afterEach)

describe('CommitDialog', () => {
  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    localStorage.clear()
    i18n.global.locale.value = 'en'
    for (const fn of [...Object.values(api), ...Object.values(toast)]) fn.mockReset()
    api.listBlueprints.mockResolvedValue(ok(list(42)))
    api.getBlueprintOptions.mockResolvedValue(ok(STATIC.blueprint_options))
    api.getBlueprintCommit.mockImplementation(({ path }: { path: { commit_id: number } }) =>
      Promise.resolve(ok(path.commit_id === 43 ? detail(43, 'ad-check v2') : detail(path.commit_id))),
    )
  })

  describe('changes', () => {
    it('lists the main blueprint first, then the rest by name, marking the deleted one', async () => {
      await workspace()
      const w = mountDialog()
      expect(w.findAll('[data-testid^="commit-change-"]').map((li) => li.attributes('data-testid'))).toEqual([
        'commit-change-main',
        'commit-change-spam',
        'commit-change-hello',
      ])
      expect(w.get('[data-testid="commit-change-main"] .cd-name').text()).toBe(t('blueprintEditor.mainName'))
      expect(w.get('[data-testid="commit-change-spam"] .cd-name').text()).toBe('ad-check')
      expect(w.get('[data-testid="commit-change-hello"] .cd-name').text()).toBe('welcome')
      expect(w.get('[data-testid="commit-change-hello"] .badge').text()).toBe(t('blueprintCommit.deletedTag'))
      expect(w.findAll('[data-testid^="commit-change-"] .badge')).toHaveLength(1)
      expect(w.find('[data-testid="commit-none"]').exists()).toBe(false)
    })

    it('adds a folder row only when the folder tree differs from the base commit', async () => {
      const ws = await workspace()
      const w = mountDialog()
      expect(w.find('[data-testid="commit-change-folders"]').exists()).toBe(false)
      ws.setFolders({ f1: '过滤', f2: '欢迎' })
      await flushPromises()
      expect(w.get('[data-testid="commit-change-folders"]').text()).toBe(t('blueprintCommit.foldersChanged'))
      ws.setFolders({ f1: '过滤' })
      await flushPromises()
      expect(w.find('[data-testid="commit-change-folders"]').exists()).toBe(false)
    })

    it('can commit a workspace whose only change is the folder tree', async () => {
      const ws = await workspace({ changes: false })
      const w = mountDialog()
      expect(w.get('[data-testid="commit-none"]').text()).toBe(t('blueprintCommit.none'))
      expect(disabled(w)).toBe(true)
      ws.setFolders({ f1: '过滤器' })
      await flushPromises()
      expect(w.findAll('[data-testid^="commit-change-"]').map((li) => li.attributes('data-testid'))).toEqual(['commit-change-folders'])
      expect(disabled(w)).toBe(false)
    })

    it('does not send an empty workspace', async () => {
      await workspace({ changes: false })
      const w = mountDialog()
      expect(disabled(w)).toBe(true)
    })
  })

  describe('commit message', () => {
    it('counts the message in characters, not bytes or UTF-16 units', async () => {
      await workspace()
      const w = mountDialog()
      expect(w.get('[data-testid="commit-message-count"]').text()).toBe(t('blueprintEditor.descriptionCount', { n: 0, limit: 200 }))
      await w.get('[data-testid="commit-message"]').setValue('改了😀')
      expect(w.get('[data-testid="commit-message-count"]').text()).toBe(t('blueprintEditor.descriptionCount', { n: 3, limit: 200 }))
    })

    it('commits a message of exactly 200 characters, even when it is 201 UTF-16 units and 601 bytes', async () => {
      await workspace()
      api.commitBlueprints.mockResolvedValue(ok(result(ref(43)), 201))
      const w = mountDialog()
      const text = `${'字'.repeat(199)}😀`
      expect(text.length).toBe(201)
      await w.get('[data-testid="commit-message"]').setValue(text)
      expect(w.get('[data-testid="commit-message-count"]').text()).toBe(t('blueprintEditor.descriptionCount', { n: 200, limit: 200 }))
      expect(w.get('[data-testid="commit-message"]').attributes('aria-invalid')).toBeUndefined()
      expect(w.find('#commit-message-help.error').exists()).toBe(false)
      expect(disabled(w)).toBe(false)
      await submit(w)
      expect(api.commitBlueprints).toHaveBeenCalledTimes(1)
      expect(api.commitBlueprints.mock.calls[0][0].body.message).toBe(text)
    })

    it('refuses a message of 201 characters and does not send it', async () => {
      await workspace()
      const w = mountDialog()
      await w.get('[data-testid="commit-message"]').setValue(`${'字'.repeat(200)}😀`)
      expect(w.get('[data-testid="commit-message-count"]').text()).toBe(t('blueprintEditor.descriptionCount', { n: 201, limit: 200 }))
      expect(w.get('[data-testid="commit-message"]').attributes('aria-invalid')).toBe('true')
      expect(w.get('#commit-message-help').text()).toBe(t('blueprintCommit.messageTooLong', { n: 200 }))
      expect(disabled(w)).toBe(true)
      await submit(w)
      await w.get('[data-testid="commit-message"]').trigger('keydown', { key: 'Enter', ctrlKey: true })
      await flushPromises()
      expect(api.commitBlueprints).not.toHaveBeenCalled()
    })

    it('sends the workspace and the trimmed message', async () => {
      await workspace()
      api.commitBlueprints.mockResolvedValue(ok(result(ref(43)), 201))
      const w = mountDialog()
      await w.get('[data-testid="commit-message"]').setValue('  加了引流标签 \n')
      await submit(w)
      expect(api.commitBlueprints.mock.calls).toEqual([
        [
          {
            path: { group_id: 12 },
            body: {
              base: 42,
              blueprints: {
                spam: { name: 'ad-check', folder: 'f1', graph: SPAM_EDITED },
                main: { name: '', folder: null, graph: MAIN_EDITED },
              },
              deleted: ['hello'],
              folders: { f1: '过滤' },
              message: '加了引流标签',
            },
          },
        ],
      ])
    })
  })

  // 提交只检查改过的蓝图和主蓝图（graph.md §4「范围」）：没改过的子蓝图有错也不拦，对话框不能说「改好后才能提交」
  describe('check errors of blueprints the commit does not check', () => {
    async function mainOnly() {
      const ws = await workspace({ changes: false })
      ws.setGraph('main', MAIN_EDITED)
      return ws
    }

    it('does not say errors of an unchanged sub blueprint must be fixed first, and commits', async () => {
      await mainOnly()
      api.commitBlueprints.mockResolvedValue(ok(result(ref(43)), 201))
      const w = mountDialog({ errors: { hello: [problem(1)] } })
      await flushPromises()
      expect(w.text().includes(t('blueprintCommit.checkErrors', { n: 1 }))).toBe(false)
      expect(disabled(w)).toBe(false)
      await submit(w)
      expect(Object.keys((api.commitBlueprints.mock.calls[0][0] as { body: { blueprints: object } }).body.blueprints)).toEqual(['main'])
      expect(w.emitted('update:show')).toEqual([[false]])
    })

    it('says errors of the main blueprint must be fixed first', async () => {
      await mainOnly()
      const w = mountDialog({ errors: { main: [problem(2)] } })
      await flushPromises()
      expect(w.get('[data-testid="commit-problems"] .cd-warn').text()).toBe(t('blueprintCommit.checkErrors', { n: 1 }))
    })

    it('says errors of a changed sub blueprint must be fixed first', async () => {
      await workspace()
      const w = mountDialog({ errors: { spam: [problem(3)] } })
      await flushPromises()
      expect(w.get('[data-testid="commit-problems"] .cd-warn').text()).toBe(t('blueprintCommit.checkErrors', { n: 1 }))
    })
  })

  describe('201 created', () => {
    it('adopts the new commit as the base, clears the changes and emits committed', async () => {
      const ws = await workspace()
      expect(localStorage.getItem(HEAD_KEY)).not.toBe(null)
      api.commitBlueprints.mockResolvedValue(ok(result(ref(43), { spam: [{ field: 'images', node_id: 'l1' }], main: null }), 201))
      const w = mountDialog()
      await w.get('[data-testid="commit-message"]').setValue('x')
      await submit(w)

      expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 43 } })
      expect(api.listBlueprints).toHaveBeenCalledTimes(1)
      expect(ws.base).toBe(43)
      expect(ws.head?.id).toBe(43)
      expect(ws.changedKeys).toEqual([])
      expect(ws.dirty).toBe(false)
      expect(ws.committed.spam.name).toBe('ad-check v2')
      expect(localStorage.getItem(HEAD_KEY)).toBe(null)
      expect(localStorage.getItem(`${HEAD_KEY}.spam`)).toBe(null)

      expect(toast.success.mock.calls).toEqual([[t('blueprintCommit.done')]])
      expect(toast.info).not.toHaveBeenCalled()
      expect(w.emitted('committed')).toEqual([[{ commit: ref(43), turnedOff: { spam: [{ field: 'images', node_id: 'l1' }], main: [] } }]])
      expect(w.emitted('invalid')).toBeUndefined()
      expect(w.emitted('update:show')).toEqual([[false]])
    })

    it('starts the next commit with an empty message', async () => {
      await workspace()
      api.commitBlueprints.mockResolvedValue(ok(result(ref(43)), 201))
      const w = mountDialog()
      await w.get('[data-testid="commit-message"]').setValue('第一次')
      await submit(w)
      await w.setProps({ show: true })
      expect((w.get('[data-testid="commit-message"]').element as HTMLTextAreaElement).value).toBe('')
    })
  })

  describe('200 nothing changed', () => {
    it('says nothing was committed and re-aligns the workspace to the server head', async () => {
      const ws = await workspace()
      api.commitBlueprints.mockResolvedValue(ok(result(), 200))
      api.listBlueprints.mockResolvedValue(ok(list(50)))
      const w = mountDialog()
      await submit(w)

      expect(api.listBlueprints).toHaveBeenCalledTimes(2)
      expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 50 } })
      expect(ws.base).toBe(50)
      expect(ws.head?.id).toBe(50)
      expect(ws.changedKeys).toEqual([])
      expect(ws.dirty).toBe(false)
      expect(toast.info.mock.calls).toEqual([[t('blueprintCommit.nothing')]])
      expect(toast.success).not.toHaveBeenCalled()
      expect(w.emitted('committed')).toEqual([[{ commit: null, turnedOff: {} }]])
      expect(w.emitted('update:show')).toEqual([[false]])
    })
  })

  describe('422 graph_invalid', () => {
    const rejected = {
      status: 422,
      issues: {
        spam: issues([1, 2, 3, 4, 5, 6].map(problem)),
        main: issues([7, 8, 9, 10, 11].map(problem)),
        hello: issues([]),
      },
    }

    async function rejectedDialog() {
      const ws = await workspace()
      api.commitBlueprints.mockResolvedValue(fail(422, 'graph_invalid', rejected))
      const w = mountDialog()
      await submit(w)
      return { ws, w }
    }

    it('emits invalid with the issues by blueprint key and keeps the dialog and the changes', async () => {
      const { ws, w } = await rejectedDialog()
      expect(w.emitted('invalid')).toEqual([[rejected.issues]])
      expect(w.emitted('committed')).toBeUndefined()
      expect(w.emitted('update:show')).toBeUndefined()
      expect(w.get('[data-testid="commit-error"]').text()).toBe(t('blueprintCommit.invalid', { n: 11 }))
      expect(ws.base).toBe(42)
      expect(ws.changedKeys).toEqual(['spam', 'main', 'hello'])
      expect(toast.success).not.toHaveBeenCalled()
      expect(toast.info).not.toHaveBeenCalled()
    })

    it('lists the issues under each blueprint, main first, skipping blueprints without errors', async () => {
      const { w } = await rejectedDialog()
      expect(w.findAll('[data-testid^="commit-problem-"]').map((li) => li.attributes('data-testid'))).toEqual(['commit-problem-main', 'commit-problem-spam'])
      expect(w.get('[data-testid="commit-problem-spam"] .cd-name').text()).toBe(t('blueprintCommit.invalidIn', { name: 'ad-check', n: 6 }))
      expect(w.get('[data-testid="commit-problem-main"] .cd-name').text()).toBe(t('blueprintCommit.invalidIn', { name: t('blueprintEditor.mainName'), n: 5 }))
      expect(w.find('[data-testid="commit-problems"] .cd-warn').exists()).toBe(false)
    })

    it('shows five issues of a blueprint and folds the rest into a count', async () => {
      const { w } = await rejectedDialog()
      expect(w.findAll('[data-testid="commit-problem-spam"] .cd-lines li').map((li) => li.text())).toEqual([
        problemLine(1),
        problemLine(2),
        problemLine(3),
        problemLine(4),
        problemLine(5),
        t('blueprintCommit.more', { n: 1 }),
      ])
      expect(w.findAll('[data-testid="commit-problem-main"] .cd-lines li').map((li) => li.text())).toEqual([7, 8, 9, 10, 11].map(problemLine))
      expect(w.findAll('[data-testid^="commit-issue-spam-"][data-testid$="-open"]').map((b) => b.attributes('data-testid'))).toEqual([0, 1, 2, 3, 4].map((n) => `commit-issue-spam-${String(n)}-open`))
    })

    it('opens the blueprint from its show button and closes the dialog', async () => {
      const { w } = await rejectedDialog()
      await w.get('[data-testid="commit-open-spam"]').trigger('click')
      expect(w.emitted('open')).toEqual([['spam']])
      expect(w.emitted('update:show')).toEqual([[false]])
    })

    it('forgets the rejection when opened again and goes back to the check errors it was given', async () => {
      const { w } = await rejectedDialog()
      await w.setProps({ show: false })
      await w.setProps({ show: true, errors: { spam: [problem(1)] } })
      expect(w.find('[data-testid="commit-error"]').exists()).toBe(false)
      expect(w.findAll('[data-testid^="commit-problem-"]').map((li) => li.attributes('data-testid'))).toEqual(['commit-problem-spam'])
      expect(w.get('[data-testid="commit-problems"] .cd-warn').text()).toBe(t('blueprintCommit.checkErrors', { n: 1 }))
    })

    describe('locating each problem', () => {
      const located = {
        status: 422,
        issues: {
          spam: issues([
            { code: 'ref_unknown', location: 'nodes/l1/inputs/x', param: 'evt.a' },
            { code: 'ref_unknown', location: 'edges/l1/out', param: 'evt.b' },
            { code: 'limit', location: 'graph' },
          ]),
          main: issues([{ code: 'ref_unknown', location: 'nodes/message/config/enrich/images', param: 'evt.c' }]),
        },
      }

      async function locatedDialog() {
        await workspace()
        api.commitBlueprints.mockResolvedValue(fail(422, 'graph_invalid', located))
        const w = mountDialog()
        await submit(w)
        return w
      }

      it('starts each problem with the node or line it is on, by the name in the workspace', async () => {
        const w = await locatedDialog()
        expect(w.get('[data-testid="commit-issue-spam-0-open"]').text()).toBe(t('blueprintCommit.whereNode', { name: '标记' }))
        expect(w.get('[data-testid="commit-issue-spam-1-open"]').text()).toBe(t('blueprintCommit.whereEdge', { name: '标记', port: t('blueprintNode.execOut') }))
        expect(w.get('[data-testid="commit-issue-main-0-open"]').text()).toBe(t('blueprintCommit.whereNode', { name: '消息源' }))
        expect(w.get('[data-testid="commit-issue-spam-1"]').text()).toBe(
          `${t('blueprintCommit.whereEdge', { name: '标记', port: t('blueprintNode.execOut') })}${t('blueprintCommit.whereSep')}${t('graphError.ref_unknown', { param: 'evt.b' })}`,
        )
      })

      it('names the node as the workspace has it now, not as it was committed', async () => {
        const ws = await workspace()
        ws.setGraph('spam', { ...SPAM_EDITED, nodes: [{ ...SPAM_EDITED.nodes![0], name: '新标记' }] })
        api.commitBlueprints.mockResolvedValue(fail(422, 'graph_invalid', located))
        const w = mountDialog()
        await submit(w)
        expect(w.get('[data-testid="commit-issue-spam-0-open"]').text()).toBe(t('blueprintCommit.whereNode', { name: '新标记' }))
      })

      it('has no locate button for a problem about the whole blueprint', async () => {
        const w = await locatedDialog()
        expect(w.find('[data-testid="commit-issue-spam-2-open"]').exists()).toBe(false)
        expect(w.get('[data-testid="commit-issue-spam-2"]').text()).toBe(t('graphError.limit'))
      })

      it('emits open with the blueprint key and the location of the problem, and closes', async () => {
        const w = await locatedDialog()
        await w.get('[data-testid="commit-issue-spam-1-open"]').trigger('click')
        expect(w.emitted('open')).toStrictEqual([['spam', 'edges/l1/out']])
        expect(w.emitted('update:show')).toEqual([[false]])
      })

      it('emits open with the key alone from the show button of the blueprint', async () => {
        const w = await locatedDialog()
        await w.get('[data-testid="commit-open-main"]').trigger('click')
        expect(w.emitted('open')).toStrictEqual([['main']])
      })
    })

    async function overLimit() {
      const ws = await workspace()
      const key = ws.createSub('新子蓝图')
      const over = { status: 422, issues: { [key]: issues([{ location: 'graph', code: 'limit' }]) } }
      api.commitBlueprints.mockResolvedValue(fail(422, 'graph_invalid', over))
      const w = mountDialog()
      await submit(w)
      return { ws, w, key, over }
    }

    it('lists the sub blueprint over the limit under its own name, like any other structural error', async () => {
      const { ws, w, key, over } = await overLimit()
      expect(w.emitted('invalid')).toEqual([[over.issues]])
      expect(w.get('[data-testid="commit-error"]').text()).toBe(t('blueprintCommit.invalid', { n: 1 }))
      expect(w.findAll('[data-testid^="commit-problem-"]').map((li) => li.attributes('data-testid'))).toEqual([`commit-problem-${key}`])
      expect(w.get(`[data-testid="commit-problem-${key}"] .cd-name`).text()).toBe(t('blueprintCommit.invalidIn', { name: '新子蓝图', n: 1 }))
      expect(w.findAll(`[data-testid="commit-problem-${key}"] .cd-lines li`)).toHaveLength(1)
      expect(ws.changedKeys).toEqual(['spam', 'main', key, 'hello'])
      expect(w.emitted('update:show')).toBeUndefined()
    })

    it('words the limit problem with its own text', async () => {
      const { w, key } = await overLimit()
      expect(w.findAll(`[data-testid="commit-problem-${key}"] .cd-lines li`).map((li) => li.text())).toEqual([t('graphError.limit')])
    })
  })

  describe('other failures', () => {
    it.each([
      ['409 conflict', 409, 'conflict', 'blueprintCommit.conflict'],
      ['409 head_moved', 409, 'head_moved', 'blueprintCommit.headMoved'],
      ['429', 429, 'rate_limited', 'blueprintCommit.rateLimited'],
      ['403', 403, null, 'blueprintCommit.forbidden'],
      ['404', 404, null, 'blueprintCommit.failed'],
      ['422 invalid_input', 422, 'invalid_input', 'blueprintCommit.invalidInput'],
      ['413', 413, null, 'blueprintCommit.tooLarge'],
      ['503', 503, null, 'common.unavailable'],
      ['500', 500, null, 'blueprintCommit.failed'],
    ] as const)('says what went wrong on %s and keeps the workspace', async (_, status, reason, key) => {
      const ws = await workspace()
      api.commitBlueprints.mockResolvedValue(fail(status, reason))
      const w = mountDialog()
      await w.get('[data-testid="commit-message"]').setValue('留着')
      await submit(w)
      expect(w.get('[data-testid="commit-error"]').text()).toBe(t(key))
      expect(w.find('[data-testid="commit-problems"]').exists()).toBe(false)
      expect(w.emitted('committed')).toBeUndefined()
      expect(w.emitted('invalid')).toBeUndefined()
      expect(w.emitted('update:show')).toBeUndefined()
      expect(ws.base).toBe(42)
      expect(ws.changedKeys).toEqual(['spam', 'main', 'hello'])
      expect((w.get('[data-testid="commit-message"]').element as HTMLTextAreaElement).value).toBe('留着')
      expect(disabled(w)).toBe(false)
    })

    it('says the commit failed when the request itself throws', async () => {
      await workspace()
      api.commitBlueprints.mockRejectedValue(new TypeError('Failed to fetch'))
      const w = mountDialog()
      await submit(w)
      expect(w.get('[data-testid="commit-error"]').text()).toBe(t('blueprintCommit.failed'))
      expect(disabled(w)).toBe(false)
    })

    it('clears the last error when trying again', async () => {
      await workspace()
      api.commitBlueprints.mockResolvedValueOnce(fail(409, 'conflict'))
      const pending = deferred<unknown>()
      api.commitBlueprints.mockReturnValueOnce(pending.promise)
      const w = mountDialog()
      await submit(w)
      expect(w.find('[data-testid="commit-error"]').exists()).toBe(true)
      await submit(w)
      expect(w.find('[data-testid="commit-error"]').exists()).toBe(false)
      pending.resolve(fail(413, null))
      await flushPromises()
      expect(w.get('[data-testid="commit-error"]').text()).toBe(t('blueprintCommit.tooLarge'))
    })
  })

  // 基础提交被清理了：工作区接不上任何提交，对话框关掉，编辑器换成「基础已清理」（只能下载或丢弃）
  describe('410 base_gone', () => {
    it('closes the dialog and puts the workspace into base_gone, keeping the changes in memory and in the browser', async () => {
      const ws = await workspace()
      const storedBefore = { head: localStorage.getItem(HEAD_KEY), spam: localStorage.getItem(`${HEAD_KEY}.spam`), main: localStorage.getItem(`${HEAD_KEY}.main`) }
      api.commitBlueprints.mockResolvedValue(fail(410, 'base_gone'))
      const w = mountDialog()
      await w.get('[data-testid="commit-message"]').setValue('留着')
      await submit(w)
      expect(w.emitted('update:show')).toEqual([[false]])
      expect(ws.status).toBe('base_gone')
      expect(ws.base).toBe(42)
      expect(ws.changedKeys).toEqual(['spam', 'main', 'hello'])
      expect(ws.view.spam.graph).toEqual(SPAM_EDITED)
      expect(ws.view.main.graph).toEqual(MAIN_EDITED)
      expect({ head: localStorage.getItem(HEAD_KEY), spam: localStorage.getItem(`${HEAD_KEY}.spam`), main: localStorage.getItem(`${HEAD_KEY}.main`) }).toEqual(storedBefore)
      expect(JSON.parse(storedBefore.main!)).toEqual({ name: '', folder: null, graph: MAIN_EDITED })
      expect(w.emitted('committed')).toBeUndefined()
      expect(w.emitted('invalid')).toBeUndefined()
      expect(toast.success).not.toHaveBeenCalled()
      expect(toast.info).not.toHaveBeenCalled()
      expect(api.getBlueprintCommit).toHaveBeenCalledTimes(1)
    })
  })

  describe('422 invalid_input: the workspace is too large to check', () => {
    it.each([
      ['too many changed blueprints', [{ location: 'body.blueprints', message: 'too_many' }], () => t('blueprintCommit.refusal.tooMany')],
      [
        'too many nodes in one blueprint',
        [{ location: 'body.blueprints.spam.graph.nodes', message: 'too_many_nodes' }],
        () => t('blueprintCommit.refusal.tooManyNodes', { name: 'ad-check', n: STATIC.blueprint_options.limits.nodes }),
      ],
      [
        'too many nodes in the main blueprint, written with slashes',
        [{ location: 'body/blueprints/main/graph/nodes', message: 'too_many_nodes' }],
        () => t('blueprintCommit.refusal.tooManyNodes', { name: t('blueprintEditor.mainName'), n: STATIC.blueprint_options.limits.nodes }),
      ],
      ['a field it does not know', [{ location: 'body.message', message: 'too_long' }], () => t('blueprintCommit.invalidInput')],
    ])('says so for %s, with no list of structural errors', async (_, errors, want) => {
      const ws = await workspace()
      api.commitBlueprints.mockResolvedValue(fail(422, 'invalid_input', { status: 422, errors }))
      const w = mountDialog()
      await submit(w)
      expect(w.get('[data-testid="commit-error"]').text()).toBe(want())
      expect(w.find('[data-testid="commit-problems"]').exists()).toBe(false)
      expect(w.emitted('invalid')).toBeUndefined()
      expect(w.emitted('update:show')).toBeUndefined()
      expect(ws.status).toBe('ready')
    })

    it('names every refusal, one after the other', async () => {
      await workspace()
      api.commitBlueprints.mockResolvedValue(
        fail(422, 'invalid_input', {
          status: 422,
          errors: [
            { location: 'body.blueprints', message: 'too_many' },
            { location: 'body.blueprints.spam.graph.nodes', message: 'too_many_nodes' },
          ],
        }),
      )
      const w = mountDialog()
      await submit(w)
      expect(w.get('[data-testid="commit-error"]').text()).toBe(
        `${t('blueprintCommit.refusal.tooMany')} ${t('blueprintCommit.refusal.tooManyNodes', { name: 'ad-check', n: STATIC.blueprint_options.limits.nodes })}`,
      )
    })
  })

  describe('in flight', () => {
    it('sends one commit at a time and locks the dialog until it returns', async () => {
      await workspace()
      const pending = deferred<unknown>()
      api.commitBlueprints.mockReturnValue(pending.promise)
      const w = mountDialog()
      await submit(w)
      expect(disabled(w)).toBe(true)
      expect(w.get('[data-testid="commit-dialog"]').attributes('aria-busy')).toBe('true')
      expect(w.get('.rg-dialog-close').attributes('disabled')).toBe('')

      await submit(w)
      await w.get('[data-testid="commit-message"]').trigger('keydown', { key: 'Enter', ctrlKey: true })
      await w.get('[data-testid="commit-message"]').trigger('keydown', { key: 'Enter', metaKey: true })
      await flushPromises()
      expect(api.commitBlueprints).toHaveBeenCalledTimes(1)

      pending.resolve(ok(result(ref(43)), 201))
      await flushPromises()
      expect(api.commitBlueprints).toHaveBeenCalledTimes(1)
      expect(w.emitted('committed')).toHaveLength(1)
    })

    it('unlocks after a failure so the user can try again', async () => {
      await workspace()
      const pending = deferred<unknown>()
      api.commitBlueprints.mockReturnValueOnce(pending.promise).mockResolvedValueOnce(ok(result(ref(43)), 201))
      const w = mountDialog()
      await submit(w)
      pending.resolve(fail(409, 'conflict'))
      await flushPromises()
      expect(disabled(w)).toBe(false)
      await submit(w)
      expect(api.commitBlueprints).toHaveBeenCalledTimes(2)
      expect(w.emitted('committed')).toHaveLength(1)
    })
  })

  // ---- T120：提交合不上（409 conflict 带着合到一半的工作区） ----
  describe('409 conflict with the merge (T120)', () => {
    const LI = { id: 4, name: '李四' }
    const LABELS = { id: 'x1', kind: 'value' as const, blueprint: 'spam', node: 'l1', path: 'config.labels', base: ['广告'], theirs: ['广告', '外链'], mine: ['广告', '引流'], by: LI }
    const MERGE: MergeConflictError = {
      title: 'Conflict',
      status: 409,
      detail: 'conflict',
      head: { id: 44, by: LI, at: '2026-12-31T10:00:00Z' },
      workspace: { base: 44, blueprints: { spam: { name: 'ad-check', folder: 'f1', graph: SPAM_EDITED } }, deleted: [], folders: { f1: '过滤' } },
      conflicts: [LABELS],
      issues: {},
      renamed: [
        { blueprint: 'spam', kind: 'ref', node: 'l1', from: 'l1', to: 'l2' },
        { blueprint: 'hello', kind: 'name', from: 'welcome', to: 'welcome(2)' },
      ],
    }
    const blocked = (w: Wrapper) => w.find('[data-testid="commit-blocked"]')

    beforeEach(() => {
      conflictPlaceholders()
    })

    it('takes the merge in, closes and says how many conflicts are left and who committed', async () => {
      const ws = await workspace()
      api.commitBlueprints.mockResolvedValue(fail(409, 'conflict', structuredClone(MERGE)))
      const w = mountDialog()
      await submit(w)
      expect(api.getBlueprintCommit).toHaveBeenLastCalledWith({ path: { group_id: 12, commit_id: 44 } })
      expect(w.emitted('update:show')).toEqual([[false]])
      expect(toast.warning.mock.calls).toEqual([[t('blueprintConflict.mergedLeft', { name: '李四', n: 1 })]])
      expect([ws.base, ws.merge?.head.id, ws.pendingConflicts.map((c) => c.id)]).toEqual([44, 44, ['x1']])
      expect(ws.blueprints).toEqual(MERGE.workspace.blueprints)
      expect(w.emitted('committed')).toBeUndefined()
      expect(w.find('[data-testid="commit-error"]').exists()).toBe(false)
    })

    it('says the merge only failed the check when there is no conflict', async () => {
      const ws = await workspace()
      api.commitBlueprints.mockResolvedValue(fail(409, 'conflict', { ...structuredClone(MERGE), conflicts: [], issues: { spam: issues([problem(1)]) } }))
      const w = mountDialog()
      await submit(w)
      expect(w.emitted('update:show')).toEqual([[false]])
      expect(toast.warning.mock.calls).toEqual([[t('blueprintConflict.mergedErrors', { name: '李四' })]])
      expect(ws.merge?.head.id).toBe(44)
    })

    it('takes the reason from the body when the header is missing', async () => {
      const ws = await workspace()
      api.commitBlueprints.mockResolvedValue(fail(409, null, structuredClone(MERGE)))
      const w = mountDialog()
      await submit(w)
      expect(ws.base).toBe(44)
      expect(w.emitted('update:show')).toEqual([[false]])
    })

    it('goes by the header over the body: head_moved stays a plain failure', async () => {
      const ws = await workspace()
      api.commitBlueprints.mockResolvedValue(fail(409, 'head_moved', structuredClone(MERGE)))
      const w = mountDialog()
      await submit(w)
      expect(w.get('[data-testid="commit-error"]').text()).toBe(t('blueprintCommit.headMoved'))
      expect([ws.base, ws.merge]).toEqual([42, null])
      expect(w.emitted('update:show')).toBeUndefined()
    })

    it('stays open with the changes as they were when the new head cannot be fetched', async () => {
      const ws = await workspace()
      api.commitBlueprints.mockResolvedValue(fail(409, 'conflict', structuredClone(MERGE)))
      api.getBlueprintCommit.mockResolvedValue({ data: undefined, error: {}, response: new Response(null, { status: 404 }) })
      const w = mountDialog()
      await submit(w)
      expect(w.get('[data-testid="commit-error"]').text()).toBe(t('blueprintConflict.adoptFailed'))
      expect(w.emitted('update:show')).toBeUndefined()
      expect(toast.warning).not.toHaveBeenCalled()
      expect([ws.base, ws.merge, ws.changedKeys]).toEqual([42, null, ['spam', 'main', 'hello']])
      expect(disabled(w)).toBe(false)
    })

    describe('while merging', () => {
      async function merging() {
        const ws = await workspace()
        await ws.adoptMerge(structuredClone(MERGE))
        return ws
      }

      it('blocks the commit while a conflict is left, and lets it go once handled', async () => {
        const ws = await merging()
        const w = mountDialog()
        expect(blocked(w).text()).toBe(t('blueprintConflict.blockedLeft', { n: 1 }))
        expect(disabled(w)).toBe(true)
        await submit(w)
        await w.get('[data-testid="commit-message"]').trigger('keydown', { key: 'Enter', ctrlKey: true })
        await flushPromises()
        expect(api.commitBlueprints).not.toHaveBeenCalled()
        ws.resolveConflict('x1')
        await flushPromises()
        expect(blocked(w).exists()).toBe(false)
        expect(disabled(w)).toBe(false)
        api.commitBlueprints.mockResolvedValue(ok(result(ref(45)), 201))
        await submit(w)
        expect(api.commitBlueprints).toHaveBeenCalledTimes(1)
        expect(api.commitBlueprints.mock.calls[0][0].body.base).toBe(44)
      })

      it('blocks the commit while the check of the merge has errors, all conflicts handled', async () => {
        const ws = await merging()
        ws.resolveConflict('x1')
        ws.applyCheck({ spam: issues([problem(1)]) })
        const w = mountDialog()
        expect(blocked(w).text()).toBe(t('blueprintConflict.blockedErrors'))
        expect(disabled(w)).toBe(true)
        ws.applyCheck({ spam: issues([]) })
        await flushPromises()
        expect(blocked(w).exists()).toBe(false)
      })

      it('does not block a commit outside a merge, errors or not', async () => {
        const ws = await workspace()
        ws.applyCheck({ spam: issues([problem(1)]) })
        const w = mountDialog()
        expect(blocked(w).exists()).toBe(false)
        expect(disabled(w)).toBe(false)
      })

      it('lists what the merge renamed', async () => {
        await merging()
        const w = mountDialog()
        expect(w.get('[data-testid="commit-renamed"] h3').text()).toBe(t('blueprintConflict.renamed', { n: 2 }))
        expect(w.get('[data-testid="commit-renamed-0"]').text()).toBe(t('blueprintConflict.renamedRef', { from: 'l1', to: 'l2', blueprint: 'ad-check', node: '标记' }))
        expect(w.get('[data-testid="commit-renamed-1"]').text()).toBe(t('blueprintConflict.renamedName', { from: 'welcome', to: 'welcome(2)', blueprint: 'welcome', node: '' }))
      })

      it('lists no renames outside a merge', async () => {
        await workspace()
        expect(mountDialog().find('[data-testid="commit-renamed"]').exists()).toBe(false)
      })
    })
  })
})
