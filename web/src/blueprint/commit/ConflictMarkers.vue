<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import type { Graph, MergeRenamed } from '../../api/gen/types.gen'
import AppIcon from '../../components/AppIcon.vue'
import { relativePast } from '../../format'
import { useIssueText } from '../text'
import { MAIN_KEY, useWorkspaceStore, type WorkspaceConflict } from '../workspace'
import { useWhereText } from './where'

// 合到一半时的冲突：不带 blueprint 是页面上的整块（谁先提交了、还剩几处、自动改过的名字）；
// 带 blueprint（和 node / edge）只列那里的几条，放在检查器里选中的节点、连线旁边
const props = defineProps<{ blueprint?: string; node?: string; edge?: { from: string; port: string } }>()
const emit = defineEmits<{ open: [key: string, location?: string] }>()
const { t, locale } = useI18n()
const ws = useWorkspaceStore()
const where = useWhereText()
const issueText = useIssueText()

const VALUE_MAX = 80
const SHOWN_ISSUES = 5

const compact = computed(() => props.blueprint !== undefined)
const merge = computed(() => (ws.status === 'ready' ? ws.merge : null))
const pending = computed(() => new Set(ws.pendingConflicts.map((c) => c.id)))

const sep = computed(() => t('blueprintTerms.listSep'))
const blueprintName = (k: string) => (k === MAIN_KEY ? t('blueprintEditor.mainName') : (ws.view[k]?.name ?? ws.committed[k]?.name ?? k))
const folderName = (k: string) => ws.folders[k] ?? ws.committedFolders[k] ?? k
const graphOf = (k: string | undefined): Graph | undefined => (k ? (ws.view[k]?.graph ?? ws.committed[k]?.graph) : undefined)

const shown = computed(() =>
  ws.conflicts.filter((c) => {
    if (!compact.value) return true
    if (c.blueprint !== props.blueprint) return false
    if (props.edge) return c.node === props.edge.from && c.port === props.edge.port
    if (props.node !== undefined) return c.node === props.node && !c.port
    return true
  }),
)

function state(c: WorkspaceConflict): 'pending' | 'changed' | 'resolved' {
  if (c.resolved) return 'resolved'
  return pending.value.has(c.id) ? 'pending' : 'changed'
}

const FIELD_KEYS = ['name', 'description', 'folder', 'pos', 'ref']

function fieldName(c: WorkspaceConflict): string | null {
  if (c.port) return null
  if (!c.path) return null
  const [head, second] = c.path.split('.')
  if (head === 'inputs' && second && c.node) {
    const n = (graphOf(c.blueprint)?.nodes ?? []).find((x) => x.id === c.node)
    const callee = n?.kind === 'call_blueprint' ? n.config?.blueprint : undefined
    const input = callee ? (graphOf(callee)?.nodes ?? []).find((x) => x.kind === 'start') : undefined
    const declared = input?.kind === 'start' ? (input.config?.inputs ?? []).find((i) => i.id === second) : undefined
    return declared?.name ?? where.portName(graphOf(c.blueprint), c.node, second)
  }
  if (!second && FIELD_KEYS.includes(head)) return t(`blueprintHistory.diff.field.${head}`)
  return c.path
}

function placeText(c: WorkspaceConflict): string {
  if (c.folder) return t('blueprintConflict.whereFolder', { name: folderName(c.folder) })
  const parts = [compact.value ? null : blueprintName(c.blueprint ?? '')]
  if (c.node) {
    const g = graphOf(c.blueprint)
    parts.push(c.port ? t('blueprintCommit.whereEdge', { name: where.nodeName(g, c.node), port: where.portName(g, c.node, c.port) }) : where.nodeName(g, c.node))
  }
  return parts.filter((p): p is string => !!p).join(' · ')
}

