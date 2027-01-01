<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import { setBlueprintBypass } from '../../api/gen/sdk.gen'
import type { BlueprintOptions } from '../../api/gen/types.gen'
import { statusOf, unwrap } from '../../api/result'
import AppIcon from '../../components/AppIcon.vue'
import { applySwitch } from '../../composables/switchRevert'
import type { Scope } from '../expr/complete'
import { fieldIssues, type Issue } from '../issues'
import { callInputs } from '../ports'
import RefInput from '../RefInput.vue'
import { byRef, folderGroups, plainLimits, scalarText, startEvent, type CallConfig } from '../sub'
import { MAIN_KEY, startInputs, useWorkspaceStore, type WorkspaceBlueprint } from '../workspace'
import FieldIssues from './FieldIssues.vue'
import type { NodeInputValues } from './NodeInputs.vue'

const props = defineProps<{
  nodeId: string
  config: CallConfig
  inputs?: NodeInputValues
  options: BlueprintOptions
  event?: string
  scope?: Scope
  issues?: Issue[]
  warnings?: Issue[]
  readonly?: boolean
}>()
const emit = defineEmits<{ update: [config: CallConfig]; 'update-inputs': [inputs: NodeInputValues]; open: [key: string] }>()
const { t } = useI18n()
const ws = useWorkspaceStore()
const uid = useId()

const callee = computed(() => props.config.blueprint)
const target = computed(() => (callee.value ? ws.view[callee.value] : undefined))
// 子蓝图多了也好找：有文件夹时按文件夹分组，和左边的树同一个顺序
const groups = computed(() => {
  const hasFolders = Object.keys(ws.folders).length > 0
  return folderGroups(ws.view, ws.folders, MAIN_KEY)
    .filter((g) => g.subs.length && (hasFolders || g.key === null))
    .map((g) => ({ ...g, heading: hasFolders }))
})
const declared = computed(() => new Map((startInputs(target.value?.graph) ?? []).map((i) => [i.id ?? '', i])))
const ports = computed(() =>
  callInputs(ws.view, { config: props.config, inputs: props.inputs }).map((p) => {
    const d = declared.value.get(p.name)
    return { ...p, label: d?.name || p.name, help: d?.help ?? '', fallback: d?.default }
  }),
)
const calleeEvent = computed(() => startEvent(target.value?.graph))

const at = (path: string) => fieldIssues(props.issues, path)
const textMax = computed(() => plainLimits(props.options).text_const)
const typeName = (type: string | undefined) => (type ? t(`blueprintTerms.type.${type}`) : '')

function setValue(id: string, v: { ref?: string; const?: unknown } | null) {
  const next: NodeInputValues = { ...(props.inputs ?? {}) }
  if (v === null) {
    // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
    delete next[id]
  } else next[id] = v
  emit('update-inputs', next)
}

function setRef(id: string, ref: string) {
  setValue(id, ref === '' ? null : { ref })
}

function setConst(id: string, type: string | undefined, raw: string) {
  if (raw === '') setValue(id, null)
  else if (type === 'number') {
    // 解析不了的数字原样存下，让 mismatch 标红，而不是悄悄丢掉
    const n = Number(raw)
    setValue(id, Number.isFinite(n) ? { const: n } : { const: raw })
  } else if (type === 'bool') setValue(id, { const: raw === 'true' })
  else setValue(id, { const: raw })
}

function constText(id: string): string {
  return scalarText(props.inputs?.[id]?.const)
}

function placeholder(p: { required?: boolean; fallback?: unknown; type?: string }): string {
  if (p.required) return ''
  if (p.fallback === undefined || p.fallback === null) return t('blueprintEditor.call.emptyWhenUnset')
  const shown = p.type === 'bool' ? t(p.fallback ? 'blueprintEditor.call.true' : 'blueprintEditor.call.false') : scalarText(p.fallback)
  return t('blueprintEditor.call.defaultIs', { value: shown })
}

// 直通只认 head 提交里主蓝图上的调用节点，不在里面的会 404。工作区只取了基础提交的图：
// 基础就是 head 时判断是准的；基础比 head 旧时也按基础判断，判错了靠 404 → bypassGone 兜底
const committedNode = computed(() => {
  if (!ws.head) return false
  const graph = (ws.committed[MAIN_KEY] as WorkspaceBlueprint | undefined)?.graph
  return (graph?.nodes ?? []).some((n) => n.id === props.nodeId && n.kind === 'call_blueprint')
})
const bypassed = computed(() => !!ws.list?.bypasses?.includes(props.nodeId))
const busy = ref(false)
const bypassError = ref<string | null>(null)

