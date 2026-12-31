<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Translation, useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { listActionFailures, listFailedTraces, listGroupKvBusyFailures, listQuotaFailures } from '../api/gen/sdk.gen'
import type { ActionFailureItem, GroupKvBusyFailure, QuotaFailureItem } from '../api/gen/types.gen'
import { unwrap } from '../api/result'
import { useGroup } from '../composables/useGroup'
import { dateTime, dayTime, relativePast } from '../format'
import AppIcon from '../components/AppIcon.vue'
import { MAIN_KEY, useWorkspaceStore } from '../blueprint/workspace'
import FolderTree from '../blueprint/FolderTree.vue'
import HistoryPanel from '../blueprint/commit/HistoryPanel.vue'
import WorkspaceBar from '../blueprint/commit/WorkspaceBar.vue'
import PresenceBar from '../blueprint/PresenceBar.vue'
import ExportDialog from '../blueprint/export/ExportDialog.vue'
import { usePresenceReporter } from '../blueprint/presence'
import { useAuthStore } from '../stores/auth'
import type { BlueprintIssues } from '../api/gen/types.gen'
import BlueprintEditorPage from './BlueprintEditorPage.vue'

const i18n = useI18n()
const { t, locale } = i18n
const te = (key: string) => i18n.te(key)
const route = useRoute()
const router = useRouter()
const { group } = useGroup()
const ws = useWorkspaceStore()

const now = ref(Date.now())
const groupId = computed(() => group.value.id)
const actions = computed(() => group.value.allowed_actions ?? [])
// 繁忙提示、记录页等处的链接按蓝图 ID 指过来：树的高亮和「正在编辑」要的是键，和编辑器里同一个换法
const key = computed(() => {
  const k = typeof route.params.blueprintId === 'string' ? route.params.blueprintId : MAIN_KEY
  if (k in ws.view || !/^\d+$/.test(k)) return k
  return ws.list?.blueprints?.find((b) => b.id === Number(k))?.key ?? k
})
const treeReady = computed(() => ws.status === 'ready' && ws.groupId === groupId.value)
const barShown = computed(() => ws.groupId === groupId.value && (ws.status === 'ready' || ws.status === 'base_gone'))
const canManage = computed(() => actions.value.includes('group.blueprints.manage'))
const auth = useAuthStore()
usePresenceReporter({
  groupId: () => groupId.value,
  me: () => auth.me?.telegram_id ?? 0,
  open: () => key.value,
  dirty: () => ws.changedKeys,
  enabled: () => canManage.value && treeReady.value,
})
const historyOpen = ref(false)
const exportOpen = ref(false)
const exportKeys = ref<string[]>([])

function openExport(keys: string[]) {
  exportKeys.value = keys
  exportOpen.value = true
}
// 抽屉第一次打开才挂上：它要的消息和确认框只在打开时才用得到
const historyMounted = ref(false)
watch(historyOpen, (open) => {
  if (open) historyMounted.value = true
})

// 回到旧提交通不过检查：旧状态已在工作区里，打开第一张有错的蓝图让用户改
function onRestoreInvalid(issues: Record<string, BlueprintIssues>) {
  const keys = Object.entries(issues).filter(([, v]) => (v.errors ?? []).length).map(([k]) => k)
  const first = keys.includes(MAIN_KEY) ? MAIN_KEY : keys[0]
  if (first === undefined || first === key.value) return
  void router.push(first === MAIN_KEY ? `/groups/${groupId.value}/blueprints` : `/groups/${groupId.value}/blueprints/${first}`)
}

const failures = ref<ActionFailureItem[]>([])
const quotaFailures = ref<QuotaFailureItem[]>([])
const busyFailures = ref<GroupKvBusyFailure[]>([])
const failedTraces = ref<Map<number, number>>(new Map())

async function loadFailures() {
  if (!actions.value.includes('group.actions.view')) {
    failures.value = []
    return
  }
  try {
    failures.value = unwrap(await listActionFailures({ path: { group_id: groupId.value } })).items ?? []
  } catch {
    failures.value = []
  }
}

