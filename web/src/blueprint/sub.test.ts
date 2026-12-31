import { describe, expect, it } from 'vitest'
import type { BlueprintOptions, Graph } from '../api/gen/types.gen'
import { STATIC } from '../mock/static'
import { optionsWithoutPlainLimits } from '../testing/options.fixture'
import { byRef, constOk, folderGroups, INPUT_TYPES, newInputId, nextName, plainLimits, plainTypes, scalarText, startEvent, subList } from './sub'

// 字符表 a–z0–9：第 i 个字符要 floor(r * 36) = i，取格子中点免得浮点落到边上
function draws(chars: string[]): () => number {
  const queue = chars.flatMap((c) => Array.from({ length: 6 }, () => ('abcdefghijklmnopqrstuvwxyz0123456789'.indexOf(c) + 0.5) / 36))
  return () => {
    const r = queue.shift()
    if (r === undefined) throw new Error('random drawn more often than expected')
    return r
  }
}

const OPTIONS: BlueprintOptions = STATIC.blueprint_options

describe('newInputId', () => {
  it('draws i_ and six characters from the injected random source', () => {
    expect(newInputId([], draws(['a']))).toBe('i_aaaaaa')
    expect(newInputId([], draws(['9']))).toBe('i_999999')
  })

  it('draws again while the ID is taken, ignoring inputs without an ID', () => {
    expect(newInputId(['i_aaaaaa', undefined], draws(['a', 'b']))).toBe('i_bbbbbb')
    expect(newInputId(new Set(['i_aaaaaa', 'i_bbbbbb']), draws(['a', 'b', '0']))).toBe('i_000000')
  })

  it('keeps to the plain input ID format', () => {
    expect(newInputId([])).toMatch(/^i_[a-z0-9]{6}$/)
  })
})

describe('constOk', () => {
  it.each([
    ['text', '价格', true],
    ['text', '', true],
    ['text', 3, false],
    ['text', true, false],
    ['number', 3, true],
    ['number', -0.5, true],
    ['number', '3', false],
    ['number', Number.NaN, false],
    ['number', Number.POSITIVE_INFINITY, false],
    ['bool', false, true],
    ['bool', 'true', false],
    ['bool', 0, false],
    ['message', 'evt.message', false],
    ['participant', null, false],
    [undefined, 'x', false],
  ] as const)('%s with %j is %s', (type, v, ok) => {
    expect(constOk(type, v)).toBe(ok)
  })
})

describe('scalarText', () => {
  it('shows scalars as they are, nothing for null or undefined, and JSON for anything else', () => {
    expect([scalarText('价格'), scalarText(3), scalarText(false), scalarText(undefined), scalarText(null)]).toEqual(['价格', '3', 'false', '', ''])
    expect(scalarText({ a: 1 })).toBe('{"a":1}')
    expect(scalarText([1, 'x'])).toBe('[1,"x"]')
  })
})

describe('byRef', () => {
  it('fills messages and participants by reference and the rest by constant', () => {
    expect(['message', 'participant', 'text', 'number', 'bool', 'event', '', undefined].map(byRef)).toEqual([true, true, false, false, false, false, false, false])
  })
})

describe('nextName', () => {
  const format = (n: number) => `子蓝图 ${String(n)}`

  it('takes the first number not used yet', () => {
    expect(nextName([], format)).toBe('子蓝图 1')
    expect(nextName(['子蓝图 1', '子蓝图 2', '子蓝图 4'], format)).toBe('子蓝图 3')
    expect(nextName(new Set(['子蓝图 2', '广告检测']), format)).toBe('子蓝图 1')
  })
})

describe('subList', () => {
  it('lists the sub blueprints by name without the main blueprint, falling back to the key for an empty name', () => {
    const view = { main: { name: '主蓝图' }, k2: { name: 'Welcome' }, k1: { name: 'Ad check' }, k3: { name: '' }, k4: { name: 'Ad check' } }
    expect(subList(view, 'main')).toEqual([
      { key: 'k1', name: 'Ad check' },
      { key: 'k4', name: 'Ad check' },
      { key: 'k3', name: 'k3' },
      { key: 'k2', name: 'Welcome' },
    ])
    expect(subList({ main: { name: 'x' } }, 'main')).toEqual([])
  })
})

