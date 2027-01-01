import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { EditorView } from '@codemirror/view'
import { startCompletion } from '@codemirror/autocomplete'
import { i18n } from '../i18n'
import { STATIC } from '../mock/static'
import ExprInput from './ExprInput.vue'
import { complete, type Scope } from './expr/complete'
import RefInput from './RefInput.vue'

enableAutoUnmount(afterEach)

const EVENTS = STATIC.blueprint_options.events

function mountRef(props: Record<string, unknown> = {}) {
  return mount(RefInput, { props: { modelValue: '', event: 'message', events: EVENTS, ...props }, global: { plugins: [i18n] }, attachTo: document.body })
}

function view(w: ReturnType<typeof mountRef>): EditorView {
  const v = EditorView.findFromDOM(w.get('.cm-editor').element as HTMLElement)
  if (!v) throw new Error('no editor')
  return v
}

function type(w: ReturnType<typeof mountRef>, text: string) {
  const v = view(w)
  v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: text } })
}

// 输入框的补全就是拿交给 ExprInput 的 scope 调 complete
function labels(w: ReturnType<typeof mountRef>, text: string): string[] {
  const scope = w.getComponent(ExprInput).props('scope') as Scope
  return complete(text, text.length, scope)?.options.map((o) => o.label) ?? []
}

describe('RefInput', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  it.each(['evt', 'evt.sender', 'evt.reply_message', 'input.目标'])('passes on %s', async (path) => {
    const w = mountRef()
    type(w, path)
    await flushPromises()
    expect(w.emitted('update:modelValue')).toEqual([[path]])
    expect(w.find('[data-testid="ref-malformed"]').exists()).toBe(false)
  })

  it.each(['evt.message.text', 'd1.answer', 'run.at', 'evt message', 'evt.', 'src.message', 'input.a.b'])('marks %s and does not pass it on', async (path) => {
    const w = mountRef()
    type(w, path)
    await flushPromises()
    expect(w.emitted('update:modelValue')).toBeUndefined()
    expect(w.get('[data-testid="ref-malformed"]').text()).not.toBe('')
    expect(w.get('.cm-content').attributes('aria-invalid')).toBe('true')
  })

  it('passes on an empty value to clear the input, and keeps a half-typed path while the value stays', async () => {
    const w = mountRef({ modelValue: 'evt.sender' })
    type(w, 'evt.')
    await flushPromises()
    expect(w.emitted('update:modelValue')).toBeUndefined()
    expect(w.get('.cm-content').text()).toBe('evt.')
    type(w, '')
    await flushPromises()
    expect(w.emitted('update:modelValue')).toEqual([['']])
  })

  it('follows a new value from outside', async () => {
    const w = mountRef({ modelValue: 'evt' })
    await w.setProps({ modelValue: 'evt.message' })
    expect(w.get('.cm-content').text()).toBe('evt.message')
    expect(w.emitted('update:modelValue')).toBeUndefined()
  })

  it('completes the properties of the node event and the plain inputs of the check scope', () => {
    const scope = { run: { kind: 'struct' as const }, input: { kind: 'struct' as const, fields: { 目标: { kind: 'struct' as const } } } }
    const w = mountRef({ event: 'member_join', scope })
    const vars = EVENTS.find((e) => e.event === 'member_join')!.vars!.map((v) => v.name)
    expect(labels(w, 'e')).toEqual(['evt', 'input'])
    expect(labels(w, 'evt.')).toEqual(vars)
    expect(labels(w, 'input.')).toEqual(['目标'])
    expect(vars).not.toContain('message')
  })

  it('offers no roots for an unknown event outside a sub blueprint', () => {
    const w = mountRef({ event: undefined })
    expect(w.getComponent(ExprInput).props('scope')).toEqual({})
  })

  it('is read-only on request', () => {
    const w = mountRef({ modelValue: 'evt', readonly: true })
    expect(w.get('.cm-content').attributes('contenteditable')).toBe('false')
  })

  it('shows the event properties a data input does not take dimmed and last in the completion list', async () => {
    vi.useFakeTimers()
    const w = mountRef({ type: 'participant', typeGroups: STATIC.blueprint_options.type_groups })
    const v = view(w)
    v.dispatch({ changes: { from: 0, insert: 'evt.' }, selection: { anchor: 4 } })
    v.focus()
    startCompletion(v)
    await vi.advanceTimersByTimeAsync(200)
    const items = [...document.querySelectorAll('.cm-tooltip-autocomplete li')]
    // CodeMirror 在同一档里按字母排，所以灰掉的整体在后、每档内部是字母序
    expect(items.map((li) => [li.querySelector('.cm-completionLabel')?.textContent, li.classList.contains('bp-x-dim')])).toEqual([
      ['reply_sender', false],
      ['sender', false],
      ['message', true],
      ['reply_message', true],
    ])
    expect(w.emitted('update:modelValue')).toBeUndefined()
    vi.useRealTimers()
  })
})