function failureParts(f: ActionFailureItem) {
  const source = f.source === 'group_setting' ? t('actionLogs.failureSetting') : t('actionLogs.failureBlueprint', { name: f.blueprint_name || t('actionLogs.deletedBlueprint') })
  const right = te(`actionLogs.right.${f.reason}`) ? t(`actionLogs.right.${f.reason}`) : te(`failure.reason.${f.reason}`) ? t(`failure.reason.${f.reason}`) : f.reason
  return { source, right, n: String(f.count), time: dayTime(f.last_at) }
}

async function loadQuotaFailures() {
  try {
    quotaFailures.value = unwrap(await listQuotaFailures({ path: { group_id: groupId.value } })).items ?? []
  } catch {
    quotaFailures.value = []
  }
}

async function loadBusyFailures() {
  if (!actions.value.includes('group.blueprints.view')) {
    busyFailures.value = []
    return
  }
  try {
    busyFailures.value = unwrap(await listGroupKvBusyFailures({ path: { group_id: groupId.value } })).items ?? []
  } catch {
    busyFailures.value = []
  }
}

async function loadFailedTraces() {
  try {
    const items = unwrap(await listFailedTraces({ path: { group_id: groupId.value } })).items ?? []
    failedTraces.value = new Map(items.map((i) => [i.blueprint_id, i.count]))
  } catch {
    failedTraces.value = new Map()
  }
}

// 文件夹树上逐张标出之前，先只提示正在看的这一张
const shownId = computed(() => (ws.groupId === groupId.value ? (ws.list?.blueprints?.find((b) => b.key === key.value)?.id ?? 0) : 0))
const shownFailed = computed(() => (shownId.value ? (failedTraces.value.get(shownId.value) ?? 0) : 0))
const tracesLink = computed(() => ({ path: `/groups/${groupId.value}/blueprints/${key.value}`, query: { traces: '1' } }))

const ago = (iso: string) => relativePast(iso, locale.value, now.value)

let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => (timer = setInterval(() => (now.value = Date.now()), 60_000)))
onBeforeUnmount(() => {
  clearInterval(timer)
})

watch(
  groupId,
  () => {
    void loadFailures()
    void loadQuotaFailures()
    void loadBusyFailures()
    void loadFailedTraces()
  },
  { immediate: true },
)
</script>

