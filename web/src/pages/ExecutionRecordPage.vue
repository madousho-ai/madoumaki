<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import { NButton, NSpin } from 'naive-ui'
import { getBlueprintCommit, getBlueprintOptions, getExecutionRecord } from '../api/gen/sdk.gen'
import type { BlueprintEvent, BlueprintNodeKind, ExecutionRecordDetail, Graph } from '../api/gen/types.gen'
import { statusOf, unwrap } from '../api/result'
import { useGroup } from '../composables/useGroup'
import { dateTime } from '../format'
import AppIcon from '../components/AppIcon.vue'
import ExecBotLabel from '../components/ExecBotLabel.vue'
import PageHead from '../components/PageHead.vue'
import TraceView from '../blueprint/TraceView.vue'

const { t } = useI18n()
const route = useRoute()
const { group } = useGroup()

const record = ref<ExecutionRecordDetail | null>(null)
const graphs = ref<Record<string, Graph>>({})
const names = ref<Record<string, string>>({})
const graphState = ref<'loading' | 'gone' | 'failed' | 'denied' | null>(null)
const graph = computed(() => (record.value ? (graphs.value[record.value.trace.main.blueprint.key] ?? null) : null))
const nodeKinds = ref<BlueprintNodeKind[] | null>(null)
const events = ref<BlueprintEvent[] | null>(null)
const loadError = ref<number | null>(null)
const loading = ref(false)

const groupId = computed(() => group.value.id)
const recordId = computed(() => Number(route.params.recordId))
const canViewBlueprints = computed(() => (group.value.allowed_actions ?? []).includes('group.blueprints.view'))
const fromActions = computed(() => route.query.from === 'actions')
const backLink = computed(() => {
  const { from: _from, ...query } = route.query
  return { path: `/groups/${groupId.value}/${fromActions.value ? 'action-logs' : 'records'}`, query }
})
const backText = computed(() => (fromActions.value ? t('records.backToActionLogs') : t('records.back')))

let generation = 0

async function load() {
  const gen = ++generation
  if (!Number.isSafeInteger(recordId.value) || recordId.value <= 0) {
    loadError.value = 404
    return
  }
  loading.value = true
  try {
    const r = unwrap(await getExecutionRecord({ path: { group_id: groupId.value, record_id: recordId.value } }))
    if (gen !== generation) return
    record.value = r
    graphs.value = {}
    names.value = {}
    loadError.value = null
    void loadGraph(gen, r)
  } catch (err) {
    if (gen !== generation) return
    record.value = null
    loadError.value = statusOf(err)
  } finally {
    if (gen === generation) loading.value = false
  }
}

// 执行记录不带图，按它跑的那次提交去取整套图（子蓝图帧也要）。
// 提交已被清理（404）才说「已被清理」；网络、5xx 是取图失败，可以重试；没有查看蓝图的权限不去取
async function loadGraph(gen: number, r: ExecutionRecordDetail) {
  if (!canViewBlueprints.value) {
    graphState.value = 'denied'
    return
  }
  graphState.value = 'loading'
  try {
    const c = unwrap(await getBlueprintCommit({ path: { group_id: groupId.value, commit_id: r.commit_id } }))
    if (gen !== generation) return
    graphs.value = Object.fromEntries((c.blueprints ?? []).map((b) => [b.key, b.graph]))
    names.value = Object.fromEntries((c.blueprints ?? []).map((b) => [b.key, b.name]))
    graphState.value = graphs.value[r.trace.main.blueprint.key] ? null : 'gone'
  } catch (err) {
    if (gen !== generation) return
    graphs.value = {}
    names.value = {}
    const status = statusOf(err)
    graphState.value = status === 404 ? 'gone' : status === 403 ? 'denied' : 'failed'
  }
}

function retryGraph() {
  if (record.value) void loadGraph(generation, record.value)
}

