// 后端名字规则不许任何空白，所以后缀是「(2)」不带空格，和三方合并给新建子蓝图改名同一套
export const NAME_MAX = 32

export function suffixed(base: string, n: number, max = NAME_MAX): string {
  const tail = n > 1 ? `(${String(n)})` : ''
  const chars = Array.from(base)
  const room = max - Array.from(tail).length
  return `${chars.slice(0, Math.max(0, room)).join('')}${tail}`
}

export function freeName(base: string, taken: Iterable<string>, from = 1, max = NAME_MAX): { name: string; n: number } {
  const used = new Set(taken)
  for (let n = Math.max(1, from); ; n++) {
    const name = suffixed(base, n, max)
    if (!used.has(name)) return { name, n }
  }
}
