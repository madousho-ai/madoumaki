<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDrawer, NDrawerContent, NSpin, useMessage } from 'naive-ui'
import { listBlueprintCommits, previewBlueprintGc, restoreBlueprintCommit, runBlueprintGc } from '../../api/gen/sdk.gen'
import type { BlueprintGcPreview, BlueprintHistoryEntry, BlueprintIssues, GraphInvalidError } from '../../api/gen/types.gen'
import { REASON_HEADER, statusOf, unwrap } from '../../api/result'
import AppIcon from '../../components/AppIcon.vue'
import { useConfirm } from '../../composables/useConfirm'
import { dateTime, relativePast } from '../../format'
import { MAIN_KEY, useWorkspaceStore } from '../workspace'
import CommitDiff from './CommitDiff.vue'

const props = defineProps<{ groupId: number; canManage: boolean }>()
// invalid：回到旧提交通不过检查，旧状态已放进工作区，页面去指给用户看
const emit = defineEmits<{ invalid: [issues: Record<string, BlueprintIssues>] }>()
const show = defineModel<boolean>('show', { required: true })

const PAGE = 20

const { t, locale } = useI18n()
const message = useMessage()
const { confirm } = useConfirm()
const ws = useWorkspaceStore()

const items = ref<BlueprintHistoryEntry[]>([])
const cursor = ref<string | null>(null)
const loading = ref(false)
const more = ref(false)
const error = ref<string | null>(null)
const opened = ref<number | null>(null)
const minesOpen = ref(new Set<number>())
const restoring = ref<number | null>(null)
const now = ref(Date.now())

const headId = computed(() => ws.head?.id ?? null)
const staleBase = computed(() => ws.base !== null && ws.base !== headId.value)

function failText(err: unknown, fallback: string) {
  return statusOf(err) === 503 ? t('common.unavailable') : fallback
}

async function load(next = false) {
  if (next) more.value = true
  else loading.value = true
  error.value = null
  try {
    const page = unwrap(await listBlueprintCommits({ path: { group_id: props.groupId }, query: { limit: PAGE, ...(next && cursor.value ? { cursor: cursor.value } : {}) } }))
    items.value = next ? [...items.value, ...(page.items ?? [])] : (page.items ?? [])
    cursor.value = page.next_cursor
    now.value = Date.now()
  } catch (err) {
    error.value = failText(err, t('blueprintHistory.loadFailed'))
  } finally {
    loading.value = false
    more.value = false
  }
}

function nameOf(key: string): string {
  if (key === MAIN_KEY) return t('blueprintEditor.mainName')
  return ws.view[key]?.name ?? ws.committed[key]?.name ?? key
}

function kindText(e: BlueprintHistoryEntry): string | null {
  if (e.kind === 'restore') return e.restored_from !== null ? t('blueprintHistory.kind.restoreFrom', { id: e.restored_from }) : t('blueprintHistory.kind.restore')
  return e.kind === 'normal' ? null : t(`blueprintHistory.kind.${e.kind}`)
}

function who(e: BlueprintHistoryEntry) {
  return e.committed_by.display_name || String(e.committed_by.telegram_id)
}

function toggleDiff(id: number) {
  opened.value = opened.value === id ? null : id
}

function toggleMine(id: number) {
  const next = new Set(minesOpen.value)
  if (!next.delete(id)) next.add(id)
  minesOpen.value = next
}

// 回到旧提交会换掉工作区的基础；没提交的改动接不上了，先让用户提交或丢掉
const restoreBlocked = computed(() => (ws.dirty ? t('blueprintHistory.restoreDirty') : ws.status !== 'ready' ? t('blueprintHistory.restoreNotReady') : null))

async function askRestore(e: BlueprintHistoryEntry) {
  if (!props.canManage || restoreBlocked.value || restoring.value !== null) return
  await confirm({
    tone: 'warning',
    title: t('blueprintHistory.restoreTitle', { id: e.id }),
    content: t('blueprintHistory.restoreConfirm', { id: e.id }),
    positiveText: t('blueprintHistory.restore'),
    action: () => restore(e),
  }).catch(() => undefined)
}

