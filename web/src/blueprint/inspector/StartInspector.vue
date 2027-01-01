<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import type { BlueprintOptions } from '../../api/gen/types.gen'
import AppIcon from '../../components/AppIcon.vue'
import SegControl from '../../components/SegControl.vue'
import type { SourceConfig } from '../config'
import { fieldIssues, issuesUnder, type Issue } from '../issues'
import { byRef, constOk, newInputId, plainLimits, plainTypes, scalarText, type InputType, type StartConfig, type StartInput } from '../sub'
import EventSourceInspector from './EventSourceInspector.vue'
import FieldIssues from './FieldIssues.vue'

type Event = StartConfig['event']

const props = defineProps<{
  config: StartConfig
  options: BlueprintOptions
  issues?: Issue[]
  warnings?: Issue[]
  readonly?: boolean
}>()
const emit = defineEmits<{ update: [config: StartConfig] }>()
const { t } = useI18n()

const inputs = computed(() => props.config.inputs ?? [])
const events = computed(() => props.options.events ?? [])
const limits = computed(() => plainLimits(props.options))
const types = computed(() => plainTypes(props.options))
const full = computed(() => limits.value.plain_inputs !== undefined && inputs.value.length >= limits.value.plain_inputs)
const at = (path: string) => fieldIssues(props.issues, `config/${path}`)
const invalid = (path: string) => at(path).length > 0
const typeName = (type: string | undefined) => (type ? t(`blueprintTerms.type.${type}`) : '')

function set(patch: Partial<StartConfig>) {
  emit('update', { ...props.config, ...patch })
}

// 材料增强的开关随事件种类变：只留新事件有的，已开的保留
function pickEvent(event: Event) {
  const fields = events.value.find((e) => e.event === event)?.config_fields ?? []
  const old = (props.config.enrich ?? {}) as Record<string, boolean | undefined>
  set({ event, enrich: Object.fromEntries(fields.map((f) => [f, !!old[f]])) })
}

function setInputs(next: StartInput[]) {
  set({ inputs: next })
}

function edit(i: number, patch: Partial<StartInput>) {
  setInputs(inputs.value.map((x, j) => (j === i ? { ...x, ...patch } : x)))
}

function setType(i: number, type: InputType) {
  const cur = inputs.value[i]
  const next: StartInput = { ...cur, type }
  // 消息 / 参与者不能有默认值；文字 / 数字 / 真假之间换了类型，旧默认值对不上也清掉，不转换
  if (byRef(type) || !constOk(type, cur.default)) delete next.default
  setInputs(inputs.value.map((x, j) => (j === i ? next : x)))
}

function setDefault(i: number, raw: string) {
  const cur = inputs.value[i]
  const next: StartInput = { ...cur }
  if (raw === '') delete next.default
  else if (cur.type === 'number') {
    const n = Number(raw)
    if (Number.isFinite(n)) next.default = n
  } else if (cur.type === 'bool') next.default = raw === 'true'
  else next.default = raw
  setInputs(inputs.value.map((x, j) => (j === i ? next : x)))
}

function add() {
  const n = inputs.value.length + 1
  setInputs([...inputs.value, { id: newInputId(inputs.value.map((x) => x.id)), name: t('blueprintEditor.start.newName', { n }), type: 'text', required: false, help: '' }])
}

function remove(i: number) {
  setInputs(inputs.value.filter((_, j) => j !== i))
}

function move(i: number, d: -1 | 1) {
  const j = i + d
  if (j < 0 || j >= inputs.value.length) return
  const next = [...inputs.value]
  ;[next[i], next[j]] = [next[j], next[i]]
  setInputs(next)
}

function defaultText(x: StartInput): string {
  return scalarText(x.default)
}

const enrichConfig = computed<SourceConfig>(() => ({ enrich: props.config.enrich }))
</script>

