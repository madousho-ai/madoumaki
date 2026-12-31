<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { NodeProps } from '@xyflow/vue'
import type { CanvasNode } from '../flow'
import { switchBranches } from '../macro'
import NodeShell from './NodeShell.vue'

const props = defineProps<NodeProps<CanvasNode>>()
const { t } = useI18n()
const branches = computed(() => switchBranches(props.data.config))
const empty = computed(() => branches.value.filter((b) => !b.expr.trim()).length)
</script>

<template>
  <NodeShell
    :id="id"
    kind="switch"
    :name="data.name"
    :ref-name="data.ref"
    :description="data.description"
    :selected="selected"
  >
    <span :data-testid="`switch-summary-${id}`">{{ branches.length ? t('blueprintNode.switch.branches', { n: branches.length }) : t('blueprintNode.switch.none') }}</span>
    <span
      v-if="empty"
      class="bp-node-empty"
      :data-testid="`switch-empty-${id}`"
    > · {{ t('blueprintNode.switch.noExpr', { n: empty }) }}</span>
  </NodeShell>
</template>

<style scoped>
.bp-node-empty {
  color: var(--muted);
}
</style>
