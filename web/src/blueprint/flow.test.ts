import { describe, expect, it } from 'vitest'
import type { Graph } from '../api/gen/types.gen'
import {
  CONNECTION_REASONS,
  connectionProblem,
  edgeId,
  flowToGraph,
  graphToFlow,
  isValidConnection,
  newId,
  replacedEdge,
  NODE_DESCRIPTION,
  nodeHeight,
  PORT_ROW,
  renameNodeRef,
  uniqueName,
  unreachableNodes,
  type CanvasNode,
} from './flow'
import { portLookup, portTable } from './ports'
import { OPTIONS } from '../testing/ports.fixture'

const GRAPH: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', name: '', ref: '', pos: [0, 0], config: { enrich: { references: true, public_pages: false, images: true, personal_channel: false } } },
    {
      id: 'k3f9a2',
      kind: 'decision',
      name: '金钱',
      ref: 'd1',
      pos: [240, 12.5],
      config: {
        llm_upstream: { kind: 'platform', id: 3 },
        model: { preset_id: 11 },
        blocks: ['message', 'sender'],
        questions: [
          { name: 'money', type: 'yes_no', instructions: '是否包含金钱相关内容', options: [] },
          { name: 'kind', type: 'choice', instructions: '哪一类', options: [{ name: 'ad', description: '推广' }, { name: 'chat', description: '' }] },
        ],
      },
      inputs: { material: { ref: 'evt.message' } },
    },
    { id: 'r1a2b3', kind: 'record_sink', name: '记录', ref: 'r1', pos: [480, 0], config: { image_storage: 'metadata' } },
    { id: 'l1a2b3', kind: 'add_labels', name: '标签', ref: 'l1', pos: [480, 160], config: { labels: [] } },
  ],
  edges: [
    { from: 'message', port: 'out', to: 'k3f9a2' },
    { from: 'k3f9a2', port: 'out', to: 'r1a2b3' },
  ],
}

describe('graphToFlow / flowToGraph', () => {
  const table = portTable(OPTIONS)

  it('round-trips a graph without losing fields', () => {
    const { nodes, edges } = graphToFlow(GRAPH, table)
    expect(flowToGraph(nodes, edges)).toEqual(GRAPH)
    const bare = graphToFlow(GRAPH)
    expect(flowToGraph(bare.nodes, bare.edges)).toEqual(GRAPH)
  })

  it('maps nodes and edges onto the canvas shape, the edge landing on the target execution input', () => {
    const { nodes, edges } = graphToFlow(GRAPH, table)
    expect(nodes[1]).toMatchObject({ id: 'k3f9a2', type: 'decision', position: { x: 240, y: 12.5 }, data: { name: '金钱', ref: 'd1', inputs: { material: { ref: 'evt.message' } } } })
    expect(nodes[0].deletable).toBe(false)
    expect(nodes[1].deletable).toBe(true)
    expect(edges[0]).toEqual({ id: 'message/out', source: 'message', sourceHandle: 'out', target: 'k3f9a2', targetHandle: 'in' })
    expect(graphToFlow(GRAPH).edges[0].targetHandle).toBeNull()
    expect(edgeId('k3f9a2', 'out')).toBe('k3f9a2/out')
  })

  it('copies config and inputs so canvas edits do not reach the source graph', () => {
    const { nodes, edges } = graphToFlow(GRAPH)
    ;(nodes[2].data.config as { image_storage: string }).image_storage = 'stored'
    nodes[1].data.inputs!.material = { ref: 'evt.reply_message' }
    expect(GRAPH.nodes![2].config).toEqual({ image_storage: 'metadata' })
    expect(GRAPH.nodes![1].inputs).toEqual({ material: { ref: 'evt.message' } })
    const back = flowToGraph(nodes, edges)
    ;(nodes[2].data.config as { image_storage: string }).image_storage = 'metadata'
    expect(back.nodes![2].config).toEqual({ image_storage: 'stored' })
  })

  it('writes schema 4, keeps a missing ref empty and leaves out empty inputs', () => {
    const { nodes, edges } = graphToFlow({ schema: 4, nodes: [{ id: 'x', kind: 'add_labels', name: 'n', pos: [0, 0], config: { labels: [] }, inputs: {} }], edges: [] })
    expect(nodes[0].data.ref).toBe('')
    const out = flowToGraph(nodes, edges)
    expect(out.schema).toBe(4)
    expect('inputs' in out.nodes![0]).toBe(false)
  })

  it('ignores canvas-only node and edge state', () => {
    const { nodes, edges } = graphToFlow(GRAPH, table)
    const decorated = nodes.map((n) => ({ ...n, selected: true, dragging: false, measured: { width: 168, height: 107 }, class: 'bp-unreachable' }))
    expect(flowToGraph(decorated, edges.map((e) => ({ ...e, selected: true, class: 'x' })))).toEqual(GRAPH)
  })

  it('leaves the description out of nodes that have none', () => {
    const { nodes, edges } = graphToFlow(GRAPH)
    expect(nodes.every((n) => !n.data.description)).toBe(true)
    expect(flowToGraph(nodes, edges).nodes!.some((n) => 'description' in n)).toBe(false)
  })

  it('carries a node description both ways', () => {
    const described: Graph = { ...GRAPH, nodes: GRAPH.nodes!.map((n) => (n.id === 'k3f9a2' ? { ...n, description: '看消息里有没有谈钱' } : n)) }
    const { nodes, edges } = graphToFlow(described)
    expect(nodes[1].data.description).toBe('看消息里有没有谈钱')
    expect(flowToGraph(nodes, edges)).toEqual(described)
  })

  it('drops the key once the description is cleared', () => {
    const described: Graph = { ...GRAPH, nodes: GRAPH.nodes!.map((n) => (n.id === 'r1a2b3' ? { ...n, description: '留个底' } : n)) }
    const { nodes, edges } = graphToFlow(described)
    const cleared = nodes.map((n) => (n.id === 'r1a2b3' ? { ...n, data: { ...n.data, description: '' } } : n))
    const out = flowToGraph(cleared, edges)
    expect('description' in out.nodes!.find((n) => n.id === 'r1a2b3')!).toBe(false)
    expect(out).toEqual(GRAPH)
  })
})

