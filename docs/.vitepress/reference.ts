import zh from '../../web/src/i18n/zh-CN.ts'
import data from '../reference/data.json' with { type: 'json' }
import antispam from '../public/examples/antispam-facts.madoumaki.json' with { type: 'json' }
import {
  decisionFieldDesc,
  fieldDesc,
  kvFieldDesc,
  limitDesc,
  materialDesc,
  materialTitle,
  otherLimitDesc,
  segmentDesc,
} from '../reference/fields.ts'

type Shape = {
  kind: string
  fields?: Record<string, Shape>
  values?: string[]
  nullable?: boolean
  unit?: boolean
}

type Field = { name: string; shape: Shape }

// 管理面板的文案按 vue-i18n 语法转义了 { } @ 等字符（写成 {'@'}），这里还原成原字符。
function unescape(s: string): string {
  return s.replace(/\{'([^']*)'\}/g, '$1')
}

function lookup(path: string): string | undefined {
  let cur: unknown = zh
  for (const k of path.split('.')) {
    if (cur === null || typeof cur !== 'object') return undefined
    cur = (cur as Record<string, unknown>)[k]
  }
  return typeof cur === 'string' ? unescape(cur) : undefined
}

// 缺文案或说明时让构建失败，免得代码里加了节点、字段，文档悄悄漏掉。
function term(path: string): string {
  const v = lookup(path)
  if (v === undefined) throw new Error(`docs: web/src/i18n/zh-CN.ts 里没有 ${path}`)
  return v
}

function termOr(path: string, fallback: string): string {
  return lookup(path) ?? fallback
}

function need(table: Record<string, string> | undefined, key: string, where: string): string {
  const v = table?.[key]
  if (v === undefined) throw new Error(`docs: docs/reference/fields.ts 里没有 ${where} 的说明`)
  return v
}

const cell = (s: string) => s.replace(/\|/g, '\\|').replace(/\n/g, ' ')
const code = (s: string) => '`' + s + '`'

function table(head: string[], rows: string[][]): string {
  return [
    `| ${head.join(' | ')} |`,
    `|${head.map(() => '---').join('|')}|`,
    ...rows.map((r) => `| ${r.map(cell).join(' | ')} |`),
  ].join('\n')
}

const kindLabel: Record<string, string> = {
  string: '字符串',
  number: '数',
  bool: '布尔',
  list: '字符串列表',
  struct: '对象',
  any: '任意',
}

function shapeLabel(s: Shape): string {
  let out = kindLabel[s.kind] ?? s.kind
  if (s.unit) out += '（0–1）'
  if (s.nullable) out += '，可能为空'
  return out
}

function valuesNote(s: Shape): string {
  return s.values?.length ? ' 取值：' + s.values.map((v) => code(`"${v}"`)).join('、') : ''
}

function fieldRows(
  fields: Field[],
  desc: Record<string, string> | undefined,
  where: string,
  sub?: Record<string, Record<string, string>>,
  prefix = '',
): string[][] {
  const out: string[][] = []
  for (const f of fields) {
    const path = prefix ? `${prefix}.${f.name}` : f.name
    out.push([code(path), shapeLabel(f.shape), need(desc, f.name, `${where} ${path}`) + valuesNote(f.shape)])
    if (sub && f.shape.kind === 'struct' && f.shape.fields) {
      const nested = Object.entries(f.shape.fields).map(([name, shape]) => ({ name, shape }))
      out.push(...fieldRows(nested, sub[f.name], where, sub, path))
    }
  }
  return out
}

const portKind: Record<string, string> = {
  exec_in: '执行输入',
  exec_out: '执行输出',
  data_in: '数据输入',
}

const typeName = (t: string) => termOr(`blueprintTerms.type.${t}`, t)

const placement: Record<string, string> = {
  main: '只能放在主蓝图里',
  sub: '只能放在子蓝图里',
  both: '主蓝图、子蓝图都能放',
}

function where(k: { kind: string; placement: string; macro?: boolean }): string {
  const p = placement[k.placement]
  if (!p) throw new Error(`docs: docs/.vitepress/reference.ts 的 placement 里没有 ${k.placement}（节点 ${k.kind}）`)
  return p + (k.macro ? '，是宏节点' : '')
}