describe('startEvent', () => {
  it('reads the event of the start node, and nothing without one', () => {
    const sub: Graph = { schema: 4, nodes: [{ id: 'start', kind: 'start', pos: [0, 0], config: { event: 'member_join', inputs: [] } }], edges: [] }
    expect(startEvent(sub)).toBe('member_join')
    expect(startEvent({ schema: 4, nodes: [], edges: [] })).toBeUndefined()
    expect(startEvent(undefined)).toBeUndefined()
  })
})

describe('plainLimits and plainTypes', () => {
  it('reads the limits and the type list the backend gives', () => {
    const { plain_inputs, plain_input_name, plain_input_help, text_const } = STATIC.blueprint_options.limits
    expect(plainLimits(OPTIONS)).toMatchObject({ plain_inputs, plain_input_name, plain_input_help, text_const })
    expect(plainTypes(OPTIONS)).toEqual(['message', 'participant', 'text', 'number', 'bool'])
  })

  // 数字故意和真实上限不同、类型清单故意只列两种：读的是 options，不是写死的值
  it('takes the limits and types from the options it is given, not from fixed values', () => {
    const options: BlueprintOptions = { ...OPTIONS, limits: { ...OPTIONS.limits, plain_inputs: 3, plain_input_name: 5, plain_input_help: 7, text_const: 9 }, plain_types: ['bool', 'text'] }
    expect(plainLimits(options)).toMatchObject({ plain_inputs: 3, plain_input_name: 5, plain_input_help: 7, text_const: 9 })
    expect(plainTypes(options)).toEqual(['text', 'bool'])
  })

  it('makes up no limit and offers every type when the options do not list them', () => {
    const bare = optionsWithoutPlainLimits()
    const got = plainLimits(bare)
    expect([got.plain_inputs, got.plain_input_name, got.plain_input_help, got.text_const]).toEqual([undefined, undefined, undefined, undefined])
    expect(plainTypes(bare)).toEqual(['message', 'participant', 'text', 'number', 'bool'])
    expect(INPUT_TYPES).toEqual(['message', 'participant', 'text', 'number', 'bool'])
  })
})

describe('folderGroups', () => {
  const view = {
    main: { name: '主蓝图', folder: null },
    k1: { name: 'Spam words', folder: 'fb' },
    k2: { name: 'Ad check', folder: 'fb' },
    k3: { name: 'Welcome', folder: null },
    k4: { name: 'Lost', folder: 'fgone' },
    k5: { name: 'Archive', folder: null },
  }
  const folders = { fb: 'Anti spam', fz: 'Zebra', fa: 'Greeting' }

  it('puts the folders by name, each with its sub blueprints by name, and the ones in no folder last', () => {
    expect(folderGroups(view, folders, 'main')).toEqual([
      {
        key: 'fb',
        name: 'Anti spam',
        subs: [
          { key: 'k2', name: 'Ad check' },
          { key: 'k1', name: 'Spam words' },
        ],
      },
      { key: 'fa', name: 'Greeting', subs: [] },
      { key: 'fz', name: 'Zebra', subs: [] },
      {
        key: null,
        name: '',
        subs: [
          { key: 'k5', name: 'Archive' },
          { key: 'k4', name: 'Lost' },
          { key: 'k3', name: 'Welcome' },
        ],
      },
    ])
  })

  it('puts a sub blueprint whose folder is not in the table with the ones in no folder', () => {
    const groups = folderGroups({ main: { name: 'm', folder: null }, k4: { name: 'Lost', folder: 'fgone' } }, { fa: 'Greeting' }, 'main')
    expect(groups.map((g) => [g.key, g.subs.map((b) => b.key)])).toEqual([
      ['fa', []],
      [null, ['k4']],
    ])
  })

  it('gives one group of every sub blueprint when there are no folders, never the main blueprint', () => {
    expect(folderGroups(view, {}, 'main')).toEqual([
      {
        key: null,
        name: '',
        subs: [
          { key: 'k2', name: 'Ad check' },
          { key: 'k5', name: 'Archive' },
          { key: 'k4', name: 'Lost' },
          { key: 'k1', name: 'Spam words' },
          { key: 'k3', name: 'Welcome' },
        ],
      },
    ])
    expect(folderGroups({ main: { name: 'm', folder: null } }, {}, 'main')).toEqual([{ key: null, name: '', subs: [] }])
  })
})