describe('nodeHeight', () => {
  const ports = { inputs: [1, 2], outputs: [1] }

  it('adds a fixed band for a node with a description, so the ports start lower', () => {
    expect(nodeHeight(ports)).toBe(76 + 2 * PORT_ROW)
    expect(nodeHeight(ports, '')).toBe(nodeHeight(ports))
    expect(nodeHeight(ports, '看消息里有没有谈钱')).toBe(nodeHeight(ports) + NODE_DESCRIPTION)
    expect(nodeHeight(ports, 'x'.repeat(120))).toBe(nodeHeight(ports, 'x'))
    expect(NODE_DESCRIPTION).toBeGreaterThan(0)
  })
})

describe('unreachableNodes', () => {
  it('takes the nodes the check says will not run', () => {
    const got = unreachableNodes([
      { location: 'nodes/d2', code: 'unreachable' },
      { location: 'nodes/d3', code: 'unreachable' },
      { location: 'nodes/d4', code: 'maybe_nil' },
      { location: 'nodes/d5/config/expr', code: 'unreachable' },
      { location: 'graph', code: 'unreachable' },
    ])
    expect([...got]).toEqual(['d2', 'd3'])
    expect(unreachableNodes(null).size).toBe(0)
  })
})

describe('isValidConnection', () => {
  const table = portTable(OPTIONS)
  const { nodes, edges } = graphToFlow(GRAPH, table)
  const extra: Pick<CanvasNode, 'id' | 'type'>[] = [
    { id: 'k2', type: 'decision' },
    { id: 'c1', type: 'condition' },
    { id: 'c2', type: 'condition' },
    { id: 'member_join', type: 'event_source' },
  ]
  const ports = portLookup([...nodes, ...extra], table)
  const conn = (source: string, sourceHandle: string, target: string, targetHandle: string) => ({ source, sourceHandle, target, targetHandle })
  const edge = (source: string, sourceHandle: string, target: string, targetHandle = 'in') => ({ id: edgeId(source, sourceHandle), ...conn(source, sourceHandle, target, targetHandle) })
  const ok = (c: ReturnType<typeof conn>, list: Parameters<typeof isValidConnection>[1] = []) => isValidConnection(c, list, ports)

  it('accepts an execution output to an execution input', () => {
    expect(ok(conn('k3f9a2', 'out', 'l1a2b3', 'in'), edges.filter((e) => e.id !== 'k3f9a2/out'))).toBe(true)
  })

  it('rejects unknown ports, input to output, and anything into a message source', () => {
    expect(ok(conn('r1a2b3', 'in', 'l1a2b3', 'in'))).toBe(false)
    expect(ok(conn('l1a2b3', 'out', 'message', 'out'))).toBe(false)
    expect(ok(conn('l1a2b3', 'out', 'member_join', 'in'))).toBe(false)
    expect(ok(conn('l1a2b3', 'missing', 'r1a2b3', 'in'))).toBe(false)
    expect(ok(conn('ghost', 'out', 'r1a2b3', 'in'))).toBe(false)
  })

  it('has no data ports to connect', () => {
    expect(ok(conn('message', 'out', 'k2', 'material'))).toBe(false)
    expect(ok(conn('message', 'message', 'k2', 'in'))).toBe(false)
  })

  it('rejects a connection to the same node', () => {
    expect(ok(conn('l1a2b3', 'out', 'l1a2b3', 'in'))).toBe(false)
  })

  it('allows one edge per execution output, many per execution input', () => {
    expect(ok(conn('c1', 'yes', 'l1a2b3', 'in'), [edge('c1', 'yes', 'r1a2b3')])).toBe(false)
    expect(ok(conn('c2', 'no', 'k2', 'in'), [edge('c1', 'no', 'k2')])).toBe(true)
    expect(ok(conn('member_join', 'out', 'k2', 'in'), [edge('message', 'out', 'k2')])).toBe(true)
  })

  it('rejects an execution cycle', () => {
    const chain = [...edges, edge('r1a2b3', 'out', 'l1a2b3')]
    expect(ok(conn('l1a2b3', 'out', 'k3f9a2', 'in'), chain)).toBe(false)
    expect(ok(conn('l1a2b3', 'out', 'k3f9a2', 'in'), edges)).toBe(true)
  })
})

