import { describe, expect, it } from 'vitest'
import type { BlueprintEvent } from '../api/gen/types.gen'
import { STATIC } from '../mock/static'
import { branchLabel, newBranchId, quickDefaults, quickItems, quickTicked, SWITCH_ELSE, switchBranches } from './macro'

const EVENTS = STATIC.blueprint_options.events
const ID_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789'

// 让 random() 依次落在给定字符上。用完就抛错而不是从头再来：newBranchId 一直抽到撞键时会同步死循环，用例超时打不断
function spelling(...words: string[]): () => number {
  const picks = words.join('').split('').map((c) => (ID_CHARS.indexOf(c) + 0.5) / ID_CHARS.length)
  let i = 0
  return () => {
    if (i >= picks.length) throw new Error(`newBranchId drew more than ${String(picks.length)} characters`)
    return picks[i++]
  }
}

describe('newBranchId', () => {
  it('is b and four lowercase letters or digits', () => {
    expect(newBranchId([], spelling('k3f9'))).toBe('bk3f9')
    expect(newBranchId([])).toMatch(/^b[a-z0-9]{4}$/)
  })

  it('draws again while the ID is taken', () => {
    expect(newBranchId(['baaaa', 'bzzzz'], spelling('aaaa', 'zzzz', 'x1y2'))).toBe('bx1y2')
  })

  // 分支 ID 是执行输出的端口名；固定的 else、in 连形状都对不上，抽到这几个字母也只会是 belse
  it('never gives the fixed port names, whatever the draw', () => {
    expect(newBranchId([], spelling('else'))).toBe('belse')
    expect(SWITCH_ELSE).toBe('else')
  })
})

describe('switchBranches', () => {
  it('fills the missing fields with empty strings and keeps the order', () => {
    expect(switchBranches({ branches: [{ id: 'b2' }, { id: 'b1', name: '/help', expr: 'evt.message.text == "/help"' }, { name: 'x' }] })).toEqual([
      { id: 'b2', name: '', expr: '' },
      { id: 'b1', name: '/help', expr: 'evt.message.text == "/help"' },
      { id: '', name: 'x', expr: '' },
    ])
  })

  it('gives no branch for a config without a branch list', () => {
    expect(switchBranches({})).toEqual([])
    expect(switchBranches(undefined)).toEqual([])
    expect(switchBranches({ branches: 'b1' })).toEqual([])
  })

  it('keeps only id, name and expr', () => {
    expect(switchBranches({ branches: [{ id: 'b1', name: 'a', expr: 'true', extra: 1 }] })).toEqual([{ id: 'b1', name: 'a', expr: 'true' }])
  })
})

describe('branchLabel', () => {
  it('uses the name, then the condition, then nothing', () => {
    expect(branchLabel({ name: '/help', expr: 'evt.message.text == "/help"' })).toBe('/help')
    expect(branchLabel({ name: '', expr: 'evt.message.text == "/help"' })).toBe('evt.message.text == "/help"')
    expect(branchLabel({ name: '', expr: '' })).toBe('')
    expect(branchLabel(undefined)).toBe('')
  })

  // 只有空白的名字 / 条件当作没填：名字空白时用条件，条件也空白时给空串，调用方回落到分支 ID
  it('treats a name or a condition of only whitespace as not filled in', () => {
    expect(branchLabel({ name: '  \t', expr: 'evt.message.text == "/help"' })).toBe('evt.message.text == "/help"')
    expect(branchLabel({ name: ' ', expr: ' \n ' })).toBe('')
    expect(branchLabel({ name: '', expr: '   ' })).toBe('')
  })
})

describe('quickItems and quickDefaults', () => {
  it('lists the quick items of the event in the order the options give', () => {
    expect(quickItems(EVENTS, 'message').map((i) => i.key)).toEqual(['not_admin', 'not_bot', 'not_auto_forward', 'not_edited'])
    expect(quickItems(EVENTS, 'member_join').map((i) => i.key)).toEqual(['not_bot', 'not_added_by_admin'])
  })

  it('has no items for join requests, unknown events or no event', () => {
    expect(quickItems(EVENTS, 'join_request')).toEqual([])
    expect(quickItems(EVENTS, 'nope')).toEqual([])
    expect(quickItems(EVENTS, undefined)).toEqual([])
    expect(quickItems(undefined, 'message')).toEqual([])
  })

  it('ticks the default items of the event', () => {
    expect(quickDefaults(EVENTS, 'message')).toEqual({ not_admin: true, not_bot: true, not_auto_forward: true, not_edited: true })
    expect(quickDefaults(EVENTS, 'member_join')).toEqual({ not_bot: true, not_added_by_admin: true })
    expect(quickDefaults(EVENTS, 'join_request')).toEqual({})
    expect(quickDefaults(EVENTS, undefined)).toEqual({})
  })

  // 生成物里的项现在都默认勾着；手造一项不默认勾的，看它不会被勾上
  it('leaves an item that is not ticked by default unticked', () => {
    const events = [{ ...EVENTS[0], quick_items: [{ key: 'a', expr: 'true', default: true }, { key: 'b', expr: 'false', default: false }] }] as BlueprintEvent[]
    expect(quickDefaults(events, EVENTS[0].event)).toEqual({ a: true })
  })
})

describe('quickTicked', () => {
  it('lists only the keys set to true', () => {
    expect(quickTicked({ not_admin: true, not_bot: false, not_edited: true, junk: 'yes' })).toEqual(['not_admin', 'not_edited'])
    expect(quickTicked({})).toEqual([])
    expect(quickTicked(undefined)).toEqual([])
  })
})