async function loadKinds() {
  if (!canViewBlueprints.value || nodeKinds.value) return
  try {
    const o = unwrap(await getBlueprintOptions({ path: { group_id: groupId.value } }))
    nodeKinds.value = o.node_kinds ?? null
    events.value = o.events ?? null
  } catch {
    nodeKinds.value = null
    events.value = null
  }
}

watch(
  [groupId, recordId],
  () => {
    void load()
    void loadKinds()
  },
  { immediate: true },
)
</script>

<template>
  <PageHead
    index="04"
    :section="group.title || t('groupTerms.untitled')"
    :title="t('records.detailTitle', { id: route.params.recordId })"
  >
    <template v-if="record">
      {{ dateTime(record.created_at) }}
      <span class="rec-head-bot"><span class="rec-head-bot-label">{{ t('execBot.title') }}</span><ExecBotLabel
        :bot="record.bot"
        inline
        testid="record-bot"
      /></span>
      <span
        v-if="record.labels?.length"
        class="rec-head-labels"
        data-testid="record-labels"
      ><span
        v-for="(l, i) in record.labels"
        :key="i"
        class="badge compact tone-accent"
        :data-testid="`record-label-${i}`"
      >{{ l }}</span></span>
    </template>
    <template #actions>
      <span class="rec-actions">
        <RouterLink
          :to="backLink"
          class="rg-link"
          data-testid="back"
        ><AppIcon
          name="arrow"
          :size="13"
          class="flip"
        />{{ backText }}</RouterLink>
        <RouterLink
          v-if="record && canViewBlueprints"
          :to="`/groups/${groupId}/blueprints`"
          class="rg-link"
          data-testid="open-blueprint"
        >
          <AppIcon
            name="blueprint"
            :size="13"
          />{{ record.trace.main.blueprint.name }}
        </RouterLink>
        <NButton
          v-if="record?.summary.link"
          tag="a"
          type="primary"
          :href="record.summary.link"
          target="_blank"
          rel="noopener noreferrer"
          data-testid="open-in-telegram"
        >
          <template #icon><AppIcon
            name="telegram"
            :size="14"
          /></template>{{ t('records.openInTelegram') }}
        </NButton>
      </span>
    </template>
  </PageHead>

  <section
    v-if="loadError === 404 || loadError === 403"
    class="rg-state"
    data-testid="record-not-found"
  >
    <AppIcon
      name="search"
      :size="22"
    />
    <h2>{{ t('common.notFound') }}</h2>
    <p>{{ t('records.notFoundDesc') }}</p>
    <RouterLink
      :to="backLink"
      class="rg-link"
    ><AppIcon
      name="arrow"
      :size="13"
      class="flip"
    />{{ backText }}</RouterLink>
  </section>

  <section
    v-else-if="loadError !== null"
    class="rg-state tone-red"
    role="alert"
    data-testid="record-load-error"
  >
    <AppIcon
      name="warn"
      :size="22"
    />
    <h2>{{ loadError === 503 ? t('common.unavailable') : t('records.loadFailed') }}</h2>
    <NButton
      size="small"
      :loading="loading"
      @click="load"
    >
      {{ t('common.retry') }}
    </NButton>
  </section>

  <section
    v-else-if="!record"
    class="rg-state"
    :aria-busy="true"
  >
    <NSpin size="small" />
  </section>

  <TraceView
    v-else
    :trace="record.trace"
    :graph="graph"
    :graphs="graphs"
    :names="names"
    :graph-state="graphState"
    :node-kinds="nodeKinds"
    :events="events"
    @retry-graph="retryGraph"
  />
</template>

<style scoped>
.rec-head-bot {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  margin-left: 10px;
  padding-left: 10px;
  border-left: 1px solid var(--edge);
}
.rec-head-bot-label {
  color: var(--muted);
  font-size: 11px;
}
.rec-head-labels {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 3px;
  margin-left: 8px;
  vertical-align: 1px;
}
.rec-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 8px 16px;
}
.flip {
  transform: scaleX(-1);
}
@media (max-width: 650px) {
  .rec-actions {
    justify-content: flex-start;
  }
}
</style>
