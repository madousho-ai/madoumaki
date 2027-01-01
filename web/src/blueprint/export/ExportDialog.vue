<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import { exportBlueprints } from '../../api/gen/sdk.gen'
import type { Graph } from '../../api/gen/types.gen'
import { HttpError, unwrap, type FieldError } from '../../api/result'
import AppIcon from '../../components/AppIcon.vue'
import DialogShell from '../../components/DialogShell.vue'
import { useWhereText } from '../commit/where'
import { saveJson } from '../download'
import { tokenize } from '../expr/tokenize'
import { MAIN_KEY, useWorkspaceStore } from '../workspace'

// 导出在后端，只导出已提交的状态（research R24）：工作区的基础提交。没提交的改动不在里面，先提示
export type ExportKind = 'subs' | 'fragment' | 'group'

const props = withDefaults(
  defineProps<{ kind: ExportKind; blueprints?: string[]; nodes?: string[]; commitable?: boolean; save?: (name: string, data: unknown) => void }>(),
  { blueprints: () => [], nodes: () => [], commitable: false, save: undefined },
)
const emit = defineEmits<{ commit: []; exported: [] }>()
const show = defineModel<boolean>('show', { required: true })
const i18n = useI18n()
const { t } = i18n
const te = (key: string) => i18n.te(key)
const ws = useWorkspaceStore()
const where = useWhereText()

const KV_PREFIX_MAX = 64

const prefix = ref('')
const busy = ref(false)
const failure = ref<string | null>(null)
const problems = ref<{ key: string; text: string }[]>([])

watch(show, (open) => {
  if (!open) return
  prefix.value = ''
  failure.value = null
  problems.value = []
})

const commit = computed(() => ws.base)
const blueprintName = (k: string) => (k === MAIN_KEY ? t('blueprintEditor.mainName') : (ws.committed[k]?.name ?? ws.view[k]?.name ?? k))
const committedMain = computed<Graph | undefined>(() => ws.committed[MAIN_KEY]?.graph)

// 只导出提交里有的：没提交过的子蓝图、没提交过的节点不在那次提交里
const picked = computed(() => props.blueprints.filter((k) => k in ws.committed && k !== MAIN_KEY))
const skipped = computed(() => props.blueprints.filter((k) => !(k in ws.committed)).map(blueprintName))
const committedNodes = computed(() => new Set((committedMain.value?.nodes ?? []).map((n) => n.id)))
const pickedNodes = computed(() => props.nodes.filter((id) => committedNodes.value.has(id)))
const skippedNodes = computed(() => props.nodes.length - pickedNodes.value.length)

const what = computed(() => {
  if (props.kind === 'group') return t('blueprintExport.what.group', { n: Object.keys(ws.committed).length - 1, folders: Object.keys(ws.committedFolders).length })
  if (props.kind === 'subs') return t('blueprintExport.what.subs', { names: picked.value.map(blueprintName).join(t('blueprintTerms.listSep')), n: picked.value.length })
  return t('blueprintExport.what.fragment', { n: pickedNodes.value.length })
})

const empty = computed(() => (props.kind === 'subs' ? !picked.value.length : props.kind === 'fragment' ? !pickedNodes.value.length : false))
const prefixBad = computed(() => /\s/.test(prefix.value) || Array.from(prefix.value).length > KV_PREFIX_MAX)
const canExport = computed(() => commit.value !== null && !empty.value && !prefixBad.value && !busy.value)

function nodeName(key: string, id: string) {
  return where.nodeName(ws.committed[key]?.graph, id)
}

function codeText(code: string) {
  return te(`graphError.${code}`) ? t(`graphError.${code}`) : code
}

function fieldAt(config: unknown, path: string[]): unknown {
  return path.reduce<unknown>((v, seg) => (v && typeof v === 'object' ? (v as Record<string, unknown>)[seg] : undefined), config)
}

