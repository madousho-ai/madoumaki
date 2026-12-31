import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { defineComponent } from 'vue'
import { i18n } from '../../i18n'
import { STATIC } from '../../mock/static'
import { placeholders } from '../../testing/i18n'
import { useWorkspaceStore } from '../workspace'
import { refusalsOf, useRefusalText, type Refusal } from './refusal'

const t = (key: string, named: Record<string, unknown> = {}) => i18n.global.t(key, named)

placeholders({
  'blueprintCommit.refusal.tooMany': [],
  'blueprintCommit.refusal.tooManyNodes': ['name', 'n'],
})

describe('refusalsOf', () => {
  it('reads too_many on the blueprint map as too many changed blueprints', () => {
    expect(refusalsOf([{ location: 'body.blueprints', message: 'too_many' }])).toEqual([{ code: 'too_many' }])
  })

  it.each([
    ['dots', 'body.blueprints.k1.graph.nodes'],
    ['slashes', 'body/blueprints/k1/graph/nodes'],
  ])('reads too_many_nodes on the node list of one blueprint, written with %s, with that key', (_, location) => {
    expect(refusalsOf([{ location, message: 'too_many_nodes' }])).toEqual([{ code: 'too_many_nodes', key: 'k1' }])
  })

  it('keeps every refusal it reads, in order, and drops the rest', () => {
    expect(
      refusalsOf([
        { location: 'body.blueprints.main.graph.nodes', message: 'too_many_nodes' },
        { location: 'body.message', message: 'too_long' },
        { location: 'body.blueprints', message: 'too_many' },
        { location: 'body.blueprints.k2.graph.nodes', message: 'too_many_nodes' },
      ]),
    ).toEqual([{ code: 'too_many_nodes', key: 'main' }, { code: 'too_many' }, { code: 'too_many_nodes', key: 'k2' }])
  })

  it.each([
    ['no errors at all', []],
    ['a field outside the blueprints', [{ location: 'body.message', message: 'too_many' }]],
    ['too_many on a single blueprint', [{ location: 'body.blueprints.k1', message: 'too_many' }]],
    ['too_many_nodes on the blueprint map', [{ location: 'body.blueprints', message: 'too_many_nodes' }]],
    ['too_many_nodes on the edges', [{ location: 'body.blueprints.k1.graph.edges', message: 'too_many_nodes' }]],
    ['another message on the node list', [{ location: 'body.blueprints.k1.graph.nodes', message: 'expected_array' }]],
  ])('gives one other refusal for %s', (_, errors) => {
    expect(refusalsOf(errors)).toEqual([{ code: 'other' }])
  })
})

describe('useRefusalText', () => {
  let pinia: Pinia

  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    i18n.global.locale.value = 'en'
  })

  function texts(refusals: Refusal[]): string[] {
    let out: string[] = []
    mount(
      defineComponent({
        setup() {
          const text = useRefusalText()
          out = refusals.map(text)
          return () => null
        },
      }),
      { global: { plugins: [i18n, pinia] } },
    )
    return out
  }

  it('names the blueprint over the node limit and the limit from the options', () => {
    const ws = useWorkspaceStore()
    ws.options = STATIC.blueprint_options
    ws.committed = { main: { name: '', folder: null, graph: { schema: 4, nodes: [], edges: [] } }, k1: { name: '广告检测', folder: null, graph: { schema: 4, nodes: [], edges: [] } } }
    const n = STATIC.blueprint_options.limits.nodes
    expect(texts([{ code: 'too_many_nodes', key: 'k1' }, { code: 'too_many_nodes', key: 'main' }, { code: 'too_many' }, { code: 'other' }])).toEqual([
      t('blueprintCommit.refusal.tooManyNodes', { name: '广告检测', n }),
      t('blueprintCommit.refusal.tooManyNodes', { name: t('blueprintEditor.mainName'), n }),
      t('blueprintCommit.refusal.tooMany'),
      t('blueprintCommit.invalidInput'),
    ])
  })

  it('falls back to the key for a blueprint the workspace does not have, and to 0 before the options are loaded', () => {
    expect(texts([{ code: 'too_many_nodes', key: 'kgone01' }])).toEqual([t('blueprintCommit.refusal.tooManyNodes', { name: 'kgone01', n: 0 })])
  })
})