<template>
  <div class="bp-fields">
    <fieldset class="rg-field">
      <legend class="label">
        {{ t('blueprintEditor.start.event') }}
      </legend>
      <SegControl
        :model-value="config.event"
        :options="events.map((e) => ({ value: e.event as Event, label: t(`blueprintTerms.event.${e.event}`), testid: `start-event-${e.event}` }))"
        :aria-label="t('blueprintEditor.start.event')"
        :disabled="readonly"
        size="small"
        @update:model-value="pickEvent"
      />
      <span class="hint">{{ t('blueprintEditor.start.eventHint') }}</span>
      <FieldIssues :codes="at('event')" />
    </fieldset>

    <div
      class="bp-group bp-start-inputs"
      role="group"
      aria-labelledby="bp-start-inputs"
      data-testid="start-inputs"
    >
      <div class="bp-start-inputs-head">
        <span
          id="bp-start-inputs"
          class="label"
        >{{ t('blueprintEditor.start.inputs') }}</span>
        <span
          v-if="limits.plain_inputs !== undefined"
          class="bp-count mono"
          :class="{ full }"
          data-testid="start-inputs-count"
        >{{ inputs.length }} / {{ limits.plain_inputs }}</span>
      </div>
      <span class="hint">{{ t('blueprintEditor.start.inputsHint') }}</span>
      <FieldIssues :codes="issuesUnder(issues, 'config/inputs').filter((x) => x.path === 'config/inputs')" />
      <p
        v-if="!inputs.length"
        class="muted bp-note"
        data-testid="start-inputs-empty"
      >
        {{ t('blueprintEditor.start.noInputs') }}
      </p>
      <fieldset
        v-for="(x, i) in inputs"
        :key="x.id ?? i"
        class="bp-question"
        :data-testid="`start-input-${i}`"
      >
        <legend class="bp-question-head">
          <span class="bp-start-input-title">
            <code class="mono">{{ `input.${x.name || '…'}` }}</code>
            <span class="badge compact">{{ typeName(x.type) }}</span>
          </span>
          <span
            v-if="!readonly"
            class="bp-start-input-tools"
          >
            <button
              type="button"
              class="bp-icon-button"
              :disabled="i === 0"
              :aria-label="t('blueprintEditor.start.moveUp', { n: i + 1 })"
              :title="t('blueprintEditor.start.moveUp', { n: i + 1 })"
              :data-testid="`start-input-${i}-up`"
              @click="move(i, -1)"
            >
              <AppIcon
                name="up"
                :size="13"
              />
            </button>
            <button
              type="button"
              class="bp-icon-button"
              :disabled="i === inputs.length - 1"
              :aria-label="t('blueprintEditor.start.moveDown', { n: i + 1 })"
              :title="t('blueprintEditor.start.moveDown', { n: i + 1 })"
              :data-testid="`start-input-${i}-down`"
              @click="move(i, 1)"
            >
              <AppIcon
                name="down"
                :size="13"
              />
            </button>
            <button
              type="button"
              class="bp-icon-button"
              :aria-label="t('blueprintEditor.start.remove', { n: i + 1 })"
              :title="t('blueprintEditor.start.remove', { n: i + 1 })"
              :data-testid="`start-input-${i}-remove`"
              @click="remove(i)"
            >
              <AppIcon
                name="trash"
                :size="13"
              />
            </button>
          </span>
        </legend>
        <FieldIssues :codes="at(`inputs/${i}`).concat(at(`inputs/${i}/id`))" />
        <label class="rg-field">
          <span class="label">{{ t('blueprintEditor.start.name') }}</span>
          <input
            class="rg-input mono"
            :value="x.name ?? ''"
            :maxlength="limits.plain_input_name"
            :disabled="readonly"
            spellcheck="false"
            autocomplete="off"
            :aria-invalid="invalid(`inputs/${i}/name`)"
            :data-testid="`start-input-${i}-name`"
            @input="edit(i, { name: ($event.target as HTMLInputElement).value })"
          >
          <span class="hint">{{ t('blueprintEditor.start.nameHint') }}</span>
          <FieldIssues :codes="at(`inputs/${i}/name`)" />
        </label>
        <div class="bp-start-input-row">
          <label class="rg-field">
            <span class="label">{{ t('blueprintEditor.start.type') }}</span>
            <select
              class="rg-input"
              :value="x.type"
              :disabled="readonly"
              :aria-invalid="invalid(`inputs/${i}/type`)"
              :data-testid="`start-input-${i}-type`"
              @change="setType(i, ($event.target as HTMLSelectElement).value as InputType)"
            >
              <option
                v-for="ty in types"
                :key="ty"
                :value="ty"
              >
                {{ typeName(ty) }}
              </option>
            </select>
            <FieldIssues :codes="at(`inputs/${i}/type`)" />
          </label>
          <label class="rg-toggle bp-start-required">
            <input
              type="checkbox"
              :checked="!!x.required"
              :disabled="readonly"
              :data-testid="`start-input-${i}-required`"
              @change="edit(i, { required: ($event.target as HTMLInputElement).checked })"
            >
            <span>{{ t('blueprintEditor.start.required') }}</span>
          </label>
        </div>
        <FieldIssues :codes="at(`inputs/${i}/required`)" />
        <label
          v-if="!byRef(x.type)"
          class="rg-field"
        >
          <span class="label">{{ t('blueprintEditor.start.default') }}</span>
          <select
            v-if="x.type === 'bool'"
            class="rg-input"
            :value="defaultText(x)"
            :disabled="readonly"
            :aria-invalid="invalid(`inputs/${i}/default`)"
            :data-testid="`start-input-${i}-default`"
            @change="setDefault(i, ($event.target as HTMLSelectElement).value)"
          >
            <option value="">
              {{ t('blueprintEditor.start.noDefault') }}
            </option>
            <option value="true">
              {{ t('blueprintEditor.call.true') }}
            </option>
            <option value="false">
              {{ t('blueprintEditor.call.false') }}
            </option>
          </select>
          <input
            v-else
            class="rg-input"
            :class="{ mono: x.type === 'number' }"
            :type="x.type === 'number' ? 'number' : 'text'"
            :value="defaultText(x)"
            :maxlength="x.type === 'text' ? limits.text_const : undefined"
            :disabled="readonly"
            :placeholder="t('blueprintEditor.start.noDefault')"
            :aria-invalid="invalid(`inputs/${i}/default`)"
            :data-testid="`start-input-${i}-default`"
            @input="setDefault(i, ($event.target as HTMLInputElement).value)"
          >
          <span class="hint">{{ x.required ? t('blueprintEditor.start.defaultRequired') : t('blueprintEditor.start.defaultHint') }}</span>
          <FieldIssues :codes="at(`inputs/${i}/default`)" />
        </label>
        <p
          v-else
          class="hint"
          :data-testid="`start-input-${i}-no-default`"
        >
          {{ t('blueprintEditor.start.refNoDefault') }}
        </p>
        <label class="rg-field">
          <span class="label">{{ t('blueprintEditor.start.help') }}</span>
          <input
            class="rg-input"
            :value="x.help ?? ''"
            :maxlength="limits.plain_input_help"
            :disabled="readonly"
            :aria-invalid="invalid(`inputs/${i}/help`)"
            :data-testid="`start-input-${i}-help`"
            @input="edit(i, { help: ($event.target as HTMLInputElement).value })"
          >
          <FieldIssues :codes="at(`inputs/${i}/help`)" />
        </label>
      </fieldset>
      <NButton
        v-if="!readonly && !full"
        size="small"
        class="rg-subtle bp-add"
        data-testid="start-add-input"
        @click="add"
      >
        <AppIcon
          name="plus"
          :size="13"
        />{{ t('blueprintEditor.start.add') }}
      </NButton>
    </div>

    <EventSourceInspector
      :event="config.event"
      :config="enrichConfig"
      :events="options.events"
      :grants="options.grants"
      :issues="issues"
      :warnings="warnings"
      :readonly="readonly"
      @update="(c) => set({ enrich: c.enrich })"
    />
  </div>
</template>

<style scoped>
.bp-start-inputs-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.bp-start-input-title {
  display: inline-flex;
  flex: 1;
  align-items: center;
  gap: 6px;
  min-width: 0;
  overflow: hidden;
  color: var(--ink);
  white-space: nowrap;
}
.bp-start-input-title code {
  overflow: hidden;
  text-overflow: ellipsis;
}
.bp-start-input-tools {
  display: inline-flex;
  flex: none;
  gap: 2px;
}
.bp-start-input-row {
  display: flex;
  align-items: flex-end;
  gap: 10px;
}
.bp-start-input-row > .rg-field {
  flex: 1;
  min-width: 0;
}
.bp-start-required {
  flex: none;
  padding-bottom: 7px;
  font-size: 12px;
}
</style>
