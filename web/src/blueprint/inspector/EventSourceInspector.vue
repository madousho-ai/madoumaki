<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BlueprintEvent, GrantSet } from '../../api/gen/types.gen'
import type { Enrich, SourceConfig } from '../config'
import { fieldIssues, type Issue } from '../issues'
import AppIcon from '../../components/AppIcon.vue'
import FieldIssues from './FieldIssues.vue'

type Flag = keyof Enrich
type Switch = { key: Flag; label: string; hint?: string; value: boolean; granted: boolean; idle: boolean; warnings: Issue[]; set: (v: boolean) => void }

// 消息源的事件种类就是它的节点 ID，配置里不存
const props = defineProps<{
  event: string
  config: SourceConfig
  events?: BlueprintEvent[] | null
  grants?: GrantSet | null
  issues?: Issue[]
  warnings?: Issue[]
  readonly?: boolean
}>()
const emit = defineEmits<{ update: [config: SourceConfig] }>()
const FLAGS: Flag[] = ['references', 'public_pages', 'images', 'personal_channel']

const i18n = useI18n()

const { t } = i18n

const te = (key: string) => i18n.te(key)

const fields = computed(() => props.events?.find((e) => e.event === props.event)?.config_fields ?? [])

const text = (key: string) => `blueprintEditor.source.${key}`
const camel = (field: string) => field.replace(/_(\w)/g, (_, c: string) => c.toUpperCase())
const path = (key: Flag) => `config/enrich/${key}`

function flag(key: Flag): Switch {
  const name = camel(key)
  return {
    key,
    label: t(text(name)),
    hint: te(text(`${name}Hint`)) ? t(text(`${name}Hint`)) : undefined,
    value: !!props.config.enrich?.[key],
    granted: !props.grants || props.grants[key],
    idle: key === 'public_pages' && !props.config.enrich?.references,
    warnings: fieldIssues(props.warnings, path(key)).filter((w) => w.code === 'not_granted'),
    set: (v) => { emit('update', { ...props.config, enrich: { ...props.config.enrich, [key]: v } }); },
  }
}

const enrich = computed(() => fields.value.filter((f): f is Flag => (FLAGS as string[]).includes(f)).map(flag))
</script>

<template>
  <div class="bp-fields">
    <p
      v-if="event === 'member_join'"
      class="rg-fieldset-warn"
      role="note"
      data-testid="member-join-hint"
    >
      <AppIcon
        name="warn"
        :size="12"
      />{{ t('blueprintEditor.memberJoinHint') }}
    </p>
    <p
      v-if="event === 'join_request'"
      class="hint"
      data-testid="source-join-request-hint"
    >
      {{ t('blueprintEditor.source.joinRequestHint') }}
    </p>
    <div
      v-if="enrich.length"
      class="bp-group bp-enrich"
      role="group"
      aria-labelledby="bp-source-enrich"
      data-testid="source-enrich"
    >
      <span
        id="bp-source-enrich"
        class="label"
      >{{ t('blueprintEditor.source.enrich') }}</span>
      <div
        v-for="s in enrich"
        :key="s.key"
        class="bp-switch-row"
        :class="{ 'is-idle': s.idle }"
        :data-testid="`enrich-row-${s.key}`"
      >
        <label class="rg-toggle bp-switch">
          <input
            type="checkbox"
            role="switch"
            class="rg-switch"
            :checked="s.value"
            :disabled="readonly || ((!s.granted || s.idle) && !s.value)"
            :data-testid="`source-${s.key}`"
            @change="s.set(($event.target as HTMLInputElement).checked)"
          >
          <span>{{ s.label }}</span>
          <span
            v-if="!s.granted"
            class="badge compact tone-warning bp-grant"
            :data-testid="`grant-${s.key}`"
          >
            <AppIcon
              name="lock"
              :size="10"
            />{{ t('blueprintEditor.source.needsGrant') }}
          </span>
        </label>
        <span
          v-if="s.idle"
          class="hint bp-needs"
          data-testid="needs-references"
        >{{ t('blueprintEditor.source.needsReferences') }}</span>
        <span
          v-if="s.hint"
          class="hint"
        >{{ s.hint }}</span>
        <p
          v-for="(w, i) in s.warnings"
          :key="i"
          class="rg-fieldset-warn"
          role="status"
          :data-testid="`not-granted-${s.key}`"
        >
          <AppIcon
            name="warn"
            :size="12"
          />{{ t('blueprintEditor.source.notGranted') }}
        </p>
        <FieldIssues :codes="fieldIssues(issues, path(s.key))" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.bp-enrich {
  gap: 9px;
  padding-top: 11px;
  border-top: 1px solid var(--edge);
}
.bp-grant {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  margin-left: auto;
  white-space: nowrap;
}
.bp-switch-row.is-idle .bp-switch > span:not(.bp-grant) {
  color: var(--muted);
}
.bp-switch-row.is-idle .rg-switch {
  opacity: 0.55;
}
.bp-needs {
  display: flex;
  align-items: center;
  gap: 5px;
}
.bp-needs::before {
  content: '';
  flex: none;
  width: 10px;
  height: 7px;
  margin-top: -3px;
  border-bottom: 1.5px solid var(--edge-strong);
  border-left: 1.5px solid var(--edge-strong);
  border-bottom-left-radius: 3px;
}
</style>
