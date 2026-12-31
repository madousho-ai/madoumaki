import { describe, expect, it } from 'vitest'
import { BLUEPRINT_OPTIONS, MAIN_GRAPH } from './fixtures'
import { graphScope } from './scope'

const protocolOf = (ref: { kind: 'platform' | 'group'; id: number }) => BLUEPRINT_OPTIONS.llm_upstreams.platform?.find((u) => ref.kind === 'platform' && u.id === ref.id)?.protocol

describe('mock graph scope', () => {
  it('gives the decision refs of the main blueprint the fields the editor completes, without evt', () => {
    const scope = graphScope(MAIN_GRAPH, protocolOf)
    expect(Object.keys(scope).sort()).toEqual(['d1', 'd2', 'kvdb1', 'kvdb2', 'kvdb3', 'kvdb4', 'kvdb5', 'run'])
    expect(scope.d2.fields?.human.fields?.prob).toEqual({ kind: 'number', unit: true })
    expect(scope.d2.fields?.reason.fields?.answer.values).toEqual(['topic', 'friend', 'unclear'])
    expect(Object.keys(scope.d2.fields?.reason.fields?.probs.fields ?? {})).toEqual(['topic', 'friend', 'unclear'])
  })

  it('gives KV nodes their command result', () => {
    const scope = graphScope(MAIN_GRAPH, protocolOf)
    expect(scope.kvdb2.fields?.value).toEqual({ kind: 'number' })
  })
})
