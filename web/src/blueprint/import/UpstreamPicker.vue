<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MAIN_KEY, useWorkspaceStore } from '../workspace'
import type { UpstreamNeed, UpstreamRef } from './session'

// 导入进来的决策节点：导出时去掉了LLM上游、只留协议。逐个让用户在同协议的上游里选；不选的留空，检查会报出来
const props = defineProps<{ needs: UpstreamNeed[] }>()
const { t } = useI18n()
const ws = useWorkspaceStore()

const picked = ref<Record<string, string>>({})
const id = (n: UpstreamNeed) => `${n.blueprint}/${n.node}`
const value = (r: UpstreamRef) => `${r.kind}:${String(r.id)}`

// 不替用户选，哪怕只有一个能选：用哪个上游关系到费用和数据去向
watch(
  () => props.needs,
  () => {
    picked.value = {}
  },
)

function upstreamName(r: UpstreamRef): string {
  const list = r.kind === 'platform' ? ws.options?.llm_upstreams.platform : ws.options?.llm_upstreams.group
  const u = (list ?? []).find((x) => x.id === r.id)
  return u ? t(r.kind === 'platform' ? 'blueprintImport.upstream.platform' : 'blueprintImport.upstream.own', { name: u.name }) : String(r.id)
}

const blueprintName = (k: string) => (k === MAIN_KEY ? t('blueprintEditor.mainName') : (ws.view[k]?.name ?? k))
function nodeName(n: UpstreamNeed): string {
  const node = (ws.view[n.blueprint]?.graph.nodes ?? []).find((x) => x.id === n.node)
  return node?.name || node?.ref || n.node
}

const rows = computed(() =>
  props.needs.map((n) => ({
    n,
    id: id(n),
    where: `${blueprintName(n.blueprint)} · ${nodeName(n)}`,
    options: n.choices.map((c) => ({ value: value(c), label: upstreamName(c) })),
  })),
)

// 把选好的写回工作区：按蓝图合成一次 setGraph，撤销记录里是一步
function apply(): number {
  const by = new Map<string, Map<string, UpstreamRef>>()
  for (const n of props.needs) {
    const v = picked.value[id(n)]
    const ref = v ? n.choices.find((c) => value(c) === v) : undefined
    if (!ref) continue
    if (!by.has(n.blueprint)) by.set(n.blueprint, new Map())
    by.get(n.blueprint)?.set(n.node, ref)
  }
  for (const [key, nodes] of by) {
    const b = ws.view[key] as (typeof ws.view)[string] | undefined
    if (!b) continue
    const graph = {
      ...b.graph,
      nodes: (b.graph.nodes ?? []).map((n) => {
        const r = n.id ? nodes.get(n.id) : undefined
        return r && n.kind === 'decision' ? { ...n, config: { ...(n.config ?? { questions: [] }), llm_upstream: r } } : n
      }),
    }
    ws.setGraph(key, graph)
  }
  return [...by.values()].reduce((s, m) => s + m.size, 0)
}

defineExpose({ apply })
</script>

<template>
  <section
    class="up"
    data-testid="import-upstreams"
  >
    <p class="up-desc">
      {{ t('blueprintImport.upstream.desc', { n: needs.length }) }}
    </p>
    <ul class="up-list">
      <li
        v-for="r in rows"
        :key="r.id"
        class="up-row"
        :data-testid="`import-upstream-${r.n.blueprint}-${r.n.node}`"
      >
        <span class="up-where">
          <span class="up-name">{{ r.where }}</span>
          <span class="muted up-protocol">{{ r.n.protocol ? t('blueprintImport.upstream.protocol', { protocol: r.n.protocol }) : t('blueprintImport.upstream.anyProtocol') }}</span>
        </span>
        <select
          v-if="r.options.length"
          v-model="picked[r.id]"
          class="rg-input up-select"
          :aria-label="t('blueprintImport.upstream.pick', { name: r.where })"
          :data-testid="`import-upstream-${r.n.blueprint}-${r.n.node}-select`"
        >
          <option value="">
            {{ t('blueprintImport.upstream.later') }}
          </option>
          <option
            v-for="o in r.options"
            :key="o.value"
            :value="o.value"
          >
            {{ o.label }}
          </option>
        </select>
        <span
          v-else
          class="badge compact tone-warning"
          :data-testid="`import-upstream-${r.n.blueprint}-${r.n.node}-none`"
        >{{ t('blueprintImport.upstream.none') }}</span>
      </li>
    </ul>
  </section>
</template>

<style scoped>
.up {
  display: grid;
  gap: 8px;
}
.up-desc {
  margin: 0;
  color: var(--soft);
  font-size: 12.5px;
}
.up-list {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.up-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(10em, 14em);
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
  border: 1px solid var(--edge);
  border-radius: 5px;
  background: var(--surface);
}
.up-where {
  display: grid;
  min-width: 0;
}
.up-name {
  overflow: hidden;
  color: var(--ink);
  font-size: 12.5px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.up-protocol {
  font-size: 11px;
}
.up-select {
  min-width: 0;
}
</style>
