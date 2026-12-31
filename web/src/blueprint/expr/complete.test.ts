import { describe, expect, it } from 'vitest'
import { STATIC } from '../../mock/static'
import { complete, completeRef, completeTemplate, eventVars, exprScope, isRefPath, refScope, typeAccepts, type Scope } from './complete'

const SCOPE: Scope = {
  d1: {
    kind: 'struct',
    fields: {
      money: {
        kind: 'struct',
        fields: { answer: { kind: 'string', values: ['yes', 'no'] }, prob: { kind: 'number' } },
      },
    },
  },
  evt: {
    kind: 'struct',
    fields: {
      message: { kind: 'struct', fields: { text: { kind: 'string' }, links: { kind: 'list' } } },
      sender: { kind: 'struct', fields: { id: { kind: 'number' }, is_bot: { kind: 'bool' } } },
      reply_message: { kind: 'struct', nullable: true, fields: { text: { kind: 'string' } } },
      reply_sender: { kind: 'struct', nullable: true, fields: { id: { kind: 'number' } } },
    },
  },
  d2: { kind: 'any' },
}

function at(text: string, scope: Scope = SCOPE) {
  const r = complete(text, text.length, scope)
  return r && { from: r.from, to: r.to, labels: r.options.map((o) => o.label), quote: r.quote }
}

describe('complete', () => {
  it('offers the blueprint ref names of the scope at the start of a new word', () => {
    expect(at('')).toEqual({ from: 0, to: 0, labels: ['d1', 'evt', 'd2'], quote: undefined })
    expect(at('d1.money.prob >= 0.5 and ')).toMatchObject({ from: 25, to: 25, labels: ['d1', 'evt', 'd2'] })
    expect(at('not (e')).toMatchObject({ from: 5, to: 6, labels: ['d1', 'evt', 'd2'] })
  })

  it('offers the question IDs after d1.', () => {
    expect(at('d1.')).toMatchObject({ from: 3, to: 3, labels: ['money'] })
    expect(at('d1.mo')).toMatchObject({ from: 3, to: 5, labels: ['money'] })
  })

  it('offers the fields one level further down after d1.money.', () => {
    expect(at('d1.money.')).toMatchObject({ from: 9, to: 9, labels: ['answer', 'prob'] })
    const r = complete('d1.money.', 9, SCOPE)!
    expect(r.options).toEqual([
      { label: 'answer', kind: 'string' },
      { label: 'prob', kind: 'number' },
    ])
  })

  it('offers the blueprint variables of the event source after evt.', () => {
    expect(at('evt.')).toMatchObject({ labels: ['message', 'sender', 'reply_message', 'reply_sender'] })
    expect(at('evt.reply_sender != nil and evt.')).toMatchObject({ from: 32, labels: ['message', 'sender', 'reply_message', 'reply_sender'] })
  })

  it('offers the allowed values right after a comparison and an opening quote', () => {
    expect(at('d1.money.answer == "')).toEqual({ from: 20, to: 20, labels: ['yes', 'no'], quote: '"' })
    expect(at("d1.money.answer != 'y")).toEqual({ from: 20, to: 21, labels: ['yes', 'no'], quote: "'" })
    expect(at('d1.money.answer in ["yes", "')).toMatchObject({ from: 28, labels: ['yes', 'no'] })
  })

  it('offers no values for a string without allowed values, a closed string or a number', () => {
    expect(at('d1.money.prob == "')).toBeNull()
    expect(at('d1.money.answer == "yes"')).toBeNull()
    expect(at('d1.money.answer == "yes" and "')).toBeNull()
  })

  it('offers nothing after a path whose shape is any', () => {
    expect(at('d2.')).toBeNull()
    expect(at('d2.ad.')).toBeNull()
  })

  it('offers nothing after a path that does not lead to a structure', () => {
    expect(at('d1.money.prob.')).toBeNull()
    expect(at('d3.')).toBeNull()
    expect(at('d1.mony.')).toBeNull()
  })

  it('takes every candidate from the scope it is given', () => {
    expect(at('', {})).toMatchObject({ labels: [] })
    expect(at('', { jev: { kind: 'struct', fields: {} } })).toMatchObject({ labels: ['jev'] })
  })

  it('lists the fields of an event variable after evt.sender.', () => {
    expect(at('evt.sender.')).toEqual({ from: 11, to: 11, labels: ['id', 'is_bot'], quote: undefined })
    expect(at('evt.message.l')).toMatchObject({ from: 12, to: 13, labels: ['text', 'links'] })
  })

  it('marks nullable blueprint variables', () => {
    const r = complete('evt.', 4, SCOPE)!
    expect(r.options).toEqual([
      { label: 'message', kind: 'struct' },
      { label: 'sender', kind: 'struct' },
      { label: 'reply_message', kind: 'struct', nullable: true },
      { label: 'reply_sender', kind: 'struct', nullable: true },
    ])
  })

  it('takes the personal channel of a participant and its fields from the scope', () => {
    const scope: Scope = {
      evt: {
        kind: 'struct',
        fields: {
          sender: {
            kind: 'struct',
            fields: {
              id: { kind: 'number' },
              personal_channel: {
                kind: 'struct',
                nullable: true,
                fields: {
                  id: { kind: 'number' },
                  title: { kind: 'string' },
                  username: { kind: 'string' },
                  subscribers: { kind: 'number' },
                  description: { kind: 'string' },
                },
              },
            },
          },
        },
      },
    }
    expect(complete('evt.sender.', 11, scope)!.options).toEqual([
      { label: 'id', kind: 'number' },
      { label: 'personal_channel', kind: 'struct', nullable: true },
    ])
    expect(complete('evt.sender.personal_channel.', 28, scope)!.options).toEqual([
      { label: 'id', kind: 'number' },
      { label: 'title', kind: 'string' },
      { label: 'username', kind: 'string' },
      { label: 'subscribers', kind: 'number' },
      { label: 'description', kind: 'string' },
    ])
    expect(at('evt.sender.personal_channel != nil and evt.sender.personal_channel.sub', scope)).toMatchObject({
      labels: ['id', 'title', 'username', 'subscribers', 'description'],
    })
    expect(at('evt.sender.', SCOPE)).toMatchObject({ labels: ['id', 'is_bot'] })
  })

  it('offers nothing right after a value or inside a number', () => {
    expect(at('d1.money.prob >= 0.5')).toBeNull()
    expect(at('d1 ')).toBeNull()
    expect(at('count([1], #')).toBeNull()
  })

  it('uses the cursor, not the end of the text', () => {
    const text = 'd1. >= 0.5'
    expect(complete(text, 3, SCOPE)).toMatchObject({ from: 3, to: 3, options: [{ label: 'money', kind: 'struct' }] })
  })
})

