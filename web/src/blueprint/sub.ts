import type { BlueprintOptions, CallBlueprintNode, Graph, StartNode } from '../api/gen/types.gen'

// 普通输入表读 workspace.ts 的 startInputs、调用节点的端口读 ports.ts 的 callInputs；这里只放它们没有的

export type StartConfig = NonNullable<StartNode['config']>
export type StartInput = NonNullable<StartConfig['inputs']>[number]
export type InputType = NonNullable<StartInput['type']>
export type CallConfig = NonNullable<CallBlueprintNode['config']>

// options 里没有普通输入类型清单，只能照生成的联合类型列；用 Record 写，生成物多一个类型这里就编译不过
const BY_REF: Record<InputType, boolean> = { message: true, participant: true, text: false, number: false, bool: false }

export const INPUT_TYPES = Object.keys(BY_REF) as InputType[]

export function byRef(type: string | undefined): boolean {
  return !!type && (BY_REF as Record<string, boolean | undefined>)[type] === true
}

export function startEvent(graph: Graph | undefined): StartConfig['event'] | undefined {
  return (graph?.nodes ?? []).find((n): n is StartNode => n.kind === 'start')?.config?.event
}

// 新建子蓝图的默认名：「子蓝图 N」取第一个没被占的 N
export function nextName(taken: Iterable<string>, format: (n: number) => string): string {
  const used = new Set(taken)
  for (let n = 1; ; n++) if (!used.has(format(n))) return format(n)
}

export interface SubEntry {
  key: string
  name: string
}

// 节点面板、文件夹树、调用节点检查器列子蓝图用同一个顺序
export function subList(view: Record<string, { name: string }>, main: string): SubEntry[] {
  return Object.entries(view)
    .filter(([k]) => k !== main)
    .map(([key, b]) => ({ key, name: b.name || key }))
    .sort((a, b) => a.name.localeCompare(b.name) || a.key.localeCompare(b.key))
}

export interface FolderGroup {
  // null：不放文件夹
  key: string | null
  name: string
  subs: SubEntry[]
}

// 文件夹按名字排在前，「不放文件夹」在最后；指向文件夹表里没有的键的子蓝图算不放文件夹（检查会报 folder_missing）
export function folderGroups(view: Record<string, { name: string; folder: string | null }>, folders: Record<string, string>, main: string): FolderGroup[] {
  const subs = subList(view, main)
  const groups: FolderGroup[] = Object.entries(folders)
    .map(([key, name]) => ({ key, name, subs: subs.filter((b) => view[b.key].folder === key) }))
    .sort((a, b) => a.name.localeCompare(b.name) || a.key.localeCompare(b.key))
  groups.push({ key: null, name: '', subs: subs.filter((b) => { const f = view[b.key].folder; return f === null || !(f in folders) }) })
  return groups
}

const ID_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789'

// 调用节点按 ID 存值，所以 ID 在浏览器里随机生成、改名不改；形状要合后端的 ^[A-Za-z0-9_-]{1,32}$
export function newInputId(taken: Iterable<string | undefined>, random: () => number = Math.random): string {
  const used = new Set(taken)
  for (;;) {
    let id = 'i_'
    for (let i = 0; i < 6; i++) id += ID_CHARS[Math.floor(random() * ID_CHARS.length) % ID_CHARS.length]
    if (!used.has(id)) return id
  }
}

// 默认值和常量在生成类型里是 unknown，旧数据或手改的 JSON 可能放了对象
export function scalarText(v: unknown): string {
  if (v === undefined || v === null) return ''
  if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') return String(v)
  return JSON.stringify(v)
}

// 文字 / 数字 / 真假的默认值和常量在 JSON 里各是字符串、数字、布尔
export function constOk(type: string | undefined, v: unknown): boolean {
  if (type === 'text') return typeof v === 'string'
  if (type === 'number') return typeof v === 'number' && Number.isFinite(v)
  if (type === 'bool') return typeof v === 'boolean'
  return false
}

type PlainLimit = 'plain_inputs' | 'plain_input_name' | 'plain_input_help' | 'text_const'

// 旧后端的 options 里没有这几项：读不到就不在前端拦、靠后端问题码，不写死回退值
export function plainLimits(options: BlueprintOptions): Partial<Record<PlainLimit, number>> {
  return options.limits
}

export function plainTypes(options: BlueprintOptions): InputType[] {
  const listed = (options as { plain_types?: readonly string[] }).plain_types
  return listed ? INPUT_TYPES.filter((t) => listed.includes(t)) : INPUT_TYPES
}
