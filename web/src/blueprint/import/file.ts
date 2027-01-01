import type { Bundle, BundleBlueprint, BundleFolder, Graph } from '../../api/gen/types.gen'

// 导入的文件就是后端导出的 bundle（research R24）；解析后缺的简介补空串
export type BlueprintFile = Bundle

export interface BlueprintLayout {
  blueprint_count: number
  blueprint_limit: number
  folder_count: number
  folder_limit: number
}

export const MAX_FILE_BYTES = 10 * 1024 * 1024
export const FILE_FORMAT = 'madoumaki.blueprints'
export const FILE_VERSION = 2
// 后端 bundle_id / bundle_key 的列宽
export const MAX_REF = 64

export type GateCode = 'too_large' | 'not_json' | 'bad_format' | 'old_format' | 'file_newer' | 'schema_newer' | 'too_many_nodes'

export interface GateError {
  code: GateCode
  // 出问题的是第几张子蓝图；片段、主蓝图、整份文件不带
  index?: number
}

const KINDS: readonly string[] = ['subs', 'fragment', 'group']

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

function isRef(v: unknown): v is string {
  return typeof v === 'string' && v !== '' && v.length <= MAX_REF
}

export function tooLarge(bytes: number): boolean {
  return bytes > MAX_FILE_BYTES
}

function readBlueprint(b: unknown): BundleBlueprint | null {
  if (!isObject(b) || !isRef(b.key) || typeof b.name !== 'string' || b.name === '' || !isObject(b.graph)) return null
  if (b.folder !== undefined && b.folder !== null && !isRef(b.folder)) return null
  return {
    key: b.key,
    name: b.name,
    description: typeof b.description === 'string' ? b.description : '',
    ...(typeof b.folder === 'string' ? { folder: b.folder } : {}),
    graph: b.graph as Graph,
  }
}

export function parseBlueprintFile(text: string): { file: BlueprintFile } | { error: GateError } {
  if (tooLarge(new TextEncoder().encode(text).length)) return { error: { code: 'too_large' } }
  let data: unknown
  try {
    data = JSON.parse(text)
  } catch {
    return { error: { code: 'not_json' } }
  }
  const bad = { error: { code: 'bad_format' as const } }
  if (!isObject(data) || data.format !== FILE_FORMAT) return bad
  if (typeof data.version !== 'number' || !Number.isInteger(data.version) || data.version < 1) return bad
  if (data.version < FILE_VERSION) return { error: { code: 'old_format' } }
  if (data.version > FILE_VERSION) return { error: { code: 'file_newer' } }
  if (!isRef(data.id) || typeof data.kind !== 'string' || !KINDS.includes(data.kind)) return bad
  const kind = data.kind as Bundle['kind']
  const raw = data.blueprints ?? []
  if (!Array.isArray(raw) || (kind === 'subs' && !raw.length)) return bad
  const blueprints: BundleBlueprint[] = []
  for (const [index, b] of raw.entries()) {
    const read = readBlueprint(b)
    if (!read) return { error: { code: 'bad_format', index } }
    blueprints.push(read)
  }
  if (data.kv_prefix !== undefined && typeof data.kv_prefix !== 'string') return bad
  const file: BlueprintFile = {
    format: FILE_FORMAT,
    version: FILE_VERSION,
    id: data.id,
    kind,
    blueprints,
    ...(typeof data.kv_prefix === 'string' ? { kv_prefix: data.kv_prefix } : {}),
  }
  if (kind === 'fragment') {
    const f = data.fragment
    if (!isObject(f) || !isObject(f.graph) || (f.event !== null && f.event !== undefined && typeof f.event !== 'string')) return bad
    file.fragment = { event: typeof f.event === 'string' ? f.event : null, graph: f.graph as Graph }
  }
  if (kind === 'group') {
    const m = data.main
    if (!isObject(m) || typeof m.name !== 'string' || !isObject(m.graph)) return bad
    const folders = data.folders ?? []
    if (!Array.isArray(folders) || !folders.every((f): f is BundleFolder => isObject(f) && isRef(f.key) && typeof f.name === 'string' && f.name !== '')) return bad
    file.main = { name: m.name, description: typeof m.description === 'string' ? m.description : '', graph: m.graph as Graph }
    file.folders = folders.map((f) => ({ key: f.key, name: f.name }))
  }
  return { file }
}

const newer = (g: Graph, schema: number) => typeof g.schema === 'number' && g.schema > schema
const crowded = (g: Graph, nodes: number) => (g.nodes?.length ?? 0) > nodes

// 只看文件本身；数量上限要看导入哪些，见 crowding
export function gate(file: BlueprintFile, limits: { nodes: number; schema: number }): GateError | null {
  const list = file.blueprints ?? []
  const at = list.findIndex((b) => newer(b.graph, limits.schema))
  if (at >= 0) return { code: 'schema_newer', index: at }
  if ((file.fragment && newer(file.fragment.graph, limits.schema)) || (file.main && newer(file.main.graph, limits.schema))) return { code: 'schema_newer' }
  const full = list.findIndex((b) => crowded(b.graph, limits.nodes))
  if (full >= 0) return { code: 'too_many_nodes', index: full }
  if ((file.fragment && crowded(file.fragment.graph, limits.nodes)) || (file.main && crowded(file.main.graph, limits.nodes))) return { code: 'too_many_nodes' }
  return null
}

// adding 是要新建的子蓝图张数；null 表示替换整群，它会删掉现有的全部子蓝图、换掉文件夹，所以只和上限比
export function crowding(file: BlueprintFile, adding: number | null, layout: BlueprintLayout): 'too_many_blueprints' | 'folders_full' | null {
  if (adding === null) {
    if ((file.blueprints?.length ?? 0) > layout.blueprint_limit) return 'too_many_blueprints'
    if ((file.folders?.length ?? 0) > layout.folder_limit) return 'folders_full'
    return null
  }
  return adding + layout.blueprint_count > layout.blueprint_limit ? 'too_many_blueprints' : null
}
