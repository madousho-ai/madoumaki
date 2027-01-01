import type { BlueprintOptions, BlueprintVar, Shape } from '../../api/gen/types.gen'
import { tokenize, type Token } from './tokenize'
import { segmentAt } from './segments'

export type Scope = Record<string, Shape>

export interface Candidate {
  label: string
  kind: Shape['kind']
  nullable?: boolean
  dim?: boolean
}

export interface Completion {
  from: number
  to: number
  options: Candidate[]
  quote?: string
}

const COMPARE = new Set(['==', '!='])
const OPERAND_END = new Set(['ident', 'number', 'string', 'hash'])
const CLOSERS = new Set([')', ']', '}'])
const VALUE_WORDS = new Set(['nil', 'true', 'false'])

function isWord(t: Token | undefined): boolean {
  return t?.type === 'ident' || t?.type === 'keyword'
}

function pathEndingAt(ts: Token[], end: number): string[] | null {
  const path: string[] = []
  for (let i = end; ; i -= 2) {
    const t = ts[i]
    const dot = ts[i - 1]
    const member = dot?.text === '.'
    if (!t || !(member ? isWord(t) : t.type === 'ident')) return null
    path.unshift(t.text)
    if (!member) return path
  }
}

function resolve(scope: Scope, path: string[]): Shape | undefined {
  let shape: Shape | undefined = Object.hasOwn(scope, path[0]) ? scope[path[0]] : undefined
  for (const seg of path.slice(1)) {
    if (shape?.kind !== 'struct' || !shape.fields || !Object.hasOwn(shape.fields, seg)) return undefined
    shape = shape.fields[seg]
  }
  return shape
}

function candidates(fields: Record<string, Shape> | undefined): Candidate[] {
  return Object.entries(fields ?? {}).map(([label, s]) => ({ label, kind: s.kind, ...(s.nullable ? { nullable: true } : {}) }))
}

function comparedPathEnd(ts: Token[], str: number): number | null {
  const before = ts[str - 1]
  if (before && COMPARE.has(before.text)) return str - 2
  let j = str - 1
  while (ts[j]?.text === ',' && ts[j - 1]?.type === 'string' && !ts[j - 1].open) j -= 2
  if (ts[j]?.text === '[' && ts[j - 1]?.type === 'keyword' && ts[j - 1].text === 'in') return j - 2
  return null
}

function allowedValues(ts: Token[], str: number, scope: Scope): string[] | null {
  const end = comparedPathEnd(ts, str)
  const path = end === null ? null : pathEndingAt(ts, end)
  const shape = path ? resolve(scope, path) : undefined
  return shape?.kind === 'string' && shape.values?.length ? shape.values : null
}

function endsOperand(t: Token | undefined): boolean {
  if (!t) return false
  if (t.type === 'keyword') return VALUE_WORDS.has(t.text)
  return OPERAND_END.has(t.type) || CLOSERS.has(t.text)
}

export function complete(text: string, cursor: number, scope: Scope): Completion | null {
  const ts = tokenize(text.slice(0, cursor))
  const last = ts.at(-1)
  const touching = last?.to === cursor ? last : undefined

  if (touching?.type === 'string') {
    if (!touching.open) return null
    const values = allowedValues(ts, ts.length - 1, scope)
    if (!values) return null
    return { from: touching.from + 1, to: cursor, options: values.map((label) => ({ label, kind: 'string' })), quote: touching.text[0] }
  }

  let word = ts.length
  let from = cursor
  if (touching && isWord(touching)) {
    word = ts.length - 1
    from = touching.from
  } else if (touching && touching.type !== 'operator' && touching.type !== 'punct') {
    return null
  }

  const prev = ts[word - 1]
  if (prev?.text === '.') {
    const path = pathEndingAt(ts, word - 2)
    const shape = path ? resolve(scope, path) : undefined
    if (shape?.kind !== 'struct') return null
    return { from, to: cursor, options: candidates(shape.fields) }
  }
  if (prev?.text === '?.' || endsOperand(prev)) return null
  return { from, to: cursor, options: candidates(scope) }
}

export function completeTemplate(text: string, cursor: number, scope: Scope): Completion | null {
  const seg = segmentAt(text, cursor)
  if (!seg) return null
  const r = complete(text.slice(seg.from, cursor), cursor - seg.from, scope)
  return r && { ...r, from: r.from + seg.from, to: r.to + seg.from }
}

