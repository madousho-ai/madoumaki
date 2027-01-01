<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import type { BlueprintOptions } from '../../api/gen/types.gen'
import AppIcon from '../../components/AppIcon.vue'
import ExprInput from '../ExprInput.vue'
import { exprScope, type Scope } from '../expr/complete'
import { fieldIssues, issuesUnder, type Issue } from '../issues'
import { branchLabel, newBranchId, switchBranches, type SwitchBranch, type SwitchConfig } from '../macro'
import { useIssueText } from '../text'
import FieldIssues from './FieldIssues.vue'

const props = defineProps<{
  config: SwitchConfig
  options?: BlueprintOptions | null
  event?: string
  scope?: Scope
  issues?: Issue[]
  warnings?: Issue[]
  readonly?: boolean
}>()
const emit = defineEmits<{ update: [config: SwitchConfig] }>()
const { t } = useI18n()
const issueText = useIssueText()
const uid = useId()

const branches = computed(() => switchBranches(props.config))
const limit = computed(() => props.options?.limits.switch_branches)
const nameMax = computed(() => props.options?.limits.name)
const full = computed(() => limit.value !== undefined && branches.value.length >= limit.value)
const fullScope = computed(() => exprScope(props.scope, props.options, props.event))

const at = (path: string) => fieldIssues(props.issues, `config/${path}`)
const warnAt = (path: string) => fieldIssues(props.warnings, `config/${path}`)
const branchHasIssues = (i: number) => issuesUnder(props.issues, `config/branches/${i}`).length > 0

function setBranches(next: SwitchBranch[]) {
  emit('update', { ...props.config, branches: next })
}

function edit(i: number, patch: Partial<SwitchBranch>) {
  setBranches(branches.value.map((b, j) => (j === i ? { ...b, ...patch } : b)))
}

function add() {
  if (full.value) return
  setBranches([...branches.value, { id: newBranchId(branches.value.map((b) => b.id)), name: '', expr: '' }])
}

// 删分支连同它出口上的线：线由页面按新的端口清掉
function remove(i: number) {
  setBranches(branches.value.filter((_, j) => j !== i))
}

function move(from: number, to: number) {
  if (from === to || to < 0 || to >= branches.value.length) return
  const next = [...branches.value]
  const [b] = next.splice(from, 1)
  next.splice(to, 0, b)
  setBranches(next)
}

const dragFrom = ref<number | null>(null)
const dragOver = ref<number | null>(null)

function onDragStart(e: DragEvent, i: number) {
  if (props.readonly || !e.dataTransfer) return
  dragFrom.value = i
  e.dataTransfer.effectAllowed = 'move'
  // Firefox 不带数据就不开始拖
  e.dataTransfer.setData('text/plain', branches.value[i].id)
}

function onDragOver(e: DragEvent, i: number) {
  if (dragFrom.value === null) return
  e.preventDefault()
  dragOver.value = i
}

function onDrop(i: number) {
  if (dragFrom.value !== null) move(dragFrom.value, i)
  endDrag()
}

function endDrag() {
  dragFrom.value = null
  dragOver.value = null
}

function title(b: SwitchBranch, i: number) {
  return branchLabel(b) || t('blueprintEditor.switch.untitled', { n: i + 1 })
}

function sliceOf(w: Issue, expr: string) {
  if (w.from === undefined || w.to === undefined || w.to <= w.from) return ''
  return expr.slice(w.from, w.to)
}
</script>