describe('connectionProblem', () => {
  const table = portTable(OPTIONS)
  const nodes = [
    { id: 'message', type: 'event_source' },
    { id: 'k1', type: 'decision' },
    { id: 'k2', type: 'decision' },
    { id: 'k3', type: 'decision' },
    { id: 'c1', type: 'condition' },
    { id: 'c2', type: 'condition' },
  ]
  type E = [source: string, sourceHandle: string, target: string, targetHandle: string]
  const edge = ([source, sourceHandle, target, targetHandle]: E) => ({ id: edgeId(source, sourceHandle), source, sourceHandle, target, targetHandle })
  const ports = portLookup(nodes, table)

  const rows: { name: string; conn: E; edges?: E[]; want: ReturnType<typeof connectionProblem> }[] = [
    { name: 'a node to itself', conn: ['k1', 'out', 'k1', 'in'], want: { code: 'self' } },
    { name: 'a port that does not exist', conn: ['k1', 'ghost', 'k2', 'in'], want: { code: 'port_unknown' } },
    { name: 'an input to an input', conn: ['k1', 'in', 'k2', 'in'], want: { code: 'port_unknown' } },
    { name: 'the source out to a decision material', conn: ['message', 'out', 'k1', 'material'], want: { code: 'port_unknown' } },
    { name: 'a second edge from a condition yes', conn: ['c1', 'yes', 'k2', 'in'], edges: [['c1', 'yes', 'k1', 'in']], want: { code: 'output_taken' } },
    { name: 'two condition no outputs into one decision in', conn: ['c2', 'no', 'k3', 'in'], edges: [['c1', 'no', 'k3', 'in']], want: null },
    { name: 'd1 out back to d1 in through d2', conn: ['k2', 'out', 'k1', 'in'], edges: [['k1', 'out', 'k2', 'in']], want: { code: 'cycle' } },
    { name: 'the source out to a decision in', conn: ['message', 'out', 'k1', 'in'], want: null },
  ]

  it.each(rows)('$name', ({ conn, edges = [], want }) => {
    const list = edges.map(edge)
    const [source, sourceHandle, target, targetHandle] = conn
    expect(connectionProblem({ source, sourceHandle, target, targetHandle }, list, ports)).toEqual(want)
    expect(isValidConnection({ source, sourceHandle, target, targetHandle }, list, ports)).toBe(want === null)
  })

  it('checks the reasons in order and covers every one', () => {
    const covered = new Set(rows.flatMap((r) => (r.want ? [r.want.code] : [])))
    expect([...CONNECTION_REASONS].filter((c) => !covered.has(c))).toEqual([])
    const taken = [edge(['c1', 'yes', 'k1', 'in'])]
    expect(connectionProblem({ source: 'c1', sourceHandle: 'yes', target: 'c1', targetHandle: 'in' }, taken, ports)?.code).toBe('self')
    expect(connectionProblem({ source: 'c1', sourceHandle: 'yes', target: 'k1', targetHandle: 'material' }, taken, ports)?.code).toBe('port_unknown')
  })

  it('lets a new edge from a taken execution output replace the old one, and says which', () => {
    const list = [edge(['c1', 'yes', 'k1', 'in'])]
    const conn = { source: 'c1', sourceHandle: 'yes', target: 'k2', targetHandle: 'in' }
    expect(connectionProblem(conn, list, ports, { replace: true })).toBeNull()
    expect(replacedEdge(conn, list, ports)?.id).toBe('c1/yes')
    expect(replacedEdge({ source: 'c1', sourceHandle: 'no', target: 'k2', targetHandle: 'in' }, list, ports)).toBeUndefined()
    expect(replacedEdge({ source: 'c1', sourceHandle: 'ghost', target: 'k2', targetHandle: 'in' }, list, ports)).toBeUndefined()
    const loop = [edge(['k1', 'out', 'k2', 'in']), edge(['k2', 'out', 'k3', 'in'])]
    expect(connectionProblem({ source: 'k2', sourceHandle: 'out', target: 'k1', targetHandle: 'in' }, loop, ports, { replace: true })?.code).toBe('cycle')
  })
})

