<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Enrichment, Graph, Trace } from '../api/gen/types.gen'
import { dateTimeSeconds } from '../format'
import AppIcon from '../components/AppIcon.vue'
import TraceProfiles from './TraceProfiles.vue'
import { startInputs } from './workspace'
import { failedAt, formatMs, KEPT_TONE, MAIN_FRAME, OUTCOME_TONE, RECORDED_TONE, useTraceText, walkTrace } from './trace'

const props = defineProps<{ trace: Trace; graph: Graph | null | undefined; graphs?: Record<string, Graph | null | undefined>; profiles?: boolean; jumpFailed?: boolean }>()
const emit = defineEmits<{ showFailed: [nodeId: string, frame: string] }>()

const { t } = useI18n()
const text = useTraceText()

const failedHere = computed(() => failedAt(props.trace))
const failed = computed(() => failedHere.value?.step)
// 失败在子蓝图里时前面带上那张子蓝图的名字
const failedWhere = computed(() => {
  const f = failedHere.value
  if (!f) return ''
  const name = f.step.name || f.step.node_id
  return f.frame === MAIN_FRAME ? name : t('trace.inBlueprint', { blueprint: f.blueprint.name || f.blueprint.key, node: name })
})
const recorded = computed(() => !!props.trace.recorded?.length)
const labels = computed(() => props.trace.labels ?? [])
const verdictIcon = computed(() => {
  if (props.trace.outcome === 'failed' || props.trace.outcome === 'aborted') return 'warn'
  if (props.trace.outcome === 'expired') return 'clock'
  return recorded.value ? 'record' : 'check'
})
const recordWriteFailed = computed(() => props.trace.error?.reason === 'record_write')
// 没走到任何节点就失败（试跑子蓝图时必填输入读到空）：原因只在整次执行的 error 上，没有失败的步骤可指。
// nil_input 的 reason 是子蓝图的输入 ID，换成开始节点里的输入名
const traceFailure = computed(() => {
  const e = props.trace.error
  if (!e || failed.value?.error || recordWriteFailed.value) return ''
  if (e.category !== 'nil_input') return text.failure(e)
  const graph = props.graphs?.[props.trace.main.blueprint.key] ?? props.graph ?? undefined
  const name = startInputs(graph)?.find((x) => x.id === e.reason)?.name || e.reason
  return `${text.category(e.category)} · ${name}`
})
const ENRICH_ITEMS: (keyof Enrichment)[] = ['references', 'public_pages', 'images', 'personal_channel']
const ENRICH_TONE: Record<string, string> = { on: 'tone-good', off: '', not_granted: 'tone-warning' }
const enrichment = computed(() => {
  const e = props.trace.main.enrich
  return e ? ENRICH_ITEMS.map((item) => ({ item, status: e[item] })) : []
})
const storage = computed(() => props.trace.image_store ?? null)
// 记录节点可能在任意一帧；按蓝图键和节点 ID 在走过的步骤里找名字，找不到再看图
const recordNode = computed(() => {
  const mainKey = props.trace.main.blueprint.key
  const names = (props.trace.recorded ?? []).map((r) => {
    let step: string | undefined
    let blueprint = r.blueprint
    walkTrace(props.trace, (f, s) => {
      if (step === undefined && f.frame.blueprint.key === r.blueprint && s.node_id === r.node) {
        step = s.name
        blueprint = f.frame.blueprint.name || r.blueprint
      }
    })
    const graph = r.blueprint === mainKey ? props.graph : props.graphs?.[r.blueprint]
    const name = step || graph?.nodes?.find((n) => n.id === r.node)?.name || r.node
    return r.blueprint === mainKey ? name : t('trace.inBlueprint', { blueprint, node: name })
  })
  return [...new Set(names)].join(t('blueprintTerms.listSep'))
})
const commitText = computed(() => {
  const c = props.trace.commit
  if (props.trace.workspace) return c === null ? t('trace.workspaceNoBase') : t('trace.workspaceOn', { id: c })
  return c === null ? t('trace.noCommit') : `#${c}`
})
</script>