function valueText(c: WorkspaceConflict, v: unknown, side?: string): string {
  if (v === null || v === undefined || v === '') {
    if (c.port) return t('blueprintConflict.unlinked')
    // callee 的值是调用节点指向哪张；基础里没有这个节点（是新加的调用）时为 null，
    // 但那张子蓝图在基础里一定还在（合并只在这时报 callee），「原来」写它的名字而不是「删掉了」
    const callee = c.mine ?? c.theirs
    if (c.kind === 'callee' && side === 'base' && typeof callee === 'string') return blueprintName(callee)
    return c.kind === 'deleted' || c.kind === 'callee' ? t('blueprintConflict.deleted') : t('blueprintConflict.empty')
  }
  if (c.port && typeof v === 'string') return where.nodeName(graphOf(c.blueprint), v)
  if (c.path === 'folder' && !c.node && typeof v === 'string') return folderName(v)
  if (c.path === 'config.blueprint' && typeof v === 'string') return blueprintName(v)
  if (v && typeof v === 'object' && !Array.isArray(v)) {
    const o = v as { const?: unknown; ref?: unknown }
    if (typeof o.ref === 'string' && Object.keys(o).length === 1) return o.ref
    if ('const' in o && Object.keys(o).length === 1) return valueText(c, o.const)
  }
  if (Array.isArray(v) && v.every((x) => typeof x === 'string')) return v.join(sep.value)
  const s = typeof v === 'string' ? v : JSON.stringify(v)
  return s.length > VALUE_MAX ? `${s.slice(0, VALUE_MAX)}…` : s
}

function fullText(v: unknown): string {
  return typeof v === 'string' ? v : JSON.stringify(v, null, 2)
}

// 蓝图、节点已经不在了就没处可跳；文件夹在左边的树上，也不跳
function target(c: WorkspaceConflict): { key: string; location?: string } | null {
  if (c.folder || !c.blueprint || !(c.blueprint in ws.view)) return null
  if (!c.node) return { key: c.blueprint }
  if (!(ws.view[c.blueprint].graph.nodes ?? []).some((n) => n.id === c.node)) return { key: c.blueprint }
  if (c.port) return { key: c.blueprint, location: `edges/${c.node}/${c.port}` }
  return { key: c.blueprint, location: c.path ? `nodes/${c.node}/${c.path.split('.').join('/')}` : `nodes/${c.node}` }
}

function jump(c: WorkspaceConflict) {
  const to = target(c)
  if (!to) return
  if (to.location === undefined) emit('open', to.key)
  else emit('open', to.key, to.location)
}

const rows = computed(() =>
  shown.value.map((c) => ({
    c,
    state: state(c),
    place: placeText(c),
    field: fieldName(c),
    jumpable: !compact.value && target(c) !== null,
    values: [
      { side: 'base', label: t('blueprintConflict.base'), v: c.base },
      { side: 'theirs', label: t('blueprintConflict.theirs', { name: c.by.name }), v: c.theirs },
      { side: 'mine', label: t('blueprintConflict.mine'), v: c.mine },
    ].map((x) => ({ ...x, text: valueText(c, x.v, x.side), full: fullText(x.v) })),
  })),
)

const openRows = computed(() => rows.value.filter((r) => r.state === 'pending'))
const doneRows = computed(() => rows.value.filter((r) => r.state !== 'pending'))

function renamedText(r: MergeRenamed): string {
  const params = { from: r.from, to: r.to, blueprint: blueprintName(r.blueprint), node: r.node ? where.nodeName(graphOf(r.blueprint), r.node) : '' }
  if (r.kind === 'name') return t('blueprintConflict.renamedName', params)
  if (r.kind === 'id') return t('blueprintConflict.renamedId', params)
  return t('blueprintConflict.renamedRef', params)
}

const left = computed(() => ws.pendingConflicts.length)
const checkErrors = computed(() =>
  Object.entries(ws.checks)
    .filter(([, v]) => (v.errors ?? []).length > 0)
    .map(([k, v]) => ({ key: k, name: blueprintName(k), texts: (v.errors ?? []).map((e) => issueText.error(e)) })),
)
const errorCount = computed(() => checkErrors.value.reduce((n, b) => n + b.texts.length, 0))
const summary = computed(() => {
  if (left.value) return t('blueprintConflict.left', { n: left.value })
  if (errorCount.value) return ws.conflicts.length ? t('blueprintConflict.doneButErrors', { n: errorCount.value }) : t('blueprintConflict.onlyErrors', { n: errorCount.value })
  return t('blueprintConflict.ready')
})
</script>