// 后端只给出是哪个节点的哪个字段读了框外的东西，没带变量名；照着框外节点的引用名在那段文字里找出来
function outsideRefs(id: string, field: string[]): string[] {
  const g = committedMain.value
  const node = (g?.nodes ?? []).find((n) => n.id === id)
  const text = fieldAt(node?.config, field)
  if (typeof text !== 'string') return []
  const inside = new Set(pickedNodes.value)
  const outside = new Set((g?.nodes ?? []).filter((n) => !inside.has(n.id ?? '') && n.ref).map((n) => n.ref ?? ''))
  const found = tokenize(text).filter((tok) => tok.type === 'ident' && outside.has(tok.text)).map((tok) => tok.text)
  return [...new Set(found)]
}

function describe(reason: string | null, e: FieldError): string {
  const loc = e.location
  const node = /^nodes\/([^/]+)(?:\/config\/(.+))?$/.exec(loc)
  const kv = /^blueprints\/([^/]+)\/nodes\/([^/]+)\/config\/(.+)$/.exec(loc)
  if (reason === 'fragment_events' && node) return t('blueprintExport.error.eventMixed', { name: nodeName(MAIN_KEY, node[1]) })
  if (reason === 'fragment_outside_vars' && node) {
    const field = node[2] ?? ''
    const refs = outsideRefs(node[1], field.split('/'))
    return refs.length
      ? t('blueprintExport.error.outsideVar', { name: nodeName(MAIN_KEY, node[1]), field, refs: refs.join(t('blueprintTerms.listSep')) })
      : t('blueprintExport.error.outsideVarBare', { name: nodeName(MAIN_KEY, node[1]), field })
  }
  if (reason === 'kv_prefix_invalid' && kv) {
    return t('blueprintExport.error.kvKey', { blueprint: blueprintName(kv[1]), name: nodeName(kv[1], kv[2]), field: kv[3], problem: codeText(e.message) })
  }
  if (loc === 'body.kv_prefix') return t('blueprintExport.error.prefix', { problem: codeText(e.message) })
  return `${loc}: ${codeText(e.message)}`
}

function failureText(e: unknown): string {
  if (!(e instanceof HttpError)) return t('blueprintExport.error.failed')
  if (e.status === 404 || e.status === 410) return t('blueprintExport.error.gone', { id: commit.value ?? 0 })
  if (e.status === 422 && e.reason && te(`blueprintExport.reason.${e.reason}`)) return t(`blueprintExport.reason.${e.reason}`, { n: e.errors.length })
  if (e.status === 403) return t('blueprintCommit.forbidden')
  if (e.status === 503) return t('common.unavailable')
  return t('blueprintExport.error.failed')
}

