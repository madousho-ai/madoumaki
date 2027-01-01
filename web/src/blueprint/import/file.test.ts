import { describe, expect, it } from 'vitest'
import type { Bundle, BundleBlueprint, Graph } from '../../api/gen/types.gen'
import { STATIC } from '../../mock/static'
import { crowding, gate, MAX_FILE_BYTES, parseBlueprintFile, type BlueprintLayout, type GateError } from './file'

// bundle 格式版本 2（research R24）；形状照生成类型 Bundle
const SCHEMA = STATIC.blueprint_options.schema_version
const ID = 'Q6RZ3WJ7KDN2XYMBTAHLVFPSGE'

function graph(nodes: number, schema = SCHEMA): Graph {
  return {
    schema,
    nodes: Array.from({ length: nodes }, (_, i) =>
      i === 0
        ? { id: 'start', kind: 'start', ref: '', pos: [0, 0], config: { event: 'message', inputs: [], enrich: {} } }
        : { id: `n${String(i)}`, kind: 'stop', ref: `s${String(i)}`, pos: [240 * i, 0] },
    ),
    edges: [],
  }
}

function sub(key: string, over: Partial<BundleBlueprint> = {}): BundleBlueprint {
  return { key, name: `sub-${key}`, description: '', graph: graph(1), ...over }
}

function bundle(over: Record<string, unknown> = {}): Bundle {
  return { format: 'madoumaki.blueprints', version: 2, id: ID, kind: 'subs', blueprints: [sub('k3f9a2')], ...over }
}

const FRAGMENT = {
  event: 'message',
  graph: {
    schema: SCHEMA,
    nodes: [
      { id: 'n1', kind: 'condition', ref: 'c1', pos: [0, 0], config: { expr: 'evt.message.text != ""' } },
      { id: 'n2', kind: 'call_blueprint', ref: 'call1', pos: [240, 0], config: { blueprint: 'k3f9a2' } },
    ],
    edges: [{ from: 'n1', port: 'yes', to: 'n2' }],
  } as Graph,
}

const MAIN = { name: '主蓝图', description: '整群备份', graph: { schema: SCHEMA, nodes: [{ id: 'message', kind: 'event_source', pos: [0, 0], config: { enrich: {} } }], edges: [] } as Graph }

function layout(over: Partial<BlueprintLayout> = {}): BlueprintLayout {
  return { blueprint_count: 3, blueprint_limit: 10, folder_count: 2, folder_limit: 20, ...over }
}

// 图格式版本从 blueprint-options 读，和节点上限一起交给 gate
const LIMITS = { nodes: 3, schema: SCHEMA }

function parsed(text: string): Bundle {
  const r = parseBlueprintFile(text)
  if ('error' in r) throw new Error(`refused: ${r.error.code}`)
  return r.file
}

function refusal(text: string): GateError | null {
  const r = parseBlueprintFile(text)
  return 'error' in r ? r.error : null
}

function gated(b: Bundle): GateError | null {
  return gate(b, LIMITS)
}

const subs = (n: number) => Array.from({ length: n }, (_, i) => sub(`k${String(i)}`))
const folders = (n: number) => Array.from({ length: n }, (_, i) => ({ key: `f${String(i)}`, name: `文件夹${String(i)}` }))
const group = (over: Record<string, unknown> = {}) => bundle({ kind: 'group', folders: [], main: MAIN, ...over })

