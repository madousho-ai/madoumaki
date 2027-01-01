<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BlueprintEvent, BlueprintOptions } from '../api/gen/types.gen'
import AppIcon from '../components/AppIcon.vue'
import ExprInput from './ExprInput.vue'
import { completeRef, isRefPath, refScope, type Scope } from './expr/complete'
import type { Issue } from './issues'
import { useIssueText } from './text'

const props = defineProps<{
  modelValue: string
  event?: string
  events?: readonly BlueprintEvent[] | null
  scope?: Scope
  type?: string
  typeGroups?: BlueprintOptions['type_groups']
  errors?: Issue[]
  warnings?: Issue[]
  readonly?: boolean
  labelledby?: string
  describedby?: string
  testid?: string
}>()
// 只在写法合法或清空时往外交值；写到一半的不合法写法只留在输入框里
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useI18n()

const draft = ref(props.modelValue)
watch(
  () => props.modelValue,
  (v) => {
    if (v !== draft.value) draft.value = v
  },
)

const vars = computed(() => props.events?.find((e) => e.event === props.event)?.vars)
const completions = computed(() => refScope(vars.value, props.scope))
const completer = (text: string, pos: number) => completeRef(text, pos, { vars: vars.value ?? [], scope: props.scope, want: props.type, groups: props.typeGroups })
const malformed = computed(() => draft.value !== '' && !isRefPath(draft.value))
const issueText = useIssueText()
// 输入框只能在字符区间上标提示；没有区间的（例如 maybe_nil：引用整个可能是空）写在下面，页面的通用列表就不再重复列
const loose = computed(() => (props.warnings ?? []).filter((w) => w.from === undefined || w.to === undefined))

function onInput(v: string) {
  draft.value = v
  if (v === '' || (isRefPath(v) && v !== props.modelValue)) emit('update:modelValue', v)
}
</script>

<template>
  <div
    class="bp-ref-input"
    :data-testid="testid"
  >
    <ExprInput
      :model-value="draft"
      single
      :scope="completions"
      :completer="completer"
      :errors="errors"
      :warnings="warnings"
      :readonly="readonly"
      :invalid="malformed || !!errors?.length"
      :labelledby="labelledby"
      :describedby="describedby"
      @update:model-value="onInput"
    />
    <p
      v-if="malformed && !readonly"
      class="error bp-ref-malformed"
      data-testid="ref-malformed"
    >
      {{ t('blueprintEditor.ref.malformed') }}
    </p>
    <ul
      v-if="loose.length"
      class="bp-warnings bp-ref-warnings"
      :data-testid="testid ? `${testid}-warnings` : 'ref-warnings'"
    >
      <li
        v-for="(w, i) in loose"
        :key="i"
        :data-issue-path="w.path"
      >
        <AppIcon
          name="warn"
          :size="12"
        />{{ issueText.warning(w) }}
      </li>
    </ul>
  </div>
</template>

<style scoped>
.bp-ref-warnings {
  margin-top: 4px;
}
.bp-ref-malformed {
  margin: 4px 0 0;
  font-size: 12px;
}
</style>
