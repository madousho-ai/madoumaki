<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { NodeProps } from '@xyflow/vue'
import type { CanvasNode } from '../flow'
import type { CallConfig } from '../sub'
import { useWorkspaceStore } from '../workspace'
import NodeShell from './NodeShell.vue'

const props = defineProps<NodeProps<CanvasNode>>()
const { t } = useI18n()
const ws = useWorkspaceStore()
const callee = computed(() => (props.data.config as Partial<CallConfig>).blueprint ?? '')
// 名字从工作区现读：子蓝图改了名，节点上立刻跟着变
const target = computed(() => (callee.value ? ws.view[callee.value] : undefined))
const bypassed = computed(() => !!ws.list?.bypasses?.includes(props.id))
</script>

<template>
  <NodeShell
    :id="id"
    kind="call_blueprint"
    :name="data.name"
    :ref-name="data.ref"
    :description="data.description"
    :selected="selected"
  >
    <span
      v-if="bypassed"
      class="badge compact tone-warning bp-call-bypass"
      :title="t('blueprintNode.call.bypassedHint')"
      :data-testid="`call-bypassed-${id}`"
    >{{ t('blueprintNode.call.bypassed') }}</span>
    <span
      v-if="target"
      class="bp-call-target"
      :title="target.name"
      :data-testid="`call-target-${id}`"
    >{{ target.name }}</span>
    <span
      v-else
      class="bp-call-missing"
      :data-testid="`call-missing-${id}`"
    >{{ callee ? t('blueprintNode.call.missing', { key: callee }) : t('blueprintNode.call.none') }}</span>
  </NodeShell>
</template>

<style scoped>
.bp-call-target {
  color: var(--ink);
}
.bp-call-missing {
  color: var(--red);
}
.bp-call-bypass {
  margin-right: 5px;
}
</style>
