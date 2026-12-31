import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent } from 'vue'
import type { Graph } from '../../api/gen/types.gen'
import { i18n } from '../../i18n'
import { placeholders } from '../../testing/i18n'
import { useWorkspaceStore } from '../workspace'
import { useWhereText } from './where'

const t = (key: string, named: Record<string, unknown> = {}) => i18n.global.t(key, named)

placeholders({
  'blueprintCommit.whereNode': ['name'],
  'blueprintCommit.whereEdge': ['name', 'port'],
  'blueprintCommit.whereFolder': ['name'],
  'blueprintCommit.whereFolders': [],
})

type GraphNode = NonNullable<Graph['nodes']>[number]

// 分流节点不在生成的主蓝图节点联合类型里，转一下
const GRAPH: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', name: '消息源', pos: [0, 0], config: { enrich: {} } },
    { id: 'r1', kind: 'record_sink', name: '', ref: 'r1', pos: [0, 0], config: { image_storage: 'metadata' } },
    {
      id: 'sw',
      kind: 'switch',
      name: '分流',
      ref: 'sw1',
      pos: [0, 0],
      config: {
        branches: [
          { id: 'bhelp', name: '/help', expr: 'evt.message.text == "/help"' },
          { id: 'bexpr', name: ' ', expr: 'evt.message.text == "/report"' },
          { id: 'bnone', name: '  ', expr: ' \t' },
        ],
      },
    },
    { id: 'odd', kind: 'not_a_kind', name: '', pos: [0, 0], config: {} },
  ] as unknown as GraphNode[],
  edges: [],
}

let where!: ReturnType<typeof useWhereText>

beforeEach(() => {
  i18n.global.locale.value = 'en'
  mount(
    defineComponent({
      setup() {
        where = useWhereText()
        return () => null
      },
    }),
    { global: { plugins: [i18n] } },
  )
})

describe('nodeName', () => {
  it('uses the name of the node, then the name of its kind', () => {
    expect(where.nodeName(GRAPH, 'message')).toBe('消息源')
    expect(where.nodeName(GRAPH, 'r1')).toBe(t('blueprintTerms.kind.record_sink'))
  })

  it('shows a kind it has no text for as it is', () => {
    expect(where.nodeName(GRAPH, 'odd')).toBe('not_a_kind')
  })

  it('names a node the graph does not have by its kind and ID, or by its ID alone', () => {
    expect(where.nodeName(GRAPH, 'gone', 'record_sink')).toBe(`${t('blueprintTerms.kind.record_sink')} gone`)
    expect(where.nodeName(GRAPH, 'gone')).toBe('gone')
    expect(where.nodeName(undefined, 'gone')).toBe('gone')
    expect(where.nodeName(null, 'gone', 'decision')).toBe(`${t('blueprintTerms.kind.decision')} gone`)
  })
})

describe('portName', () => {
  it('names a switch branch by its name, then by its condition when the name is only spaces', () => {
    expect(where.portName(GRAPH, 'sw', 'bhelp')).toBe('/help')
    expect(where.portName(GRAPH, 'sw', 'bexpr')).toBe('evt.message.text == "/report"')
  })

  it('falls back to the branch ID when name and condition are only whitespace', () => {
    expect(where.portName(GRAPH, 'sw', 'bnone')).toBe('bnone')
  })

  it('names the fixed ports the way the canvas does', () => {
    expect(where.portName(GRAPH, 'sw', 'else')).toBe(t('blueprintTerms.port.else'))
    expect(where.portName(GRAPH, 'message', 'out')).toBe(t('blueprintNode.execOut'))
    expect(where.portName(GRAPH, 'gone', 'in')).toBe(t('blueprintNode.execIn'))
  })
})

describe('where', () => {
  it('says which line an edge location is about', () => {
    expect(where.where(GRAPH, 'edges/message/out')).toBe(t('blueprintCommit.whereEdge', { name: '消息源', port: t('blueprintNode.execOut') }))
    expect(where.where(GRAPH, 'edges/sw/bhelp')).toBe(t('blueprintCommit.whereEdge', { name: '分流', port: '/help' }))
  })

  it('says which node a node location is about, however deep the field', () => {
    expect(where.where(GRAPH, 'nodes/message')).toBe(t('blueprintCommit.whereNode', { name: '消息源' }))
    expect(where.where(GRAPH, 'nodes/r1/inputs/subject')).toBe(t('blueprintCommit.whereNode', { name: t('blueprintTerms.kind.record_sink') }))
    expect(where.where(GRAPH, 'nodes/gone/config/x')).toBe(t('blueprintCommit.whereNode', { name: 'gone' }))
  })

  it.each(['graph', 'name', 'folder', ''])('has no place for the location %j', (location) => {
    expect(where.where(GRAPH, location)).toBe(null)
  })
})

describe('where, for folders (US7)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useWorkspaceStore().folders = { fb: 'Anti spam', fa: 'Greeting' }
  })

  it('names the folder a folder location is about, by its name in the workspace', () => {
    expect(where.where(GRAPH, 'folders/fb/name')).toBe(t('blueprintCommit.whereFolder', { name: 'Anti spam' }))
    expect(where.where(GRAPH, 'folders/fa')).toBe(t('blueprintCommit.whereFolder', { name: 'Greeting' }))
  })

  it('falls back to the key of a folder the workspace does not have', () => {
    expect(where.where(GRAPH, 'folders/fgone/name')).toBe(t('blueprintCommit.whereFolder', { name: 'fgone' }))
  })

  it('says the folder tree as a whole for the folders location itself', () => {
    expect(where.where(GRAPH, 'folders')).toBe(t('blueprintCommit.whereFolders'))
  })
})
