import { describe, expect, it } from 'vitest'
import type { Graph, InputGot, Step, StepError, StepInput } from '../api/gen/types.gen'
import { OPTIONS } from '../testing/ports.fixture'
import { callStep, MAIN_BLUEPRINT, sourceStep, startStep, step, SUB_BLUEPRINT, subFrame, v4Trace } from '../testing/trace.fixture'
import { portNames, portTable } from './ports'
import { caughtCall, childFrame, failedAt, failedStep, filledShown, findFrame, gotShown, MAIN_FRAME, portLabel, switchView, traceFrames, tracePorts, walkTrace } from './trace'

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

const ERR: StepError = { category: 'upstream', reason: 'invalid_key' }
const OTHER_SUB = { id: 11, key: 'kwel001', name: '欢迎', version: 2 }

function nestedSteps(): Step[] {
  return [
    sourceStep(),
    callStep('c1', { end: 'returned', frame: subFrame([startStep(), step('x1', 'condition', { port: 'yes' }), step('x2', 'add_labels')]) }),
    step('a1', 'add_labels'),
    callStep('c2', { end: 'returned', frame: { blueprint: { ...OTHER_SUB }, steps: [startStep(), step('y1', 'record_sink')] } }),
  ]
}

describe('walkTrace', () => {
  it('visits a call step, then every step of the frame it called, then the rest of the outer frame, like records.Walk', () => {
    const seen: string[] = []
    walkTrace(v4Trace({ steps: nestedSteps() }), (f, s, i) => seen.push(`${f.id}:${f.frame.blueprint.key}:${s.node_id}@${i}`))
    expect(seen).toEqual([
      'main:main:message@0',
      'main:main:c1@1',
      'main/1:k3f9a2:start@0',
      'main/1:k3f9a2:x1@1',
      'main/1:k3f9a2:x2@2',
      'main:main:a1@2',
      'main:main:c2@3',
      'main/3:kwel001:start@0',
      'main/3:kwel001:y1@1',
    ])
  })

  it('does not go into a call step that has no frame', () => {
    const seen: string[] = []
    walkTrace(v4Trace({ steps: [sourceStep(), callStep('c1', { end: 'bypassed' }), step('a1', 'add_labels')] }), (f, s) => seen.push(`${f.id}:${s.node_id}`))
    expect(seen).toEqual(['main:message', 'main:c1', 'main:a1'])
  })

  it('visits nothing when the main frame has no steps', () => {
    const seen: string[] = []
    walkTrace(v4Trace({ main: { steps: null } }), (_f, s) => seen.push(s.node_id))
    expect(seen).toEqual([])
  })
})

describe('frames', () => {
  it('names the main frame main and a called frame by the frame it was called from and the index of the call step', () => {
    expect(MAIN_FRAME).toBe('main')
    expect(childFrame('main', 2)).toBe('main/2')
    expect(childFrame('main/2', 0)).toBe('main/2/0')
  })

  it('lists the main frame first, then each called frame in walk order, with the step that called it and its depth', () => {
    const t = v4Trace({ steps: nestedSteps() })
    const frames = traceFrames(t)
    expect(frames.map((f) => [f.id, f.frame.blueprint.key, f.depth, f.call && [f.call.frame, f.call.index, f.call.step.node_id]])).toEqual([
      ['main', 'main', 0, null],
      ['main/1', 'k3f9a2', 1, ['main', 1, 'c1']],
      ['main/3', 'kwel001', 1, ['main', 3, 'c2']],
    ])
  })

  it('keeps the outer frame ID in front of a frame called from inside a sub blueprint', () => {
    const inner = subFrame([startStep(), callStep('cc', { end: 'returned', frame: { blueprint: { ...OTHER_SUB }, steps: [startStep()] } })])
    const t = v4Trace({ steps: [sourceStep(), step('a1', 'add_labels'), callStep('c1', { end: 'returned', frame: inner })] })
    expect(traceFrames(t).map((f) => f.id)).toEqual(['main', 'main/2', 'main/2/1'])
    expect(findFrame(t, 'main/2/1')?.frame.blueprint.key).toBe('kwel001')
    expect(findFrame(t, 'main/2/1')?.call?.frame).toBe('main/2')
  })

  it('finds a frame by its ID and nothing for a step that called no frame or an index that does not exist', () => {
    const t = v4Trace({ steps: nestedSteps() })
    expect(findFrame(t, 'main')?.frame).toBe(t.main)
    expect(findFrame(t, 'main/3')?.frame.blueprint.key).toBe('kwel001')
    expect(findFrame(t, 'main/2')).toBeNull()
    expect(findFrame(t, 'main/9')).toBeNull()
    expect(findFrame(t, '')).toBeNull()
  })
})

describe('caughtCall', () => {
  const caught = [callStep('c1', { end: 'failed', frame: subFrame([startStep()]) }, { port: 'failed' }), step('a1', 'add_labels')]

  it('is a call step on the failed output with more steps after it in its frame', () => {
    expect(caughtCall(caught, 0)).toBe(true)
  })

  it('is not caught when the failed output was the last step, the call took out, or the step is not a call', () => {
    expect(caughtCall([caught[0]], 0)).toBe(false)
    expect(caughtCall([callStep('c1', { end: 'returned' }), step('a1', 'add_labels')], 0)).toBe(false)
    expect(caughtCall([step('q1', 'condition', { port: 'failed' }), step('a1', 'add_labels')], 0)).toBe(false)
    expect(caughtCall(caught, 1)).toBe(false)
    expect(caughtCall(caught, 5)).toBe(false)
  })
})