<template>
  <p
    v-if="recordWriteFailed"
    class="tv-record-write"
    role="alert"
    data-testid="trace-record-write"
  >
    <AppIcon
      name="warn"
      :size="14"
    /><span>{{ t('trace.recordWrite') }}</span>
  </p>
  <header class="tv-head">
    <div
      class="tv-verdict"
      :class="trace.outcome === 'ok' && recorded ? RECORDED_TONE : OUTCOME_TONE[trace.outcome]"
      data-testid="trace-outcome"
    >
      <AppIcon
        :name="verdictIcon"
        :size="18"
      />
      <div>
        <strong>{{ text.outcome(trace.outcome) }}</strong>
        <span
          v-if="trace.outcome === 'expired'"
          class="tv-verdict-sub"
          data-testid="trace-expired"
        >{{ t('trace.expiredBody', { time: formatMs(trace.queued_ms ?? 0) }) }}</span>
        <span
          v-if="failed?.error"
          class="tv-verdict-sub"
          data-testid="trace-failed-at"
        >{{ failedWhere }} · {{ text.stepFailure(failed) }}</span>
        <span
          v-else-if="traceFailure"
          class="tv-verdict-sub"
          data-testid="trace-failure"
        >{{ traceFailure }}</span>
        <span
          v-if="recorded"
          class="tv-verdict-sub"
          data-testid="trace-recorded"
        >{{ t('trace.recordedAt', { node: recordNode }) }}</span>
        <button
          v-if="jumpFailed && failed"
          type="button"
          class="tv-verdict-jump"
          data-testid="trace-show-failed"
          @click="emit('showFailed', failed.node_id, failedHere?.frame ?? MAIN_FRAME)"
        >
          {{ t('trace.showFailed') }}<AppIcon
            name="chevron"
            :size="11"
          />
        </button>
      </div>
    </div>
    <div
      v-if="labels.length || recorded"
      class="tv-labels"
      data-testid="trace-labels"
    >
      <span class="tv-records-h">{{ t('trace.labels') }}</span>
      <ul v-if="labels.length">
        <li
          v-for="(l, i) in labels"
          :key="i"
          class="tv-label"
          :data-testid="`trace-label-${i}`"
        >
          <AppIcon
            name="tag"
            :size="10"
          /><span>{{ l }}</span>
        </li>
      </ul>
      <span
        v-else
        class="muted"
        data-testid="trace-no-labels"
      >{{ t('trace.noLabels') }}</span>
      <span
        v-if="labels.length && !recorded && trace.trigger !== 'dry_run'"
        class="tv-labels-note muted"
        data-testid="trace-labels-unkept"
      >{{ t('trace.labelsUnkept') }}</span>
    </div>
    <dl class="tv-meta">
      <div>
        <dt>{{ t('trace.blueprint') }}</dt>
        <dd data-testid="trace-blueprint">
          {{ trace.main.blueprint.name }} <span
            v-if="trace.main.blueprint.version"
            class="mono muted"
          >v{{ trace.main.blueprint.version }}</span>
        </dd>
      </div>
      <div>
        <dt>{{ t('trace.commit') }}</dt>
        <dd data-testid="trace-commit">
          <span :class="{ mono: !trace.workspace }">{{ commitText }}</span>
          <span
            v-if="trace.workspace"
            class="badge compact tone-warning"
            :title="t('trace.workspaceHint')"
            data-testid="trace-workspace"
          >{{ t('trace.workspace') }}</span>
        </dd>
      </div>
      <div>
        <dt>{{ t('trace.event') }}</dt>
        <dd>
          <span class="badge compact">{{ text.event(trace.event) }}</span>
          <span
            v-if="trace.edited"
            class="badge compact tone-warning"
            data-testid="trace-edited"
          >
            {{ trace.edit_date ? t('trace.editedAt', { time: dateTimeSeconds(trace.edit_date) }) : t('trace.edited') }}
          </span>
        </dd>
      </div>
      <div>
        <dt>{{ t('trace.startedAt') }}</dt>
        <dd class="mono">
          {{ dateTimeSeconds(trace.started_at) }}
        </dd>
      </div>
      <div v-if="trace.queued_ms != null">
        <dt>{{ t('trace.queued') }}</dt>
        <dd
          class="mono"
          data-testid="trace-queued"
        >
          {{ formatMs(trace.queued_ms) }}
        </dd>
      </div>
      <div>
        <dt>{{ t('trace.duration') }}</dt>
        <dd
          class="mono"
          data-testid="trace-duration"
        >
          {{ formatMs(trace.duration_ms) }}
        </dd>
      </div>
      <div>
        <dt>{{ t('trace.triggerLabel') }}</dt>
        <dd>{{ text.trigger(trace.trigger) }}</dd>
      </div>
      <div v-if="trace.kept_for">
        <dt>{{ t('trace.keptForLabel') }}</dt>
        <dd>
          <span
            class="badge compact"
            :class="KEPT_TONE[trace.kept_for] ?? 'tone-warning'"
          >{{ text.keptFor(trace.kept_for) }}</span>
        </dd>
      </div>
    </dl>
    <div
      v-if="enrichment.length"
      class="tv-enrich"
      data-testid="trace-enrichment"
    >
      <span class="tv-records-h">{{ t('trace.enrichment') }}</span>
      <ul>
        <li
          v-for="e in enrichment"
          :key="e.item"
          class="tv-enrich-item"
          :class="[ENRICH_TONE[e.status], { 'is-off': e.status === 'off' }]"
          :data-status="e.status"
          :data-testid="`trace-enrichment-${e.item}`"
        >
          <span class="tv-enrich-name">{{ t(`blueprintTerms.grant.${e.item}`) }}</span>
          <span class="tv-enrich-status"><AppIcon
            v-if="e.status === 'not_granted'"
            name="warn"
            :size="11"
          />{{ t(`trace.enrichmentStatus.${e.status}`) }}</span>
        </li>
      </ul>
    </div>
    <div
      v-if="storage"
      class="tv-enrich tv-storage"
      :class="{ 'tone-warning': storage.downgraded }"
      :data-actual="storage.actual"
      data-testid="trace-image-storage"
    >
      <span class="tv-records-h">{{ t('trace.imageStorage') }}</span>
      <span class="tv-enrich-item">
        <span class="tv-enrich-name">
          <template v-if="storage.downgraded && storage.wanted !== storage.actual">
            <del
              class="tv-storage-wanted"
              :title="t('trace.imageStorageWanted', { tier: t(`trace.imageStorageTier.${storage.wanted}`) })"
              data-testid="trace-image-storage-wanted"
            >{{ t(`trace.imageStorageTier.${storage.wanted}`) }}</del>
            <span
              class="tv-storage-arrow"
              aria-hidden="true"
            >→</span>
          </template>
          <span class="tv-storage-actual">{{ t(`trace.imageStorageTier.${storage.actual}`) }}</span>
        </span>
        <span
          v-if="storage.downgraded"
          class="tv-enrich-status"
          data-testid="trace-image-storage-downgraded"
        ><AppIcon
          name="warn"
          :size="11"
        />{{ t('trace.imageStorageDowngraded') }}</span>
      </span>
    </div>
    <div
      v-if="profiles"
      class="tv-head-profiles"
    >
      <span class="tv-records-h">{{ t('trace.profiles') }}</span>
      <TraceProfiles :profiles="trace.profiles" />
    </div>
  </header>
