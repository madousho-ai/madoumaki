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

  it('gives kinds without a ref prefix no ref name', () => {
    expect(newRef(table, 'switch', [])).toBe('')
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
