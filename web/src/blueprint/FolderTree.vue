<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import AppIcon from '../components/AppIcon.vue'
import { useConfirm } from '../composables/useConfirm'
import { folderGroups, nextName, startEvent, subList } from './sub'
import { usePresenceStore, type PresenceUser } from './presence'
import { useIssueText } from './text'
import { MAIN_KEY, useWorkspaceStore, type WorkspaceBlueprint } from './workspace'

const props = defineProps<{ groupId: number; current: string; readonly?: boolean }>()
const emit = defineEmits<{ export: [keys: string[]] }>()
const { t } = useI18n()
const router = useRouter()
const ws = useWorkspaceStore()
const { confirm } = useConfirm()
const uid = useId()

const subs = computed(() => subList(ws.view, MAIN_KEY))
const limit = computed(() => ws.list?.blueprint_limit ?? 0)
const full = computed(() => subs.value.length >= limit.value)
const nameMax = computed(() => ws.options?.limits.name)
const folderNameMax = computed(() => ws.options?.limits.folder_name)
const folderLimit = computed(() => ws.list?.folder_limit ?? 0)
const folderFull = computed(() => Object.keys(ws.folders).length >= folderLimit.value)
const hasFolders = computed(() => Object.keys(ws.folders).length > 0)
const groups = computed(() => folderGroups(ws.view, ws.folders, MAIN_KEY))
const issueText = useIssueText()

// 文件夹的问题报在主蓝图的检查结果里，位置 folders 或 folders/<键>/…
const folderProblems = computed(() => (ws.checks[MAIN_KEY]?.errors ?? []).filter((e) => e.location === 'folders' || e.location.startsWith('folders/')))
const foldersIssue = computed(() => folderProblems.value.filter((e) => e.location === 'folders').map((e) => issueText.error(e)))
const folderIssues = (key: string) =>
  folderProblems.value.filter((e) => e.location === `folders/${key}` || e.location.startsWith(`folders/${key}/`)).map((e) => issueText.error(e))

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
const presence = usePresenceStore()
const presenceName = (u: PresenceUser) => (u.self ? t('presence.selfName') : u.name)
// 有人改着没提交比只是开着更要紧：只要有一个人有未提交的改动，这张就标成「改着」
function editing(key: string) {
  const at = presence.byKey.get(key)
  if (!at) return null
  const users = [...at.dirty, ...at.open.filter((u) => !at.dirty.some((d) => d.id === u.id))]
  if (!users.length) return null
  const names = (list: PresenceUser[]) => list.map(presenceName).join(t('blueprintTerms.listSep'))
  const title = [
    at.dirty.length ? t('presence.treeDirty', { names: names(at.dirty) }) : '',
    at.open.length ? t('presence.treeOpen', { names: names(at.open) }) : '',
  ].filter(Boolean).join(' ')
  const first = presenceName(users[0])
  return {
    state: at.dirty.length ? 'dirty' : 'open',
    text: users.length > 1 ? t('presence.treeMore', { name: first, n: users.length - 1 }) : first,
    title,
  }
}

// 合到一半时还没处理的冲突，按蓝图、文件夹数
const conflictCounts = computed(() => {
  const blueprints = new Map<string, number>()
  const folders = new Map<string, number>()
  for (const c of ws.pendingConflicts) {
    if (c.folder) folders.set(c.folder, (folders.get(c.folder) ?? 0) + 1)
    else if (c.blueprint) blueprints.set(c.blueprint, (blueprints.get(c.blueprint) ?? 0) + 1)
  }
  return { blueprints, folders }
})
const conflictsOf = (key: string) => conflictCounts.value.blueprints.get(key) ?? 0
const folderConflictsOf = (key: string) => conflictCounts.value.folders.get(key) ?? 0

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

const renamingFolder = ref<string | null>(null)
const folderDraft = ref('')

async function startRenameFolder(key: string) {
  if (props.readonly) return
  renamingFolder.value = key
  folderDraft.value = ws.folders[key] ?? ''
  await nextTick()
  const input = listEl.value?.querySelector<HTMLInputElement>(`[data-testid="tree-folder-${key}-rename-input"]`)
  input?.focus()
  input?.select()
}