describe('parseBlueprintFile: bundle version 2', () => {
  it('reads a bundle of sub blueprints as it is', () => {
    const b = bundle({ blueprints: [sub('k3f9a2', { description: '拦广告' }), sub('k77xq1')], kv_prefix: 'antispam:' })
    expect(parsed(JSON.stringify(b))).toEqual(b)
  })

  it('reads a bundle with a main blueprint fragment, which may call no sub blueprint', () => {
    const b = bundle({ kind: 'fragment', blueprints: [], fragment: FRAGMENT })
    expect(parsed(JSON.stringify(b))).toEqual(b)
  })

  it('reads a fragment that no event source reaches, with no event', () => {
    const b = bundle({ kind: 'fragment', blueprints: [], fragment: { ...FRAGMENT, event: null } })
    expect(parsed(JSON.stringify(b)).fragment).toEqual({ ...FRAGMENT, event: null })
  })

  it('reads a group bundle with the whole main blueprint and every folder', () => {
    const b = bundle({ kind: 'group', blueprints: [sub('k3f9a2', { folder: 'f1' }), sub('k77xq1')], folders: [{ key: 'f1', name: '反垃圾' }], main: MAIN })
    expect(parsed(JSON.stringify(b))).toEqual(b)
  })

  it('takes a missing description as empty', () => {
    const { description: _, ...bare } = sub('k3f9a2')
    expect(parsed(JSON.stringify(bundle({ blueprints: [bare] }))).blueprints).toEqual([sub('k3f9a2')])
  })

  const rows: { name: string; text: string; error: GateError }[] = [
    { name: 'a file over 10 MB', text: JSON.stringify(bundle({ pad: 'x'.repeat(MAX_FILE_BYTES) })), error: { code: 'too_large' } },
    { name: 'text that is not JSON', text: '{"format": "madoumaki.blueprints",', error: { code: 'not_json' } },
    { name: 'JSON of another format', text: JSON.stringify(bundle({ format: 'something.else' })), error: { code: 'bad_format' } },
    { name: 'a version 1 blueprint file', text: JSON.stringify({ format: 'madoumaki.blueprints', version: 1, blueprints: [{ name: 'a', description: '', on_failure: 'continue', graph: graph(1, 3) }] }), error: { code: 'old_format' } },
    { name: 'a bundle version newer than 2', text: JSON.stringify(bundle({ version: 3 })), error: { code: 'file_newer' } },
    { name: 'a version that is not a whole number', text: JSON.stringify(bundle({ version: 2.5 })), error: { code: 'bad_format' } },
    { name: 'a bundle without an ID', text: JSON.stringify(bundle({ id: undefined })), error: { code: 'bad_format' } },
    { name: 'a bundle with an empty ID', text: JSON.stringify(bundle({ id: '' })), error: { code: 'bad_format' } },
    { name: 'a bundle of an unknown kind', text: JSON.stringify(bundle({ kind: 'everything' })), error: { code: 'bad_format' } },
    { name: 'a bundle of sub blueprints without any', text: JSON.stringify(bundle({ blueprints: [] })), error: { code: 'bad_format' } },
    { name: 'blueprints that are not a list', text: JSON.stringify(bundle({ blueprints: { key: 'k1' } })), error: { code: 'bad_format' } },
    { name: 'a sub blueprint without a key', text: JSON.stringify(bundle({ blueprints: [sub('k1'), sub('')] })), error: { code: 'bad_format', index: 1 } },
    { name: 'a sub blueprint without a name', text: JSON.stringify(bundle({ blueprints: [sub('k1'), sub('k2', { name: '' })] })), error: { code: 'bad_format', index: 1 } },
    { name: 'a sub blueprint without a graph', text: JSON.stringify(bundle({ blueprints: [sub('k1', { graph: undefined })] })), error: { code: 'bad_format', index: 0 } },
    { name: 'a fragment bundle without the fragment', text: JSON.stringify(bundle({ kind: 'fragment', blueprints: [] })), error: { code: 'bad_format' } },
    { name: 'a fragment without a graph', text: JSON.stringify(bundle({ kind: 'fragment', blueprints: [], fragment: { event: 'message' } })), error: { code: 'bad_format' } },
    { name: 'a group bundle without the main blueprint', text: JSON.stringify(bundle({ kind: 'group', folders: [] })), error: { code: 'bad_format' } },
  ]

  it.each(rows)('refuses $name', ({ text, error }) => {
    expect(refusal(text)).toEqual(error)
  })

  it('refuses an array, null or a string at the top', () => {
    expect(['[]', 'null', '"x"'].map(refusal)).toEqual([{ code: 'bad_format' }, { code: 'bad_format' }, { code: 'bad_format' }])
  })

  // 后端 bundle_id / bundle_key 的列宽是 64
  it('takes an ID, a sub blueprint key and a folder key of 64 characters', () => {
    const b = bundle({ id: 'I'.repeat(64), kind: 'group', blueprints: [sub('k'.repeat(64), { folder: 'f'.repeat(64) })], folders: [{ key: 'f'.repeat(64), name: '反垃圾' }], main: MAIN })
    expect(parsed(JSON.stringify(b))).toEqual(b)
  })

  it.each([
    { name: 'an ID', over: { id: 'I'.repeat(65) }, error: { code: 'bad_format' } },
    { name: 'a sub blueprint key', over: { blueprints: [sub('k1'), sub('k'.repeat(65))] }, error: { code: 'bad_format', index: 1 } },
    { name: 'the folder of a sub blueprint', over: { kind: 'group', blueprints: [sub('k1', { folder: 'f'.repeat(65) })], folders: [], main: MAIN }, error: { code: 'bad_format', index: 0 } },
    { name: 'a folder key', over: { kind: 'group', blueprints: [], folders: [{ key: 'f'.repeat(65), name: '反垃圾' }], main: MAIN }, error: { code: 'bad_format' } },
  ])('refuses $name of 65 characters', ({ over, error }) => {
    expect(refusal(JSON.stringify(bundle(over)))).toEqual(error)
  })

  it('counts the 10 MB in bytes', () => {
    expect(refusal(JSON.stringify(bundle({ pad: '字'.repeat(Math.ceil(MAX_FILE_BYTES / 3) + 1) })))).toEqual({ code: 'too_large' })
    expect(MAX_FILE_BYTES).toBe(10 * 1024 * 1024)
  })
})

