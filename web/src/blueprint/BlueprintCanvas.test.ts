import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, nextTick, ref } from 'vue'
import type { Graph } from '../api/gen/types.gen'
import { i18n } from '../i18n'
import { VueFlow } from '@xyflow/vue'
import BlueprintCanvas from './BlueprintCanvas.vue'
import ConnectionWatch from './ConnectionWatch.vue'
import { flowToGraph, graphToFlow, type CanvasEdge, type CanvasNode } from './flow'
import { portLookup, portTable } from './ports'
import { OPTIONS } from '../testing/ports.fixture'
import { STATIC } from '../mock/static'

const SCHEMA = STATIC.blueprint_options.schema_version

const GRAPH: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', name: '', ref: '', pos: [0, 0], config: { enrich: {} } },
    { id: 'k1', kind: 'decision', name: '金钱', ref: 'd1', pos: [240, 0], config: {}, inputs: { material: { ref: 'evt.message' } } },
    { id: 'k2', kind: 'decision', name: '广告', ref: 'd2', pos: [480, 0], config: {} },
  ],
  edges: [
    { from: 'message', port: 'out', to: 'k1' },
    { from: 'k1', port: 'ghost', to: 'k2' },
  ],
}

const CONDITION: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', name: '', ref: '', pos: [0, 0], config: { enrich: {} } },
    { id: 'k1', kind: 'decision', name: '金钱', ref: 'd1', pos: [240, 0], config: {} },
    { id: 'c1', kind: 'condition', name: '条件', ref: 'c1', pos: [480, 0], config: { expr: 'd1.money.prob >= 0.5 and evt.reply_sender != nil' } },
    { id: 's1', kind: 'add_labels', name: '打标签', ref: 'l1', pos: [720, 0], config: { labels: [] } },
  ],
  edges: [
    { from: 'k1', port: 'out', to: 'c1' },
    { from: 'c1', port: 'yes', to: 's1' },
    { from: 'c1', port: 'no', to: 's1' },
  ],
}

function edgeClass(e: CanvasEdge | undefined): string {
  const c = e?.class
  if (typeof c !== 'string') throw new Error(`edge class is not a string: ${typeof c}`)
  return c
}

function mountCanvas(
  readonly = false,
  graph = GRAPH,
  edgeWarnings?: Map<string, string>,
  extra: { walkedNodes?: Map<string, { step: number; failed: boolean }>; walkedEdges?: Set<string>; unreachable?: Set<string>; placing?: string | null } = {},
) {
  const table = portTable(OPTIONS)
  const flow = graphToFlow(graph, table)
  const nodes = ref<CanvasNode[]>(flow.nodes)
  const edges = ref<CanvasEdge[]>(flow.edges)
  const Host = defineComponent(() => () =>
    h('div', { style: 'width: 800px; height: 400px' }, [
      h(BlueprintCanvas, {
        nodes: nodes.value,
        edges: edges.value,
        readonly,
        ports: portLookup(nodes.value, table),
        edgeWarnings,
        ...extra,
        'onUpdate:nodes': (v: CanvasNode[]) => (nodes.value = v),
        'onUpdate:edges': (v: CanvasEdge[]) => (edges.value = v),
      }),
    ]),
  )
  const wrapper = mount(Host, { global: { plugins: [i18n] }, attachTo: document.body })
  return { wrapper, nodes, edges }
}

enableAutoUnmount(afterEach)

