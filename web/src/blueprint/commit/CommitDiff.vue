<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSpin } from 'naive-ui'
import { diffBlueprintCommit, getBlueprintCommit } from '../../api/gen/sdk.gen'
import type { BlueprintCommitDiff, BlueprintFieldChange, Graph } from '../../api/gen/types.gen'
import { statusOf, unwrap } from '../../api/result'
import AppIcon from '../../components/AppIcon.vue'
import { MAIN_KEY } from '../workspace'
import { useWhereText } from './where'

// 和上一个提交的差异；名字从两个提交里的图取，删掉的节点只在上一个提交里有
const props = defineProps<{ groupId: number; commitId: number }>()
const { t } = useI18n()
const where = useWhereText()

const VALUE_MAX = 80

const diff = ref<BlueprintCommitDiff | null>(null)
const after = ref<Record<string, { name: string; graph: Graph }>>({})
const before = ref<Record<string, { name: string; graph: Graph }>>({})
const folderNames = ref<Record<string, string>>({})
const loading = ref(false)
const error = ref<string | null>(null)

async function graphsOf(id: number) {
  const d = unwrap(await getBlueprintCommit({ path: { group_id: props.groupId, commit_id: id } }))
  return {
    blueprints: Object.fromEntries((d.blueprints ?? []).map((b) => [b.key, { name: b.name, graph: b.graph }])),
    folders: Object.fromEntries((d.folders ?? []).map((f) => [f.key, f.name])),
  }
}

async function load() {
  loading.value = true
  error.value = null
  try {
    const d = unwrap(await diffBlueprintCommit({ path: { group_id: props.groupId, commit_id: props.commitId } }))
    diff.value = d
    // 名字取不到只是退回显示 ID，不算差异失败
    const [mine, parent] = await Promise.allSettled([graphsOf(props.commitId), d.parent !== null && !d.parent_gone ? graphsOf(d.parent) : Promise.reject(new Error('no parent'))])
    after.value = mine.status === 'fulfilled' ? mine.value.blueprints : {}
    before.value = parent.status === 'fulfilled' ? parent.value.blueprints : {}
    folderNames.value = { ...(parent.status === 'fulfilled' ? parent.value.folders : {}), ...(mine.status === 'fulfilled' ? mine.value.folders : {}) }
  } catch (err) {
    error.value = statusOf(err) === 404 ? t('blueprintHistory.diff.gone') : statusOf(err) === 503 ? t('common.unavailable') : t('blueprintHistory.diff.failed')
  } finally {
    loading.value = false
  }
}

watch(() => props.commitId, load, { immediate: true })

function blueprintName(key: string): string {
  if (key === MAIN_KEY) return t('blueprintEditor.mainName')
  return after.value[key]?.name || before.value[key]?.name || key
}

function nodeName(key: string, id: string, kind: string, removed: boolean): string {
  const graph = (removed ? before.value[key] : after.value[key])?.graph ?? before.value[key]?.graph
  return where.nodeName(graph, id, kind)
}

function targetName(key: string, id: string | null, side: 'before' | 'after'): string {
  if (id === null) return ''
  return where.nodeName((side === 'before' ? before : after).value[key]?.graph, id)
}

const FIELD_KEYS = ['name', 'description', 'folder', 'pos', 'ref']

function fieldName(f: string): string {
  return FIELD_KEYS.includes(f) ? t(`blueprintHistory.diff.field.${f}`) : f
}

function shown(v: unknown): string {
  if (v === undefined || v === null || v === '') return t('blueprintHistory.diff.empty')
  const s = typeof v === 'string' ? v : JSON.stringify(v)
  return s.length > VALUE_MAX ? `${s.slice(0, VALUE_MAX)}…` : s
}

function full(v: unknown): string {
  return typeof v === 'string' ? v : JSON.stringify(v, null, 2)
}

// 只挪了位置的字段收成一句，不逐条列
const content = (fields: BlueprintFieldChange[] | null) => (fields ?? []).filter((f) => !f.position)
const onlyMoved = (fields: BlueprintFieldChange[] | null) => (fields ?? []).length > 0 && (fields ?? []).every((f) => f.position)

const items = computed(() =>
  (diff.value?.blueprints ?? [])
    .map((b) => ({
      ...b,
      name: blueprintName(b.key),
      nodes: (b.nodes ?? []).filter((n) => n.change !== 'changed' || content(n.fields).length || onlyMoved(n.fields)),
    }))
    .sort((a, b) => Number(b.key === MAIN_KEY) - Number(a.key === MAIN_KEY) || a.name.localeCompare(b.name)),
)
const empty = computed(() => !!diff.value && !items.value.length && !(diff.value.folders ?? []).length)
</script>