describe('failedAt', () => {
  const failing = (id: string, over: Partial<Step> = {}) => step(id, 'decision', { name: id.toUpperCase(), status: 'failed', port: null, error: ERR, ...over })

  it('is null when nothing failed', () => {
    expect(failedAt(v4Trace({ steps: nestedSteps() }))).toBeNull()
    expect(failedStep(v4Trace({ steps: nestedSteps() }))).toBeUndefined()
  })

  it('names a failed step of the main blueprint in the main frame', () => {
    const k1 = failing('k1')
    expect(failedAt(v4Trace({ steps: [sourceStep(), k1] }))).toEqual({ frame: 'main', blueprint: MAIN_BLUEPRINT, step: k1 })
  })

  it('does not count a failure the failed output of the call caught', () => {
    const t = v4Trace({
      steps: [sourceStep(), callStep('c1', { end: 'failed', frame: subFrame([startStep(), failing('k9')]) }, { port: 'failed' }), step('a1', 'add_labels')],
    })
    expect(failedAt(t)).toBeNull()
  })

  it('names the failed step inside the sub blueprint when the failed output was not connected', () => {
    const k9 = failing('k9')
    const t = v4Trace({ outcome: 'failed', steps: [sourceStep(), callStep('c1', { end: 'failed', frame: subFrame([startStep(), k9]) }, { port: 'failed' })] })
    expect(failedAt(t)).toEqual({ frame: 'main/1', blueprint: SUB_BLUEPRINT, step: k9 })
  })

  it('names the innermost step on an abort, not the call step that failed with it', () => {
    const k9 = failing('k9', { error: { category: 'timeout', reason: 'deadline' } })
    const call = callStep('c1', { end: 'aborted', frame: subFrame([startStep(), k9]) }, { status: 'failed', port: null, error: { category: 'timeout', reason: 'deadline' } })
    expect(failedAt(v4Trace({ outcome: 'aborted', steps: [sourceStep(), call] }))).toEqual({ frame: 'main/1', blueprint: SUB_BLUEPRINT, step: k9 })
  })

  it('takes the last failed step of a frame', () => {
    const k1 = failing('k1')
    const k2 = failing('k2')
    expect(failedAt(v4Trace({ steps: [sourceStep(), k1, k2] }))?.step).toBe(k2)
  })

  it('takes a later uncaught failure over an earlier caught one', () => {
    const k8 = failing('k8')
    const t = v4Trace({
      steps: [
        sourceStep(),
        callStep('c1', { end: 'failed', frame: subFrame([startStep(), failing('k9')]) }, { port: 'failed' }),
        step('a1', 'add_labels'),
        callStep('c3', { end: 'failed', frame: { blueprint: { ...OTHER_SUB }, steps: [startStep(), k8] } }, { port: 'failed' }),
      ],
    })
    expect(failedAt(t)).toEqual({ frame: 'main/3', blueprint: OTHER_SUB, step: k8 })
  })

  it('names the call step itself when it failed before entering a frame', () => {
    const call = callStep('c1', { end: 'failed' }, { status: 'failed', port: null, error: { category: 'nil_input', reason: 'evt.reply_message' } })
    expect(failedAt(v4Trace({ steps: [sourceStep(), call] }))).toEqual({ frame: 'main', blueprint: MAIN_BLUEPRINT, step: call })
  })

  it('does not count a failed step without an error', () => {
    expect(failedAt(v4Trace({ steps: [sourceStep(), failing('k1', { error: undefined })] }))).toBeNull()
  })
})

describe('gotShown', () => {
  it.each([
    [null, { kind: 'none', text: '' }],
    [{}, { kind: 'none', text: '' }],
    [{ nil: true }, { kind: 'nil', text: '' }],
    [{ nil: true, snapshot: 'reply_message' }, { kind: 'nilAt', text: 'reply_message' }],
    [{ snapshot: 'message' }, { kind: 'snapshot', text: 'message' }],
    [{ value: 3 }, { kind: 'value', text: '3' }],
    [{ value: 'a b' }, { kind: 'value', text: '"a b"' }],
    [{ value: false }, { kind: 'value', text: 'false' }],
    [{ value: '' }, { kind: 'value', text: '""' }],
  ] as [InputGot | null, ReturnType<typeof gotShown>][])('shows %j as %j', (got, want) => {
    expect(gotShown(got)).toEqual(want)
  })
})

describe('filledShown', () => {
  it.each([
    [{ ref: 'evt.reply_message' }, { kind: 'ref', text: 'evt.reply_message' }],
    [{ const: 0 }, { kind: 'const', text: '0' }],
    [{ const: false }, { kind: 'const', text: 'false' }],
    [{ const: '' }, { kind: 'const', text: '""' }],
    [{ const: '多 字' }, { kind: 'const', text: '"多 字"' }],
    [{}, { kind: 'none', text: '' }],
  ] as [Pick<StepInput, 'ref' | 'const'>, ReturnType<typeof filledShown>][])('shows %j as %j', (input, want) => {
    expect(filledShown(input)).toEqual(want)
  })
})