function nodes(): string {
  return data.node_kinds
    .map((k) => {
      const ports = k.ports.map((p) => [
        `${termOr(`blueprintTerms.port.${p.name}`, p.name)} ${code(p.name)}`,
        portKind[p.kind] ?? p.kind,
        p.type ? typeName(p.type) : '',
        p.required ? '是' : '',
      ])
      return [
        `### ${term(`blueprintTerms.kind.${k.kind}`)} {#${k.kind}}`,
        term(`blueprintTerms.kindDesc.${k.kind}`),
        `代码名 ${code(k.kind)}，${where(k)}，蓝图引用名默认以 ${code(k.ref_prefix)} 开头。`,
        table(['端口', '类别', '类型', '必须接'], ports),
      ].join('\n\n')
    })
    .join('\n\n')
}

function events(): string {
  return data.events
    .map((e) => {
      const rows = e.vars.map((v) => [
        code(`evt.${v.name}`),
        termOr(`blueprintTerms.port.${v.name}`, v.name),
        typeName(v.type) + (v.nullable ? '，可能为空' : ''),
      ])
      return [`#### ${term(`blueprintTerms.event.${e.event}`)} ${code(e.event)} {#event-${e.event}}`, table(['变量', '是什么', '类型'], rows)].join('\n\n')
    })
    .join('\n\n')
}

function quick(): string {
  return data.events
    .filter((e) => e.quick_items.length)
    .map((e) => {
      const rows = e.quick_items.map((q) => [
        term(`blueprintTerms.quick.${q.key}`),
        code(q.expr),
        q.default ? '是' : '',
      ])
      return [`#### ${term(`blueprintTerms.event.${e.event}`)} {#quick-${e.event}}`, table(['勾选项', '等价的条件表达式', '默认勾上'], rows)].join('\n\n')
    })
    .join('\n\n')
}

const typeOrder = ['participant', 'message', 'member_join', 'join_request']

function types(): string {
  const known = new Set(data.types.map((t) => t.type))
  for (const t of known) if (!typeOrder.includes(t)) throw new Error(`docs: docs/.vitepress/reference.ts 的 typeOrder 里没有类型 ${t}`)
  return typeOrder
    .filter((t) => known.has(t))
    .map((t) => {
      const fields = data.types.find((x) => x.type === t)!.fields as Field[]
      return [
        `#### ${typeName(t)} ${code(t)} {#type-${t}}`,
        table(['字段', '类型', '说明'], fieldRows(fields, fieldDesc[t], typeName(t), fieldDesc)),
      ].join('\n\n')
    })
    .join('\n\n')
}

function decision(): string {
  return data.decision
    .map((d) => {
      const choice = d.question_type === 'choice'
      const rows = Object.entries(d.shape.fields as Record<string, Shape>).map(([name, shape]) => {
        const desc = need(decisionFieldDesc, name, `决策节点答案字段 ${name}`)
        if (name === 'answer' && choice) {
          const extra = shape.values?.includes('uncertain') ? '，或 `"uncertain"`' : ''
          return [code(name), shapeLabel({ kind: shape.kind }), `${desc}选项名之一${extra}。`]
        }
        return [code(name), shapeLabel(shape), desc + valuesNote(shape)]
      })
      const title = `${d.decision_protocol ? '决策协议' : 'LLM 协议'}，${choice ? '选择题' : '是非题'}`
      return [`#### ${title}`, table(['字段', '类型', '说明'], rows)].join('\n\n')
    })
    .join('\n\n')
}

function kvOps(write: boolean): string {
  return data.kv_ops
    .filter((o) => !!o.write === write)
    .map((o) => {
      const all = o.result.fields as Record<string, Shape>
      for (const n of Object.keys(all)) need(kvFieldDesc, n, `KV 结果字段 ${n}`)
      const fields = Object.keys(kvFieldDesc)
        .filter((n) => n in all)
        .map((name) => ({ name, shape: all[name] }))
      return [
        `### ${term(`blueprintEditor.kv.ops.${o.op}`)} ${code(o.op)} {#${o.op}}`,
        term(`blueprintEditor.kv.opDesc.${o.op}`),
        table(['字段', '类型', '说明'], fieldRows(fields, kvFieldDesc, 'KV 结果')),
      ].join('\n\n')
    })
    .join('\n\n')
}

