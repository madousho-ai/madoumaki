import { useI18n } from 'vue-i18n'
import type { Graph } from '../../api/gen/types.gen'
import { branchLabel, switchBranches } from '../macro'
import { usePortText } from '../text'

// 提交被拒的问题、提交差异里的节点和连线，都要写成人看得懂的「哪个节点 / 哪条线」
export function useWhereText() {
  const i18n = useI18n()
  const { t } = i18n
  const port = usePortText()
  const kindName = (kind: string) => (i18n.te(`blueprintTerms.kind.${kind}`) ? t(`blueprintTerms.kind.${kind}`) : kind)

  function node(graph: Graph | null | undefined, id: string) {
    return (graph?.nodes ?? []).find((n) => n.id === id)
  }

  function nodeName(graph: Graph | null | undefined, id: string, kind?: string): string {
    const n = node(graph, id)
    if (n) return n.name || kindName(n.kind)
    return kind ? `${kindName(kind)} ${id}` : id
  }

  // 分流节点的端口是分支 ID，显示分支名
  function portName(graph: Graph | null | undefined, from: string, p: string): string {
    const n = node(graph, from)
    if (n?.kind === 'switch') {
      const b = switchBranches(n.config).find((x) => x.id === p)
      if (b) return branchLabel(b) || p
    }
    return port.name(p)
  }

  function where(graph: Graph | null | undefined, location: string): string | null {
    const e = /^edges\/([^/]+)\/([^/]+)/.exec(location)
    if (e) return t('blueprintCommit.whereEdge', { name: nodeName(graph, e[1]), port: portName(graph, e[1], e[2]) })
    const n = /^nodes\/([^/]+)/.exec(location)
    if (n) return t('blueprintCommit.whereNode', { name: nodeName(graph, n[1]) })
    return null
  }

  return { kindName, nodeName, portName, where }
}
