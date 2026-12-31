import { describe, expect, it } from 'vitest'
import { OPTIONS } from '../testing/ports.fixture'
import { isValidConnection } from './flow'
import { CATEGORY, KIND_ORDER } from './context'
import { defaultConfig } from './config'
import { dataInputs, execInput, kindPorts, newRef, nodePorts, portLookup, portNames, portTable, REF_INPUT } from './ports'

describe('portTable', () => {
  const table = portTable(OPTIONS)

  it('puts only the execution ports of the kind table on the canvas', () => {
    expect(portNames(kindPorts(table, 'decision'))).toEqual({ inputs: ['in'], outputs: ['out'] })
    expect(portNames(kindPorts(table, 'condition'))).toEqual({ inputs: ['in'], outputs: ['yes', 'no'] })
    expect(portNames(kindPorts(table, 'record_sink'))).toEqual({ inputs: ['in'], outputs: ['out'] })
    expect(portNames(kindPorts(table, 'send_message'))).toEqual({ inputs: ['in'], outputs: ['out'] })
  })

  it('gives a message source only its execution output, whatever its config', () => {
    expect(portNames(nodePorts(table, { id: 'message', type: 'event_source' }))).toEqual({ inputs: [], outputs: ['out'] })
    expect(execInput(table, 'event_source')).toBeUndefined()
    expect(execInput(table, 'decision')).toBe('in')
  })

  it('keeps the data inputs apart for the inspector', () => {
    expect(dataInputs(table, 'decision').map((p) => [p.name, p.type, !!p.required])).toEqual([['material', 'event', true]])
    expect(dataInputs(table, 'record_sink').map((p) => [p.name, p.type, !!p.required])).toEqual([['subject', 'event', false]])
    expect(dataInputs(table, 'send_message').map((p) => p.name)).toEqual(['@mention', '@reply'])
    expect(dataInputs(table, 'condition')).toEqual([])
    expect(dataInputs(table, undefined)).toEqual([])
  })

  it('has no ports for unknown kinds or missing options', () => {
    expect(kindPorts(table, 'ghost')).toEqual({ inputs: [], outputs: [] })
    expect(kindPorts(portTable(null), 'decision')).toEqual({ inputs: [], outputs: [] })
    expect(portLookup([], table)('x')).toBeUndefined()
  })

  it('looks up each node by its kind', () => {
    const ports = portLookup(
      [
        { id: 'message', type: 'event_source' },
        { id: 'c9d8e7', type: 'condition' },
      ],
      table,
    )
    expect(portNames(ports('c9d8e7')!)).toEqual({ inputs: ['in'], outputs: ['yes', 'no'] })
    expect(portNames(ports('message')!)).toEqual({ inputs: [], outputs: ['out'] })
  })
})

describe('action node ports', () => {
  const table = portTable(OPTIONS)

  it('reads the action kinds with one execution input and output, the targets as data inputs', () => {
    expect(dataInputs(table, 'delete_message').map((p) => [p.name, p.kind, p.type])).toEqual([['message', 'data_in', 'message']])
    for (const k of ['kick', 'ban', 'mute']) {
      expect(portNames(kindPorts(table, k))).toEqual({ inputs: ['in'], outputs: ['out'] })
      expect(dataInputs(table, k).map((p) => [p.name, p.type])).toEqual([['participant', 'participant']])
    }
    expect(newRef(table, 'mute', ['a1'])).toBe('a2')
    expect(newRef(table, 'kick', [])).toBe('a1')
  })

  it('reads approve and decline', () => {
    for (const k of ['approve_join_request', 'decline_join_request']) {
      expect(portNames(kindPorts(table, k))).toEqual({ inputs: ['in'], outputs: ['out'] })
      expect(dataInputs(table, k).map((p) => [p.name, p.type])).toEqual([['join_request', 'join_request']])
    }
  })
})

describe('newRef', () => {
  const table = portTable(OPTIONS)

  it('gives a message source no ref name', () => {
    expect(newRef(table, 'event_source', [])).toBe('')
  })

  // 生成的种类表里现在每种都有前缀；把一行的前缀改空来表达这条规则
  it('gives kinds without a ref prefix no ref name', () => {
    const row = OPTIONS.node_kinds!.find((k) => k.kind === 'condition')!
    const bare = portTable({ node_kinds: [{ ...row, ref_prefix: '' }] })
    expect(newRef(bare, 'condition', [])).toBe('')
    expect(newRef(table, 'condition', [])).toBe('c1')
  })

  it('takes the smallest positive integer not used yet', () => {
    expect(newRef(table, 'decision', [])).toBe('d1')
    expect(newRef(table, 'decision', ['', 'd1', 'd3'])).toBe('d2')
    expect(newRef(table, 'condition', ['c1', 'c2', ''])).toBe('c3')
    expect(newRef(table, 'record_sink', ['d1'])).toBe('r1')
  })
})

