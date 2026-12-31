import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { i18n } from '../../i18n'
import type { Scope } from '../expr/complete'
import ExprInput from '../ExprInput.vue'
import { STATIC } from '../../mock/static'
import { EVT_FIELDS, evtFields } from '../../testing/events.fixture'
import ConditionInspector from './ConditionInspector.vue'

const CHECKED: Scope = { d1: { kind: 'struct', fields: { money: { kind: 'struct' } } }, run: { kind: 'struct', fields: { at: { kind: 'number' } } } }

function mountInspector(extra: Record<string, unknown> = {}) {
  return mount(ConditionInspector, { props: { config: { expr: 'true' }, scope: CHECKED, ...extra }, global: { plugins: [i18n] } })
}

const scopeOf = (w: ReturnType<typeof mountInspector>) => w.getComponent(ExprInput).props('scope') as Scope

enableAutoUnmount(afterEach)

describe('ConditionInspector scope', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  it.each(['message', 'member_join', 'join_request'] as const)('gives the expression evt with the properties of a %s line', (event) => {
    const scope = scopeOf(mountInspector({ options: STATIC.blueprint_options, event }))
    expect(evtFields(scope)).toEqual(EVT_FIELDS[event])
  })

  it('keeps the blueprint variables and run from the check beside evt', () => {
    const scope = scopeOf(mountInspector({ options: STATIC.blueprint_options, event: 'message' }))
    expect(Object.keys(scope).sort()).toEqual(['d1', 'evt', 'run'])
    expect(scope.d1).toEqual(CHECKED.d1)
    expect(scope.run).toEqual(CHECKED.run)
  })

  it('gives each property the fields of its type', () => {
    const scope = scopeOf(mountInspector({ options: STATIC.blueprint_options, event: 'join_request' }))
    expect(scope.evt.fields!.applicant.fields!.username).toEqual({ kind: 'string' })
  })

  it('has no evt on a node that is on no execution line, or without options', () => {
    expect(scopeOf(mountInspector({ options: STATIC.blueprint_options }))).toEqual(CHECKED)
    expect(scopeOf(mountInspector({ event: 'message' }))).toEqual(CHECKED)
  })

  it('follows the event when the node moves to another line', async () => {
    const w = mountInspector({ options: STATIC.blueprint_options, event: 'message' })
    await w.setProps({ event: 'member_join' })
    expect(evtFields(scopeOf(w))).toEqual(EVT_FIELDS.member_join)
  })
})
