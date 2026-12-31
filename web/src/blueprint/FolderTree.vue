<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import AppIcon from '../components/AppIcon.vue'
import { useConfirm } from '../composables/useConfirm'
import { nextName, startEvent, subList } from './sub'
import { MAIN_KEY, useWorkspaceStore, type WorkspaceBlueprint } from './workspace'

const props = defineProps<{ groupId: number; current: string; readonly?: boolean }>()
const { t } = useI18n()
const router = useRouter()
const ws = useWorkspaceStore()
const { confirm } = useConfirm()
const uid = useId()

const subs = computed(() => subList(ws.view, MAIN_KEY))
const limit = computed(() => ws.list?.blueprint_limit ?? 0)
const full = computed(() => subs.value.length >= limit.value)
const nameMax = computed(() => ws.options?.limits.name)

// 后端的 uncalled 只对这次改过的子蓝图给，没改过的不在检查结果里，所以「未被调用」在这里按工作区现算
const callers = computed(() => {
  const m = new Map<string, number>()
  for (const n of (ws.view[MAIN_KEY] as WorkspaceBlueprint | undefined)?.graph.nodes ?? []) {
    if (n.kind !== 'call_blueprint') continue
    const k = n.config?.blueprint
    if (k) m.set(k, (m.get(k) ?? 0) + 1)
  }
  return m
})

const deletedList = computed(() =>
  ws.deleted
    .filter((k) => k !== MAIN_KEY)
    .map((k) => ({ key: k, name: (ws.committed[k] as WorkspaceBlueprint | undefined)?.name || k }))
    .sort((a, b) => a.name.localeCompare(b.name)),
)

const changed = computed(() => new Set(ws.changedKeys))

// 调试模式按蓝图开，到点自动关；每分钟重算一次，标记跟着消失
const now = ref(Date.now())
let tick: ReturnType<typeof setInterval> | undefined
onMounted(() => (tick = setInterval(() => (now.value = Date.now()), 60_000)))
onBeforeUnmount(() => {
  clearInterval(tick)
})
const debugging = computed(() => {
  const on = new Set<string>()
  for (const b of ws.list?.blueprints ?? []) {
    const until = b.debug_until ? Date.parse(b.debug_until) : NaN
    if (until > now.value) on.add(b.key)
  }
  return on
})
const errorsOf = (k: string) => ws.checks[k]?.errors?.length ?? 0
const eventOf = (k: string) => startEvent((ws.view[k] as WorkspaceBlueprint | undefined)?.graph)
const linkTo = (k: string) => (k === MAIN_KEY ? `/groups/${props.groupId}/blueprints` : `/groups/${props.groupId}/blueprints/${k}`)

// 窄屏下树收成一条，点开才列出；换了画布就收起
const open = ref(false)
watch(() => props.current, () => (open.value = false))
const currentName = computed(() => (props.current === MAIN_KEY ? t('blueprintEditor.mainName') : (ws.view[props.current]?.name ?? props.current)))

const renaming = ref<string | null>(null)
const draft = ref('')
const listEl = ref<HTMLElement | null>(null)

async function startRename(key: string) {
  if (props.readonly) return
  renaming.value = key
  draft.value = ws.view[key]?.name ?? ''
  await nextTick()
  const input = listEl.value?.querySelector<HTMLInputElement>(`[data-testid="tree-rename-input-${key}"]`)
  input?.focus()
  input?.select()
}

function commitRename() {
  const key = renaming.value
  if (key === null) return
  renaming.value = null
  const name = draft.value.trim()
  if (name && name !== ws.view[key]?.name) ws.setBlueprint(key, { name })
}

function cancelRename() {
  renaming.value = null
}

async function create() {
  if (props.readonly || full.value) return
  const key = ws.createSub(nextName(Object.values(ws.view).map((b) => b.name), (n) => t('blueprintTree.newName', { n })))
  await router.push(linkTo(key))
  await startRename(key)
}

// 没提交过的子蓝图删了就没了，撤销不回来；只剩开始节点的空蓝图不必问
function unrecoverable(key: string): boolean {
  return !(key in ws.committed) && (ws.view[key]?.graph.nodes ?? []).length > 1
}

