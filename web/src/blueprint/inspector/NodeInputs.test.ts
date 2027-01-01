import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { i18n } from '../../i18n'
import type { Scope } from '../expr/complete'
import type { Issue } from '../issues'
import RefInput from '../RefInput.vue'
import { STATIC } from '../../mock/static'
import NodeInputs from './NodeInputs.vue'

const t = (key: string) => i18n.global.t(key)
const OPTIONS = STATIC.blueprint_options
const SCOPE: Scope = { input: { kind: 'struct', fields: { kw: { kind: 'string' } } } }

function mountInputs(kind: string, extra: Record<string, unknown> = {}) {
  return mount(NodeInputs, { props: { kind, options: OPTIONS, event: 'message', ...extra }, global: { plugins: [i18n] } })
}

type Wrapper = ReturnType<typeof mountInputs>

const refs = (w: Wrapper) => w.findAllComponents(RefInput)
const hint = (w: Wrapper, port: string) => w.get(`[data-testid="node-input-${port}"] .label .hint`).text()

enableAutoUnmount(afterEach)

describe('NodeInputs', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  it('draws one reference input per data input, leaving out the execution ports', () => {
    expect(mountInputs('ban').findAll('[data-testid^="node-input-"]').map((f) => f.attributes('data-testid'))).toEqual(['node-input-participant'])
    expect(mountInputs('send_message').findAll('[data-testid^="node-input-"]').map((f) => f.attributes('data-testid'))).toEqual(['node-input-@mention', 'node-input-@reply'])
    expect(mountInputs('add_labels').find('[data-testid="node-inputs"]').exists()).toBe(false)
    expect(mountInputs('ban', { options: null }).find('[data-testid="node-inputs"]').exists()).toBe(false)
  })

  it('hands each reference input the type of its port and the type groups', () => {
    const ban = refs(mountInputs('ban'))
    expect(ban.map((r) => [r.props('type'), r.props('typeGroups')])).toEqual([['participant', { event: ['message', 'member_join', 'join_request'] }]])
    const decision = refs(mountInputs('decision'))
    expect(decision.map((r) => r.props('type'))).toEqual(['event'])
    expect(decision[0].props('typeGroups')).toEqual({ event: ['message', 'member_join', 'join_request'] })
    expect(refs(mountInputs('send_message')).map((r) => r.props('type'))).toEqual(['participant', 'message'])
  })

  it('hands each reference input the event of the line, the event list, the scope and its own testid', () => {
    const [r] = refs(mountInputs('ban', { event: 'join_request', scope: SCOPE }))
    expect(r.props('event')).toBe('join_request')
    expect(r.props('events')).toEqual(OPTIONS.events)
    expect(r.props('scope')).toEqual(SCOPE)
    expect(r.props('testid')).toBe('ref-participant')
  })

  it('names the type of each input and marks the optional ones', () => {
    const send = mountInputs('send_message')
    expect(hint(send, '@mention')).toBe(`${t('blueprintTerms.type.participant')} · ${t('blueprintEditor.ref.optional')}`)
    expect(hint(send, '@reply')).toBe(`${t('blueprintTerms.type.message')} · ${t('blueprintEditor.ref.optional')}`)
    expect(hint(mountInputs('ban'), 'participant')).toBe(t('blueprintTerms.type.participant'))
    expect(hint(mountInputs('decision'), 'material')).toBe(t('blueprintTerms.type.event'))
  })

  it('shows the current paths and writes a new one under the port name, keeping the others', () => {
    const w = mountInputs('send_message', { inputs: { '@reply': { ref: 'evt.message' } } })
    expect(refs(w).map((r) => r.props('modelValue'))).toEqual(['', 'evt.message'])
    refs(w)[0].vm.$emit('update:modelValue', 'evt.reply_sender')
    expect(w.emitted('update-inputs')).toEqual([[{ '@reply': { ref: 'evt.message' }, '@mention': { ref: 'evt.reply_sender' } }]])
  })

  it('drops the key of an input that is emptied, instead of keeping an empty path', () => {
    const w = mountInputs('ban', { inputs: { participant: { ref: 'evt.sender' } } })
    refs(w)[0].vm.$emit('update:modelValue', '')
    expect(w.emitted('update-inputs')).toEqual([[{}]])
  })

  it('does not change the inputs it was given', () => {
    const inputs = { participant: { ref: 'evt.sender' } }
    const w = mountInputs('ban', { inputs })
    refs(w)[0].vm.$emit('update:modelValue', 'evt.reply_sender')
    expect(inputs).toEqual({ participant: { ref: 'evt.sender' } })
  })

  it('hands the issues at inputs/<name> to that input only', () => {
    const issues: Issue[] = [
      { path: 'inputs/@mention', code: 'ref_type' },
      { path: 'inputs/@reply', code: 'ref_unknown', param: 'evt.x' },
    ]
    const warnings: Issue[] = [{ path: 'inputs/@reply', code: 'maybe_nil' }]
    const [mention, reply] = refs(mountInputs('send_message', { issues, warnings }))
    expect(mention.props('errors')).toEqual([{ path: 'inputs/@mention', code: 'ref_type' }])
    expect(mention.props('warnings')).toEqual([])
    expect(reply.props('errors')).toEqual([{ path: 'inputs/@reply', code: 'ref_unknown', param: 'evt.x' }])
    expect(reply.props('warnings')).toEqual([{ path: 'inputs/@reply', code: 'maybe_nil' }])
  })

  it('makes every input read-only when the node is', () => {
    expect(refs(mountInputs('send_message', { readonly: true })).map((r) => r.props('readonly'))).toEqual([true, true])
  })
})