<template>
  <div class="bp-fields">
    <div
      class="bp-group"
      role="group"
      :aria-labelledby="`${uid}-branches`"
      data-testid="switch-branches"
    >
      <div class="bp-switch-head">
        <span
          :id="`${uid}-branches`"
          class="label"
        >{{ t('blueprintEditor.switch.branches') }}</span>
        <span
          v-if="limit !== undefined"
          class="bp-count mono"
          :class="{ full }"
          data-testid="switch-count"
        >{{ branches.length }} / {{ limit }}</span>
      </div>
      <span class="hint">{{ t('blueprintEditor.switch.branchesHint') }}</span>
      <FieldIssues :codes="at('branches')" />
      <p
        v-if="!branches.length"
        class="muted bp-note"
        data-testid="switch-empty"
      >
        {{ t('blueprintEditor.switch.noBranches') }}
      </p>
      <ol class="bp-switch-list">
        <li
          v-for="(b, i) in branches"
          :key="b.id"
          class="bp-question bp-branch"
          :class="{ dragging: dragFrom === i, over: dragOver === i && dragFrom !== i, flagged: branchHasIssues(i) }"
          :data-testid="`switch-branch-${i}`"
          @dragover="onDragOver($event, i)"
          @dragleave="dragOver === i && (dragOver = null)"
          @drop.prevent="onDrop(i)"
        >
          <div class="bp-question-head">
            <span
              v-if="!readonly"
              class="bp-branch-grip"
              draggable="true"
              :title="t('blueprintEditor.switch.drag')"
              aria-hidden="true"
              :data-testid="`switch-branch-${i}-grip`"
              @dragstart="onDragStart($event, i)"
              @dragend="endDrag"
            >
              <AppIcon
                name="grip"
                :size="13"
              />
            </span>
            <span class="bp-branch-order mono">{{ i + 1 }}</span>
            <span
              class="bp-branch-title"
              :class="{ mono: !b.name && !!b.expr }"
              :title="title(b, i)"
              :data-testid="`switch-branch-${i}-title`"
            >{{ title(b, i) }}</span>
            <span
              v-if="!readonly"
              class="bp-branch-tools"
            >
              <button
                type="button"
                class="bp-icon-button"
                :disabled="i === 0"
                :aria-label="t('blueprintEditor.switch.moveUp', { name: title(b, i) })"
                :title="t('blueprintEditor.switch.moveUp', { name: title(b, i) })"
                :data-testid="`switch-branch-${i}-up`"
                @click="move(i, i - 1)"
              >
                <AppIcon
                  name="up"
                  :size="13"
                />
              </button>
              <button
                type="button"
                class="bp-icon-button"
                :disabled="i === branches.length - 1"
                :aria-label="t('blueprintEditor.switch.moveDown', { name: title(b, i) })"
                :title="t('blueprintEditor.switch.moveDown', { name: title(b, i) })"
                :data-testid="`switch-branch-${i}-down`"
                @click="move(i, i + 1)"
              >
                <AppIcon
                  name="down"
                  :size="13"
                />
              </button>
              <button
                type="button"
                class="bp-icon-button"
                :aria-label="t('blueprintEditor.switch.remove', { name: title(b, i) })"
                :title="t('blueprintEditor.switch.remove', { name: title(b, i) })"
                :data-testid="`switch-branch-${i}-remove`"
                @click="remove(i)"
              >
                <AppIcon
                  name="trash"
                  :size="13"
                />
              </button>
            </span>
          </div>
          <FieldIssues :codes="at(`branches/${i}`).concat(at(`branches/${i}/id`))" />
          <label class="rg-field">
            <span class="label">{{ t('blueprintEditor.switch.name') }}<span class="hint"> · {{ t('blueprintEditor.ref.optional') }}</span></span>
            <input
              class="rg-input"
              :value="b.name"
              :maxlength="nameMax"
              :disabled="readonly"
              :placeholder="b.expr || t('blueprintEditor.switch.namePlaceholder')"
              autocomplete="off"
              :aria-invalid="at(`branches/${i}/name`).length > 0"
              :data-testid="`switch-branch-${i}-name`"
              @input="edit(i, { name: ($event.target as HTMLInputElement).value })"
            >
            <FieldIssues :codes="at(`branches/${i}/name`)" />
          </label>
          <div class="rg-field">
            <span
              :id="`${uid}-${b.id}-expr`"
              class="label"
            >{{ t('blueprintEditor.switch.expr') }}</span>
            <ExprInput
              :model-value="b.expr"
              :scope="fullScope"
              :errors="at(`branches/${i}/expr`)"
              :warnings="warnAt(`branches/${i}/expr`)"
              :readonly="readonly"
              :invalid="at(`branches/${i}/expr`).length > 0"
              :labelledby="`${uid}-${b.id}-expr`"
              :data-testid="`switch-branch-${i}-expr`"
              @update:model-value="(v: string) => edit(i, { expr: v })"
            />
            <FieldIssues
              :codes="at(`branches/${i}/expr`)"
              :source="b.expr"
            />
            <ul
              v-if="warnAt(`branches/${i}/expr`).length"
              class="bp-warnings"
              :data-testid="`switch-branch-${i}-warnings`"
            >
              <li
                v-for="(w, k) in warnAt(`branches/${i}/expr`)"
                :key="k"
              >
                <AppIcon
                  name="warn"
                  :size="12"
                />{{ issueText.warning(w) }}<code
                  v-if="sliceOf(w, b.expr)"
                  class="mono"
                >{{ sliceOf(w, b.expr) }}</code>
              </li>
            </ul>
          </div>
          <span
            class="hint bp-branch-id mono"
            :title="t('blueprintEditor.switch.idHint')"
          >{{ t('blueprintEditor.switch.id', { id: b.id }) }}</span>
        </li>
      </ol>
      <div
        class="bp-branch-else"
        data-testid="switch-else"
      >
        <AppIcon
          name="arrow"
          :size="12"
        />
        <span>{{ t('blueprintEditor.switch.else') }}</span>
      </div>
      <NButton
        v-if="!readonly"
        size="small"
        class="rg-subtle bp-add"
        :disabled="full"
        :title="full ? t('blueprintEditor.switch.full', { n: limit }) : undefined"
        data-testid="switch-add"
        @click="add"
      >
        <AppIcon
          name="plus"
          :size="13"
        />{{ t('blueprintEditor.switch.add') }}
      </NButton>
    </div>
  </div>
</template>

<style scoped>
.bp-switch-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.bp-switch-list {
  display: grid;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.bp-branch {
  transition: border-color 0.14s, opacity 0.14s, box-shadow 0.14s;
}
.bp-branch.flagged {
  border-color: color-mix(in srgb, var(--red) 40%, var(--edge));
}
.bp-branch.dragging {
  opacity: 0.45;
}
.bp-branch.over {
  border-color: var(--violet);
  box-shadow: 0 -2px 0 var(--violet);
}
.bp-question-head {
  float: none;
}
.bp-branch-grip {
  display: inline-grid;
  flex: none;
  place-items: center;
  width: 18px;
  height: 22px;
  color: var(--muted);
  cursor: grab;
}
.bp-branch-grip:active {
  cursor: grabbing;
}
.bp-branch-order {
  display: inline-grid;
  flex: none;
  place-items: center;
  min-width: 18px;
  height: 18px;
  padding: 0 4px;
  border-radius: 3px;
  background: color-mix(in srgb, var(--violet) 14%, var(--surface));
  color: var(--violet);
  font-size: 10px;
  font-weight: 650;
}
.bp-branch-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  color: var(--ink);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.bp-branch-tools {
  display: inline-flex;
  flex: none;
  gap: 2px;
}
.bp-branch-id {
  justify-self: end;
  font-size: 10px;
}
.bp-branch-else {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 7px 9px;
  border: 1px dashed var(--edge-strong);
  border-radius: 6px;
  color: var(--muted);
  font-size: 11.5px;
}
@media (prefers-reduced-motion: reduce) {
  .bp-branch {
    transition: none;
  }
}
</style>
