import type { BlueprintEvent, BlueprintQuickItem, SwitchNode } from '../api/gen/types.gen'

export type SwitchConfig = NonNullable<SwitchNode['config']>
// 读出来时补齐成字符串，写回去也是这三个字段：后端对配置做封闭校验，多一个键就 422
export type SwitchBranch = Required<SwitchConfig['branches'][number]>

// 勾选项的布尔表，缺的键 = 没勾。生成的类型把键写死了，这里的键只从 options 的 quick_items 来，同样不会多出别的键
export type QuickConfig = Record<string, boolean>

export const SWITCH_ELSE = 'else'
// 分支 ID 就是执行输出端口名，不能和固定端口撞
const RESERVED_BRANCH_IDS: readonly string[] = [SWITCH_ELSE, 'in']

export function switchBranches(config: unknown): SwitchBranch[] {
  const list = (config as Partial<SwitchConfig> | undefined)?.branches
  return Array.isArray(list) ? list.map((b) => ({ id: b.id ?? '', name: b.name ?? '', expr: b.expr ?? '' })) : []
}

const ID_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789'

// 连线挂在分支 ID 上，所以 ID 在浏览器里随机生成、改名排序都不变；随机而不是 b1、b2 递增，删掉的分支 ID 不会被新分支接着用，旧执行链里的分支不会认错
export function newBranchId(taken: Iterable<string>, random: () => number = Math.random): string {
  const used = new Set([...taken, ...RESERVED_BRANCH_IDS])
  for (;;) {
    let id = 'b'
    for (let i = 0; i < 4; i++) id += ID_CHARS[Math.floor(random() * ID_CHARS.length) % ID_CHARS.length]
    if (!used.has(id)) return id
  }
}

// 分支在画布、执行链上显示的名字：没起名字的显示条件本身
// 只有空白的名字 / 条件当作没填，回落到 ID（和节点上数「没写条件」的口径一致）
export function branchLabel(b: Pick<SwitchBranch, 'name' | 'expr'> | undefined): string {
  if (b?.name.trim()) return b.name
  return b?.expr.trim() ? b.expr : ''
}

export function quickItems(events: readonly BlueprintEvent[] | null | undefined, event: string | undefined): BlueprintQuickItem[] {
  return (event ? events?.find((e) => e.event === event)?.quick_items : undefined) ?? []
}

export function quickDefaults(events: readonly BlueprintEvent[] | null | undefined, event: string | undefined): QuickConfig {
  return Object.fromEntries(quickItems(events, event).filter((i) => i.default).map((i) => [i.key, true]))
}

export function quickTicked(config: unknown): string[] {
  return Object.entries((config ?? {}) as Record<string, unknown>)
    .filter(([, v]) => v === true)
    .map(([k]) => k)
}