describe('BlueprintCanvas', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    )
  })
  afterEach(() => vi.unstubAllGlobals())

  it.each([false, true])('keeps loaded edges that no longer fit their ports (readonly %s)', async (readonly) => {
    const { wrapper, nodes, edges } = mountCanvas(readonly)
    await flushPromises()
    expect(edges.value.map((e) => e.id)).toEqual(['message/out', 'k1/ghost'])
    expect(flowToGraph(nodes.value, edges.value, SCHEMA)).toEqual(GRAPH)
    expect(wrapper.find('[data-testid="canvas-counts"]').text()).toContain('2')
  })

  it('speaks the canvas in the interface language and names the zoom group', async () => {
    const locale = i18n.global.locale.value
    onTestFinished(() => void (i18n.global.locale.value = locale))
    const { wrapper } = mountCanvas()
    i18n.global.locale.value = 'zh-CN'
    await flushPromises()
    expect(wrapper.get('.bp-zoom').attributes('aria-label')).toBe('缩放')
    expect(document.body.textContent).toContain('按回车或空格选中节点')
    expect(wrapper.get('.bp-zoom-value').attributes('aria-live')).toBeUndefined()
  })

  it('draws a placeholder port for an edge whose port is gone, and no data ports at all', async () => {
    const { wrapper, edges } = mountCanvas()
    await flushPromises()
    const k1 = wrapper.get('[data-testid="node-k1"]')
    expect(k1.find('.bp-port.stray[data-handleid="ghost"]').exists()).toBe(true)
    expect(k1.find('.bp-port[data-handleid="out"]').classes()).not.toContain('stray')
    expect(k1.find('.bp-port[data-handleid="material"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="node-message"]').findAll('.bp-port').map((p) => p.attributes('data-handleid'))).toEqual(['out'])
    expect(wrapper.find('.bp-port.data').exists()).toBe(false)
    expect(edgeClass(edges.value.find((e) => e.id === 'k1/ghost'))).toContain('has-error')
    expect(edgeClass(edges.value.find((e) => e.id === 'message/out'))).not.toContain('has-error')
  })

  it('draws a condition node with its expression and labelled branches, without data inputs', async () => {
    const { wrapper } = mountCanvas(false, CONDITION)
    const locale = i18n.global.locale.value
    onTestFinished(() => void (i18n.global.locale.value = locale))
    i18n.global.locale.value = 'zh-CN'
    await flushPromises()
    const node = wrapper.get('[data-testid="node-c1"]')
    const expr = node.get('[data-testid="node-expr-c1"]')
    expect(expr.text()).toBe('d1.money.prob >= 0.5 and evt.reply_sender != nil')
    expect(expr.attributes('title')).toBe('d1.money.prob >= 0.5 and evt.reply_sender != nil')
    expect(expr.classes()).toContain('mono')
    expect(node.classes()).toContain('cat-condition')
    const labels = node.findAll('.bp-port-label').map((l) => [l.text(), l.classes().includes('mono')])
    expect(labels).toEqual([
      ['是', false],
      ['否', false],
    ])
    expect(node.findAll('.bp-port').map((p) => p.attributes('data-handleid'))).toEqual(['in', 'yes', 'no'])
    expect(node.get('.bp-port[data-handleid="in"]').classes()).toEqual(expect.arrayContaining(['exec', 'linked']))
    expect(node.get('.bp-port[data-handleid="yes"]').classes()).toContain('exec')
  })

  it('draws a send message node with its text and only its execution ports', async () => {
    const graph: Graph = {
      schema: 4,
      nodes: [
        { id: 'message', kind: 'event_source', name: '', ref: '', pos: [0, 0], config: { enrich: {} } },
        {
          id: 'm1',
          kind: 'send_message',
          name: '提醒',
          ref: 'a1',
          pos: [240, 0],
          config: { text: '{{ d1.ad.answer }} 第一行\n第二行', mention_admins: false, mentions: [], delete_after: 60 },
          inputs: { '@mention': { ref: 'evt.sender' } },
        },
      ],
      edges: [{ from: 'message', port: 'out', to: 'm1' }],
    }
    const { wrapper } = mountCanvas(false, graph)
    const locale = i18n.global.locale.value
    onTestFinished(() => void (i18n.global.locale.value = locale))
    i18n.global.locale.value = 'zh-CN'
    await flushPromises()
    const node = wrapper.get('[data-testid="node-m1"]')
    expect(node.classes()).toContain('cat-action')
    expect(node.findAll('.bp-port').map((p) => p.attributes('data-handleid'))).toEqual(['in', 'out'])
    expect(node.find('.bp-port[data-handleid="@mention"]').exists()).toBe(false)
    const text = node.get('[data-testid="node-text-m1"]')
    expect(text.text()).toBe('{{ d1.ad.answer }} 第一行')
    expect(text.attributes('title')).toBe('{{ d1.ad.answer }} 第一行\n第二行')
    expect(node.get('[data-testid="action-summary-m1"]').text()).toContain('· 60 秒后删除')
  })

  it('greys out the nodes the check says will not run, and labels them', async () => {
    const { wrapper, nodes } = mountCanvas(false, CONDITION, undefined, { unreachable: new Set(['c1', 's1']) })
    await flushPromises()
    const shell = (id: string) => wrapper.get(`.vue-flow__node[data-id="${id}"]`).classes()
    expect(shell('c1')).toContain('bp-unreachable')
    expect(shell('s1')).toContain('bp-unreachable')
    expect(shell('k1')).not.toContain('bp-unreachable')
    expect(nodes.value.find((n) => n.id === 'c1')!.class).toBe('bp-unreachable')
    expect(nodes.value.find((n) => n.id === 'k1')!.class).toBeUndefined()
    expect(wrapper.get('.bp-canvas').attributes('style')).toContain(`--bp-unreachable-label: ${JSON.stringify(i18n.global.t('blueprintEditor.unreachable'))}`)
    expect(flowToGraph(nodes.value, [], SCHEMA).nodes).toEqual(CONDITION.nodes)
  })

  describe('right-drag box selection', () => {
    const at = (type: string, x: number, y: number, target: EventTarget = window) =>
      target.dispatchEvent(new MouseEvent(type, { button: 2, clientX: x, clientY: y, bubbles: true, cancelable: true }))

    async function boxSelect(readonly: boolean, from: [number, number], to: [number, number]) {
      const m = mountCanvas(readonly)
      await flushPromises()
      const flow = m.wrapper.findComponent(VueFlow).vm as unknown as { setViewport: (v: { x: number; y: number; zoom: number }) => Promise<boolean> }
      await flow.setViewport({ x: 0, y: 0, zoom: 1 })
      const pane = m.wrapper.get('.vue-flow__pane').element
      at('pointerdown', ...from, pane)
      at('pointermove', ...to)
      await nextTick()
      const drawn = m.wrapper.find('[data-testid="marquee"]').exists()
      at('pointerup', ...to)
      await flushPromises()
      return { ...m, drawn, pane }
    }

    const picked = (nodes: CanvasNode[]) => nodes.filter((n) => n.selected).map((n) => n.id)
    const selections = (w: ReturnType<typeof mountCanvas>['wrapper']) =>
      w.findComponent(BlueprintCanvas).emitted('select') as [{ node: string | null; edge: string | null }][] | undefined

    it('selects every node the box touches, and closes the single-node selection', async () => {
      const { wrapper, nodes, drawn } = await boxSelect(false, [-20, -20], [300, 40])
      expect(drawn).toBe(true)
      expect(picked(nodes.value)).toEqual(['message', 'k1'])
      expect(selections(wrapper)?.at(-1)).toEqual([{ node: null, edge: null }])
      expect(wrapper.find('[data-testid="marquee"]').exists()).toBe(false)
    })

    it('selects a lone node as the inspected node', async () => {
      const { wrapper, nodes } = await boxSelect(false, [470, -20], [500, 40])
      expect(picked(nodes.value)).toEqual(['k2'])
      expect(selections(wrapper)?.at(-1)).toEqual([{ node: 'k2', edge: null }])
    })

    it('treats a right click without movement as no selection, and swallows the pane menu', async () => {
      const { nodes, drawn, pane } = await boxSelect(false, [-20, -20], [-18, -19])
      expect(drawn).toBe(false)
      expect(picked(nodes.value)).toEqual([])
      expect(at('contextmenu', 0, 0, pane)).toBe(false)
    })

    it('does nothing on a read-only canvas', async () => {
      const { nodes, drawn, pane } = await boxSelect(true, [-20, -20], [300, 40])
      expect(drawn).toBe(false)
      expect(picked(nodes.value)).toEqual([])
      expect(at('contextmenu', 0, 0, pane)).toBe(true)
    })
  })

  // 导入模式：点空白处把片段放在那里，位置换成流坐标
  describe('placing an imported fragment', () => {
    async function placingCanvas(placing: string | null) {
      const m = mountCanvas(false, GRAPH, undefined, { placing })
      await flushPromises()
      const flow = m.wrapper.findComponent(VueFlow).vm as unknown as { setViewport: (v: { x: number; y: number; zoom: number }) => Promise<boolean> }
      await flow.setViewport({ x: 100, y: 50, zoom: 2 })
      return { ...m, canvas: m.wrapper.findComponent(BlueprintCanvas) }
    }
    const click = (target: Element, x: number, y: number) => target.dispatchEvent(new MouseEvent('click', { clientX: x, clientY: y, bubbles: true, cancelable: true }))

    it('shows the hint and places where the blank canvas is clicked, in flow coordinates', async () => {
      const { wrapper, canvas } = await placingCanvas('点画布空白处放下 6 个节点')
      expect(wrapper.get('[data-testid="placing-bar"] span').text()).toBe('点画布空白处放下 6 个节点')
      // 视口平移 (100, 50)、放大 2 倍：(316 − 100) / 2 = 108，(146 − 50) / 2 = 48，都在 4 的网格上
      click(wrapper.get('.vue-flow__pane').element, 316, 146)
      await flushPromises()
      expect(canvas.emitted('place')).toEqual([[{ x: 108, y: 48 }]])
    })

    it('gives up placing from the hint', async () => {
      const { wrapper, canvas } = await placingCanvas('放下')
      await wrapper.get('[data-testid="placing-cancel"]').trigger('click')
      expect([canvas.emitted('cancelPlace'), canvas.emitted('place')]).toEqual([[[]], undefined])
    })

    it('places nothing and shows no hint when not placing', async () => {
      const { wrapper, canvas } = await placingCanvas(null)
      expect(wrapper.find('[data-testid="placing-bar"]').exists()).toBe(false)
      click(wrapper.get('.vue-flow__pane').element, 300, 140)
      await flushPromises()
      expect(canvas.emitted('place')).toBeUndefined()
    })
  })

  it('draws the edge leaving No dashed, and Yes solid', async () => {
    const { edges } = mountCanvas(false, CONDITION)
    await flushPromises()
    const cls = Object.fromEntries(edges.value.map((e) => [e.id, edgeClass(e)]))
    expect(cls['c1/no']).toContain('branch-no')
    expect(cls['c1/no']).toContain('exec')
    expect(cls['c1/yes']).not.toContain('branch-no')
    expect(cls['k1/out']).toContain('exec')
    expect(Object.values(cls).some((c) => c.includes('bp-type-') || c.includes('data'))).toBe(false)
    expect(cls['k1/out']).not.toContain('has-error')
  })

  it('draws a warned edge in the warning style and names the warning on hover', async () => {
    const { wrapper, edges } = mountCanvas(false, CONDITION, new Map([['c1/yes', 'may read nil']]))
    await flushPromises()
    expect(edgeClass(edges.value.find((e) => e.id === 'c1/yes'))).toContain('has-warning')
    expect(edgeClass(edges.value.find((e) => e.id === 'c1/no'))).not.toContain('has-warning')
    const flow = wrapper.findComponent(VueFlow)
    flow.vm.$emit('edgeMouseEnter', { event: new MouseEvent('mouseenter', { clientX: 40, clientY: 30 }), edge: { id: 'c1/yes' } })
    await flushPromises()
    expect(wrapper.get('[data-testid="edge-hint"]').text()).toBe('may read nil')
    flow.vm.$emit('edgeMouseLeave', { event: new MouseEvent('mouseleave'), edge: { id: 'c1/yes' } })
    await flushPromises()
    expect(wrapper.find('[data-testid="edge-hint"]').exists()).toBe(false)
    flow.vm.$emit('edgeMouseEnter', { event: new MouseEvent('mouseenter'), edge: { id: 'c1/no' } })
    await flushPromises()
    expect(wrapper.find('[data-testid="edge-hint"]').exists()).toBe(false)
  })

  it('leaves every exec edge undimmed when no walked edges are given', async () => {
    const { edges } = mountCanvas(true, CONDITION)
    await flushPromises()
    for (const e of edges.value) {
      expect(edgeClass(e)).not.toContain('dim')
      expect(edgeClass(e)).not.toContain('walked')
    }
  })

  it('marks walked nodes with their step and dims the rest, without touching the bound nodes', async () => {
    const walkedNodes = new Map([
      ['k1', { step: 1, failed: false }],
      ['c1', { step: 2, failed: true }],
    ])
    const { wrapper, nodes } = mountCanvas(false, CONDITION, undefined, { walkedNodes, walkedEdges: new Set(['k1/out']) })
    await flushPromises()
    const k1 = wrapper.get('[data-testid="node-k1"]')
    expect(k1.attributes('data-step')).toBe('1')
    expect(k1.classes()).toContain('trace-walked')
    expect(k1.classes()).not.toContain('trace-failed')
    const c1 = wrapper.get('[data-testid="node-c1"]')
    expect(c1.attributes('data-step')).toBe('2')
    expect(c1.classes()).toEqual(expect.arrayContaining(['trace-walked', 'trace-failed']))
    const s1 = wrapper.get('[data-testid="node-s1"]')
    expect(s1.attributes('data-step')).toBeUndefined()
    expect(s1.classes()).toContain('trace-dim')
    for (const n of nodes.value) {
      expect(n.class).toBeUndefined()
      expect(n.domAttributes).toBeUndefined()
    }
  })

  describe('while dragging a connection', () => {
    const cell = (w: ReturnType<typeof mountCanvas>['wrapper'], node: string, port: string) =>
      w.get(`[data-testid="node-${node}"]`).get(`.bp-port[data-handleid="${port}"]`).element.closest('.bp-port-cell')!.classList

    async function start(node: string, handleId: string, handleType: 'source' | 'target' = 'source') {
      const m = mountCanvas(false, CONDITION)
      await flushPromises()
      m.wrapper.findComponent(VueFlow).vm.$emit('connectStart', { nodeId: node, handleId, handleType })
      await nextTick()
      return m
    }

    function over(w: ReturnType<typeof mountCanvas>['wrapper'], nodeId: string, id: string, type: 'source' | 'target' = 'target') {
      w.findComponent(ConnectionWatch).vm.$emit('change', {
        inProgress: true,
        isValid: false,
        toHandle: { nodeId, id, type },
        pointer: { x: 120, y: 60 },
      })
      return nextTick()
    }

    it('highlights the ports it can connect to and dims the rest', async () => {
      const { wrapper } = await start('message', 'out')
      expect(cell(wrapper, 'message', 'out')).toContain('drag-from')
      expect(cell(wrapper, 'k1', 'in')).toContain('drag-ok')
      expect(cell(wrapper, 'c1', 'in')).toContain('drag-ok')
      expect(cell(wrapper, 's1', 'in')).toContain('drag-ok')
      expect(cell(wrapper, 'c1', 'yes')).toContain('drag-blocked')
      expect(cell(wrapper, 'k1', 'out')).toContain('drag-blocked')
      wrapper.findComponent(VueFlow).vm.$emit('connectEnd', { event: new MouseEvent('mouseup'), connectionState: { toHandle: null, isValid: null } })
      await nextTick()
      expect(cell(wrapper, 'k1', 'in')).not.toContain('drag-ok')
      expect(cell(wrapper, 'c1', 'yes')).not.toContain('drag-blocked')
    })

    it('works from an input too, and lets a taken output be replaced but not close a cycle', async () => {
      const { wrapper } = await start('s1', 'in', 'target')
      expect(cell(wrapper, 's1', 'in')).toContain('drag-from')
      expect(cell(wrapper, 'message', 'out')).toContain('drag-ok')
      expect(cell(wrapper, 'k1', 'out')).toContain('drag-ok')
      expect(cell(wrapper, 'c1', 'yes')).toContain('drag-ok')
      expect(cell(wrapper, 's1', 'out')).toContain('drag-blocked')
      expect(cell(wrapper, 'c1', 'in')).toContain('drag-blocked')
    })

    it('blocks the outputs downstream of the input it starts from', async () => {
      const { wrapper } = await start('k1', 'in', 'target')
      expect(cell(wrapper, 'message', 'out')).toContain('drag-ok')
      expect(cell(wrapper, 's1', 'out')).toContain('drag-blocked')
      expect(cell(wrapper, 'c1', 'yes')).toContain('drag-blocked')
      expect(cell(wrapper, 'k1', 'out')).toContain('drag-blocked')
    })

    it('names the reason beside the pointer over a port it cannot connect to', async () => {
      const { wrapper } = await start('s1', 'out')
      await over(wrapper, 'k1', 'in')
      const tip = wrapper.get('[data-testid="connect-hint"]')
      expect(tip.text()).toBe('This would make a cycle')
      expect(tip.attributes('style')).toContain('left: 134px')
      await over(wrapper, 'message', 'out', 'source')
      expect(wrapper.get('[data-testid="connect-hint"]').text()).toBe('Cannot connect here')
    })

    it('says nothing over a port it can connect to', async () => {
      const { wrapper } = await start('message', 'out')
      await over(wrapper, 'k1', 'in')
      expect(wrapper.find('[data-testid="connect-hint"]').exists()).toBe(false)
    })

    it('keeps the reason for a moment after dropping on a port it cannot connect to', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      onTestFinished(() => void vi.useRealTimers())
      const { wrapper } = await start('k1', 'out')
      await over(wrapper, 'k1', 'in')
      wrapper.findComponent(ConnectionWatch).vm.$emit('change', { inProgress: false, toHandle: null })
      wrapper.findComponent(VueFlow).vm.$emit('connectEnd', {
        event: new MouseEvent('mouseup', { clientX: 40, clientY: 30 }),
        connectionState: { toHandle: { nodeId: 'k1', id: 'in', type: 'target' }, isValid: false },
      })
      await nextTick()
      const tip = wrapper.get('[data-testid="connect-hint"]')
      expect(tip.text()).toBe('Cannot connect a node to itself')
      expect(tip.classes()).toContain('dropped')
      vi.advanceTimersByTime(2400)
      await nextTick()
      expect(wrapper.find('[data-testid="connect-hint"]').exists()).toBe(false)
    })
  })
})