// 空名、和别的文件夹同名都不保存：后端会报 required / dup_name，不如留着原名
function commitFolderRename() {
  const key = renamingFolder.value
  if (key === null) return
  renamingFolder.value = null
  const name = folderDraft.value.trim()
  if (!name || name === ws.folders[key] || Object.entries(ws.folders).some(([k, n]) => k !== key && n === name)) return
  ws.setFolders({ ...ws.folders, [key]: name })
}

function cancelFolderRename() {
  renamingFolder.value = null
}

async function createFolder() {
  if (props.readonly || folderFull.value) return
  const key = ws.createFolder(nextName(Object.values(ws.folders), (n) => t('blueprintTree.newFolderName', { n })))
  await startRenameFolder(key)
}

function removeFolder(key: string) {
  if (!props.readonly) ws.removeFolder(key)
}

// 拖放：被拖的子蓝图记在组件里（dataTransfer 也写一份给浏览器），文件夹和「不放文件夹」组是放下的目标；
// 节点面板拖来的东西 dragging 为空，不接
const DRAG_TYPE = 'application/x-madoumaki-blueprint'
const dragging = ref<string | null>(null)
const over = ref<string | null>(null)
const dropId = (folder: string | null) => folder ?? ''

function onDragStart(e: DragEvent, key: string) {
  if (props.readonly) {
    e.preventDefault()
    return
  }
  dragging.value = key
  e.dataTransfer?.setData(DRAG_TYPE, key)
  if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move'
}

function onDragOver(e: DragEvent, folder: string | null) {
  if (props.readonly || dragging.value === null) return
  e.preventDefault()
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
  over.value = dropId(folder)
}

function onDragLeave(e: DragEvent, folder: string | null) {
  const to = e.relatedTarget as Node | null
  if (to && (e.currentTarget as HTMLElement).contains(to)) return
  if (over.value === dropId(folder)) over.value = null
}

function onDrop(e: DragEvent, folder: string | null) {
  const key = dragging.value
  over.value = null
  dragging.value = null
  if (props.readonly || key === null) return
  e.preventDefault()
  moveTo(key, folder)
}

function onDragEnd() {
  dragging.value = null
  over.value = null
}

// 勾选要导出的子蓝图：导出的是已提交的状态，没提交过的勾不了。只读的人也能导出（导出要「看」）
const picking = ref(false)
const chosen = ref<string[]>([])
const exportable = (key: string) => key in ws.committed

function togglePicking() {
  picking.value = !picking.value
  chosen.value = []
}

function toggleChosen(key: string) {
  if (!exportable(key)) return
  chosen.value = chosen.value.includes(key) ? chosen.value.filter((k) => k !== key) : [...chosen.value, key]
}

function exportChosen() {
  if (!chosen.value.length) return
  emit('export', [...chosen.value])
  picking.value = false
  chosen.value = []
}