async function remove(key: string) {
  if (props.readonly) return
  const name = ws.view[key]?.name || key
  const n = callers.value.get(key) ?? 0
  const lost = unrecoverable(key)
  const drop = async () => {
    ws.remove(key)
    if (props.current === key) await router.push(linkTo(MAIN_KEY))
  }
  if (!n && !lost) return drop()
  const lines = [n ? t('blueprintTree.deleteCalled', { n }) : '', lost ? t('blueprintTree.deleteLost') : t('blueprintTree.deleteUndo')].filter(Boolean)
  await confirm({
    tone: lost ? 'danger' : 'warning',
    title: t('blueprintTree.deleteTitle', { name }),
    content: lines.join(' '),
    positiveText: t('blueprintTree.deleteConfirm'),
    action: drop,
  })
}

function restore(key: string) {
  if (!props.readonly) ws.discard(key)
}
</script>

<template>
  <nav
    class="ft"
    :class="{ open }"
    :aria-label="t('blueprintTree.title')"
    data-testid="folder-tree"
  >
    <div class="bp-panel-head ft-head">
      <h2>{{ t('blueprintTree.title') }}</h2>
      <span
        class="ft-count mono"
        :class="{ full }"
        :title="t('blueprintTree.countLabel', { n: subs.length, max: limit })"
        data-testid="tree-count"
      >{{ subs.length }} / {{ limit }}</span>
      <button
        v-if="!readonly"
        type="button"
        class="bp-icon-button ft-new"
        :disabled="full"
        :aria-label="t('blueprintTree.new')"
        :title="full ? t('blueprintTree.full', { n: limit }) : t('blueprintTree.new')"
        data-testid="tree-new"
        @click="create"
      >
        <AppIcon
          name="plus"
          :size="14"
        />
      </button>
    </div>

    <button
      type="button"
      class="ft-toggle"
      :aria-expanded="open"
      :aria-controls="`${uid}-list`"
      data-testid="tree-toggle"
      @click="open = !open"
    >
      <AppIcon
        name="blueprint"
        :size="14"
      />
      <span class="ft-toggle-name">{{ currentName }}</span>
      <AppIcon
        name="down"
        :size="13"
        class="ft-toggle-chevron"
      />
    </button>

    <div
      :id="`${uid}-list`"
      ref="listEl"
      class="ft-body"
    >
      <ul class="ft-list">
        <li
          class="ft-item ft-main"
          :class="{ current: current === MAIN_KEY }"
          data-testid="tree-main"
        >
          <RouterLink
            :to="linkTo(MAIN_KEY)"
            class="ft-link"
            :aria-current="current === MAIN_KEY ? 'page' : undefined"
            data-testid="tree-link-main"
          >
            <AppIcon
              name="bolt"
              :size="14"
              class="ft-icon"
            />
            <span class="ft-text">
              <span class="ft-name">{{ t('blueprintEditor.mainName') }}</span>
              <span
                v-if="changed.has(MAIN_KEY) || errorsOf(MAIN_KEY) || ws.list?.main_disabled || debugging.has(MAIN_KEY)"
                class="ft-marks"
              >
                <span
                  v-if="ws.list?.main_disabled"
                  class="badge compact tone-red"
                  data-testid="tree-mark-disabled"
                >{{ t('blueprintTree.disabled') }}</span>
                <span
                  v-if="errorsOf(MAIN_KEY)"
                  class="badge compact tone-red"
                  data-testid="tree-mark-errors-main"
                >{{ t('blueprintTree.errors') }}</span>
                <span
                  v-if="changed.has(MAIN_KEY)"
                  class="badge compact tone-warning"
                  data-testid="tree-mark-uncommitted-main"
                >{{ t('blueprintTree.uncommitted') }}</span>
                <span
                  v-if="debugging.has(MAIN_KEY)"
                  class="badge compact tone-accent"
                  data-testid="tree-mark-debug-main"
                >{{ t('blueprintTree.debugging') }}</span>
              </span>
            </span>
          </RouterLink>
        </li>
      </ul>

      <p
        :id="`${uid}-subs`"
        class="ft-section"
      >
        {{ t('blueprintTree.subs') }}
      </p>
      <ul
        class="ft-list"
        :aria-labelledby="`${uid}-subs`"
      >
        <li
          v-for="b in subs"
          :key="b.key"
          class="ft-item"
          :class="{ current: current === b.key, renaming: renaming === b.key }"
          :data-testid="`tree-item-${b.key}`"
        >
          <div
            v-if="renaming === b.key"
            class="ft-rename"
          >
            <AppIcon
              name="blueprint"
              :size="14"
              class="ft-icon"
            />
            <input
              v-model="draft"
              class="rg-input ft-rename-input"
              :maxlength="nameMax"
              :aria-label="t('blueprintTree.renameLabel')"
              spellcheck="false"
              autocomplete="off"
              :data-testid="`tree-rename-input-${b.key}`"
              @keydown.enter.prevent="commitRename"
              @keydown.esc.prevent="cancelRename"
              @blur="commitRename"
            >
          </div>
          <template v-else>
            <RouterLink
              :to="linkTo(b.key)"
              class="ft-link"
              :aria-current="current === b.key ? 'page' : undefined"
              :title="b.name"
              :data-testid="`tree-link-${b.key}`"
              @dblclick.prevent="startRename(b.key)"
            >
              <AppIcon
                name="blueprint"
                :size="14"
                class="ft-icon"
              />
              <span class="ft-text">
                <span class="ft-name">{{ b.name }}</span>
                <span class="ft-marks">
                  <span
                    v-if="eventOf(b.key)"
                    class="ft-event"
                  >{{ t(`blueprintTerms.event.${eventOf(b.key)}`) }}</span>
                  <span
                    v-if="errorsOf(b.key)"
                    class="badge compact tone-red"
                    :data-testid="`tree-mark-errors-${b.key}`"
                  >{{ t('blueprintTree.errors') }}</span>
                  <span
                    v-if="!callers.get(b.key)"
                    class="badge compact"
                    :data-testid="`tree-mark-uncalled-${b.key}`"
                  >{{ t('blueprintTree.uncalled') }}</span>
                  <span
                    v-if="changed.has(b.key)"
                    class="badge compact tone-warning"
                    :data-testid="`tree-mark-uncommitted-${b.key}`"
                  >{{ t('blueprintTree.uncommitted') }}</span>
                  <span
                    v-if="debugging.has(b.key)"
                    class="badge compact tone-accent"
                    :data-testid="`tree-mark-debug-${b.key}`"
                  >{{ t('blueprintTree.debugging') }}</span>
                </span>
              </span>
            </RouterLink>
            <span
              v-if="!readonly"
              class="ft-tools"
            >
              <button
                type="button"
                class="bp-icon-button"
                :aria-label="t('blueprintTree.rename', { name: b.name })"
                :title="t('blueprintTree.rename', { name: b.name })"
                :data-testid="`tree-rename-${b.key}`"
                @click="startRename(b.key)"
              >
                <AppIcon
                  name="pencil"
                  :size="13"
                />
              </button>
              <button
                type="button"
                class="bp-icon-button ft-delete"
                :aria-label="t('blueprintTree.delete', { name: b.name })"
                :title="t('blueprintTree.delete', { name: b.name })"
                :data-testid="`tree-delete-${b.key}`"
                @click="remove(b.key)"
              >
                <AppIcon
                  name="trash"
                  :size="13"
                />
              </button>
            </span>
          </template>
        </li>
        <li
          v-for="b in deletedList"
          :key="`deleted-${b.key}`"
          class="ft-item ft-deleted"
          :data-testid="`tree-deleted-${b.key}`"
        >
          <span class="ft-link">
            <AppIcon
              name="blueprint"
              :size="14"
              class="ft-icon"
            />
            <span class="ft-text">
              <s class="ft-name">{{ b.name }}</s>
              <span class="ft-marks">
                <span class="badge compact tone-warning">{{ t('blueprintTree.deleted') }}</span>
              </span>
            </span>
          </span>
          <span
            v-if="!readonly"
            class="ft-tools ft-tools-shown"
          >
            <button
              type="button"
              class="bp-icon-button"
              :aria-label="t('blueprintTree.restore', { name: b.name })"
              :title="t('blueprintTree.restore', { name: b.name })"
              :data-testid="`tree-restore-${b.key}`"
              @click="restore(b.key)"
            >
              <AppIcon
                name="undo"
                :size="13"
              />
            </button>
          </span>
        </li>
      </ul>
      <p
        v-if="!subs.length && !deletedList.length"
        class="ft-empty"
        data-testid="tree-empty"
      >
        {{ readonly ? t('blueprintTree.noSubs') : t('blueprintTree.noSubsHint') }}
      </p>
    </div>
  </nav>