async function restore(e: BlueprintHistoryEntry) {
  const seen = headId.value
  if (seen === null) return
  restoring.value = e.id
  error.value = null
  try {
    const res = await restoreBlueprintCommit({ path: { group_id: props.groupId, commit_id: e.id }, body: { seen_head: seen } })
    const status = res.response?.status ?? 0
    const reason = res.response?.headers.get(REASON_HEADER) ?? null
    if (res.data && (status === 200 || status === 201)) {
      const commit = status === 201 ? (res.data.commit ?? null) : null
      await ws.adoptCommit(commit ?? undefined)
      const grantOff = Object.values(res.data.issues).some((i) => (i.warnings ?? []).some((w) => w.code === 'grant_off'))
      if (!commit) message.info(t('blueprintHistory.restoreSame'))
      else if (grantOff) message.warning(t('blueprintHistory.restoredGrantOff', { id: e.id }))
      else message.success(t('blueprintHistory.restored', { id: e.id }))
      await load()
      return
    }
    if (status === 409 && reason === 'head_moved') {
      await ws.adoptCommit()
      await load()
      error.value ??= t('blueprintHistory.headMoved')
      return
    }
    const body = status === 422 ? (res.error as GraphInvalidError | undefined) : undefined
    if (status === 422 && reason === 'graph_invalid' && body?.workspace) {
      await ws.loadWorkspace(body.workspace)
      message.warning(t('blueprintHistory.restoreInvalid', { id: e.id }))
      show.value = false
      emit('invalid', body.issues)
      return
    }
    if (status === 404) {
      await load()
      error.value ??= t('blueprintHistory.restoreGone', { id: e.id })
      return
    }
    error.value = status === 503 ? t('common.unavailable') : t('blueprintHistory.restoreFailed')
  } catch {
    error.value = t('blueprintHistory.restoreFailed')
  } finally {
    restoring.value = null
  }
}

const gc = ref<BlueprintGcPreview | null>(null)
const gcBusy = ref(false)
const gcEmpty = computed(() => !!gc.value && !gc.value.commits && !gc.value.versions)

async function loadGc() {
  try {
    gc.value = unwrap(await previewBlueprintGc({ path: { group_id: props.groupId } }))
  } catch {
    gc.value = null
  }
}

async function askGc() {
  const p = gc.value
  if (!p || gcEmpty.value || gcBusy.value) return
  await confirm({
    tone: 'danger',
    title: t('blueprintHistory.gc.title'),
    content: t('blueprintHistory.gc.confirm', { commits: p.commits, versions: p.versions }),
    positiveText: t('blueprintHistory.gc.run'),
    action: runGc,
  }).catch((err: unknown) => {
    error.value = failText(err, t('blueprintHistory.gc.failed'))
  })
}

async function runGc() {
  gcBusy.value = true
  try {
    const r = unwrap(await runBlueprintGc({ path: { group_id: props.groupId } }))
    message.success(t('blueprintHistory.gc.done', { commits: r.commits, versions: r.versions }))
    await Promise.all([load(), loadGc()])
  } finally {
    gcBusy.value = false
  }
}

// 页面第一次打开抽屉时才挂上这个组件，挂上时 show 已经是真：不立即执行就不会加载。
// 放在最后：立即执行时要用到上面声明的 gc 等状态
watch(
  show,
  (open) => {
    if (!open) return
    opened.value = null
    void load()
    if (props.canManage) void loadGc()
  },
  { immediate: true },
)
</script>