describe('completeTemplate', () => {
  const tat = (text: string, cursor = text.length) => {
    const r = completeTemplate(text, cursor, SCOPE)
    return r && { from: r.from, to: r.to, labels: r.options.map((o) => o.label) }
  }

  it('offers nothing outside {{ }}', () => {
    expect(tat('hello d')).toBeNull()
    expect(tat('{{ d1 }} after')).toBeNull()
    expect(tat('evt.')).toBeNull()
  })

  it('offers what the scope has inside a segment, at positions in the whole text', () => {
    expect(tat('😀 你好 {{ ')).toEqual({ from: 9, to: 9, labels: ['d1', 'evt', 'd2'] })
    expect(tat('a {{ evt.se')).toEqual({ from: 9, to: 11, labels: ['message', 'sender', 'reply_message', 'reply_sender'] })
    expect(tat('a {{ d1.money.answer == "y }} b', 26)).toMatchObject({ from: 25, to: 26, labels: ['yes', 'no'] })
    const text = 'x {{ d1. }} y'
    expect(tat(text, 8)).toEqual({ from: 8, to: 8, labels: ['money'] })
  })

  it('takes the candidates only from the scope', () => {
    expect(completeTemplate('{{ ', 3, {})!.options).toEqual([])
  })
})

describe('reference paths', () => {
  it('accepts only evt, evt.<property> and input.<name>', () => {
    for (const p of ['evt', 'evt.message', 'evt.reply_sender', 'input.目标', 'input.target_2']) expect(isRefPath(p), p).toBe(true)
    for (const p of ['', 'evt.', 'evt.message.text', 'd1.answer', 'run.at', 'src.message', 'input', 'input.', 'input.a.b', 'evt message', ' evt', 'evt ', 'evt.sender != nil']) expect(isRefPath(p), p).toBe(false)
  })

  const message = STATIC.blueprint_options.events.find((e) => e.event === 'message')!.vars

  it('offers the properties of the event, then nothing deeper', () => {
    const scope = refScope(message, {})
    expect(complete('', 0, scope)!.options.map((o) => o.label)).toEqual(['evt'])
    expect(complete('evt.', 4, scope)!.options.map((o) => [o.label, o.nullable ?? false])).toEqual(message!.map((v) => [v.name, v.nullable]))
    expect(complete('evt.message.', 12, scope)?.options ?? []).toEqual([])
  })

  it('offers the plain inputs of the check scope after input., one level deep', () => {
    const scope = refScope(message, {
      run: { kind: 'struct', fields: { at: { kind: 'number' } } },
      input: { kind: 'struct', fields: { 目标: { kind: 'struct', fields: { text: { kind: 'string' } } }, 次数: { kind: 'number', nullable: true } } },
    })
    expect(Object.keys(scope)).toEqual(['evt', 'input'])
    expect(complete('input.', 6, scope)!.options).toEqual([{ label: '目标', kind: 'struct' }, { label: '次数', kind: 'number', nullable: true }])
    expect(complete('input.目标.', 9, scope)?.options ?? []).toEqual([])
  })

  it('has no roots without an event or inputs', () => {
    expect(refScope(undefined, { input: { kind: 'struct', fields: {} } })).toEqual({})
  })
})