</template>

<style scoped>
.ft {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  border: 1px solid var(--edge);
  border-radius: var(--radius);
  background: var(--surface);
  overflow: hidden;
}
.ft-head {
  gap: 8px;
}
.ft-head h2 {
  flex: 1;
}
.ft-count {
  color: var(--muted);
  font-size: 10px;
}
.ft-count.full {
  color: var(--warning);
}
.ft-toggle {
  display: none;
}
.ft-body {
  display: grid;
  align-content: start;
  gap: 4px;
  padding: 8px 6px 10px;
  overflow: auto;
}
.ft-list {
  display: grid;
  gap: 2px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.ft-section {
  margin: 10px 8px 2px;
  color: var(--muted);
  font-size: 10px;
  font-weight: 550;
  letter-spacing: 0.14em;
}
.ft-item {
  position: relative;
  display: flex;
  align-items: center;
  min-width: 0;
  border-radius: 4px;
  transition: background-color 0.14s;
}
.ft-item:hover {
  background: var(--hover);
}
/* 当前画布：左边一道金线，和画布选中节点同一种强调 */
.ft-item.current {
  background: color-mix(in srgb, var(--accent) 10%, var(--surface));
}
.ft-item.current::before {
  content: '';
  position: absolute;
  top: 5px;
  bottom: 5px;
  left: 0;
  width: 2px;
  border-radius: 1px;
  background: var(--accent);
}
.ft-link {
  display: flex;
  flex: 1;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
  padding: 6px 8px 6px 10px;
  color: var(--soft);
  text-decoration: none;
}
.ft-link:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: -2px;
  border-radius: 4px;
}
.ft-icon {
  flex: none;
  margin-top: 2px;
  color: var(--muted);
}
.ft-main .ft-icon,
.ft-item.current .ft-icon {
  color: var(--accent);
}
.ft-text {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.ft-name {
  overflow: hidden;
  color: var(--ink);
  font-size: 12.5px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ft-main .ft-name {
  font-weight: 650;
  letter-spacing: 0.02em;
}
.ft-marks {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 3px;
}
.ft-marks:empty {
  display: none;
}
.ft-event {
  margin-right: 2px;
  color: var(--muted);
  font-size: 10px;
}
.ft-tools {
  display: inline-flex;
  flex: none;
  gap: 1px;
  padding-right: 4px;
  opacity: 0;
  transition: opacity 0.14s;
}
.ft-item:hover .ft-tools,
.ft-item:focus-within .ft-tools,
.ft-item.current .ft-tools,
.ft-tools-shown {
  opacity: 1;
}
.ft-delete:hover:not(:disabled) {
  color: var(--red);
}
.ft-deleted .ft-name {
  color: var(--muted);
  font-weight: 500;
}
.ft-deleted .ft-icon {
  opacity: 0.5;
}
.ft-rename {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 8px;
  min-width: 0;
  padding: 3px 6px 3px 10px;
}
.ft-rename-input {
  flex: 1;
  min-width: 0;
  min-height: 26px;
  font-size: 12.5px;
}
.ft-empty {
  margin: 4px 8px;
  color: var(--muted);
  font-size: 11px;
  line-height: 1.5;
}
@media (pointer: coarse) {
  .ft-tools {
    opacity: 1;
  }
}
@media (max-width: 900px) {
  .ft-head {
    display: none;
    border-top: 1px solid var(--edge);
  }
  .ft.open .ft-head {
    display: flex;
  }
  .ft-toggle {
    order: -1;
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    min-height: 40px;
    padding: 0 12px;
    border: 0;
    background: var(--surface-2);
    color: var(--ink);
    text-align: left;
    cursor: pointer;
  }
  .ft-toggle > :first-child {
    color: var(--accent);
  }
  .ft-toggle-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    font-size: 13px;
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ft-toggle-chevron {
    color: var(--muted);
    transition: transform 0.16s;
  }
  .ft.open .ft-toggle-chevron {
    transform: rotate(180deg);
  }
  .ft-body {
    display: none;
    max-height: 50svh;
    border-top: 1px solid var(--edge);
  }
  .ft.open .ft-body {
    display: grid;
  }
}
@media (prefers-reduced-motion: reduce) {
  .ft-item,
  .ft-tools,
  .ft-toggle-chevron {
    transition: none;
  }
}
</style>
