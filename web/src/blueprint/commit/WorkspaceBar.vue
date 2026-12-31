<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import AppIcon from '../../components/AppIcon.vue'
import { dateTime, relativeTime } from '../../format'
import { MAIN_KEY, useWorkspaceStore } from '../workspace'

// 蓝图页顶部的一条：工作区有没有没提交的改动、存没存进浏览器、有没有被别的标签页盖掉，和提交历史的入口
const props = defineProps<{ canManage: boolean }>()
const emit = defineEmits<{ history: [] }>()
const { t, locale } = useI18n()
const ws = useWorkspaceStore()

const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => (timer = setInterval(() => (now.value = Date.now()), 60_000)))
onBeforeUnmount(() => {
  clearInterval(timer)
  clearTimeout(armTimer)
})

const editable = computed(() => ws.status === 'ready')
const changed = computed(() => ws.changedKeys.length)
const pending = computed(() => editable.value && ws.dirty)
const head = computed(() => ws.head)
const staleBase = computed(() => editable.value && !!head.value && ws.base !== null && ws.base !== head.value.id)

const nameOf = (k: string) => (k === MAIN_KEY ? t('blueprintEditor.mainName') : (ws.view[k]?.name ?? ws.committed[k]?.name ?? k))
const overwrittenNames = computed(() => ws.overwritten.map(nameOf).join(t('blueprintTerms.listSep')))
const who = computed(() => (head.value ? head.value.committed_by.display_name || String(head.value.committed_by.telegram_id) : ''))

// 两步确认留在条上：第一下变成“确认丢弃”，几秒不点就退回去
const CONFIRM_MS = 4000
const arming = ref(false)
let armTimer: ReturnType<typeof setTimeout> | undefined

function disarm() {
  arming.value = false
  clearTimeout(armTimer)
}

function discardAll() {
  if (!props.canManage || !pending.value) return
  if (!arming.value) {
    arming.value = true
    armTimer = setTimeout(disarm, CONFIRM_MS)
    return
  }
  disarm()
  ws.discard()
}
</script>

<template>
  <div
    v-if="editable || ws.status === 'base_gone'"
    class="wb"
    data-testid="workspace-bar"
  >
    <div
      class="wb-main"
      :class="{ pending }"
    >
      <span
        class="wb-dot"
        aria-hidden="true"
      />
      <span
        v-if="pending"
        class="wb-text"
        role="status"
        data-testid="workspace-pending"
      >
        <strong>{{ changed ? t('workspaceBar.uncommitted', { n: changed }) : t('workspaceBar.foldersOnly') }}</strong>
        <span
          v-if="staleBase"
          class="muted wb-stale"
          data-testid="workspace-stale"
        >{{ t('workspaceBar.staleBase', { base: ws.base, head: head?.id }) }}</span>
      </span>
      <span
        v-else-if="head"
        class="wb-text muted"
        data-testid="workspace-clean"
      >
        {{ t('workspaceBar.clean', { id: head.id, name: who }) }}
        <time
          :datetime="head.created_at"
          :title="dateTime(head.created_at)"
        >{{ relativeTime(head.created_at, locale, now) }}</time>
      </span>
      <span
        v-else
        class="wb-text muted"
        data-testid="workspace-never"
      >{{ t('workspaceBar.never') }}</span>
      <span class="wb-actions">
        <NButton
          v-if="pending && canManage"
          size="tiny"
          :class="arming ? 'rg-danger' : 'rg-subtle'"
          class="wb-discard"
          :title="t('workspaceBar.discardConfirm', { n: changed })"
          data-testid="workspace-discard"
          @click="discardAll"
          @blur="disarm"
        >
          {{ arming ? t('workspaceBar.discardTitle') : t('workspaceBar.discard') }}
        </NButton>
        <NButton
          size="tiny"
          class="rg-subtle"
          data-testid="open-history"
          @click="emit('history')"
        >
          <AppIcon
            name="history"
            :size="13"
          />{{ t('workspaceBar.history') }}
        </NButton>
      </span>
    </div>

    <div
      v-if="ws.persistFailed && ws.dirty"
      class="rg-notice tone-red wb-notice"
      role="alert"
      data-testid="workspace-persist-failed"
    >
      <AppIcon
        name="warn"
        :size="16"
      /><span>{{ t('workspaceBar.persistFailed') }}</span>
      <NButton
        size="tiny"
        class="rg-subtle"
        data-testid="workspace-download"
        @click="ws.downloadChanges()"
      >
        <AppIcon
          name="download"
          :size="12"
        />{{ t('workspaceBar.download') }}
      </NButton>
    </div>

    <div
      v-if="ws.overwritten.length"
      class="rg-notice tone-warning wb-notice"
      role="status"
      data-testid="workspace-overwritten"
    >
      <AppIcon
        name="warn"
        :size="16"
      /><span>{{ t('workspaceBar.overwritten', { names: overwrittenNames, n: ws.overwritten.length }) }}</span>
      <button
        type="button"
        class="wb-close"
        :aria-label="t('common.close')"
        data-testid="workspace-overwritten-close"
        @click="ws.clearOverwritten()"
      >
        <AppIcon
          name="cross"
          :size="13"
        />
      </button>
    </div>
  </div>
</template>

<style scoped>
.wb {
  display: grid;
  gap: 8px;
  margin-bottom: 11px;
}
.wb-main {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
  min-height: 36px;
  padding: 5px 8px 5px 12px;
  border: 1px solid var(--edge);
  border-radius: var(--radius);
  background: var(--surface);
  font-size: 12.5px;
}
.wb-main.pending {
  border-color: color-mix(in srgb, var(--warning) 45%, var(--edge));
  background: color-mix(in srgb, var(--warning) 6%, var(--surface));
}
.wb-dot {
  flex: none;
  width: 7px;
  height: 7px;
  border-radius: 1px;
  background: var(--good);
  transform: rotate(45deg);
}
.wb-main.pending .wb-dot {
  background: var(--warning);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--warning) 22%, transparent);
}
.wb-text {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 10px;
  min-width: 0;
}
.wb-text strong {
  color: var(--ink);
  font-weight: 650;
}
.wb-stale {
  font-size: 11.5px;
}
.wb-actions {
  display: inline-flex;
  gap: 6px;
  margin-left: auto;
}
.wb-notice {
  margin: 0;
}
.wb-notice > .n-button,
.wb-close {
  flex: none;
  margin-left: auto;
}
.wb-close {
  display: inline-grid;
  place-items: center;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: inherit;
  cursor: pointer;
}
.wb-close:hover {
  background: var(--hover);
}
</style>
