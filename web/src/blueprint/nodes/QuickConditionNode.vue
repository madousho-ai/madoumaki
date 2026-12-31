<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { NodeProps } from '@xyflow/vue'
import type { CanvasNode } from '../flow'
import { quickTicked } from '../macro'
import NodeShell from './NodeShell.vue'

const props = defineProps<NodeProps<CanvasNode>>()
const i18n = useI18n()
const { t } = i18n
const itemName = (k: string) => (i18n.te(`blueprintTerms.quick.${k}`) ? t(`blueprintTerms.quick.${k}`) : k)
const ticked = computed(() => quickTicked(props.data.config).map(itemName))
const joined = computed(() => ticked.value.join(t('blueprintTerms.listSep')))
</script>

<template>
  <NodeShell
    :id="id"
    kind="quick_condition"
    :name="data.name"
    :ref-name="data.ref"
    :description="data.description"
    :selected="selected"
  >
    <span
      v-if="ticked.length"
      class="bp-quick-items"
      :title="joined"
      :data-testid="`quick-summary-${id}`"
    >{{ joined }}</span>
    <span
      v-else
      class="bp-node-empty"
      :data-testid="`quick-summary-${id}`"
    >{{ t('blueprintNode.quick.none') }}</span>
  </NodeShell>
</template>

<style scoped>
.bp-quick-items {
  color: var(--ink);
}
.bp-node-empty {
  color: var(--muted);
}
</style>
