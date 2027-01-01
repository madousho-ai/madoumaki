import { useI18n } from 'vue-i18n'
import type { FieldError } from '../../api/result'
import { MAIN_KEY, useWorkspaceStore } from '../workspace'

// 检查和提交都可能因为请求体太大被 422 invalid_input 拒绝：这不是结构错误，没有问题列表，要单独说清楚
export type Refusal = { code: 'too_many' } | { code: 'too_many_nodes'; key: string } | { code: 'other' }

// 位置写法可能是 body.blueprints.k1.graph.nodes，也可能是 body.blueprints/k1/graph/nodes
function parts(location: string): string[] {
  return location
    .replace(/^body[./]?/, '')
    .split(/[./[\]]+/)
    .filter(Boolean)
}

export function refusalsOf(errors: readonly FieldError[]): Refusal[] {
  const out: Refusal[] = []
  for (const e of errors) {
    const p = parts(e.location)
    if (p[0] !== 'blueprints') continue
    if (p.length === 1 && e.message === 'too_many') out.push({ code: 'too_many' })
    else if (p.length >= 3 && p[p.length - 1] === 'nodes' && e.message === 'too_many_nodes') out.push({ code: 'too_many_nodes', key: p[1] })
  }
  return out.length ? out : [{ code: 'other' }]
}

export function useRefusalText() {
  const { t } = useI18n()
  const ws = useWorkspaceStore()
  const nameOf = (key: string) => (key === MAIN_KEY ? t('blueprintEditor.mainName') : (ws.view[key]?.name ?? key))
  return (r: Refusal): string => {
    if (r.code === 'too_many') return t('blueprintCommit.refusal.tooMany')
    if (r.code === 'too_many_nodes') return t('blueprintCommit.refusal.tooManyNodes', { name: nameOf(r.key), n: ws.options?.limits.nodes ?? 0 })
    return t('blueprintCommit.invalidInput')
  }
}