<template>
  <section
    v-if="merge && !compact"
    class="cm"
    :class="{ settled: !left && !errorCount }"
    role="region"
    :aria-label="t('blueprintConflict.title', { id: merge.head.id })"
    data-testid="conflict-panel"
  >
    <header class="cm-head">
      <span
        class="cm-sigil"
        aria-hidden="true"
      ><AppIcon
        name="branch"
        :size="15"
      /></span>
      <div class="cm-title">
        <strong>{{ t('blueprintConflict.title', { id: merge.head.id }) }}</strong>
        <span class="muted">
          {{ t('blueprintConflict.desc', { name: merge.head.by.name, id: merge.head.id }) }}
          <time :datetime="merge.head.at">{{ relativePast(merge.head.at, locale) }}</time>
        </span>
      </div>
      <span
        class="cm-count"
        :class="{ done: !left }"
        role="status"
        data-testid="conflict-summary"
      >{{ summary }}</span>
    </header>

    <div class="cm-body">
      <div
        v-if="!ws.conflicts.length && errorCount"
        class="cm-issues"
        data-testid="conflict-issues"
      >
        <p>{{ t('blueprintConflict.onlyErrorsWhy') }}</p>
        <ul>
          <li
            v-for="b in checkErrors"
            :key="b.key"
            :data-testid="`conflict-issues-${b.key}`"
          >
            <button
              type="button"
              class="cm-link"
              @click="emit('open', b.key)"
            >
              {{ b.name }}
            </button>{{ t('blueprintCommit.whereSep') }}{{ b.texts.slice(0, SHOWN_ISSUES).join(' ') }}
          </li>
        </ul>
      </div>

      <ol
        v-if="openRows.length"
        class="cm-list"
      >
        <li
          v-for="r in openRows"
          :key="r.c.id"
          class="cm-item"
          :class="r.state"
          :data-state="r.state"
          :data-testid="`conflict-item-${r.c.id}`"
        >
          <div class="cm-where">
            <button
              v-if="r.jumpable"
              type="button"
              class="cm-link"
              :data-testid="`conflict-item-${r.c.id}-open`"
              @click="jump(r.c)"
            >
              {{ r.place }}
            </button>
            <span v-else>{{ r.place }}</span>
            <code
              v-if="r.field"
              class="mono cm-field"
            >{{ r.field }}</code>
            <span
              v-if="r.c.kind === 'order'"
              class="muted cm-kind"
            >{{ t('blueprintConflict.kind.order') }}</span>
            <span
              v-else-if="r.c.kind !== 'value'"
              class="muted cm-kind"
            >{{ t(`blueprintConflict.kind.${r.c.kind}`) }}</span>
          </div>
          <dl class="cm-values">
            <div
              v-for="v in r.values"
              :key="v.side"
              class="cm-value"
              :class="v.side"
              :data-testid="`conflict-item-${r.c.id}-${v.side}`"
            >
              <dt>{{ v.label }}</dt>
              <dd :title="v.full">
                {{ v.text }}
              </dd>
            </div>
          </dl>
          <div class="cm-state">
            <NButton
              v-if="r.state === 'pending'"
              size="tiny"
              class="rg-subtle"
              :data-testid="`conflict-item-${r.c.id}-resolve`"
              @click="ws.resolveConflict(r.c.id)"
            >
              <AppIcon
                name="check"
                :size="12"
              />{{ t('blueprintConflict.resolve') }}
            </NButton>
            <span
              v-else
              class="badge compact tone-good"
            >{{ r.state === 'changed' ? t('blueprintConflict.changed') : t('blueprintConflict.resolved') }}</span>
          </div>
        </li>
      </ol>

      <!-- 已处理的收到底下：仍留在 DOM 里，改回去变回待处理时会自己回到上面 -->
      <details
        v-if="doneRows.length"
        class="cm-done"
        data-testid="conflict-done"
      >
        <summary>
          <AppIcon
            name="check"
            :size="12"
          />{{ t('blueprintConflict.resolved') }}<span class="cm-done-n">{{ doneRows.length }}</span>
        </summary>
        <ol class="cm-list">
          <li
            v-for="r in doneRows"
            :key="r.c.id"
            class="cm-item"
            :class="r.state"
            :data-state="r.state"
            :data-testid="`conflict-item-${r.c.id}`"
          >
            <div class="cm-where">
              <button
                v-if="r.jumpable"
                type="button"
                class="cm-link"
                :data-testid="`conflict-item-${r.c.id}-open`"
                @click="jump(r.c)"
              >
                {{ r.place }}
              </button>
              <span v-else>{{ r.place }}</span>
              <code
                v-if="r.field"
                class="mono cm-field"
              >{{ r.field }}</code>
              <span
                v-if="r.c.kind === 'order'"
                class="muted cm-kind"
              >{{ t('blueprintConflict.kind.order') }}</span>
              <span
                v-else-if="r.c.kind !== 'value'"
                class="muted cm-kind"
              >{{ t(`blueprintConflict.kind.${r.c.kind}`) }}</span>
            </div>
            <dl class="cm-values">
              <div
                v-for="v in r.values"
                :key="v.side"
                class="cm-value"
                :class="v.side"
                :data-testid="`conflict-item-${r.c.id}-${v.side}`"
              >
                <dt>{{ v.label }}</dt>
                <dd :title="v.full">
                  {{ v.text }}
                </dd>
              </div>
            </dl>
            <div class="cm-state">
              <NButton
                v-if="r.state === 'pending'"
                size="tiny"
                class="rg-subtle"
                :data-testid="`conflict-item-${r.c.id}-resolve`"
                @click="ws.resolveConflict(r.c.id)"
              >
                <AppIcon
                  name="check"
                  :size="12"
                />{{ t('blueprintConflict.resolve') }}
              </NButton>
              <span
                v-else
                class="badge compact tone-good"
              >{{ r.state === 'changed' ? t('blueprintConflict.changed') : t('blueprintConflict.resolved') }}</span>
            </div>
          </li>
        </ol>
      </details>

      <div
        v-if="merge.renamed.length"
        class="cm-renamed"
        data-testid="conflict-renamed"
      >
        <p class="cm-renamed-h">
          <AppIcon
            name="pencil"
            :size="12"
          />{{ t('blueprintConflict.renamed', { n: merge.renamed.length }) }}
        </p>
        <ul>
          <li
            v-for="(r, i) in merge.renamed"
            :key="i"
            :data-testid="`conflict-renamed-${i}`"
          >
            {{ renamedText(r) }}
          </li>
        </ul>
        <p
          v-if="merge.renamed.some((r) => r.kind === 'ref')"
          class="muted cm-renamed-note"
        >
          {{ t('blueprintConflict.renamedNote') }}
        </p>
      </div>
    </div>
  </section>

  <ul
    v-else-if="merge && compact && rows.length"
    class="cm-list cm-compact"
    :data-testid="edge ? `conflicts-edge-${edge.from}-${edge.port}` : node !== undefined ? `conflicts-node-${node}` : `conflicts-blueprint-${blueprint}`"
  >
    <li
      v-for="r in rows"
      :key="r.c.id"
      class="cm-item"
      :class="r.state"
      :data-state="r.state"
      :data-testid="`conflict-here-${r.c.id}`"
    >
      <div class="cm-where">
        <span class="cm-compact-h"><AppIcon
          name="branch"
          :size="12"
        />{{ t('blueprintConflict.here') }}</span>
        <code
          v-if="r.field"
          class="mono cm-field"
        >{{ r.field }}</code>
      </div>
      <dl class="cm-values">
        <div
          v-for="v in r.values.filter((x) => x.side !== 'base')"
          :key="v.side"
          class="cm-value"
          :class="v.side"
        >
          <dt>{{ v.label }}</dt>
          <dd :title="v.full">
            {{ v.text }}
          </dd>
        </div>
      </dl>
      <div class="cm-state">
        <NButton
          v-if="r.state === 'pending'"
          size="tiny"
          class="rg-subtle"
          :data-testid="`conflict-here-${r.c.id}-resolve`"
          @click="ws.resolveConflict(r.c.id)"
        >
          <AppIcon
            name="check"
            :size="12"
          />{{ t('blueprintConflict.resolve') }}
        </NButton>
        <span
          v-else
          class="badge compact tone-good"
        >{{ r.state === 'changed' ? t('blueprintConflict.changed') : t('blueprintConflict.resolved') }}</span>
      </div>
    </li>
  </ul>
