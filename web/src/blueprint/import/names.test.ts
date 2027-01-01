import { describe, expect, it } from 'vitest'
import { freeName, NAME_MAX, suffixed } from './names'

// 后端名字规则不许任何空白：重名后缀是不带空格的「(2)」，和三方合并的 C16 同一套（截名字前段再拼后缀，总长 ≤ 32）
describe('suffixed', () => {
  it('keeps the name as it is the first time and adds (n) without a space after that', () => {
    expect([suffixed('later', 1), suffixed('later', 2), suffixed('later', 13)]).toEqual(['later', 'later(2)', 'later(13)'])
    expect(suffixed('广告检测', 2)).toBe('广告检测(2)')
  })

  it('cuts the end of the name so the suffix fits in 32 characters, counting characters', () => {
    const long = '蓝'.repeat(NAME_MAX)
    expect(NAME_MAX).toBe(32)
    expect(suffixed(long, 1)).toBe(long)
    expect(suffixed(long, 2)).toBe(`${'蓝'.repeat(29)}(2)`)
    expect(suffixed(long, 10)).toBe(`${'蓝'.repeat(28)}(10)`)
    expect(suffixed('a'.repeat(40), 1)).toBe('a'.repeat(32))
  })

  it('counts a character outside the BMP as one', () => {
    expect(suffixed(`${'a'.repeat(28)}😀😀😀😀`, 2)).toBe(`${'a'.repeat(28)}😀(2)`)
  })

  it('cuts only as much as the suffix needs', () => {
    expect(suffixed('a'.repeat(29), 2)).toBe(`${'a'.repeat(29)}(2)`)
    expect(suffixed('a'.repeat(30), 2)).toBe(`${'a'.repeat(29)}(2)`)
  })
})

describe('freeName', () => {
  it('keeps a name that is not taken', () => {
    expect(freeName('later', ['默认'])).toEqual({ name: 'later', n: 1 })
  })

  it('adds (2), and (3) once (2) is taken too', () => {
    expect(freeName('later', ['later'])).toEqual({ name: 'later(2)', n: 2 })
    expect(freeName('later', ['later', 'later(2)'])).toEqual({ name: 'later(3)', n: 3 })
  })

  it('does not take a name with a spaced suffix as the one it wants', () => {
    expect(freeName('later', ['later', 'later (2)'])).toEqual({ name: 'later(2)', n: 2 })
  })

  it('tries (3) when the cut name with (2) is taken', () => {
    const long = '蓝'.repeat(NAME_MAX)
    expect(freeName(long, [long, `${'蓝'.repeat(29)}(2)`])).toEqual({ name: `${'蓝'.repeat(29)}(3)`, n: 3 })
  })

  it('starts from a later suffix when asked', () => {
    expect(freeName('later', ['later'], 3)).toEqual({ name: 'later(3)', n: 3 })
  })
})
