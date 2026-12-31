import type { BlueprintNodeKind, BlueprintPort, CallBlueprintNode } from '../api/gen/types.gen'
import { branchLabel, switchBranches } from './macro'
import { startInputs, type WorkspaceBlueprint } from './workspace'

// label：端口旁显示的名字由配置决定时（分流节点的分支）才有
export type PortSpec = BlueprintPort & { stray?: boolean; label?: string }

export interface RefInput {
  fields: string[]
  template: boolean
}

const KV_FIELDS = ['key', 'member', 'field', 'value', 'amount', 'seconds', 'expires_in']

// 配置里会写到蓝图引用名的字段：改引用名时要跟着改
export const REF_INPUT: Record<string, RefInput> = {
  condition: { fields: ['expr'], template: false },
  send_message: { fields: ['text'], template: true },
  dm_admins: { fields: ['text'], template: true },
  kv_read: { fields: KV_FIELDS, template: true },
  kv_write: { fields: KV_FIELDS, template: true },
}

export function hasRefInput(kind: string | undefined): boolean {
  return !!kind && kind in REF_INPUT
}

export interface NodePorts {
  inputs: PortSpec[]
  outputs: PortSpec[]
}

export interface PortTable {
  kinds: Map<string, PortSpec[]>
  prefixes: Map<string, string>
}

export interface PortOptions {
  node_kinds?: BlueprintNodeKind[] | null
}

export type PortLookup = (nodeId: string) => NodePorts | undefined

export interface PortNode {
  id: string
  type?: string
  data?: { config?: Record<string, unknown> }
}

export const EMPTY_PORTS: NodePorts = { inputs: [], outputs: [] }

export function portTable(options: PortOptions | null | undefined): PortTable {
  const kinds = options?.node_kinds ?? []
  return {
    kinds: new Map(kinds.map((k) => [k.kind, k.ports ?? []])),
    prefixes: new Map(kinds.map((k) => [k.kind, k.ref_prefix])),
  }
}

export function isInput(p: PortSpec): boolean {
  return p.kind === 'exec_in' || p.kind === 'data_in'
}

export function isExec(p: PortSpec): boolean {
  return p.kind === 'exec_in' || p.kind === 'exec_out'
}

// 画布上只有执行端口；数据输入在检查器里用引用输入框填
export function kindPorts(table: PortTable, kind: string | undefined): NodePorts {
  if (!kind) return EMPTY_PORTS
  const all = (table.kinds.get(kind) ?? []).filter(isExec)
  return { inputs: all.filter(isInput), outputs: all.filter((p) => !isInput(p)) }
}

export function dataInputs(table: PortTable, kind: string | undefined): PortSpec[] {
  return kind ? (table.kinds.get(kind) ?? []).filter((p) => p.kind === 'data_in') : []
}

export function execInput(table: PortTable, kind: string | undefined): string | undefined {
  return kindPorts(table, kind).inputs[0]?.name
}

// 分流节点的输出按配置长出：各分支 ID 按配置顺序，最后是种类表里的固定输出（else）
export function nodePorts(table: PortTable, node: PortNode): NodePorts {
  const base = kindPorts(table, node.type)
  if (node.type !== 'switch') return base
  const branches = switchBranches(node.data?.config)
  const ids = new Set(branches.map((b) => b.id))
  const outputs: PortSpec[] = branches.map((b) => ({ name: b.id, kind: 'exec_out', label: branchLabel(b) }))
  return { inputs: base.inputs, outputs: [...outputs, ...base.outputs.filter((p) => !ids.has(p.name))] }
}

export function portLookup(nodes: PortNode[], table: PortTable): PortLookup {
  const fixed = new Map(nodes.map((n) => [n.id, nodePorts(table, n)]))
  return (id) => fixed.get(id)
}

export function portNames(p: NodePorts): { inputs: string[]; outputs: string[] } {
  return { inputs: p.inputs.map((x) => x.name), outputs: p.outputs.map((x) => x.name) }
}

// 消息源和开始节点不起蓝图引用名：后端要求它们为空
export function newRef(table: PortTable, kind: string, taken: Iterable<string | undefined>): string {
  const prefix = table.prefixes.get(kind) ?? kind
  if (kind === 'event_source' || kind === 'start' || prefix === '') return ''
  const used = new Set(taken)
  for (let i = 1; ; i++) if (!used.has(`${prefix}${i}`)) return `${prefix}${i}`
}

export type CallPort = PortSpec & { mismatch?: boolean }

const CONST_TYPES: Record<string, string> = { text: 'string', number: 'number', bool: 'boolean' }

// 只标填法和类型对不上的；引用之间的类型不符等检查返回 ref_type
function mismatched(type: string | undefined, v: { const?: unknown; ref?: string } | undefined): boolean {
  if (!v || !type) return false
  const want = CONST_TYPES[type] as string | undefined
  if (want) return v.ref !== undefined || (v.const !== undefined && typeof v.const !== want)
  return v.const !== undefined
}

// 每次从工作区里那张子蓝图的开始节点算，不存签名副本：服务器列表里的签名是 head 的
export function callInputs(blueprints: Record<string, WorkspaceBlueprint>, node: Pick<CallBlueprintNode, 'config' | 'inputs'>): CallPort[] {
  const key = node.config?.blueprint
  const declared = key === undefined ? null : startInputs((blueprints[key] as WorkspaceBlueprint | undefined)?.graph)
  return (declared ?? []).map((i) => {
    const p: CallPort = { kind: 'data_in', name: i.id ?? '', type: i.type, required: !!i.required }
    if (mismatched(i.type, node.inputs?.[i.id ?? ''])) p.mismatch = true
    return p
  })
}