describe('BlueprintCanvas execution lines by event', () => {
  // 三个消息源各接一个节点；n1 没接上任何消息源，它引出的那条线没有事件种类
  const THREE: Graph = {
    schema: 4,
    nodes: [
      { id: 'message', kind: 'event_source', name: '', ref: '', pos: [0, 0], config: { enrich: {} } },
      { id: 'member_join', kind: 'event_source', name: '', ref: '', pos: [0, 160], config: { enrich: {} } },
      { id: 'join_request', kind: 'event_source', name: '', ref: '', pos: [0, 320], config: { enrich: {} } },
      { id: 'a', kind: 'add_labels', name: 'a', ref: 'l1', pos: [240, 0], config: { labels: [] } },
      { id: 'b', kind: 'add_labels', name: 'b', ref: 'l2', pos: [240, 160], config: { labels: [] } },
      { id: 'c', kind: 'add_labels', name: 'c', ref: 'l3', pos: [240, 320], config: { labels: [] } },
      { id: 'a2', kind: 'add_labels', name: 'a2', ref: 'l4', pos: [480, 0], config: { labels: [] } },
      { id: 'n1', kind: 'add_labels', name: 'n1', ref: 'l5', pos: [240, 480], config: { labels: [] } },
      { id: 'n2', kind: 'add_labels', name: 'n2', ref: 'l6', pos: [480, 480], config: { labels: [] } },
    ],
    edges: [
      { from: 'message', port: 'out', to: 'a' },
      { from: 'member_join', port: 'out', to: 'b' },
      { from: 'join_request', port: 'out', to: 'c' },
      { from: 'a', port: 'out', to: 'a2' },
      { from: 'n1', port: 'out', to: 'n2' },
    ],
  }
  const CHECKED = { a: 'message', a2: 'message', b: 'member_join', c: 'join_request' }

  function mountEvents(nodeEvents: Record<string, string> | undefined) {
    const table = portTable(OPTIONS)
    const flow = graphToFlow(THREE, table)
    const nodes = ref<CanvasNode[]>(flow.nodes)
    const edges = ref<CanvasEdge[]>(flow.edges)
    const Host = defineComponent(() => () =>
      h('div', { style: 'width: 800px; height: 600px' }, [
        h(BlueprintCanvas, {
          nodes: nodes.value,
          edges: edges.value,
          readonly: false,
          ports: portLookup(nodes.value, table),
          nodeEvents,
          'onUpdate:nodes': (v: CanvasNode[]) => (nodes.value = v),
          'onUpdate:edges': (v: CanvasEdge[]) => (edges.value = v),
        }),
      ]),
    )
    const wrapper = mount(Host, { global: { plugins: [i18n] }, attachTo: document.body })
    return { wrapper, edges }
  }

  const events = (edges: CanvasEdge[]) =>
    Object.fromEntries(edges.map((e) => [e.id, edgeClass(e).split(' ').filter((c) => c.startsWith('event-'))]))

  const cell = (w: ReturnType<typeof mountEvents>['wrapper'], node: string, port: string) =>
    w.get(`[data-testid="node-${node}"]`).get(`.bp-port[data-handleid="${port}"]`).element.closest('.bp-port-cell')!.classList

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    )
  })
  afterEach(() => vi.unstubAllGlobals())

  it('marks each line with the event of the node it leaves, and leaves a line without one unmarked', async () => {
    const { edges } = mountEvents(CHECKED)
    await flushPromises()
    expect(events(edges.value)).toEqual({
      'message/out': ['event-message'],
      'member_join/out': ['event-member_join'],
      'join_request/out': ['event-join_request'],
      'a/out': ['event-message'],
      'n1/out': [],
    })
  })

  it('knows the lines leaving the event sources before any check has come back', async () => {
    const { edges } = mountEvents(undefined)
    await flushPromises()
    expect(events(edges.value)).toEqual({
      'message/out': ['event-message'],
      'member_join/out': ['event-member_join'],
      'join_request/out': ['event-join_request'],
      'a/out': [],
      'n1/out': [],
    })
  })

  it('blocks dragging the join request line onto a node already on the message line, and says why', async () => {
    const { wrapper } = mountEvents(CHECKED)
    await flushPromises()
    wrapper.findComponent(VueFlow).vm.$emit('connectStart', { nodeId: 'join_request', handleId: 'out', handleType: 'source' })
    await nextTick()
    expect(cell(wrapper, 'a', 'in')).toContain('drag-blocked')
    expect(cell(wrapper, 'a2', 'in')).toContain('drag-blocked')
    expect(cell(wrapper, 'b', 'in')).toContain('drag-blocked')
    expect(cell(wrapper, 'c', 'in')).toContain('drag-ok')
    expect(cell(wrapper, 'n2', 'in')).toContain('drag-ok')

    wrapper.findComponent(ConnectionWatch).vm.$emit('change', { inProgress: true, isValid: false, toHandle: { nodeId: 'a', id: 'in', type: 'target' }, pointer: { x: 120, y: 60 } })
    await nextTick()
    expect(wrapper.get('[data-testid="connect-hint"]').text()).toBe(i18n.global.t('blueprintEditor.connect.event_mixed'))
  })

  it('lets a line of the same event join a node already on it', async () => {
    const { wrapper } = mountEvents(CHECKED)
    await flushPromises()
    wrapper.findComponent(VueFlow).vm.$emit('connectStart', { nodeId: 'a2', handleId: 'in', handleType: 'target' })
    await nextTick()
    expect(cell(wrapper, 'message', 'out')).toContain('drag-ok')
    expect(cell(wrapper, 'member_join', 'out')).toContain('drag-blocked')
    expect(cell(wrapper, 'n1', 'out')).toContain('drag-ok')
  })
})