function moveTo(key: string, folder: string | null) {
  const b = ws.view[key] as WorkspaceBlueprint | undefined
  if (!b || key === MAIN_KEY) return
  const now = b.folder !== null && b.folder in ws.folders ? b.folder : null
  if (now !== folder) ws.setBlueprint(key, { folder })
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
        type="button"
        class="bp-icon-button ft-new"
        :class="{ active: picking }"
        :aria-pressed="picking"
        :disabled="!subs.length || ws.base === null"
        :aria-label="t('blueprintTree.pickExport')"
        :title="t('blueprintTree.pickExport')"
        data-testid="tree-pick-export"
        @click="togglePicking"
      >
        <AppIcon
          name="download"
          :size="14"
        />
      </button>
      <button
        v-if="!readonly"
        type="button"
        class="bp-icon-button ft-new"
        :disabled="folderFull"
        :aria-label="t('blueprintTree.newFolder')"
        :title="folderFull ? t('blueprintTree.foldersFull', { n: folderLimit }) : t('blueprintTree.newFolder')"
        data-testid="tree-new-folder"
        @click="createFolder"
      >
        <AppIcon
          name="folder"
          :size="14"
        />
      </button>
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
                v-if="changed.has(MAIN_KEY) || errorsOf(MAIN_KEY) || ws.list?.main_disabled || debugging.has(MAIN_KEY) || editing(MAIN_KEY) || conflictsOf(MAIN_KEY)"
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
                  v-if="editing(MAIN_KEY)"
                  class="ft-editing"
                  :class="editing(MAIN_KEY)?.state"
                  :data-state="editing(MAIN_KEY)?.state"
                  :title="editing(MAIN_KEY)?.title"
                  :aria-label="editing(MAIN_KEY)?.title"
                  data-testid="tree-mark-editing-main"
                >{{ editing(MAIN_KEY)?.text }}</span>
                <span
                  v-if="conflictsOf(MAIN_KEY)"
                  class="badge compact tone-warning ft-conflict"
                  :title="t('blueprintConflict.treeMark', { n: conflictsOf(MAIN_KEY) })"
                  data-testid="tree-mark-conflict-main"
                >{{ t('blueprintConflict.treeBadge', { n: conflictsOf(MAIN_KEY) }) }}</span>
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
      <p
        v-if="foldersIssue.length"
        class="ft-issue"
        role="alert"
        data-testid="tree-folders-issue"
      >
        <AppIcon
          name="warn"
          :size="12"
        /><span>{{ foldersIssue.join(' ') }}</span>
      </p>
      <div
        v-for="g in groups"
        :key="dropId(g.key)"
        class="ft-group"
        :class="{ 'ft-folder': g.key !== null, 'ft-unfiled': g.key === null && hasFolders, over: over === dropId(g.key) && dragging !== null }"
        :data-testid="g.key !== null ? `tree-folder-${g.key}` : hasFolders ? 'tree-unfiled' : undefined"
        @dragenter="onDragOver($event, g.key)"
        @dragover="onDragOver($event, g.key)"
        @dragleave="onDragLeave($event, g.key)"
        @drop="onDrop($event, g.key)"
      >
        <div
          v-if="g.key !== null"
          class="ft-folder-head"
          :class="{ renaming: renamingFolder === g.key, invalid: folderIssues(g.key).length }"
        >
          <AppIcon
            name="folder"
            :size="13"
            class="ft-folder-icon"
          />
          <input
            v-if="renamingFolder === g.key"
            v-model="folderDraft"
            class="rg-input ft-rename-input"
            :maxlength="folderNameMax"
            :aria-label="t('blueprintTree.renameFolderLabel')"
            spellcheck="false"
            autocomplete="off"
            :data-testid="`tree-folder-${g.key}-rename-input`"
            @keydown.enter.prevent="commitFolderRename"
            @keydown.esc.prevent="cancelFolderRename"
            @blur="commitFolderRename"
          >
          <template v-else>
            <span
              :id="`${uid}-folder-${g.key}`"
              class="ft-folder-name"
              :title="g.name"
              :data-testid="`tree-folder-${g.key}-name`"
              @dblclick="startRenameFolder(g.key)"
            >{{ g.name }}</span>
            <span class="ft-folder-count mono">{{ g.subs.length }}</span>
            <span
              v-if="folderIssues(g.key).length"
              class="badge compact tone-red"
              :title="folderIssues(g.key).join(' ')"
              :data-testid="`tree-mark-folder-errors-${g.key}`"
            >{{ t('blueprintTree.errors') }}</span>
            <span
              v-if="folderConflictsOf(g.key)"
              class="badge compact tone-warning ft-conflict"
              :title="t('blueprintConflict.treeMark', { n: folderConflictsOf(g.key) })"
              :data-testid="`tree-mark-folder-conflict-${g.key}`"
            >{{ t('blueprintConflict.treeBadge', { n: folderConflictsOf(g.key) }) }}</span>
            <span
              v-if="!readonly"
              class="ft-tools"
            >
              <button
                type="button"
                class="bp-icon-button"
                :aria-label="t('blueprintTree.renameFolder', { name: g.name })"
                :title="t('blueprintTree.renameFolder', { name: g.name })"
                :data-testid="`tree-folder-${g.key}-rename`"
                @click="startRenameFolder(g.key)"
              >
                <AppIcon
                  name="pencil"
                  :size="12"
                />
              </button>
              <button
                type="button"
                class="bp-icon-button ft-delete"
                :aria-label="t('blueprintTree.deleteFolder', { name: g.name })"
                :title="t('blueprintTree.deleteFolderHint', { name: g.name })"
                :data-testid="`tree-folder-${g.key}-delete`"
                @click="removeFolder(g.key)"
              >
                <AppIcon
                  name="trash"
                  :size="12"
                />
              </button>
            </span>
          </template>
        </div>
        <p
          v-else-if="hasFolders"
          :id="`${uid}-unfiled`"
          class="ft-folder-head ft-unfiled-head"
        >
          {{ t('blueprintTree.unfiled') }}
          <span class="ft-folder-count mono">{{ g.subs.length }}</span>
        </p>
        <ul
          class="ft-list"
          :aria-labelledby="g.key !== null ? `${uid}-folder-${g.key}` : hasFolders ? `${uid}-unfiled` : `${uid}-subs`"
        >
          <li
            v-for="b in g.subs"
            :key="b.key"
            class="ft-item"
            :class="{ current: current === b.key, renaming: renaming === b.key, dragging: dragging === b.key }"
            :draggable="readonly || renaming === b.key ? undefined : 'true'"
            :data-testid="`tree-item-${b.key}`"
            @dragstart="onDragStart($event, b.key)"
            @dragend="onDragEnd"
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
              <input
                v-if="picking"
                type="checkbox"
                class="ft-pick"
                :checked="chosen.includes(b.key)"
                :disabled="!exportable(b.key)"
                :title="exportable(b.key) ? undefined : t('blueprintTree.pickUncommitted')"
                :aria-label="t('blueprintTree.pickOne', { name: b.name })"
                :data-testid="`tree-pick-${b.key}`"
                @change="toggleChosen(b.key)"
              >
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
                      v-if="editing(b.key)"
                      class="ft-editing"
                      :class="editing(b.key)?.state"
                      :data-state="editing(b.key)?.state"
                      :title="editing(b.key)?.title"
                      :aria-label="editing(b.key)?.title"
                      :data-testid="`tree-mark-editing-${b.key}`"
                    >{{ editing(b.key)?.text }}</span>
                    <span
                      v-if="conflictsOf(b.key)"
                      class="badge compact tone-warning ft-conflict"
                      :title="t('blueprintConflict.treeMark', { n: conflictsOf(b.key) })"
                      :data-testid="`tree-mark-conflict-${b.key}`"
                    >{{ t('blueprintConflict.treeBadge', { n: conflictsOf(b.key) }) }}</span>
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
        </ul>
        <p
          v-if="g.key !== null && !g.subs.length && !readonly"
          class="ft-folder-empty"
        >
          {{ t('blueprintTree.folderEmpty') }}
        </p>
      </div>
      <ul
        v-if="deletedList.length"
        class="ft-list"
      >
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
      <div
        v-if="picking"
        class="ft-pick-bar"
        role="toolbar"
        :aria-label="t('blueprintTree.pickExport')"
        data-testid="tree-pick-bar"
      >
        <span>{{ t('blueprintTree.picked', { n: chosen.length }) }}</span>
        <button
          type="button"
          class="rg-link"
          :disabled="!chosen.length"
          data-testid="tree-pick-go"
          @click="exportChosen"
        >
          {{ t('blueprintTree.pickGo') }}
        </button>
        <button
          type="button"
          class="rg-link"
          data-testid="tree-pick-cancel"
          @click="togglePicking"
        >
          {{ t('common.cancel') }}
        </button>
      </div>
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
.ft-pick {
  flex: none;
  align-self: center;
  margin: 0 0 0 8px;
  accent-color: var(--accent);
}
.ft-head .ft-new.active {
  color: var(--accent);
  background: color-mix(in srgb, var(--accent) 14%, transparent);
}
.ft-pick-bar {
  position: sticky;
  bottom: 0;
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 6px;
  padding: 6px 10px;
  border: 1px dashed color-mix(in srgb, var(--accent) 50%, var(--edge));
  border-radius: 5px;
  background: color-mix(in srgb, var(--accent) 8%, var(--surface));
  font-size: 12px;
}
.ft-pick-bar > span {
  flex: 1;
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
/* 正在编辑提示：人名胶囊，左边一个点；有人改着没提交时点和边框换成警示色 */
.ft-editing {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 7.5em;
  height: 16px;
  padding: 0 6px 0 5px;
  overflow: hidden;
  border: 1px solid color-mix(in srgb, var(--accent) 40%, var(--edge));
  border-radius: 8px;
  background: color-mix(in srgb, var(--accent) 7%, var(--surface));
  color: var(--soft);
  font-size: 10px;
  line-height: 1;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ft-editing::before {
  flex: none;
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--accent);
  content: '';
}
.ft-editing.dirty {
  border-color: color-mix(in srgb, var(--warning) 50%, var(--edge));
  background: color-mix(in srgb, var(--warning) 8%, var(--surface));
  color: var(--ink);
}
.ft-editing.dirty::before {
  background: var(--warning);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--warning) 25%, transparent);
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
/* 文件夹是一层抽屉：浅色底的一块，拖着子蓝图经过时金线描边，告诉人放下去会进哪里 */
.ft-group {
  display: grid;
  gap: 2px;
  border: 1px solid transparent;
  border-radius: 5px;
  transition: border-color 0.14s, background-color 0.14s;
}
.ft-group.ft-folder {
  padding: 2px 2px 4px;
  border-color: color-mix(in srgb, var(--edge) 70%, transparent);
  background: color-mix(in srgb, var(--surface-2) 55%, var(--surface));
}
.ft-group.ft-folder + .ft-group {
  margin-top: 4px;
}
.ft-group.ft-unfiled {
  padding: 2px 2px 4px;
}
.ft-group.over {
  border-color: var(--accent);
  border-style: dashed;
  background: color-mix(in srgb, var(--accent) 8%, var(--surface));
}
.ft-folder .ft-list {
  padding-left: 10px;
}
.ft-folder-head {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  min-height: 28px;
  margin: 0;
  padding: 2px 4px 2px 8px;
  color: var(--soft);
  font-size: 11.5px;
  font-weight: 650;
}
.ft-folder-head.invalid .ft-folder-icon {
  color: var(--red);
}
.ft-folder-icon {
  flex: none;
  color: var(--muted);
}
.ft-folder-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  color: var(--ink);
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: default;
}
.ft-folder-count {
  flex: none;
  color: var(--muted);
  font-size: 10px;
  font-weight: 400;
}
.ft-folder-head .ft-tools {
  padding-right: 0;
}
.ft-folder-head:hover .ft-tools,
.ft-folder-head:focus-within .ft-tools {
  opacity: 1;
}
.ft-unfiled-head {
  color: var(--muted);
  font-size: 10px;
  font-weight: 550;
  letter-spacing: 0.08em;
}
.ft-unfiled-head .ft-folder-count {
  margin-left: auto;
  padding-right: 4px;
}
.ft-folder-empty {
  margin: 0 8px 2px 28px;
  color: var(--muted);
  font-size: 10.5px;
  font-style: italic;
}
.ft-item[draggable='true'] .ft-link {
  cursor: grab;
}
.ft-item.dragging {
  opacity: 0.45;
}
.ft-issue {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin: 0 4px 4px;
  padding: 6px 8px;
  border: 1px solid color-mix(in srgb, var(--red) 35%, var(--edge));
  border-radius: 4px;
  background: color-mix(in srgb, var(--red) 6%, var(--surface));
  color: var(--red);
  font-size: 11px;
  line-height: 1.45;
}
.ft-issue > .icon {
  flex: none;
  margin-top: 2px;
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
  .ft-group,
  .ft-tools,
  .ft-toggle-chevron {
    transition: none;
  }
}
</style>
