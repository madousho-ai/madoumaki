import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { i18n } from '../i18n'
import type { Graph, Step, Trace } from '../api/gen/types.gen'
import DryRunDrawer from './DryRunDrawer.vue'
import { emptyGraph, nestedTrace, sourceStep, SUB_BLUEPRINT, SUB_GRAPH, v4Trace, type TraceOver } from '../testing/trace.fixture'

const Drawer = defineComponent({
  name: 'NDrawer',
  props: { show: Boolean, width: String, showMask: { type: [Boolean, String], default: true } },
  setup(props, { slots }) {
    return () => (props.show ? h('div', { 'data-testid': 'drawer', 'data-width': props.width, 'data-mask': String(props.showMask) }, slots.default?.()) : null)
  },
})
const Content = defineComponent({
  name: 'NDrawerContent',
  setup(_, { slots }) {
    return () => h('div', [slots.header?.(), slots.default?.()])
  },
})

const GRAPH: Graph = emptyGraph()

function trace(steps: Step[], outcome: Trace['outcome'] = 'ok'): Trace {
  return v4Trace({ task: 'dry', trigger: 'dry_run', dry_run: true, workspace: true, duration_ms: 10, outcome, snapshot: null as unknown as Trace['snapshot'], steps })
}

const STEPS: Step[] = [
  sourceStep(),
  { node_id: 'del', kind: 'delete_message', name: '删除', started_at: '', duration_ms: 0, status: 'failed', port: null, error: { category: 'action', reason: 'forbidden' } },
]

function mountDrawer(props: Partial<{ trace: Trace; stale: boolean }> = {}) {
  return mount(DryRunDrawer, {
    props: { show: true, trace: trace(STEPS, 'failed'), graph: GRAPH, ...props },
    global: { plugins: [i18n], stubs: { NDrawer: Drawer, Drawer, NDrawerContent: Content, DrawerContent: Content } },
  })
}

enableAutoUnmount(afterEach)

describe('DryRunDrawer', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
    Element.prototype.scrollIntoView = () => {}
  })

  it('opens as wide as the trace drawer, without a mask', () => {
    const d = mountDrawer().get('[data-testid="drawer"]')
    expect(d.attributes('data-width')).toBe('max(70vw, min(100vw, 760px))')
    expect(d.attributes('data-mask')).toBe('false')
  })

  it('names the task of the dry run in the title', () => {
    expect(mountDrawer().get('.badge.mono').text()).toBe('dry')
  })

  it('marks a result that is out of date', () => {
    expect(mountDrawer().find('[data-testid="dry-run-stale"]').exists()).toBe(false)
    const w = mountDrawer({ stale: true })
    const badge = w.get('[data-testid="dry-run-stale"]')
    expect(badge.text()).toBe('Out of date')
    expect(badge.attributes('title')).toContain('graph changed')
    expect(badge.classes()).toContain('tone-warning')
  })

  it('tells the page which node a focused step belongs to', async () => {
    const w = mountDrawer()
    await w.findAll('.tv-step-title')[0].trigger('focus')
    expect(w.emitted('locate')).toEqual([['message']])
  })

  it('jumps to the failed step from the verdict', async () => {
    const w = mountDrawer()
    await w.get('[data-testid="trace-show-failed"]').trigger('click')
    expect(w.emitted('locate')).toEqual([['del']])
    expect(w.get('[data-testid="step-1"]').classes()).toContain('focused')
  })
})

describe('DryRunDrawer with sub blueprint calls', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
    Element.prototype.scrollIntoView = () => {}
  })

  const GRAPHS = { [SUB_BLUEPRINT.key]: SUB_GRAPH }
  const dry = (over: TraceOver = {}) => nestedTrace({ task: 'dry', trigger: 'dry_run', dry_run: true, workspace: true, ...over })

  function mountNested(tr: Trace, graphs?: Record<string, Graph>) {
    return mount(DryRunDrawer, {
      props: { show: true, trace: tr, graph: GRAPH, ...(graphs ? { graphs } : {}) },
      global: { plugins: [i18n], stubs: { NDrawer: Drawer, Drawer, NDrawerContent: Content, DrawerContent: Content } },
    })
  }

  it('names the inputs of a call from the graphs of the workspace', () => {
    expect(mountNested(dry(), GRAPHS).get('[data-testid="inputs-1-i_target"] .tv-input-name').text()).toBe('target')
    expect(mountNested(dry()).get('[data-testid="inputs-1-i_target"] .tv-input-name').text()).toBe('i_target')
  })

  it('leaves the canvas alone for a step inside a sub blueprint, and locates a step of the main blueprint', async () => {
    const w = mountNested(dry(), GRAPHS)
    await w.get('[data-testid="call-1-toggle"]').trigger('click')
    await w.get('[data-testid="step-1.1"] .tv-step-title').trigger('click')
    expect(w.emitted('locate')).toBeUndefined()
    expect(w.get('[data-testid="step-1.1"]').classes()).toContain('focused')
    await w.get('[data-testid="step-4"] .tv-step-title').trigger('click')
    expect(w.emitted('locate')).toEqual([['a1']])
  })

  it('opens the call down to a failed step inside a sub blueprint without locating it on the canvas', async () => {
    const [src, c1, , c3] = nestedTrace().main.steps!
    const w = mountNested(dry({ outcome: 'failed', steps: [src, c1, c3] }), GRAPHS)
    await w.get('[data-testid="trace-show-failed"]').trigger('click')
    await flushPromises()
    expect(w.emitted('locate')).toBeUndefined()
    expect(w.get('[data-testid="call-2-toggle"]').attributes('aria-expanded')).toBe('true')
    expect(w.get('[data-testid="step-2.2"]').classes()).toContain('focused')
  })
})