async function submit() {
  const groupId = ws.groupId
  const id = commit.value
  if (!canExport.value || groupId === null || id === null) return
  busy.value = true
  failure.value = null
  problems.value = []
  try {
    const bundle = unwrap(
      await exportBlueprints({
        path: { group_id: groupId },
        body: {
          commit: id,
          kind: props.kind,
          ...(props.kind === 'subs' ? { blueprints: picked.value } : {}),
          ...(props.kind === 'fragment' ? { nodes: pickedNodes.value } : {}),
          ...(prefix.value ? { kv_prefix: prefix.value } : {}),
        },
      }),
    )
    ;(props.save ?? saveJson)(`madoumaki-bundle-g${String(groupId)}-c${String(id)}-${props.kind}`, bundle)
    show.value = false
    emit('exported')
  } catch (e) {
    failure.value = failureText(e)
    if (e instanceof HttpError && e.status === 422) problems.value = e.errors.map((x, i) => ({ key: `${String(i)}-${x.location}`, text: describe(e.reason, x) }))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <DialogShell
    v-model:show="show"
    :title="t(`blueprintExport.title.${kind}`)"
    :busy="busy"
    width="min(520px, calc(100vw - 30px))"
    testid="export-bundle-dialog"
  >
    <template #desc>
      {{ t('blueprintExport.desc') }}
    </template>
    <form
      id="export-bundle-form"
      class="ex"
      @submit.prevent="submit"
    >
      <p
        class="ex-what"
        data-testid="export-bundle-what"
      >
        <AppIcon
          :name="kind === 'fragment' ? 'branch' : kind === 'group' ? 'groups' : 'blueprint'"
          :size="14"
        /><span>{{ what }}</span>
      </p>

      <p
        v-if="commit !== null"
        class="muted ex-commit"
        data-testid="export-bundle-commit"
      >
        {{ t('blueprintExport.commit', { id: commit }) }}
      </p>
      <div
        v-else
        class="rg-notice tone-red"
        role="alert"
        data-testid="export-bundle-never"
      >
        <AppIcon
          name="warn"
          :size="16"
        /><span>{{ t('blueprintExport.never') }}</span>
      </div>

      <div
        v-if="commit !== null && ws.dirty"
        class="rg-notice tone-warning"
        role="status"
        data-testid="export-bundle-dirty"
      >
        <AppIcon
          name="warn"
          :size="16"
        /><span>{{ t('blueprintExport.dirty', { id: commit }) }}</span>
        <NButton
          v-if="commitable"
          size="tiny"
          class="rg-subtle"
          data-testid="export-bundle-commit-first"
          @click="show = false; emit('commit')"
        >
          {{ t('blueprintExport.commitFirst') }}
        </NButton>
      </div>

      <p
        v-if="skipped.length || skippedNodes"
        class="muted ex-skipped"
        data-testid="export-bundle-skipped"
      >
        {{ skipped.length ? t('blueprintExport.skippedSubs', { names: skipped.join(t('blueprintTerms.listSep')) }) : t('blueprintExport.skippedNodes', { n: skippedNodes }) }}
      </p>

      <label class="rg-field">
        <span class="label">{{ t('blueprintExport.prefix') }}</span>
        <input
          v-model="prefix"
          class="rg-input mono"
          :maxlength="KV_PREFIX_MAX"
          spellcheck="false"
          autocomplete="off"
          :placeholder="t('blueprintExport.prefixPlaceholder')"
          :aria-invalid="prefixBad || undefined"
          data-testid="export-bundle-prefix"
        >
        <span
          v-if="prefixBad"
          class="error"
          role="alert"
        >{{ t('blueprintExport.prefixBad') }}</span>
        <span
          v-else
          class="hint"
        >{{ t('blueprintExport.prefixHint') }}</span>
      </label>

      <div
        v-if="failure"
        class="rg-notice tone-red ex-failure"
        role="alert"
        data-testid="export-bundle-error"
      >
        <AppIcon
          name="warn"
          :size="16"
        />
        <div>
          <span>{{ failure }}</span>
          <ul
            v-if="problems.length"
            class="ex-problems"
          >
            <li
              v-for="(p, i) in problems"
              :key="p.key"
              :data-testid="`export-bundle-problem-${i}`"
            >
              {{ p.text }}
            </li>
          </ul>
        </div>
      </div>
    </form>
    <template #footer>
      <NButton
        class="rg-subtle"
        :disabled="busy"
        @click="show = false"
      >
        {{ t('common.cancel') }}
      </NButton>
      <NButton
        attr-type="submit"
        form="export-bundle-form"
        type="primary"
        :loading="busy"
        :disabled="!canExport"
        data-testid="export-bundle-submit"
      >
        <AppIcon
          name="download"
          :size="14"
        />{{ t('blueprintExport.submit') }}
      </NButton>
    </template>
  </DialogShell>
</template>

<style scoped>
.ex {
  display: grid;
  gap: 12px;
}
.ex-what {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  margin: 0;
  color: var(--ink);
  font-size: 13px;
  line-height: 1.5;
}
.ex-what > .icon {
  flex: none;
  margin-top: 3px;
  color: var(--accent);
}
.ex-commit,
.ex-skipped {
  margin: 0;
  font-size: 12px;
}
.ex-failure > div {
  display: grid;
  gap: 4px;
}
.ex-problems {
  margin: 0;
  padding-left: 16px;
  font-size: 12px;
  line-height: 1.5;
}
</style>