<template>
  <div
    class="cdf"
    data-testid="commit-diff"
  >
    <div
      v-if="loading"
      class="cdf-state"
    >
      <NSpin size="small" />
    </div>
    <p
      v-else-if="error"
      class="error"
      role="alert"
      data-testid="commit-diff-error"
    >
      {{ error }}
    </p>
    <template v-else-if="diff">
      <p
        class="cdf-against muted"
        data-testid="commit-diff-against"
      >
        <template v-if="diff.parent_gone">
          {{ t('blueprintHistory.diff.parentGone') }}
        </template>
        <template v-else-if="diff.parent === null">
          {{ t('blueprintHistory.diff.first') }}
        </template>
        <template v-else>
          {{ t('blueprintHistory.diff.against', { id: diff.parent }) }}
        </template>
      </p>
      <p
        v-if="empty"
        class="muted cdf-empty"
        data-testid="commit-diff-empty"
      >
        {{ t('blueprintHistory.diff.none') }}
      </p>

      <section
        v-if="diff.folders?.length"
        class="cdf-bp"
        data-testid="commit-diff-folders"
      >
        <h4 class="cdf-bp-head">
          <AppIcon
            name="folder"
            :size="13"
          />{{ t('blueprintHistory.diff.folders') }}
        </h4>
        <ul class="cdf-rows">
          <li
            v-for="f in diff.folders"
            :key="f.key"
            class="cdf-row"
            :class="f.change"
            :data-testid="`commit-diff-folder-${f.key}`"
          >
            <span class="cdf-mark" />
            <span
              v-if="f.change === 'changed'"
              class="cdf-change"
            ><s>{{ f.before }}</s> → <b>{{ f.after }}</b></span>
            <span v-else>{{ f.change === 'removed' ? f.before : f.after }}</span>
          </li>
        </ul>
      </section>

      <section
        v-for="b in items"
        :key="b.key"
        class="cdf-bp"
        :class="b.change"
        :data-testid="`commit-diff-bp-${b.key}`"
      >
        <h4 class="cdf-bp-head">
          <AppIcon
            :name="b.key === MAIN_KEY ? 'bolt' : 'blueprint'"
            :size="13"
          />
          <span class="cdf-bp-name">{{ b.name }}</span>
          <span
            class="badge compact"
            :class="{ 'tone-good': b.change === 'added', 'tone-red': b.change === 'removed' }"
          >{{ t(`blueprintHistory.diff.change.${b.change}`) }}</span>
        </h4>
        <ul
          v-if="content(b.fields).length"
          class="cdf-rows"
        >
          <li
            v-for="f in content(b.fields)"
            :key="f.field"
            class="cdf-row changed"
            :data-testid="`commit-diff-bp-${b.key}-field-${f.field}`"
          >
            <span class="cdf-mark" />
            <span class="cdf-field">{{ fieldName(f.field) }}</span>
            <span class="cdf-change"><s :title="full(f.before)">{{ shown(f.before) }}</s> → <b :title="full(f.after)">{{ shown(f.after) }}</b></span>
          </li>
        </ul>
        <ul
          v-if="b.nodes.length"
          class="cdf-rows"
        >
          <li
            v-for="n in b.nodes"
            :key="n.id"
            class="cdf-node"
            :class="n.change"
            :data-testid="`commit-diff-node-${b.key}-${n.id}`"
          >
            <div class="cdf-row">
              <span class="cdf-mark" />
              <span class="cdf-node-name">{{ nodeName(b.key, n.id, n.kind, n.change === 'removed') }}</span>
              <code class="mono muted">{{ n.kind }}</code>
              <span
                v-if="n.change !== 'changed'"
                class="badge compact"
                :class="n.change === 'added' ? 'tone-good' : 'tone-red'"
              >{{ t(`blueprintHistory.diff.change.${n.change}`) }}</span>
              <span
                v-else-if="onlyMoved(n.fields)"
                class="muted cdf-moved"
                :data-testid="`commit-diff-node-${b.key}-${n.id}-moved`"
              >{{ t('blueprintHistory.diff.moved') }}</span>
            </div>
            <ul
              v-if="n.change === 'changed' && content(n.fields).length"
              class="cdf-fields"
            >
              <li
                v-for="f in content(n.fields)"
                :key="f.field"
                :data-testid="`commit-diff-node-${b.key}-${n.id}-field-${f.field}`"
              >
                <code class="mono cdf-field">{{ fieldName(f.field) }}</code>
                <span
                  v-if="f.order"
                  class="muted"
                >{{ t('blueprintHistory.diff.reordered') }}</span>
                <span
                  v-else
                  class="cdf-change"
                ><s :title="full(f.before)">{{ shown(f.before) }}</s> → <b :title="full(f.after)">{{ shown(f.after) }}</b></span>
              </li>
            </ul>
          </li>
        </ul>
        <ul
          v-if="b.edges?.length"
          class="cdf-rows"
        >
          <li
            v-for="e in b.edges"
            :key="`${e.from}/${e.port}`"
            class="cdf-row"
            :class="e.change"
            :data-testid="`commit-diff-edge-${b.key}-${e.from}-${e.port}`"
          >
            <span class="cdf-mark" />
            <span class="cdf-edge-from">{{ t('blueprintHistory.diff.edgeFrom', { name: where.nodeName(after[b.key]?.graph ?? before[b.key]?.graph, e.from), port: where.portName(after[b.key]?.graph ?? before[b.key]?.graph, e.from, e.port) }) }}</span>
            <span class="cdf-change">
              <template v-if="e.change === 'changed'"><s>{{ targetName(b.key, e.before, 'before') }}</s> → <b>{{ targetName(b.key, e.after, 'after') }}</b></template>
              <template v-else-if="e.change === 'added'">→ <b>{{ targetName(b.key, e.after, 'after') }}</b></template>
              <template v-else><s>→ {{ targetName(b.key, e.before, 'before') }}</s></template>
            </span>
          </li>
        </ul>
      </section>
    </template>
  </div>
