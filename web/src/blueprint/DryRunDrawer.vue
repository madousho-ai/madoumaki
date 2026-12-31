<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDrawer, NDrawerContent } from 'naive-ui'
import type { Graph, Trace } from '../api/gen/types.gen'
import AppIcon from '../components/AppIcon.vue'
import TraceHeader from './TraceHeader.vue'
import TraceSteps from './TraceSteps.vue'
import { MAIN_FRAME } from './trace'

// graphs：试跑时工作区里每张蓝图的图，展开调用时用来找节点名和普通输入名
defineProps<{ trace: Trace; graph: Graph; graphs?: Record<string, Graph>; stale?: boolean }>()
const emit = defineEmits<{ locate: [nodeId: string]; clear: [] }>()
const show = defineModel<boolean>('show', { required: true })
const { t } = useI18n()
const focused = ref<string | null>(null)
const focusedFrame = ref(MAIN_FRAME)
const steps = ref<InstanceType<typeof TraceSteps> | null>(null)

// 画布上是试跑的那张图；子蓝图里的步骤只在列表里看，不去画布上定位
function onSelect(id: string, reveal: boolean, frame: string = MAIN_FRAME) {
  focused.value = id
  focusedFrame.value = frame
  if (reveal && frame === MAIN_FRAME) emit('locate', id)
}

function onShowFailed(id: string, frame: string = MAIN_FRAME) {
  focused.value = id
  focusedFrame.value = frame
  steps.value?.show(id, frame)
  if (frame === MAIN_FRAME) emit('locate', id)
}
</script>

<template>
  <NDrawer
    v-model:show="show"
    width="max(70vw, min(100vw, 760px))"
    placement="right"
    class="dr-drawer"
    :show-mask="false"
    :block-scroll="false"
    :trap-focus="false"
    :auto-focus="false"
  >
    <NDrawerContent
      closable
      :body-content-style="{ padding: '12px 14px 18px' }"
    >
      <template #header>
        <span class="drd-title">
          <AppIcon
            name="bolt"
            :size="14"
          />{{ t('blueprintEditor.dryRun.resultTitle') }}
          <span class="badge compact mono">{{ trace.task }}</span>
          <span
            v-if="stale"
            class="badge compact tone-warning"
            :title="t('blueprintEditor.dryRun.staleHint')"
            data-testid="dry-run-stale"
          >
            <AppIcon
              name="warn"
              :size="10"
            />{{ t('blueprintEditor.dryRun.staleBadge') }}
          </span>
        </span>
      </template>
      <div
        class="drd"
        data-testid="dry-run-drawer"
      >
        <p
          class="drd-note"
          role="note"
        >
          <AppIcon
            name="eye"
            :size="13"
          /><span>{{ t('trace.dryRun.note') }}</span>
        </p>
        <TraceHeader
          :trace="trace"
          :graph="graph"
          :graphs="graphs"
          profiles
          jump-failed
          @show-failed="onShowFailed"
        />
        <div class="drd-bar">
          <p class="muted">
            {{ t('blueprintEditor.dryRun.locate') }}
          </p>
          <NButton
            size="tiny"
            class="rg-subtle"
            data-testid="dry-run-clear"
            @click="emit('clear')"
          >
            <AppIcon
              name="cross"
              :size="11"
            />{{ t('blueprintEditor.dryRun.clear') }}
          </NButton>
        </div>
        <TraceSteps
          ref="steps"
          :trace="trace"
          :graph="graph"
          :graphs="graphs"
          :selected="focused"
          :selected-frame="focusedFrame"
          @select="onSelect"
        />
      </div>
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
.drd-title {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 14px;
}
.drd-title .badge {
  font-weight: 400;
}
.drd {
  display: grid;
  gap: 12px;
  min-width: 0;
}
.drd-note {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  margin: 0;
  padding: 7px 10px;
  border: 1px dashed var(--edge-strong);
  border-radius: 6px;
  background: var(--surface-2);
  color: var(--soft);
  font-size: 11.5px;
  line-height: 1.45;
}
.drd-note > .icon {
  margin-top: 2px;
  color: var(--muted);
}
.drd-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.drd-bar p {
  margin: 0;
  font-size: 11px;
}
</style>
