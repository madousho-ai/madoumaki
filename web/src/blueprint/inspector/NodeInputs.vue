<script lang="ts">
export type NodeInputValues = Record<string, { ref?: string; const?: unknown }>
</script>

<script setup lang="ts">
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BlueprintOptions } from '../../api/gen/types.gen'
import type { Scope } from '../expr/complete'
import { fieldIssues, type Issue } from '../issues'
import RefInput from '../RefInput.vue'
import { usePortText } from '../text'
import FieldIssues from './FieldIssues.vue'

const props = defineProps<{
  kind: string
  options?: BlueprintOptions | null
  inputs?: NodeInputValues
  event?: string
  scope?: Scope
  issues?: Issue[]
  warnings?: Issue[]
  readonly?: boolean
}>()
const emit = defineEmits<{ 'update-inputs': [inputs: NodeInputValues] }>()
const { t } = useI18n()
const portText = usePortText()
const id = useId()

const ports = computed(() => (props.options?.node_kinds?.find((k) => k.kind === props.kind)?.ports ?? []).filter((p) => p.kind === 'data_in'))
const typeName = (type: string | undefined) => (type ? t(`blueprintTerms.type.${type}`) : '')

function set(name: string, ref: string) {
  const next: NodeInputValues = { ...(props.inputs ?? {}) }
  if (ref === '') {
    // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
    delete next[name]
  } else next[name] = { ref }
  emit('update-inputs', next)
}
</script>

<template>
  <div
    v-if="ports.length"
    class="bp-node-inputs"
    data-testid="node-inputs"
  >
    <div
      v-for="p in ports"
      :key="p.name"
      class="rg-field"
      :data-testid="`node-input-${p.name}`"
    >
      <span
        :id="`${id}-${p.name}`"
        class="label"
      >
        {{ portText.name(p.name) }}
        <span class="hint">{{ typeName(p.type) }}{{ p.required ? '' : ` · ${t('blueprintEditor.ref.optional')}` }}</span>
      </span>
      <RefInput
        :model-value="inputs?.[p.name]?.ref ?? ''"
        :event="event"
        :events="options?.events"
        :scope="scope"
        :type="p.type"
        :type-groups="options?.type_groups"
        :errors="fieldIssues(issues, `inputs/${p.name}`)"
        :warnings="fieldIssues(warnings, `inputs/${p.name}`)"
        :readonly="readonly"
        :labelledby="`${id}-${p.name}`"
        :testid="`ref-${p.name}`"
        @update:model-value="(v) => set(p.name, v)"
      />
      <FieldIssues :codes="fieldIssues(issues, `inputs/${p.name}`)" />
    </div>
  </div>
</template>