describe('connections between kinds', () => {
  const table = portTable(OPTIONS)
  const ports = portLookup(
    [
      { id: 'message', type: 'event_source' },
      { id: 'd8k2m1', type: 'decision' },
      { id: 'x1y2z3', type: 'delete_message' },
    ],
    table,
  )
  const conn = (source: string, sourceHandle: string, target: string, targetHandle: string) => ({ source, sourceHandle, target, targetHandle })

  it('connects execution outputs to execution inputs and never to a data input', () => {
    expect(isValidConnection(conn('message', 'out', 'd8k2m1', 'in'), [], ports)).toBe(true)
    expect(isValidConnection(conn('d8k2m1', 'out', 'x1y2z3', 'in'), [], ports)).toBe(true)
    expect(isValidConnection(conn('message', 'out', 'd8k2m1', 'material'), [], ports)).toBe(false)
    expect(isValidConnection(conn('message', 'out', 'x1y2z3', 'message'), [], ports)).toBe(false)
  })
})

describe('kv nodes', () => {
  it('are listed in the node order', () => {
    expect(KIND_ORDER).toContain('kv_read')
    expect(KIND_ORDER).toContain('kv_write')
    expect(CATEGORY.kv_read).toBe('data')
    expect(CATEGORY.kv_write).toBe('data')
    const fields = ['key', 'member', 'field', 'value', 'amount', 'seconds', 'expires_in']
    expect(REF_INPUT.kv_read).toEqual({ fields, template: true })
    expect(REF_INPUT.kv_write).toEqual({ fields, template: true })
    expect(defaultConfig('kv_read', 'message', [])).toEqual({ op: 'get', key: '', max_wait: 10 })
    expect(defaultConfig('kv_write', 'message', [])).toEqual({ op: 'set', key: '', value: '', if: 'always', expiry: 'clear', max_wait: 10 })
  })
})

describe('switch node ports', () => {
  const table = portTable(OPTIONS)
  const node = (branches: unknown) => ({ id: 'sw', type: 'switch', data: { config: { branches } } })

  it('puts the branches in config order with their labels, then else', () => {
    const p = nodePorts(table, node([
      { id: 'b2', name: '/help', expr: 'evt.message.text == "/help"' },
      { id: 'b1', name: '', expr: 'evt.message.text == "/start"' },
      { id: 'b3', name: '', expr: '' },
    ]))
    expect(p.inputs.map((x) => x.name)).toEqual(['in'])
    expect(p.outputs).toEqual([
      { name: 'b2', kind: 'exec_out', label: '/help' },
      { name: 'b1', kind: 'exec_out', label: 'evt.message.text == "/start"' },
      { name: 'b3', kind: 'exec_out', label: '' },
      { name: 'else', kind: 'exec_out' },
    ])
  })

  it('has only else without branches', () => {
    expect(nodePorts(table, node([])).outputs.map((x) => x.name)).toEqual(['else'])
    expect(nodePorts(table, { id: 'sw', type: 'switch' }).outputs.map((x) => x.name)).toEqual(['else'])
  })

  it('does not list else twice when a branch is called else', () => {
    expect(nodePorts(table, node([{ id: 'else', name: 'x', expr: 'true' }])).outputs.map((x) => [x.name, x.label])).toEqual([['else', 'x']])
  })

  it('gives each switch node its own ports through the lookup, other kinds the kind table ones', () => {
    const look = portLookup(
      [
        node([{ id: 'b1', name: 'a', expr: 'true' }]),
        { id: 'sw2', type: 'switch', data: { config: { branches: [{ id: 'b9', name: '', expr: 'false' }] } } },
        { id: 'q1', type: 'quick_condition', data: { config: { not_bot: true } } },
      ],
      table,
    )
    expect(look('sw')!.outputs.map((x) => x.name)).toEqual(['b1', 'else'])
    expect(look('sw2')!.outputs.map((x) => x.name)).toEqual(['b9', 'else'])
    expect(portNames(look('q1')!)).toEqual({ inputs: ['in'], outputs: ['yes', 'no'] })
    expect(look('q1')!.outputs.map((x) => x.label)).toEqual([undefined, undefined])
  })
})