<template>
  <div class="gb">
    <div
      v-if="failures.length || quotaFailures.length || busyFailures.length || shownFailed"
      class="gb-notices"
      data-testid="failure-notices"
    >
      <div
        v-for="(f, i) in failures"
        :key="`${f.source}-${f.blueprint_id}-${f.reason}`"
        class="rg-notice tone-warning"
        role="status"
        :data-testid="`failure-notice-${i}`"
      >
        <AppIcon
          name="warn"
          :size="16"
        />
        <Translation
          keypath="actionLogs.failureNotice"
          tag="span"
          scope="global"
        >
          <template #source>
            {{ failureParts(f).source }}
          </template>
          <template #right>
            {{ failureParts(f).right }}
          </template>
          <template #n>
            {{ failureParts(f).n }}
          </template>
          <template #time>
            <time
              class="mono"
              :datetime="f.last_at"
              :title="dateTime(f.last_at)"
            >{{ failureParts(f).time }}</time>
          </template>
        </Translation>
        <RouterLink
          :to="{ path: `/groups/${groupId}/action-logs`, query: { result: 'failed' } }"
          class="rg-link gb-link"
          data-testid="failure-link"
        >
          {{ t('actionLogs.failureLink') }}<AppIcon
            name="arrow"
            :size="13"
          />
        </RouterLink>
      </div>
      <div
        v-for="(f, i) in quotaFailures"
        :key="`quota-${f.blueprint_id}`"
        class="rg-notice tone-warning"
        role="status"
        :data-testid="`quota-failure-${i}`"
      >
        <AppIcon
          name="warn"
          :size="16"
        />
        <Translation
          keypath="blueprints.quotaFailure"
          tag="span"
          scope="global"
        >
          <template #blueprint>
            {{ f.blueprint_name }}
          </template>
          <template #node>
            {{ f.node_name || f.node_id }}
          </template>
          <template #upstream>
            {{ f.llm_upstream.name }}
          </template>
          <template #time>
            <time
              :datetime="f.at"
              :title="dateTime(f.at)"
            >{{ ago(f.at) }}</time>
          </template>
          <template #reset>
            <time
              :datetime="f.reset_at"
              :title="dateTime(f.reset_at)"
            >{{ ago(f.reset_at) }}</time>
          </template>
        </Translation>
      </div>
      <div
        v-for="(f, i) in busyFailures"
        :key="`kv-busy-${f.blueprint_id}-${f.node_id}`"
        class="rg-notice tone-warning"
        role="status"
        :data-testid="`kv-busy-failure-${i}`"
      >
        <AppIcon
          name="warn"
          :size="16"
        />
        <Translation
          keypath="blueprints.kvBusyFailure"
          tag="span"
          scope="global"
        >
          <template #blueprint>
            <RouterLink
              :to="`/groups/${groupId}/blueprints/${f.blueprint_id}`"
              class="rg-link rg-link-inline"
              data-testid="kv-busy-blueprint"
            >{{ f.blueprint_name }}</RouterLink>
          </template>
          <template #node>
            {{ f.node_name || f.node_id }}
          </template>
          <template #time>
            <time
              :datetime="f.at"
              :title="dateTime(f.at)"
            >{{ ago(f.at) }}</time>
          </template>
        </Translation>
      </div>
      <div
        v-if="shownFailed"
        class="rg-notice tone-warning"
        role="status"
        data-testid="failed-traces"
      >
        <AppIcon
          name="warn"
          :size="16"
        />
        <span>{{ t('blueprints.failedTracesHint', { n: shownFailed }) }}</span>
        <RouterLink
          :to="tracesLink"
          class="rg-link gb-link"
          data-testid="failed-traces-link"
        >
          {{ t('blueprintEditor.traces') }}<AppIcon
            name="arrow"
            :size="13"
          />
        </RouterLink>
      </div>
    </div>

    <WorkspaceBar
      v-if="barShown"
      :can-manage="canManage"
      @history="historyOpen = true"
    />
    <PresenceBar
      v-if="treeReady && canManage"
      @history="historyOpen = true"
    />
    <HistoryPanel
      v-if="barShown && historyMounted"
      v-model:show="historyOpen"
      :group-id="groupId"
      :can-manage="canManage"
      @invalid="onRestoreInvalid"
    />

    <div class="gb-layout">
      <aside class="gb-tree">
        <FolderTree
          v-if="treeReady"
          :group-id="groupId"
          :current="key"
          :readonly="!canManage"
          @export="openExport"
        />
      </aside>
      <ExportDialog
        v-if="treeReady"
        v-model:show="exportOpen"
        kind="subs"
        :blueprints="exportKeys"
      />
      <BlueprintEditorPage
        class="gb-editor"
        :blueprint-key="key"
      />
    </div>
  </div>
</template>

<style scoped>
.gb {
  min-width: 0;
}
.gb-notices {
  display: grid;
  gap: 8px;
  margin-bottom: 11px;
}
.gb-link {
  flex: none;
  margin-left: auto;
}
.gb-layout {
  display: grid;
  grid-template-columns: 208px minmax(0, 1fr);
  align-items: start;
  gap: 14px;
}
.gb-tree {
  position: sticky;
  top: 12px;
  display: grid;
  min-width: 0;
  max-height: calc(100svh - 24px);
}
.gb-editor {
  min-width: 0;
}
@media (max-width: 1150px) {
  .gb-layout {
    grid-template-columns: 184px minmax(0, 1fr);
    gap: 10px;
  }
}
@media (max-width: 900px) {
  .gb-layout {
    grid-template-columns: minmax(0, 1fr);
  }
  .gb-tree {
    position: static;
    max-height: none;
  }
  .gb-tree:empty {
    display: none;
  }
}
</style>