</template>

<style scoped>
/* 合到一半是要停下来处理的状态：琥珀色压一道左边线，处理完褪成金色 */
.cm {
  --cm-tone: var(--warning);
  display: grid;
  gap: 10px;
  margin-bottom: 11px;
  padding: 10px 12px 12px;
  border: 1px solid color-mix(in srgb, var(--cm-tone) 40%, var(--edge));
  border-radius: var(--radius);
  background:
    linear-gradient(90deg, color-mix(in srgb, var(--cm-tone) 9%, transparent), transparent 55%),
    var(--surface);
  box-shadow: inset 3px 0 var(--cm-tone);
  font-size: 12.5px;
  /* 冲突多时别把画布挤出一屏：标题留着，下面滚 */
  grid-template-rows: auto minmax(0, 1fr);
  max-height: min(42vh, 400px);
}
.cm-body {
  display: grid;
  gap: 10px;
  min-height: 0;
  margin-right: -6px;
  padding-right: 6px;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.cm-done summary {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--soft);
  font-size: 12px;
  cursor: pointer;
  user-select: none;
}
.cm-done[open] summary {
  margin-bottom: 6px;
}
.cm-done-n {
  padding: 0 6px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--accent) 16%, var(--surface));
  color: var(--ink);
  font-size: 11px;
  font-weight: 600;
}
.cm.settled {
  --cm-tone: var(--accent);
}
.cm-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
}
.cm-sigil {
  display: inline-grid;
  flex: none;
  place-items: center;
  width: 26px;
  height: 26px;
  border: 1px solid color-mix(in srgb, var(--cm-tone) 50%, transparent);
  border-radius: 50%;
  color: var(--cm-tone);
  transform: rotate(-90deg);
}
.cm-title {
  display: grid;
  flex: 1;
  gap: 1px;
  min-width: 12em;
}
.cm-title strong {
  color: var(--ink);
  font-weight: 650;
}
.cm-title .muted {
  font-size: 11.5px;
}
.cm-count {
  flex: none;
  padding: 2px 9px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--cm-tone) 16%, var(--surface));
  color: var(--ink);
  font-size: 11.5px;
  font-weight: 600;
}
.cm-issues p {
  margin: 0 0 4px;
  color: var(--soft);
}
.cm-issues ul,
.cm-renamed ul {
  display: grid;
  gap: 2px;
  margin: 0;
  padding-left: 18px;
  color: var(--soft);
  font-size: 12px;
  line-height: 1.5;
}
.cm-list {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.cm-item {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 5px 10px;
  padding: 7px 9px;
  border: 1px solid var(--edge);
  border-radius: 5px;
  background: var(--surface);
  transition: opacity 0.18s, border-color 0.18s;
}
.cm-item.pending {
  border-color: color-mix(in srgb, var(--warning) 45%, var(--edge));
}
.cm-item:not(.pending) {
  opacity: 0.62;
}
.cm-compact .cm-item:not(.pending) .cm-values {
  text-decoration: line-through;
  text-decoration-color: color-mix(in srgb, var(--muted) 60%, transparent);
}
.cm-where {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 8px;
  min-width: 0;
  color: var(--ink);
  font-weight: 600;
}
.cm-field {
  color: var(--soft);
  font-size: 11px;
  font-weight: 400;
}
.cm-kind {
  font-size: 11px;
  font-weight: 400;
}
.cm-state {
  grid-row: 1 / span 2;
  grid-column: 2;
  align-self: center;
}
.cm-values {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(9em, 1fr));
  gap: 4px 8px;
  margin: 0;
}
.cm-value {
  display: grid;
  gap: 1px;
  min-width: 0;
  padding: 3px 7px;
  border-radius: 4px;
  background: var(--surface-2);
}
.cm-value.theirs {
  box-shadow: inset 2px 0 var(--violet);
}
.cm-value.mine {
  box-shadow: inset 2px 0 var(--warning);
}
.cm-value dt {
  color: var(--muted);
  font-size: 10px;
  letter-spacing: 0.04em;
}
.cm-value dd {
  margin: 0;
  overflow: hidden;
  color: var(--ink);
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cm-link {
  padding: 0;
  border: 0;
  background: none;
  color: var(--ink);
  font: inherit;
  font-weight: 600;
  text-decoration: underline;
  text-decoration-color: color-mix(in srgb, var(--ink) 30%, transparent);
  text-underline-offset: 2px;
  cursor: pointer;
}
.cm-link:hover {
  text-decoration-color: currentColor;
}
.cm-renamed {
  padding-top: 8px;
  border-top: 1px dashed var(--edge);
}
.cm-renamed-h {
  display: flex;
  align-items: center;
  gap: 5px;
  margin: 0 0 3px;
  color: var(--soft);
  font-weight: 600;
}
.cm-renamed-note {
  margin: 4px 0 0;
  font-size: 11px;
}
.cm-compact {
  margin-bottom: 8px;
}
.cm-compact .cm-item {
  grid-template-columns: minmax(0, 1fr);
}
.cm-compact .cm-state {
  grid-row: auto;
  grid-column: 1;
  justify-self: start;
}
.cm-compact-h {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--warning);
}
@media (prefers-reduced-motion: reduce) {
  .cm-item {
    transition: none;
  }
}
</style>
