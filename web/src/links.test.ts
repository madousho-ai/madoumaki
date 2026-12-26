import { describe, expect, it } from 'vitest'
import { DOCS_URL, docsURL } from './links'

describe('docsURL', () => {
  it('points a release at its minor version and everything else at the master docs', () => {
    expect(docsURL('v0.3.2')).toBe(`${DOCS_URL}/v0.3/`)
    expect(docsURL('v1.10.0')).toBe(`${DOCS_URL}/v1.10/`)
    expect(docsURL('v1.0.0-rc.1')).toBe(`${DOCS_URL}/dev/`)
    expect(docsURL('')).toBe(`${DOCS_URL}/dev/`)
  })
})