describe('gate: bundle version 2', () => {
  it('refuses a graph of a newer format than this server, naming the sub blueprint', () => {
    expect(gated(bundle({ blueprints: [sub('k1'), sub('k2', { graph: graph(1, SCHEMA + 1) })] }))).toEqual({ code: 'schema_newer', index: 1 })
  })

  it('refuses a fragment or a main blueprint of a newer graph format', () => {
    expect(gated(bundle({ kind: 'fragment', blueprints: [], fragment: { ...FRAGMENT, graph: { ...FRAGMENT.graph, schema: SCHEMA + 1 } } }))).toEqual({ code: 'schema_newer' })
    expect(gated(bundle({ kind: 'group', folders: [], main: { ...MAIN, graph: { ...MAIN.graph, schema: SCHEMA + 1 } } }))).toEqual({ code: 'schema_newer' })
  })

  it('lets older graph formats through, the check upgrades them', () => {
    expect(gated(bundle({ blueprints: [sub('k1', { graph: graph(1, 1) })] }))).toBeNull()
  })

  // 张数和文件夹要看导入哪些，由 crowding 管；gate 只看文件本身
  it('lets through any number of sub blueprints and folders', () => {
    expect(gated(bundle({ blueprints: subs(500) }))).toBeNull()
    expect(gated(group({ blueprints: subs(500), folders: folders(500) }))).toBeNull()
  })

  it('refuses a graph with more nodes than allowed, naming the sub blueprint, and lets the limit through', () => {
    expect(gated(bundle({ blueprints: [sub('k1', { graph: graph(4) })] }))).toEqual({ code: 'too_many_nodes', index: 0 })
    expect(gated(bundle({ blueprints: [sub('k1', { graph: graph(3) })] }))).toBeNull()
  })

  it('refuses a fragment or a main blueprint with more nodes than allowed', () => {
    const crowded = { ...FRAGMENT.graph, nodes: [...FRAGMENT.graph.nodes!, ...graph(2).nodes!] }
    expect(gated(bundle({ kind: 'fragment', blueprints: [], fragment: { ...FRAGMENT, graph: crowded } }))).toEqual({ code: 'too_many_nodes' })
    expect(gated(bundle({ kind: 'group', folders: [], main: { ...MAIN, graph: graph(4) } }))).toEqual({ code: 'too_many_nodes' })
  })

})

describe('crowding: whether what is imported fits the group', () => {
  it('refuses new sub blueprints beyond the room the group has, and lets an exact fit through', () => {
    const file = bundle({ blueprints: subs(5) })
    expect(crowding(file, 3, layout({ blueprint_count: 8, blueprint_limit: 10 }))).toBe('too_many_blueprints')
    expect(crowding(file, 2, layout({ blueprint_count: 8, blueprint_limit: 10 }))).toBeNull()
  })

  it('counts only the sub blueprints being added, not the whole file', () => {
    expect(crowding(bundle({ blueprints: subs(30) }), 1, layout({ blueprint_count: 9, blueprint_limit: 10 }))).toBeNull()
    expect(crowding(bundle({ blueprints: subs(30) }), 0, layout({ blueprint_count: 10, blueprint_limit: 10 }))).toBeNull()
  })

  it('counts picked sub blueprints of a group bundle against the room too', () => {
    expect(crowding(group({ blueprints: subs(2) }), 2, layout({ blueprint_count: 9, blueprint_limit: 10 }))).toBe('too_many_blueprints')
  })

  it('does not look at the folders when adding sub blueprints', () => {
    expect(crowding(group({ folders: folders(30) }), 1, layout({ folder_count: 20, folder_limit: 20 }))).toBeNull()
  })

  it('counts a whole-group replace against the limit alone, as it replaces every sub blueprint', () => {
    expect(crowding(group({ blueprints: subs(10) }), null, layout({ blueprint_count: 9, blueprint_limit: 10 }))).toBeNull()
    expect(crowding(group({ blueprints: subs(11) }), null, layout({ blueprint_count: 0, blueprint_limit: 10 }))).toBe('too_many_blueprints')
  })

  it('refuses a whole-group replace with more folders than the group may have, whatever folders it has now', () => {
    expect(crowding(group({ folders: folders(3) }), null, layout({ folder_count: 20, folder_limit: 3 }))).toBeNull()
    expect(crowding(group({ folders: folders(4) }), null, layout({ folder_count: 0, folder_limit: 3 }))).toBe('folders_full')
  })

  it('names too many sub blueprints first when a whole-group replace has too many of both', () => {
    expect(crowding(group({ blueprints: subs(11), folders: folders(4) }), null, layout({ blueprint_limit: 10, folder_limit: 3 }))).toBe('too_many_blueprints')
  })
})