describe('ids and names', () => {
  it('makes ids that match the graph rule and are not taken, never a message source ID', () => {
    const id = newId(['abc', 'message', 'member_join', 'join_request'])
    expect(id).toMatch(/^[a-z0-9]{6}$/)
    expect(['abc', 'message', 'member_join', 'join_request']).not.toContain(id)
  })

  it('makes names unique within the graph', () => {
    expect(uniqueName('记录', ['消息源'])).toBe('记录')
    expect(uniqueName('记录', ['记录', '记录 2'])).toBe('记录 3')
  })
})

describe('renameNodeRef', () => {
  const REFERENCED: Graph = {
    schema: 4,
    nodes: [
      GRAPH.nodes![0],
      GRAPH.nodes![1],
      { id: 'c1', kind: 'condition', name: '多半是广告', ref: 'c1', pos: [480, 0], config: { expr: 'd1.money.prob >= 0.5 and evt.reply_sender != nil' } },
      { id: 'c2', kind: 'condition', name: '选了广告', ref: 'c2', pos: [480, 160], config: { expr: 'd1.d1x.answer == "d1" or d10.money.prob > 0.5' } },
    ],
    edges: [
      { from: 'message', port: 'out', to: 'k3f9a2' },
      { from: 'k3f9a2', port: 'out', to: 'c1' },
      { from: 'c1', port: 'yes', to: 'c2' },
    ],
  }
  const exprs = (g: Graph) => Object.fromEntries(g.nodes!.filter((n) => n.kind === 'condition').map((n) => [n.id, (n.config as { expr: string }).expr]))

  it('renames d1 referenced by two condition nodes to jev in the expressions, leaving the edges and inputs alone', () => {
    const { nodes, edges } = graphToFlow(REFERENCED)
    const out = flowToGraph(renameNodeRef(nodes, 'k3f9a2', 'jev'), edges)
    expect(out.nodes!.find((n) => n.id === 'k3f9a2')!.ref).toBe('jev')
    expect(out.nodes!.find((n) => n.id === 'k3f9a2')!.inputs).toEqual({ material: { ref: 'evt.message' } })
    expect(exprs(out)).toEqual({
      c1: 'jev.money.prob >= 0.5 and evt.reply_sender != nil',
      c2: 'jev.d1x.answer == "d1" or d10.money.prob > 0.5',
    })
    expect(out.edges).toEqual(REFERENCED.edges)
  })

  it('renames d1 inside every template field of a KV node, leaving the op and the other fields alone', () => {
    const g: Graph = {
      schema: 4,
      nodes: [
        GRAPH.nodes![0],
        GRAPH.nodes![1],
        {
          id: 'w1',
          kind: 'kv_write',
          name: '记一下',
          ref: 'kvdb1',
          pos: [480, 0],
          config: { op: 'hash_set', key: 'd1:{{ d1.money.answer }}', field: 'f', value: '{{ d1.money.prob }} d1', max_wait: 10 },
        },
      ],
      edges: [{ from: 'k3f9a2', port: 'out', to: 'w1' }],
    }
    const { nodes, edges } = graphToFlow(g)
    const out = flowToGraph(renameNodeRef(nodes, 'k3f9a2', 'jev'), edges)
    expect(out.nodes!.find((n) => n.id === 'w1')!.config).toEqual({ op: 'hash_set', key: 'd1:{{ jev.money.answer }}', field: 'f', value: '{{ jev.money.prob }} d1', max_wait: 10 })
  })

  it('renames d1 referenced by a condition node and a send message node, inside the text only within {{ }}', () => {
    const g: Graph = {
      schema: 4,
      nodes: [
        GRAPH.nodes![0],
        GRAPH.nodes![1],
        { id: 'c1', kind: 'condition', name: '条件', ref: 'c1', pos: [480, 0], config: { expr: 'd1.money.prob >= 0.5' } },
        {
          id: 'm1',
          kind: 'send_message',
          name: '提醒',
          ref: 'a1',
          pos: [720, 0],
          config: { text: 'd1 说：{{ d1.money.answer }}', mention_admins: false, mentions: [], delete_after: 0 },
          inputs: { '@mention': { ref: 'evt.sender' } },
        },
      ],
      edges: [],
    }
    const { nodes, edges } = graphToFlow(g)
    const out = flowToGraph(renameNodeRef(nodes, 'k3f9a2', 'jev'), edges)
    expect((out.nodes!.find((n) => n.id === 'c1')!.config as { expr: string }).expr).toBe('jev.money.prob >= 0.5')
    expect((out.nodes!.find((n) => n.id === 'm1')!.config as { text: string }).text).toBe('d1 说：{{ jev.money.answer }}')
    expect(out.nodes!.find((n) => n.id === 'm1')!.inputs).toEqual({ '@mention': { ref: 'evt.sender' } })
  })

  it('follows an intermediate name and comes back to a consistent graph', () => {
    const { nodes, edges } = graphToFlow(REFERENCED)
    const invalid = renameNodeRef(nodes, 'k3f9a2', '1a')
    expect(exprs(flowToGraph(invalid, edges)).c1).toBe('1a.money.prob >= 0.5 and evt.reply_sender != nil')
    const half = renameNodeRef(nodes, 'k3f9a2', 'd')
    expect(exprs(flowToGraph(half, edges)).c2).toBe('d.d1x.answer == "d1" or d10.money.prob > 0.5')
    const back = renameNodeRef(half, 'k3f9a2', 'd1')
    expect(flowToGraph(back, edges)).toEqual(REFERENCED)
  })

  it('only sets the ref when the old name is empty, and returns the same list when nothing changes', () => {
    const { nodes, edges } = graphToFlow(REFERENCED)
    const blank = nodes.map((n) => (n.id === 'k3f9a2' ? { ...n, data: { ...n.data, ref: '' } } : n))
    const r = renameNodeRef(blank, 'k3f9a2', 'jev')
    expect(r.find((n) => n.id === 'k3f9a2')!.data.ref).toBe('jev')
    expect(exprs(flowToGraph(r, edges))).toEqual(exprs(REFERENCED))
    expect(renameNodeRef(nodes, 'k3f9a2', 'd1')).toBe(nodes)
    expect(renameNodeRef(nodes, 'ghost', 'x')).toBe(nodes)
  })
})
