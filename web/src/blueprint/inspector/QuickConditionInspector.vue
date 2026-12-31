<script setup lang="ts">
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import type { BlueprintOptions } from '../../api/gen/types.gen'
import AppIcon from '../../components/AppIcon.vue'
import { fieldIssues, type Issue } from '../issues'
import { quickItems, quickTicked, type QuickConfig } from '../macro'
import FieldIssues from './FieldIssues.vue'

const props = defineProps<{
  config: QuickConfig
  options?: BlueprintOptions | null
  event?: string
  issues?: Issue[]
  readonly?: boolean
}>()
const emit = defineEmits<{ update: [config: QuickConfig] }>()
const i18n = useI18n()
const { t } = i18n
const uid = useId()

const items = computed(() => quickItems(props.options?.events, props.event))
const ticked = computed(() => new Set(quickTicked(props.config)))
const known = computed(() => new Set(items.value.map((i) => i.key)))
// 勾着、但这条执行线的事件没有这一项：多半是改接到了别的事件线上，检查报 not_applicable
const strays = computed(() => (props.event ? [...ticked.value].filter((k) => !known.value.has(k)) : []))
const itemName = (k: string) => (i18n.te(`blueprintTerms.quick.${k}`) ? t(`blueprintTerms.quick.${k}`) : k)
const at = (key: string) => fieldIssues(props.issues, `config/${key}`)

// 等价表达式只是给人看的，判断在后端；含 || 的项加括号，和 && 连起来才不变义
const equivalent = computed(() => {
  const parts = items.value.filter((i) => ticked.value.has(i.key)).map((i) => (i.expr.includes('||') ? `(${i.expr})` : i.expr))
  return parts.length ? parts.join(' && ') : 'true'
})

function set(key: string, on: boolean) {
  const next: QuickConfig = { ...props.config }
  if (on) next[key] = true
  else {
    // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
    delete next[key]
  }
  emit('update', next)
}
</script>

<template>
  <div class="bp-fields">
    <p
      v-if="!event"
      class="muted bp-note"
      data-testid="quick-no-event"
    >
      {{ t('blueprintEditor.quick.noEvent') }}
    </p>
    <template v-else>
      <fieldset class="rg-field bp-quick">
        <legend
          :id="`${uid}-items`"
          class="label"
        >
          {{ t('blueprintEditor.quick.items', { event: t(`blueprintTerms.event.${event}`) }) }}
        </legend>
        <p
          v-if="!items.length"
          class="muted bp-note"
          data-testid="quick-no-items"
        >
          {{ t('blueprintEditor.quick.noItems') }}
        </p>
        <label
          v-for="item in items"
          :key="item.key"
          class="bp-quick-item"
          :class="{ on: ticked.has(item.key) }"
          :data-testid="`quick-item-${item.key}`"
        >
          <input
            type="checkbox"
            :checked="ticked.has(item.key)"
            :disabled="readonly"
            :aria-describedby="`${uid}-${item.key}-expr`"
            :data-testid="`quick-item-${item.key}-check`"
            @change="set(item.key, ($event.target as HTMLInputElement).checked)"
          >
          <span class="bp-quick-text">
            <span class="bp-quick-name">{{ itemName(item.key) }}</span>
            <code
              :id="`${uid}-${item.key}-expr`"
              class="mono bp-quick-expr"
              :data-testid="`quick-item-${item.key}-expr`"
            >{{ item.expr }}</code>
            <FieldIssues :codes="at(item.key)" />
          </span>
        </label>
      </fieldset>

      <div
        v-if="strays.length"
        class="bp-quick-strays"
        role="group"
        :aria-labelledby="`${uid}-strays`"
        data-testid="quick-strays"
      >
        <span
          :id="`${uid}-strays`"
          class="label"
        >{{ t('blueprintEditor.quick.strays') }}</span>
        <span class="hint">{{ t('blueprintEditor.quick.straysHint', { event: t(`blueprintTerms.event.${event}`) }) }}</span>
        <div
          v-for="k in strays"
          :key="k"
          class="bp-quick-stray"
          :data-testid="`quick-stray-${k}`"
        >
          <AppIcon
            name="warn"
            :size="12"
          />
          <span class="bp-quick-name">{{ itemName(k) }}</span>
          <NButton
            v-if="!readonly"
            size="tiny"
            class="rg-subtle"
            :data-testid="`quick-stray-${k}-remove`"
            @click="set(k, false)"
          >
            {{ t('blueprintEditor.quick.untick') }}
          </NButton>
          <FieldIssues
            class="bp-quick-stray-issue"
            :codes="at(k)"
          />
        </div>
      </div>

      <div class="rg-field">
        <span class="label">{{ t('blueprintEditor.quick.equivalent') }}</span>
        <code
          class="mono bp-quick-equivalent"
          data-testid="quick-expr"
        >{{ equivalent }}</code>
        <span class="hint">{{ t('blueprintEditor.quick.equivalentHint') }}</span>
      </div>
    </template>
  </div>
</template>

<style scoped>
.bp-quick {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  border: 0;
}
.bp-quick-item {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 8px 9px;
  border: 1px solid var(--edge);
  border-radius: 6px;
  background: var(--surface-2);
  cursor: pointer;
  transition: border-color 0.14s, background-color 0.14s;
}
.bp-quick-item.on {
  border-color: color-mix(in srgb, var(--violet) 45%, var(--edge));
  background: color-mix(in srgb, var(--violet) 7%, var(--surface-2));
}
.bp-quick-item input {
  flex: none;
  margin-top: 2px;
  accent-color: var(--violet);
}
.bp-quick-text {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.bp-quick-name {
  color: var(--ink);
  font-size: 12.5px;
  font-weight: 600;
}
.bp-quick-expr {
  color: var(--muted);
  font-size: 10.5px;
  overflow-wrap: anywhere;
}
.bp-quick-strays {
  display: grid;
  gap: 5px;
  padding: 8px 9px;
  border: 1px dashed color-mix(in srgb, var(--red) 45%, var(--edge));
  border-radius: 6px;
}
.bp-quick-stray {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  color: var(--red);
}
.bp-quick-stray .bp-quick-name {
  flex: 1;
  color: var(--ink);
  text-decoration: line-through;
  text-decoration-color: color-mix(in srgb, var(--red) 60%, transparent);
}
.bp-quick-stray-issue {
  flex-basis: 100%;
}
.bp-quick-equivalent {
  display: block;
  padding: 7px 9px;
  border-radius: 4px;
  background: var(--code-bg, var(--surface-2));
  color: var(--ink);
  font-size: 11px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
@media (prefers-reduced-motion: reduce) {
  .bp-quick-item {
    transition: none;
  }
}
</style>
