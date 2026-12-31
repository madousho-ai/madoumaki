// 这份改名和 Go 的 condexpr.RenameRef 是同一套规则的两份实现：编辑器里改引用名用这份，提交合并时撞名改名用 Go 那份
// （合并改写的是真正提交进去的内容）。两边共用 internal/condexpr/testdata/rename_cases.json，rename.test.ts 和
// Go 的测试都读它；改了一边的规则就要改另一边，并在表里加一行，否则编辑器里的改名和合并时的改名会不一样。
// 这里没有完整的语法树，按词法近似 Go 按语法树的结果：注释、map 字面量的键、let 绑定之后的同名都不是引用。
// 已知的差别：表达式或文案有语法错误（如没闭合的 {{）时 Go 报错、合并时原样不改，这里照样改。
import { segments } from './segments'
import { tokenize, type Token } from './tokenize'

// 注释在 tokenize 里是普通运算符，扫一遍把落在注释里的位置找出来
function commentRanges(text: string, tokens: Token[]): [number, number][] {
  const out: [number, number][] = []
  for (let i = 0; i < tokens.length - 1; i++) {
    const t = tokens[i]
    const n = tokens[i + 1]
    if (t.type !== 'operator' || t.text !== '/' || n.from !== t.to) continue
    if (n.text === '/' || n.text === '//') {
      const end = text.indexOf('\n', t.from)
      out.push([t.from, end < 0 ? text.length : end])
    } else if (n.text.startsWith('*')) {
      const end = text.indexOf('*/', t.to + 1)
      out.push([t.from, end < 0 ? text.length : end + 2])
    } else continue
    const stop = out[out.length - 1][1]
    while (i + 1 < tokens.length && tokens[i + 1].from < stop) i++
  }
  return out
}

export function renameRef(text: string, old: string, next: string): string {
  if (old === '' || old === next) return text
  const tokens = tokenize(text)
  const comments = commentRanges(text, tokens)
  const inComment = (t: Token) => comments.some(([a, b]) => t.from >= a && t.from < b)
  const brackets: string[] = []
  let shadowed = false
  let out = ''
  let at = 0
  tokens.forEach((t, i) => {
    if (inComment(t)) return
    if (t.type === 'punct') {
      if (t.text === '{' || t.text === '(' || t.text === '[') brackets.push(t.text)
      else if (t.text === '}' || t.text === ')' || t.text === ']') brackets.pop()
      return
    }
    const prev = tokens[i - 1]
    if (t.type !== 'ident' || t.text !== old || shadowed) return
    if (prev?.text === '.' || prev?.text === '?.') return
    if (prev?.type === 'keyword' && prev.text === 'let') {
      shadowed = true
      return
    }
    const nextTok = tokens[i + 1]
    if (brackets[brackets.length - 1] === '{' && (prev?.text === '{' || prev?.text === ',') && nextTok?.text === ':') return
    out += text.slice(at, t.from) + next
    at = t.to
  })
  return out + text.slice(at)
}

export function renameTemplateRef(text: string, old: string, next: string): string {
  if (old === '' || old === next) return text
  let out = ''
  let at = 0
  for (const s of segments(text)) {
    out += text.slice(at, s.from) + renameRef(text.slice(s.from, s.to), old, next)
    at = s.to
  }
  return out + text.slice(at)
}