describe('evt in expressions and reference inputs (US1 scenario 4)', () => {
  const O = STATIC.blueprint_options
  const labels = (r: ReturnType<typeof complete>) => r?.options.map((o) => o.label) ?? []

  it('lists only the properties of the exec line of the node after evt.', () => {
    expect(labels(complete('evt.', 4, exprScope({}, O, 'message')))).toEqual(['message', 'sender', 'reply_message', 'reply_sender'])
    expect(labels(complete('evt.', 4, exprScope({}, O, 'member_join')))).toEqual(['member_join', 'member', 'inviter'])
    expect(labels(complete('evt.', 4, exprScope({}, O, 'join_request')))).toEqual(['join_request', 'applicant'])
  })

  it('lists the fields of the property type from type_shapes after evt.message.', () => {
    const scope = exprScope({ run: { kind: 'struct' } }, O, 'message')
    const fields = O.type_shapes!.find((t) => t.type === 'message')!.fields!
    const r = complete('evt.message.', 12, scope)!
    expect(r.options.map((o) => o.label)).toEqual(fields.map((f) => f.name))
    for (const f of fields) expect(r.options.find((o) => o.label === f.name)!.kind, f.name).toBe(f.shape.kind)
    expect(labels(complete('evt.message.', 12, scope))).toEqual(expect.arrayContaining(['text', 'is_edited']))
    expect(r.options.find((o) => o.label === 'text')!.kind).toBe('string')
    expect(scope.evt.fields?.sender.nullable).toBe(true)
    expect(Object.keys(scope)).toEqual(['run', 'evt'])
  })

  it('has no evt for a node that no exec line reaches', () => {
    expect(exprScope({ d1: { kind: 'struct' } }, O, undefined)).toEqual({ d1: { kind: 'struct' } })
    expect(labels(complete('', 0, exprScope({ d1: { kind: 'struct' } }, O, undefined)))).toEqual(['d1'])
    expect(complete('evt.', 4, exprScope({}, O, undefined))).toBeNull()
  })

  it('dims the properties a data input does not take, keeps them choosable and puts them last', () => {
    const vars = eventVars(O, 'message')
    const ban = completeRef('evt.', 4, { vars, want: 'participant', groups: O.type_groups })!
    expect(ban.options.map((o) => [o.label, o.dim ?? false])).toEqual([
      ['sender', false],
      ['reply_sender', false],
      ['message', true],
      ['reply_message', true],
    ])
    const record = completeRef('evt.', 4, { vars, want: 'event', groups: O.type_groups })!
    expect(record.options.map((o) => [o.label, o.dim ?? false])).toEqual([
      ['message', false],
      ['reply_message', false],
      ['sender', true],
      ['reply_sender', true],
    ])
    expect(completeRef('', 0, { vars, want: 'participant', groups: O.type_groups })!.options).toEqual([{ label: 'evt', kind: 'struct', dim: true }])
    expect(typeAccepts('event', 'join_request', O.type_groups)).toBe(true)
    expect(typeAccepts('participant', 'message', O.type_groups)).toBe(false)
  })
})