</template>

<style scoped>
.tv-head {
  display: grid;
  gap: 12px;
  padding: 14px 15px;
  border: 1px solid var(--edge);
  border-radius: var(--radius);
  background: var(--surface);
}
.tv-verdict {
  display: flex;
  align-items: center;
  gap: 11px;
  color: var(--tone, var(--soft));
}
.tv-verdict > .icon {
  display: grid;
  flex: none;
  place-items: center;
  width: 34px;
  height: 34px;
  padding: 7px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--tone, var(--muted)) 13%, var(--surface));
}
.tv-verdict strong {
  display: block;
  color: var(--ink);
  font-size: 15px;
}
.tv-verdict-sub {
  display: block;
  color: var(--tone, var(--muted));
  font-size: 12px;
  overflow-wrap: anywhere;
}
.tv-verdict-jump {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  margin-top: 3px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.tv-verdict-jump:hover {
  text-decoration: underline;
}
.tv-verdict-jump:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
  border-radius: 3px;
}
.tv-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 26px;
  margin: 0;
}
.tv-meta dt {
  margin-bottom: 3px;
  color: var(--muted);
  font-size: 10px;
  letter-spacing: 0.03em;
}
.tv-meta dd {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  margin: 0;
  color: var(--soft);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.tv-record-write {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 0 10px;
  padding: 7px 11px;
  border: 1px solid color-mix(in srgb, var(--red) 40%, var(--edge));
  border-left-width: 3px;
  border-radius: 5px;
  background: color-mix(in srgb, var(--red) 9%, var(--surface));
  color: var(--red);
  font-size: 12.5px;
  font-weight: 600;
}
.tv-labels {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 6px 12px;
  font-size: 12px;
}
.tv-labels ul {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.tv-label {
  --tone: var(--accent);
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  padding: 2px 7px 2px 6px;
  border: 1px solid color-mix(in srgb, var(--tone) 30%, var(--edge));
  border-radius: 4px;
  background: color-mix(in srgb, var(--tone) 10%, var(--surface));
  color: var(--tone);
  font-size: 11px;
  font-weight: 550;
  line-height: 1.35;
}
.tv-label span {
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.tv-labels-note {
  font-size: 11px;
}
.tv-records-h {
  color: var(--muted);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.04em;
}
.tv-enrich {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 6px 12px;
  font-size: 12px;
}
.tv-enrich ul {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.tv-enrich-item {
  display: inline-flex;
  align-items: center;
  overflow: hidden;
  border: 1px solid color-mix(in srgb, var(--tone, var(--muted)) 30%, var(--edge));
  border-radius: 5px;
  background: var(--surface);
  font-size: 11px;
  line-height: 1.35;
}
.tv-enrich-name {
  padding: 2px 7px;
  color: var(--soft);
}
.tv-enrich-status {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 7px;
  border-left: 1px solid color-mix(in srgb, var(--tone, var(--muted)) 30%, var(--edge));
  background: color-mix(in srgb, var(--tone, var(--muted)) 10%, var(--surface));
  color: var(--tone, var(--muted));
  font-weight: 550;
}
.tv-enrich-item.is-off .tv-enrich-name {
  color: var(--muted);
}
.tv-storage .tv-enrich-name {
  display: inline-flex;
  align-items: baseline;
  gap: 5px;
}
.tv-storage-actual {
  color: var(--ink);
  font-weight: 550;
}
.tv-storage-wanted {
  color: var(--muted);
  text-decoration-color: color-mix(in srgb, var(--warning) 70%, var(--muted));
  text-decoration-thickness: 1.5px;
}
.tv-storage-arrow {
  color: var(--muted);
}
.tv-head-profiles {
  display: grid;
  gap: 6px;
}
@media (max-width: 650px) {
  .tv-head {
    padding: 11px;
  }
}
</style>
