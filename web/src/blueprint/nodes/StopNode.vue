<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { NodeProps } from '@xyflow/vue'
import type { CanvasNode } from '../flow'
import NodeShell from './NodeShell.vue'

defineProps<NodeProps<CanvasNode>>()
const { t } = useI18n()
</script>

<template>
  <NodeShell
    :id="id"
    kind="stop"
    :name="data.name"
    :ref-name="data.ref"
    :description="data.description"
    :selected="selected"
  >
    <span :data-testid="`stop-summary-${id}`">{{ t('blueprintNode.stop') }}</span>
  </NodeShell>
</template>