</template>

<style scoped>
.cdf {
  display: grid;
  gap: 10px;
}
.cdf-state {
  display: grid;
  place-items: center;
  padding: 14px;
}
.cdf-against,
.cdf-empty {
  margin: 0;
  font-size: 11.5px;
}
.cdf-bp {
  display: grid;
  gap: 6px;
  padding: 9px 11px;
  border: 1px solid var(--edge);
  border-radius: 6px;
  background: var(--surface);
}
.cdf-bp.added {
  box-shadow: inset 3px 0 var(--good);
}
.cdf-bp.removed {
  box-shadow: inset 3px 0 var(--red);
}
.cdf-bp-head {
  display: flex;
  align-items: center;
  gap: 7px;
  margin: 0;
  color: var(--ink);
  font-size: 12.5px;
  font-weight: 650;
}
.cdf-bp-head > .icon {
  color: var(--muted);
}
.cdf-bp-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cdf-rows,
.cdf-fields {
  display: grid;
  gap: 4px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.cdf-row {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 7px;
  min-width: 0;
  font-size: 12px;
}
/* 增删改用左边一个小记号区分，颜色之外再靠形状：+ 加、− 删、~ 改 */
.cdf-mark {
  flex: none;
  width: 12px;
  color: var(--muted);
  font-family: var(--mono);
  font-weight: 700;
  text-align: center;
}
.added > .cdf-mark,
.added > .cdf-row > .cdf-mark {
  color: var(--good);
}
.added > .cdf-mark::before,
.added > .cdf-row > .cdf-mark::before {
  content: '+';
}
.removed > .cdf-mark,
.removed > .cdf-row > .cdf-mark {
  color: var(--red);
}
.removed > .cdf-mark::before,
.removed > .cdf-row > .cdf-mark::before {
  content: '−';
}
.changed > .cdf-mark,
.changed > .cdf-row > .cdf-mark {
  color: var(--warning);
}
.changed > .cdf-mark::before,
.changed > .cdf-row > .cdf-mark::before {
  content: '~';
}
.cdf-node-name {
  color: var(--ink);
  font-weight: 600;
}
.cdf-node.removed .cdf-node-name {
  text-decoration: line-through;
}
.cdf-node code {
  font-size: 10px;
}
.cdf-moved {
  font-size: 11px;
}
.cdf-fields {
  margin: 2px 0 2px 19px;
  padding-left: 9px;
  border-left: 1px solid var(--edge);
}
.cdf-fields li {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 3px 8px;
  font-size: 11.5px;
}
.cdf-field {
  color: var(--soft);
  font-size: 11px;
}
.cdf-change {
  min-width: 0;
  color: var(--soft);
  overflow-wrap: anywhere;
}
.cdf-change s {
  color: var(--muted);
  text-decoration-color: color-mix(in srgb, var(--red) 55%, transparent);
}
.cdf-change b {
  color: var(--ink);
  font-weight: 600;
}
.cdf-edge-from {
  color: var(--soft);
}
</style>
