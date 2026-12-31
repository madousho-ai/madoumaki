<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import AppIcon from '../components/AppIcon.vue'
import { usePresenceStore, type PresenceUser } from './presence'
import { MAIN_KEY, useWorkspaceStore } from './workspace'

// 蓝图页顶部：别人（或自己的另一个标签页）正在编辑哪几张；别人刚提交了我也在改的蓝图时提醒一句。只是提示
const emit = defineEmits<{ history: [] }>()
const { t } = useI18n()
const ws = useWorkspaceStore()
const presence = usePresenceStore()

const sep = computed(() => t('blueprintTerms.listSep'))
const nameOf = (k: string) => (k === MAIN_KEY ? t('blueprintEditor.mainName') : (ws.view[k]?.name ?? ws.committed[k]?.name ?? t('presence.newSub')))
const who = (u: PresenceUser) => (u.self ? t('presence.selfName') : u.name)

const lines = computed(() =>
  presence.lines.map((l) => ({
    user: l.user,
    text: t(l.user.self ? 'presence.editingSelf' : 'presence.editing', {
      name: l.user.name,
      list: l.keys.map((k) => (k.dirty ? t('presence.uncommitted', { name: nameOf(k.key) }) : nameOf(k.key))).join(sep.value),
    }),
  })),
)

// 载入后服务器又有了新提交、不是我提交的、改到了我没提交的蓝图
const committed = computed(() => {
  const h = presence.head
  if (!h || ws.status !== 'ready' || h.id === presence.dismissed) return null
  if (h.id <= (ws.head?.id ?? 0) || h.id === ws.base || h.committed_by.telegram_id === presence.me) return null
  const mine = new Set(ws.changedKeys)
  const both = (h.changed ?? []).filter((k) => mine.has(k))
  if (!both.length) return null
  return t('presence.committed', {
    name: h.committed_by.display_name || String(h.committed_by.telegram_id),
    list: both.map(nameOf).join(sep.value),
  })
})
</script>

<template>
  <div
    v-if="lines.length || committed"
    class="pb"
    data-testid="presence-bar"
  >
    <div
      v-if="committed"
      class="rg-notice tone-warning pb-committed"
      role="status"
      data-testid="presence-committed"
    >
      <AppIcon
        name="warn"
        :size="16"
      /><span>{{ committed }}</span>
      <span class="pb-actions">
        <NButton
          size="tiny"
          class="rg-subtle"
          data-testid="presence-committed-history"
          @click="emit('history')"
        >
          <AppIcon
            name="history"
            :size="13"
          />{{ t('workspaceBar.history') }}
        </NButton>
        <button
          type="button"
          class="pb-close"
          :aria-label="t('common.close')"
          data-testid="presence-committed-close"
          @click="presence.dismiss()"
        >
          <AppIcon
            name="cross"
            :size="13"
          />
        </button>
      </span>
    </div>
    <ul
      v-if="lines.length"
      class="pb-list"
      :aria-label="t('presence.label')"
    >
      <li
        v-for="l in lines"
        :key="l.user.id"
        class="pb-line"
        :class="{ self: l.user.self }"
        :data-testid="`presence-editor-${l.user.id}`"
      >
        <span
          class="pb-avatar"
          aria-hidden="true"
        >{{ who(l.user).slice(0, 1) }}</span>
        <span class="pb-text">{{ l.text }}</span>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.pb {
  display: grid;
  gap: 6px;
  margin: -4px 0 11px;
}
.pb-committed {
  margin: 0;
}
.pb-actions {
  display: inline-flex;
  flex: none;
  align-items: center;
  gap: 4px;
  margin-left: auto;
}
.pb-close {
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
.pb-close:hover {
  background: var(--hover);
}
.pb-list {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  margin: 0;
  padding: 0 2px;
  list-style: none;
}
.pb-line {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  color: var(--soft);
  font-size: 12px;
}
.pb-avatar {
  display: inline-grid;
  flex: none;
  place-items: center;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  background: color-mix(in srgb, var(--accent) 18%, var(--surface));
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--accent) 30%, transparent);
  color: var(--ink);
  font-size: 10px;
  font-weight: 650;
}
.pb-line.self .pb-avatar {
  background: var(--surface-2);
  box-shadow: 0 0 0 2px var(--edge);
}
.pb-text {
  min-width: 0;
  overflow-wrap: anywhere;
}
</style>
