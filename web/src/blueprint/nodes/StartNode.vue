<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { NodeProps } from '@xyflow/vue'
import type { CanvasNode } from '../flow'
import type { StartConfig } from '../sub'
import NodeShell from './NodeShell.vue'

const props = defineProps<NodeProps<CanvasNode>>()
const { t } = useI18n()
const config = computed(() => props.data.config as Partial<StartConfig>)
const names = computed(() => (config.value.inputs ?? []).map((i) => i.name || i.id || ''))
</script>

<template>
  <NodeShell
    :id="id"
    kind="start"
    :name="data.name"
    :description="data.description"
    :selected="selected"
  >
    <span
      class="bp-start-event"
      :data-testid="`start-event-${id}`"
    >{{ config.event ? t(`blueprintTerms.event.${config.event}`) : t('blueprintNode.start.noEvent') }}</span>
    <span
      class="bp-start-inputs"
      :title="names.join(t('blueprintTerms.listSep'))"
      :data-testid="`start-inputs-${id}`"
    > · {{ names.length ? t('blueprintNode.start.inputs', { n: names.length, names: names.join(t('blueprintTerms.listSep')) }) : t('blueprintNode.start.noInputs') }}</span>
  </NodeShell>
</template>

<style scoped>
.bp-start-event {
  color: var(--ink);
}
</style>
