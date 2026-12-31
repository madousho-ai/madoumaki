import { describe, expect, it } from 'vitest'
import type { Graph, Step } from '../api/gen/types.gen'
import { OPTIONS } from '../testing/ports.fixture'
import { sourceStep, v4Trace } from '../testing/trace.fixture'
import { portNames, portTable } from './ports'
import { portLabel, switchView, tracePorts } from './trace'

const table = portTable(OPTIONS)

const HELP = 'evt.message.text == "/help"'
const START = 'evt.message.text == "/start"'

const GRAPH: Graph = {
  schema: 4,
  nodes: [
    { id: 'message', kind: 'event_source', name: '', ref: '', pos: [0, 0], config: { enrich: {} } },
    {
      id: 'sw',
      kind: 'switch',
      name: '命令',
      ref: 'sw1',
      pos: [240, 0],
      config: { branches: [{ id: 'b1', name: '/help', expr: HELP }, { id: 'b2', name: '', expr: START }] },
    },
    { id: 'sw2', kind: 'switch', name: '另一个', ref: 'sw2', pos: [240, 200], config: { branches: [{ id: 'b9', name: 'nine', expr: 'true' }] } },
    { id: 'c1', kind: 'condition', name: '', ref: 'c1', pos: [480, 0], config: { expr: 'true' } },
  ],
  edges: [
    { from: 'message', port: 'out', to: 'sw' },
    { from: 'sw', port: 'b2', to: 'c1' },
  ],
}

function switchStep(over: Partial<Step> = {}): Step {
  return { node_id: 'sw', kind: 'switch', name: '命令', started_at: '', duration_ms: 1, status: 'ok', port: null, ...over }
}

describe('switchView', () => {
  it('names the branch taken and every branch evaluated from the graph of the run', () => {
    const v = switchView(
      switchStep({
        port: 'b2',
        branch: 'b2',
        evals: [
          { branch: 'b1', value: false, reads: [{ path: 'evt.message.text', nil: false, value: '/start' }] },
          { branch: 'b2', value: true, reads: [] },
        ],
      }),
      GRAPH,
    )
    expect(v).toEqual({
      taken: 'b2',
      takenLabel: START,
      evals: [
        { branch: 'b1', label: '/help', expr: HELP, value: false, reads: [{ path: 'evt.message.text', nil: false, value: '/start' }] },
        { branch: 'b2', label: START, expr: START, value: true, reads: [] },
      ],
    })
  })

  it('has no label for else and keeps an expression error on its branch', () => {
    const err = { code: 'nil_access', detail: '', param: '', from: 0, to: 3 }
    expect(switchView(switchStep({ port: 'else', branch: 'else', evals: [{ branch: 'b1', value: false, reads: null }] }), GRAPH)).toEqual({
      taken: 'else',
      takenLabel: '',
      evals: [{ branch: 'b1', label: '/help', expr: HELP, value: false, reads: null }],
    })
    expect(switchView(switchStep({ status: 'failed', evals: [{ branch: 'b1', value: null, reads: null, error: err }] }), GRAPH)).toEqual({
      taken: '',
      takenLabel: '',
      evals: [{ branch: 'b1', label: '/help', expr: HELP, value: null, reads: null, error: err }],
    })
  })

  it('falls back to the branch ID for a branch the graph no longer has', () => {
    expect(switchView(switchStep({ port: 'bgone', branch: 'bgone', evals: [{ branch: 'bgone', value: true, reads: [] }] }), GRAPH)).toEqual({
      taken: 'bgone',
      takenLabel: 'bgone',
      evals: [{ branch: 'bgone', label: 'bgone', expr: '', value: true, reads: [] }],
    })
    expect(switchView(switchStep({ port: 'b1', branch: 'b1', evals: null }), null)).toEqual({ taken: 'b1', takenLabel: 'b1', evals: [] })
  })

  it('is only for switch steps', () => {
    expect(switchView(sourceStep(), GRAPH)).toBeNull()
  })
})

describe('portLabel', () => {
  it('shows a switch port by the name of its branch, falling back to the condition', () => {
    expect(portLabel(switchStep({ port: 'b1', branch: 'b1' }), GRAPH)).toBe('/help')
    expect(portLabel(switchStep({ port: 'b2', branch: 'b2' }), GRAPH)).toBe(START)
  })

  it('leaves else, ports of other kinds and a missing port as they are', () => {
    expect(portLabel(switchStep({ port: 'else', branch: 'else' }), GRAPH)).toBe('else')
    expect(portLabel(sourceStep(), GRAPH)).toBe('out')
    expect(portLabel(switchStep({ status: 'failed' }), GRAPH)).toBe('')
  })
})

describe('tracePorts', () => {
  it('gives each switch node the ports of its own branches, then else', () => {
    const ports = tracePorts(table, GRAPH, v4Trace({ steps: [sourceStep(), switchStep({ port: 'b2', branch: 'b2' })] }))
    expect(ports.get('sw')!.outputs.map((p) => [p.name, p.label])).toEqual([
      ['b1', '/help'],
      ['b2', START],
      ['else', undefined],
    ])
    expect(ports.get('sw2')!.outputs.map((p) => [p.name, p.label])).toEqual([
      ['b9', 'nine'],
      ['else', undefined],
    ])
    expect(portNames(ports.get('c1')!)).toEqual({ inputs: ['in'], outputs: ['yes', 'no'] })
  })

  it('adds a branch the graph links or the run took that the config no longer has, to that switch node only', () => {
    const g: Graph = { ...GRAPH, edges: [...GRAPH.edges!, { from: 'sw', port: 'bold', to: 'c1' }] }
    const ports = tracePorts(table, g, v4Trace({ steps: [sourceStep(), switchStep({ port: 'bran', branch: 'bran' })] }))
    expect(ports.get('sw')!.outputs.map((p) => p.name)).toEqual(['b1', 'b2', 'else', 'bold', 'bran'])
    expect(ports.get('sw2')!.outputs.map((p) => p.name)).toEqual(['b9', 'else'])
  })
})