<template>
  <NDrawer
    v-model:show="show"
    width="min(520px, 100vw)"
    placement="right"
    :auto-focus="false"
  >
    <NDrawerContent
      :title="t('blueprintHistory.title')"
      closable
    >
      <div
        class="hp"
        data-testid="history-panel"
      >
        <p class="hp-desc muted">
          {{ t('blueprintHistory.desc') }}
        </p>
        <div
          v-if="staleBase"
          class="rg-notice tone-warning"
          role="status"
          data-testid="history-stale-base"
        >
          <AppIcon
            name="warn"
            :size="16"
          /><span>{{ t('blueprintHistory.staleBase', { base: ws.base, head: headId }) }}</span>
        </div>
        <div
          v-if="error"
          class="rg-notice tone-red"
          role="alert"
          data-testid="history-error"
        >
          <AppIcon
            name="warn"
            :size="16"
          /><span>{{ error }}</span>
        </div>

        <div
          v-if="loading"
          class="hp-state"
        >
          <NSpin size="small" />
        </div>
        <p
          v-else-if="!items.length && !error"
          class="muted hp-empty"
          data-testid="history-empty"
        >
          {{ t('blueprintHistory.empty') }}
        </p>
        <ol
          v-else
          class="hp-list"
        >
          <li
            v-for="e in items"
            :key="e.id"
            class="hp-item"
            :class="{ head: e.id === headId, open: opened === e.id, [`kind-${e.kind}`]: true }"
            :data-testid="`history-${e.id}`"
          >
            <span
              class="hp-rail"
              aria-hidden="true"
            ><i /></span>
            <div class="hp-body">
              <div class="hp-head">
                <code class="mono hp-id">#{{ e.id }}</code>
                <span
                  v-if="e.id === headId"
                  class="badge compact tone-good"
                  :data-testid="`history-${e.id}-head`"
                >{{ t('blueprintHistory.head') }}</span>
                <span
                  v-if="e.id === ws.base && staleBase"
                  class="badge compact tone-warning"
                  :data-testid="`history-${e.id}-base`"
                >{{ t('blueprintHistory.base') }}</span>
                <span
                  v-if="kindText(e)"
                  class="badge compact"
                  :class="{ 'tone-accent': e.kind === 'restore', 'tone-warning': e.kind === 'merge' }"
                  :data-testid="`history-${e.id}-kind`"
                >{{ kindText(e) }}</span>
                <time
                  class="hp-when muted"
                  :datetime="e.created_at"
                  :title="dateTime(e.created_at)"
                >{{ relativePast(e.created_at, locale, now) }}</time>
              </div>
              <p
                class="hp-message"
                :class="{ muted: !e.message }"
                :data-testid="`history-${e.id}-message`"
              >
                {{ e.message || t('blueprintHistory.noMessage') }}
              </p>
              <p class="hp-meta">
                <span class="hp-who">{{ who(e) }}</span>
                <span
                  v-if="e.changed?.length"
                  class="hp-changed"
                  :data-testid="`history-${e.id}-changed`"
                >
                  <span
                    v-for="k in e.changed"
                    :key="k"
                    class="hp-chip"
                  >{{ nameOf(k) }}</span>
                </span>
              </p>

              <div
                v-if="e.mine"
                class="hp-mine"
              >
                <button
                  type="button"
                  class="hp-link"
                  :aria-expanded="minesOpen.has(e.id)"
                  :data-testid="`history-${e.id}-mine-toggle`"
                  @click="toggleMine(e.id)"
                >
                  <AppIcon
                    name="chevron"
                    :size="11"
                    class="hp-chevron"
                    :class="{ open: minesOpen.has(e.id) }"
                  />{{ t('blueprintHistory.mine') }}
                </button>
                <div
                  v-if="minesOpen.has(e.id)"
                  class="hp-mine-body"
                  :data-testid="`history-${e.id}-mine`"
                >
                  <p class="hp-message">
                    <code class="mono hp-id">#{{ e.mine.id }}</code> {{ e.mine.message || t('blueprintHistory.noMessage') }}
                  </p>
                  <p class="hp-meta">
                    <span class="hp-who">{{ who(e.mine) }}</span>
                    <span class="hp-changed">
                      <span
                        v-for="k in e.mine.changed ?? []"
                        :key="k"
                        class="hp-chip"
                      >{{ nameOf(k) }}</span>
                    </span>
                  </p>
                </div>
              </div>

              <div class="hp-actions">
                <NButton
                  size="tiny"
                  class="rg-subtle"
                  :aria-expanded="opened === e.id"
                  :data-testid="`history-${e.id}-diff-toggle`"
                  @click="toggleDiff(e.id)"
                >
                  {{ opened === e.id ? t('blueprintHistory.hideDiff') : t('blueprintHistory.showDiff') }}
                </NButton>
                <NButton
                  v-if="canManage && e.id !== headId"
                  size="tiny"
                  class="rg-subtle"
                  :disabled="!!restoreBlocked || restoring !== null"
                  :loading="restoring === e.id"
                  :title="restoreBlocked ?? undefined"
                  :data-testid="`history-${e.id}-restore`"
                  @click="askRestore(e)"
                >
                  <AppIcon
                    name="undo"
                    :size="12"
                  />{{ t('blueprintHistory.restore') }}
                </NButton>
              </div>
              <CommitDiff
                v-if="opened === e.id"
                :group-id="groupId"
                :commit-id="e.id"
              />
            </div>
          </li>
        </ol>
        <NButton
          v-if="cursor && !loading"
          size="small"
          class="rg-subtle hp-more"
          :loading="more"
          data-testid="history-more"
          @click="load(true)"
        >
          {{ t('blueprintHistory.more') }}
        </NButton>

        <section
          v-if="canManage && gc"
          class="hp-gc"
          data-testid="history-gc"
        >
          <h3>{{ t('blueprintHistory.gc.title') }}</h3>
          <p class="muted">
            {{ gcEmpty ? t('blueprintHistory.gc.nothing') : t('blueprintHistory.gc.preview', { commits: gc.commits, versions: gc.versions }) }}
          </p>
          <NButton
            size="small"
            class="rg-danger"
            :disabled="gcEmpty || gcBusy"
            :loading="gcBusy"
            data-testid="history-gc-run"
            @click="askGc"
          >
            {{ t('blueprintHistory.gc.run') }}
          </NButton>
        </section>
      </div>
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
.hp {
  display: grid;
  gap: 12px;
}
.hp-desc {
  margin: 0;
  font-size: 12px;
}
.hp-state {
  display: grid;
  place-items: center;
  padding: 24px;
}
.hp-empty {
  margin: 0;
  font-size: 13px;
}
.hp-list {
  display: grid;
  margin: 0;
  padding: 0;
  list-style: none;
}
/* 竖着一条时间线：每个提交一个节点，最新的实心 */
.hp-item {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr);
  gap: 8px;
}
.hp-rail {
  position: relative;
  display: flex;
  justify-content: center;
}
.hp-rail::before {
  content: '';
  position: absolute;
  top: 0;
  bottom: 0;
  width: 1px;
  background: var(--edge);
}
.hp-item:first-child .hp-rail::before {
  top: 14px;
}
.hp-item:last-child .hp-rail::before {
  bottom: calc(100% - 14px);
}
.hp-rail i {
  position: relative;
  width: 9px;
  height: 9px;
  margin-top: 10px;
  border: 1.5px solid var(--edge-strong);
  border-radius: 50%;
  background: var(--surface);
}
.hp-item.head .hp-rail i {
  border-color: var(--accent);
  background: var(--accent);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 20%, transparent);
}
.hp-item.kind-merge .hp-rail i {
  border-radius: 2px;
  transform: rotate(45deg);
}
.hp-item.kind-restore .hp-rail i {
  border-color: var(--accent);
}
.hp-body {
  display: grid;
  gap: 4px;
  min-width: 0;
  padding: 6px 0 14px;
}
.hp-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.hp-id {
  color: var(--soft);
  font-size: 11px;
}
.hp-when {
  margin-left: auto;
  font-size: 11px;
}
.hp-message {
  margin: 0;
  color: var(--ink);
  font-size: 13px;
  line-height: 1.45;
  overflow-wrap: anywhere;
}
.hp-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  margin: 0;
  font-size: 11.5px;
}
.hp-who {
  color: var(--soft);
  font-weight: 600;
}
.hp-changed {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 3px;
}
.hp-chip {
  padding: 0 5px;
  border: 1px solid var(--edge);
  border-radius: 3px;
  background: var(--surface-2);
  color: var(--soft);
  font-size: 10.5px;
  line-height: 1.6;
}
.hp-mine {
  display: grid;
  gap: 4px;
}
.hp-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  justify-self: start;
  padding: 0;
  border: 0;
  background: none;
  color: var(--soft);
  font: inherit;
  font-size: 11.5px;
  cursor: pointer;
}
.hp-link:hover {
  color: var(--ink);
}
.hp-chevron {
  transition: transform 0.15s;
}
.hp-chevron.open {
  transform: rotate(90deg);
}
.hp-mine-body {
  display: grid;
  gap: 3px;
  padding: 6px 9px;
  border-left: 2px solid color-mix(in srgb, var(--warning) 50%, var(--edge));
  background: var(--surface-2);
}
.hp-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 2px;
}
.hp-more {
  justify-self: center;
}
.hp-gc {
  display: grid;
  gap: 6px;
  padding-top: 12px;
  border-top: 1px solid var(--edge);
}
.hp-gc h3 {
  margin: 0;
  font-size: 12px;
  font-weight: 650;
}
.hp-gc p {
  margin: 0;
  font-size: 12px;
}
.hp-gc .n-button {
  justify-self: start;
}
@media (prefers-reduced-motion: reduce) {
  .hp-chevron {
    transition: none;
  }
}
</style>