function duration(sec: number): string {
  if (sec < 3600 || sec % 3600 !== 0) return ''
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  return `（${[d && `${d} 天`, h && `${h} 小时`].filter(Boolean).join(' ')}）`
}

function limits(): string {
  const values = data.limits as Record<string, number>
  for (const k of Object.keys(values)) if (!limitDesc[k]) throw new Error(`docs: docs/reference/fields.ts 里没有限额 ${k} 的说明`)
  const rows = Object.entries(limitDesc).map(([k, [label, unit]]) => {
    const v = values[k]
    return [label, `${v} ${unit}${unit === '秒' ? duration(v) : ''}`]
  })
  return table(['项目', '上限'], rows)
}

function functions(): string {
  return data.expr.functions.map(code).join('、')
}

type ExampleQuestion = { name: string; instructions: string; yes: string; no: string }

const sorsQuestionTitle: Record<string, string> = {
  f1: 'F1 资料推广',
  f2: 'F2 消息推广',
  f3: 'F3 黑灰产',
  f4: 'F4 成人向',
}

// Sors-2B 训练过的四道题只在示例蓝图里存一份，这一页从那里取，免得两边措辞漂开。
function sorsQuestions(): string {
  const found = new Map<string, ExampleQuestion>()
  for (const bp of antispam.blueprints)
    for (const n of bp.graph.nodes as { kind: string; config: { protocol?: string; questions?: ExampleQuestion[] } }[])
      if (n.kind === 'decision' && n.config.protocol === 'jev') for (const q of n.config.questions ?? []) found.set(q.name, q)
  const fence = (s: string) => '```text\n' + s + '\n```'
  return Object.entries(sorsQuestionTitle)
    .map(([name, title]) => {
      const q = found.get(name)
      if (!q) throw new Error(`docs: 示例蓝图 antispam-facts 的 JEV 决策节点里没有题 ${name}`)
      return [`#### ${title}`, fence([q.instructions, q.yes, q.no].join('\n\n'))].join('\n\n')
    })
    .join('\n\n')
}


type MaterialField = { name: string; type: string; of?: string; nullable?: boolean; optional?: boolean }

const material = data.material as {
  blocks: Record<string, MaterialField>
  structs: { name: string; fields: MaterialField[] }[]
  segment_types: string[]
  example: {
    blocks: string[]
    material: unknown
    images: string[]
    requests: { protocol: string; structured: boolean; path: string; header?: Record<string, string>; body: unknown }[]
  }
}

const structTitle = (name: string) => need(materialTitle, name, `材料对象 ${name} 的标题`)

function materialType(f: MaterialField): string {
  const ref = (n: string) => `[${structTitle(n)}](#material-${n})`
  const scalar: Record<string, string> = { string: '字符串', number: '数', bool: '布尔' }
  const of = f.of ? (material.structs.some((s) => s.name === f.of) ? ref(f.of) : (scalar[f.of] ?? f.of)) : ''
  let out: string
  if (f.type === 'object') out = of
  else if (f.type === 'list') out = `${of}列表`
  else if (f.type === 'map') out = `编号 → ${of}`
  else out = scalar[f.type] ?? f.type
  const notes = [f.nullable && '可能是 null', f.optional && '可能省略'].filter(Boolean)
  return notes.length ? `${out}，${notes.join('，')}` : out
}

function materialBlocks(): string {
  const rows = data.events.map((e) => [
    term(`blueprintTerms.event.${e.event}`),
    e.blocks
      .map((b) => {
        const root = material.blocks[b]
        if (!root) throw new Error(`docs: data.json 的 material.blocks 里没有 ${b}`)
        return `${term(`blueprintTerms.block.${b}`)} ${code(b)}${e.default_blocks.includes(b) ? '（默认勾上）' : ''}`
      })
      .join('、'),
  ])
  const order = [...new Set(data.events.flatMap((e) => e.blocks))]
  const roots = order.map((b) => material.blocks[b]).map((f) => [code(f.name), term(`blueprintTerms.block.${f.name}`), materialType(f)])
  return [table(['事件', '能勾的材料'], rows), table(['顶层字段', '材料', '内容'], roots)].join('\n\n')
}