export const EVT_ROOT = 'evt'
export const INPUT_ROOT = 'input'

const REF_PATH = new RegExp(`^(?:${EVT_ROOT}(?:\\.[\\p{L}_][\\p{L}\\p{N}_]*)?|${INPUT_ROOT}\\.[^\\s.]+)$`, 'u')

// 引用路径不是条件表达式：只有 evt、evt.<属性>、input.<名字>，再往下一层或带空格都不收
export function isRefPath(path: string): boolean {
  return REF_PATH.test(path)
}

function flat(shape: Shape): Shape {
  return { kind: shape.kind, ...(shape.nullable ? { nullable: true } : {}) }
}

export type RefOptions = Pick<BlueprintOptions, 'events' | 'type_shapes' | 'type_groups'>

export function eventVars(options: Partial<RefOptions> | null | undefined, event: string | undefined): BlueprintVar[] {
  if (!event) return []
  return options?.events?.find((e) => e.event === event)?.vars ?? []
}

export function typeAccepts(want: string | undefined, have: string, groups: RefOptions['type_groups'] | undefined): boolean {
  return !want || want === have || (groups?.[want] ?? []).includes(have)
}

function typeShape(options: Partial<RefOptions> | null | undefined, type: string, nullable: boolean): Shape {
  const t = options?.type_shapes?.find((x) => x.type === type)
  return { kind: 'struct', ...(t ? { fields: Object.fromEntries((t.fields ?? []).map((f) => [f.name, f.shape])) } : {}), ...(nullable ? { nullable: true } : {}) }
}

// 条件表达式和文案模板的作用域：检查结果给的蓝图变量和 run，加上这个节点所在执行线的 evt。没接上的节点没有事件种类，就没有 evt
export function exprScope(scope: Scope | undefined, options: Partial<RefOptions> | null | undefined, event: string | undefined): Scope {
  const vars = eventVars(options, event)
  const out: Scope = { ...(scope ?? {}) }
  if (vars.length) out[EVT_ROOT] = { kind: 'struct', fields: Object.fromEntries(vars.map((v) => [v.name, typeShape(options, v.type, v.nullable)])) }
  return out
}

// 引用输入框的补全：evt 的属性里类型不被这个数据输入接受的灰掉、排到后面，但仍然能选（后端会报 ref_type）
export function completeRef(
  text: string,
  cursor: number,
  ctx: { vars: readonly BlueprintVar[]; scope?: Scope; want?: string; groups?: RefOptions['type_groups'] },
): Completion | null {
  const r = complete(text, cursor, refScope(ctx.vars, ctx.scope))
  if (!r) return r
  const before = text.slice(0, r.from)
  const typeOf = (label: string): string | undefined => {
    if (before.endsWith(`${EVT_ROOT}.`) && !before.slice(0, -EVT_ROOT.length - 1).trim()) return ctx.vars.find((v) => v.name === label)?.type
    if (!before.trim() && label === EVT_ROOT) return ctx.vars[0]?.type
    return undefined
  }
  const options = r.options.map((o) => {
    const type = typeOf(o.label)
    return type && !typeAccepts(ctx.want, type, ctx.groups) ? { ...o, dim: true } : o
  })
  return { ...r, options: [...options.filter((o) => !o.dim), ...options.filter((o) => o.dim)] }
}

// 补全只到属性这一层：evt 的属性来自 blueprint-options 里这种事件的属性表，input 来自检查结果的作用域
export function refScope(vars: readonly BlueprintVar[] | null | undefined, scope: Scope | undefined): Scope {
  const out: Scope = {}
  if (vars?.length) {
    out[EVT_ROOT] = { kind: 'struct', fields: Object.fromEntries(vars.map((v) => [v.name, { kind: 'struct', ...(v.nullable ? { nullable: true } : {}) }])) }
  }
  const input = scope?.[INPUT_ROOT]
  if (input?.kind === 'struct' && input.fields && Object.keys(input.fields).length) {
    out[INPUT_ROOT] = { kind: 'struct', fields: Object.fromEntries(Object.entries(input.fields).map(([k, s]) => [k, flat(s)])) }
  }
  return out
}