async function setBypass(on: boolean) {
  const groupId = ws.groupId
  if (groupId === null || busy.value) return
  busy.value = true
  bypassError.value = null
  try {
    const r = unwrap(await setBlueprintBypass({ path: { group_id: groupId, node_id: props.nodeId }, body: { bypass: on } }))
    ws.setBypass(props.nodeId, r.bypass)
  } catch (err) {
    const status = statusOf(err)
    bypassError.value = status === 404 ? t('blueprintEditor.call.bypassGone') : status === 503 ? t('common.unavailable') : t('blueprintEditor.call.bypassFailed')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="bp-fields">
    <label class="rg-field">
      <span class="label">{{ t('blueprintEditor.call.blueprint') }}</span>
      <select
        class="rg-input"
        :value="callee ?? ''"
        :disabled="readonly"
        :aria-invalid="at('config/blueprint').length > 0"
        data-testid="call-blueprint"
        @change="emit('update', { ...config, blueprint: ($event.target as HTMLSelectElement).value })"
      >
        <option
          v-if="!target"
          :value="callee ?? ''"
          disabled
        >
          {{ callee ? t('blueprintNode.call.missing', { key: callee }) : t('blueprintNode.call.none') }}
        </option>
        <template
          v-for="g in groups"
          :key="g.key ?? ''"
        >
          <optgroup
            v-if="g.heading"
            :label="g.key !== null ? g.name : t('blueprintTree.unfiled')"
          >
            <option
              v-for="s in g.subs"
              :key="s.key"
              :value="s.key"
            >
              {{ s.name }}
            </option>
          </optgroup>
          <template v-else>
            <option
              v-for="s in g.subs"
              :key="s.key"
              :value="s.key"
            >
              {{ s.name }}
            </option>
          </template>
        </template>
      </select>
      <span
        v-if="calleeEvent"
        class="hint"
        data-testid="call-event"
      >{{ t('blueprintEditor.call.event', { event: t(`blueprintTerms.event.${calleeEvent}`) }) }}</span>
      <FieldIssues :codes="at('config/blueprint')" />
    </label>
    <NButton
      size="small"
      class="rg-subtle bp-call-open"
      :disabled="!target"
      data-testid="call-open"
      @click="emit('open', callee)"
    >
      <AppIcon
        name="external"
        :size="13"
      />{{ t('blueprintEditor.call.open') }}
    </NButton>

    <div
      class="bp-group"
      role="group"
      :aria-labelledby="`${uid}-inputs`"
      data-testid="call-inputs"
    >
      <span
        :id="`${uid}-inputs`"
        class="label"
      >{{ t('blueprintEditor.call.inputs') }}</span>
      <p
        v-if="!ports.length"
        class="muted bp-note"
        data-testid="call-inputs-empty"
      >
        {{ target ? t('blueprintEditor.call.noInputs') : t('blueprintEditor.call.noTarget') }}
      </p>
      <div
        v-for="p in ports"
        :key="p.name"
        class="rg-field"
        :data-testid="`call-input-${p.name}`"
      >
        <span
          :id="`${uid}-${p.name}`"
          class="label"
        >
          {{ p.label }}
          <span class="hint">{{ typeName(p.type) }}{{ p.required ? '' : ` · ${t('blueprintEditor.ref.optional')}` }}</span>
        </span>
        <RefInput
          v-if="byRef(p.type)"
          :model-value="inputs?.[p.name]?.ref ?? ''"
          :event="event"
          :events="options.events"
          :scope="scope"
          :type="p.type"
          :type-groups="options.type_groups"
          :errors="at(`inputs/${p.name}`)"
          :warnings="fieldIssues(warnings, `inputs/${p.name}`)"
          :readonly="readonly"
          :labelledby="`${uid}-${p.name}`"
          :testid="`call-ref-${p.name}`"
          @update:model-value="(v) => setRef(p.name, v)"
        />
        <select
          v-else-if="p.type === 'bool'"
          class="rg-input"
          :value="constText(p.name)"
          :disabled="readonly"
          :aria-labelledby="`${uid}-${p.name}`"
          :aria-invalid="!!p.mismatch || at(`inputs/${p.name}`).length > 0"
          :data-testid="`call-const-${p.name}`"
          @change="setConst(p.name, p.type, ($event.target as HTMLSelectElement).value)"
        >
          <option value="">
            {{ placeholder(p) || t('blueprintEditor.call.unset') }}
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
          :class="{ mono: p.type === 'number' }"
          :type="p.type === 'number' ? 'number' : 'text'"
          :value="constText(p.name)"
          :maxlength="p.type === 'text' ? textMax : undefined"
          :placeholder="placeholder(p)"
          :disabled="readonly"
          :aria-labelledby="`${uid}-${p.name}`"
          :aria-invalid="!!p.mismatch || at(`inputs/${p.name}`).length > 0"
          :data-testid="`call-const-${p.name}`"
          @input="setConst(p.name, p.type, ($event.target as HTMLInputElement).value)"
        >
        <span
          v-if="p.help"
          class="hint"
        >{{ p.help }}</span>
        <p
          v-if="p.mismatch"
          class="error"
          role="alert"
          :data-testid="`call-mismatch-${p.name}`"
        >
          {{ t('blueprintEditor.call.mismatch', { type: typeName(p.type) }) }}
        </p>
        <FieldIssues :codes="at(`inputs/${p.name}`)" />
      </div>
    </div>

    <div class="bp-switch-row bp-call-bypass">
      <label class="rg-toggle bp-switch">
        <input
          type="checkbox"
          role="switch"
          class="rg-switch"
          :checked="bypassed"
          :disabled="readonly || busy || !committedNode"
          :aria-busy="busy"
          :aria-describedby="`${uid}-bypass`"
          data-testid="call-bypass"
          @change="applySwitch($event, () => bypassed, setBypass)"
        >
        <span>{{ t('blueprintEditor.call.bypass') }}</span>
      </label>
      <span
        :id="`${uid}-bypass`"
        class="hint"
        data-testid="call-bypass-hint"
      >{{ committedNode ? t('blueprintEditor.call.bypassHint') : t('blueprintEditor.needsCommit') }}</span>
      <p
        v-if="bypassError"
        class="rg-fieldset-warn"
        role="alert"
        data-testid="call-bypass-error"
      >
        <AppIcon
          name="warn"
          :size="12"
        />{{ bypassError }}
      </p>
    </div>
  </div>
</template>

<style scoped>
.bp-call-open {
  justify-self: start;
}
.bp-call-bypass {
  padding-top: 11px;
  border-top: 1px solid var(--edge);
}
</style>