function materialFields(): string {
  const known = new Set(material.structs.map((s) => s.name))
  for (const n of known) structTitle(n)
  for (const n of Object.keys(materialTitle)) if (!known.has(n)) throw new Error(`docs: data.json 的 material.structs 里没有 ${n}`)
  return Object.keys(materialTitle)
    .map((n) => {
      const s = material.structs.find((x) => x.name === n)!
      const rows = s.fields.map((f) => [code(f.name), materialType(f), need(materialDesc[n], f.name, `材料 ${n}.${f.name}`)])
      return [`### ${structTitle(n)} {#material-${n}}`, table(['字段', '类型', '说明'], rows)].join('\n\n')
    })
    .join('\n\n')
}

function materialSegments(): string {
  for (const k of Object.keys(segmentDesc))
    if (!material.segment_types.includes(k)) throw new Error(`docs: data.json 的 material.segment_types 里没有 ${k}`)
  return table(
    ['type', '是什么'],
    material.segment_types.map((t) => [code(t), need(segmentDesc, t, `消息分段 ${t}`)]),
  )
}

const jsonFence = (v: unknown) => '```json\n' + JSON.stringify(v, null, 2) + '\n```'

function exampleRequest(protocol: string): () => string {
  return () => {
    const r = material.example.requests.find((x) => x.protocol === protocol)
    if (!r) throw new Error(`docs: data.json 的 material.example 里没有 ${protocol} 的请求`)
    const head = Object.entries(r.header ?? {}).map(([k, v]) => `${k}: ${v}`)
    return ['```http\n' + [`POST ${r.path}`, ...head].join('\n') + '\n```', jsonFence(r.body)].join('\n\n')
  }
}

const blocks: Record<string, () => string> = {
  'material-blocks': materialBlocks,
  'material-fields': materialFields,
  'material-segments': materialSegments,
  'material-example': () => jsonFence(material.example.material),
  'material-jev': exampleRequest('jev'),
  'material-openai': exampleRequest('openai-compatible'),
  'sors-questions': sorsQuestions,
  nodes,
  events,
  quick,
  types,
  decision,
  'kv-read': () => kvOps(false),
  'kv-write': () => kvOps(true),
  limits,
  functions,
}

const other = data.other_limits as Record<string, number>
for (const k of Object.keys(other)) if (!otherLimitDesc[k]) throw new Error(`docs: docs/reference/fields.ts 里没有 other_limits.${k} 的说明`)
for (const k of Object.keys(otherLimitDesc)) if (other[k] === undefined) throw new Error(`docs: data.json 的 other_limits 里没有 ${k}`)
const otherValue = (k: string) => () => other[k]
const days = (k: string) => () => other[k] / 86400
const hours = (k: string) => () => other[k] / 3600
const mib = (k: string) => () => other[k] / (1 << 20)

const values: Record<string, () => string | number> = {
  'material-example-blocks': () => material.example.blocks.map((b) => term(`blueprintTerms.block.${b}`)).join('、'),
  'sub-blueprints-default': otherValue('sub_blueprints_default'),
  'sub-blueprints-min': otherValue('sub_blueprints_min'),
  'sub-blueprints-max': otherValue('sub_blueprints_max'),
  folders: otherValue('folders'),
  'workspace-mib': mib('workspace_bytes'),
  'check-rate': otherValue('check_rate'),
  'check-rate-window': otherValue('check_rate_window'),
  'traces-per-blueprint': otherValue('traces_per_blueprint'),
  'trace-ttl-hours': hours('trace_ttl'),
  'commit-keep-days': days('commit_keep'),
  'node-count': () => data.node_kinds.length,
  'max-nodes': () => data.limits.nodes,
  'switch-branches': () => data.limits.switch_branches,
  'folder-name': () => data.limits.folder_name,
  'reserved-roots': () => data.reserved_roots.map(code).join('、'),
  'function-count': () => data.expr.functions.length,
  'expr-max-len': () => data.expr.max_len,
  'expr-max-nodes': () => data.expr.max_nodes,
}

// 把 Markdown 里的 <!--ref:名字--> 换成从代码生成的内容。站点渲染、站内搜索和给 LLM 读的 .md 都走这里，三者内容一致。
export function expandRefs(src: string): string {
  return src.replace(/<!--ref:([a-z-]+)-->/g, (_, name: string) => {
    if (blocks[name]) return blocks[name]()
    if (values[name]) return String(values[name]())
    throw new Error(`docs: 没有叫 ${name} 的参考内容`)
  })
}
