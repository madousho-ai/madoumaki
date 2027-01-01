<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import { previewBlueprintImport } from '../../api/gen/sdk.gen'
import type { BlueprintImportPreview } from '../../api/gen/types.gen'
import { unwrap } from '../../api/result'
import AppIcon from '../../components/AppIcon.vue'
import DialogShell from '../../components/DialogShell.vue'
import { MAIN_KEY, useWorkspaceStore } from '../workspace'
import { crowding, gate, parseBlueprintFile, type BlueprintFile, type GateError } from './file'
import { importBundle, narrow, previewBody, pulledIn, type FolderChoice, type ImportError, type ImportPick, type ImportResult } from './session'
import UpstreamPicker from './UpstreamPicker.vue'

// 导入只改工作区：选文件 → 解析和上限 → 导入预览（撞键、以前导入过）→ 选项 → 写进工作区 → 对应LLM上游。
// 带片段的 bundle 写完子蓝图后交给画布放下（imported 事件里 placing 为真）
const props = defineProps<{ readFile?: (file: File) => Promise<string> }>()
const emit = defineEmits<{ imported: [result: ImportResult] }>()
const show = defineModel<boolean>('show', { required: true })
const { t } = useI18n()
const ws = useWorkspaceStore()

type Step = 'pick' | 'options' | 'upstreams'
const step = ref<Step>('pick')
const busy = ref(false)
const file = ref<BlueprintFile | null>(null)
const fileName = ref('')
const refusal = ref<string | null>(null)
const preview = ref<BlueprintImportPreview | null>(null)
const previewFailed = ref(false)
const again = ref<'replace' | 'copy' | null>(null)
// 整群 bundle：替换整群，或只导入选中的子蓝图；别的 bundle 总是选着导入
const mode = ref<'whole' | 'pick'>('whole')
const picked = ref<string[]>([])
const withFragment = ref(true)
const folderKind = ref<FolderChoice['kind']>('none')
const folderKey = ref('')
const folderName = ref('')
const arming = ref(false)
const failure = ref<string | null>(null)
const result = ref<ImportResult | null>(null)
const picker = ref<InstanceType<typeof UpstreamPicker> | null>(null)

watch(show, (open) => {
  if (!open) return
  step.value = 'pick'
  file.value = null
  fileName.value = ''
  refusal.value = null
  preview.value = null
  previewFailed.value = false
  again.value = null
  mode.value = 'whole'
  picked.value = []
  withFragment.value = true
  folderKind.value = 'none'
  folderKey.value = Object.keys(ws.folders)[0] ?? ''
  folderName.value = ''
  arming.value = false
  failure.value = null
  result.value = null
})

function readText(f: File): Promise<string> {
  if (props.readFile) return props.readFile(f)
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => { resolve(typeof reader.result === 'string' ? reader.result : ''); }
    reader.onerror = () => { reject(reader.error ?? new Error('FileReader failed')); }
    reader.readAsText(f)
  })
}

const subCount = computed(() => Object.keys(ws.view).filter((k) => k !== MAIN_KEY).length)

function gateText(e: GateError, f: BlueprintFile | null): string {
  const name = e.index !== undefined ? (f?.blueprints?.[e.index]?.name ?? String(e.index + 1)) : f?.kind === 'fragment' ? t('blueprintImport.fragment') : t('blueprintEditor.mainName')
  return t(`blueprintImport.gate.${e.code}`, { name, nodes: ws.options?.limits.nodes ?? 0 })
}

const layout = computed(() => ({
  blueprint_count: subCount.value,
  blueprint_limit: ws.list?.blueprint_limit ?? 0,
  folder_count: Object.keys(ws.folders).length,
  folder_limit: ws.list?.folder_limit ?? 0,
}))

async function onFile(e: Event) {
  const input = e.target as HTMLInputElement
  const f = input.files?.[0]
  input.value = ''
  if (!f) return
  refusal.value = null
  file.value = null
  fileName.value = f.name
  busy.value = true
  try {
    const parsed = parseBlueprintFile(await readText(f))
    if ('error' in parsed) {
      refusal.value = gateText(parsed.error, null)
      return
    }
    const refused = gate(parsed.file, { nodes: ws.options?.limits.nodes ?? 0, schema: ws.options?.schema_version ?? 0 })
    if (refused) {
      refusal.value = gateText(refused, parsed.file)
      return
    }
    file.value = parsed.file
    picked.value = (parsed.file.blueprints ?? []).map((b) => b.key)
    mode.value = parsed.file.kind === 'group' && !crowding(parsed.file, null, layout.value) ? 'whole' : 'pick'
    await loadPreview(parsed.file)
    step.value = 'options'
  } catch {
    refusal.value = t('blueprintImport.readFailed')
  } finally {
    busy.value = false
  }
}

// 预览失败不拦导入：只是少了撞键提醒和「以前导入过」，导入照样只进工作区
async function loadPreview(f: BlueprintFile) {
  preview.value = null
  previewFailed.value = false
  if (ws.groupId === null) return
  try {
    preview.value = unwrap(await previewBlueprintImport({ path: { group_id: ws.groupId }, body: previewBody(f) }))
  } catch {
    previewFailed.value = true
  }
}

const whole = computed(() => file.value?.kind === 'group' && mode.value === 'whole')
const all = computed(() => file.value?.blueprints ?? [])
const pick = computed<ImportPick>(() => ({ keys: picked.value, fragment: withFragment.value }))
const pulled = computed(() => (file.value && !whole.value ? pulledIn(file.value, pick.value) : new Map<string, string | null>()))
// 真正要导入的那部分：替换整群是整份文件，否则收窄到选中的和它们调用到的
const chosen = computed(() => (file.value && !whole.value ? narrow(file.value, pick.value) : file.value))
const subs = computed(() => chosen.value?.blueprints ?? [])
const collisions = computed(() => new Set(preview.value?.kv_collisions ?? []))
const before = computed(() => {
  const keys = new Set(subs.value.map((b) => b.key))
  return (preview.value?.imported ?? []).filter((i) => keys.has(i.bundle_key) && i.key in ws.view)
})
const askAgain = computed(() => !whole.value && before.value.length > 0)
const replacing = computed(() => askAgain.value && again.value === 'replace')
const showFolder = computed(() => !whole.value && subs.value.length > 0 && !(replacing.value && before.value.length >= subs.value.length))
const folderFull = computed(() => Object.keys(ws.folders).length >= (ws.list?.folder_limit ?? 0))
const kvKeys = computed(() => {
  const body = chosen.value ? previewBody(chosen.value) : null
  return body ? [...(body.kv_keys ?? []), ...(body.kv_templates ?? [])] : []
})
const fragmentCount = computed(() => file.value?.fragment?.graph.nodes?.length ?? 0)
const nothing = computed(() => !whole.value && !subs.value.length && chosen.value?.kind !== 'fragment')
const adding = computed(() => (whole.value ? null : subs.value.length - (replacing.value ? before.value.length : 0)))
const crowd = computed(() => (file.value ? crowding(file.value, adding.value, layout.value) : null))
const wholeCrowd = computed(() => (file.value?.kind === 'group' ? crowding(file.value, null, layout.value) : null))
const limitParams = computed(() => {
  const limit = ws.list?.blueprint_limit ?? 0
  return { n: adding.value ?? all.value.length, room: Math.max(0, limit - subCount.value), limit, folders: file.value?.folders?.length ?? 0, folderLimit: ws.list?.folder_limit ?? 0 }
})
const crowdText = computed(() => (crowd.value ? t(whole.value ? `blueprintImport.crowd.${crowd.value}` : 'blueprintImport.crowd.picked', limitParams.value) : null))

function toggle(key: string, el: HTMLInputElement) {
  picked.value = el.checked ? [...new Set([...picked.value, key])] : picked.value.filter((k) => k !== key)
  // 取消勾选后它若被别的选中项调用，:checked 前后都是 true，Vue 不会去改 DOM，得自己勾回去
  el.checked = pulled.value.has(key) || picked.value.includes(key)
}

function pulledText(key: string): string | null {
  if (!pulled.value.has(key)) return null
  const by = pulled.value.get(key)
  return by ? t('blueprintImport.pulledBy', { name: all.value.find((b) => b.key === by)?.name ?? by }) : t('blueprintImport.pulledByFragment')
}

const ready = computed(() => {
  if (!file.value || nothing.value || crowd.value) return false
  if (askAgain.value && !again.value) return false
  if (showFolder.value && folderKind.value === 'existing' && !(folderKey.value in ws.folders)) return false
  if (showFolder.value && folderKind.value === 'new' && (!folderName.value.trim() || /\s/.test(folderName.value.trim()) || folderFull.value)) return false
  return true
})

watch(mode, () => {
  arming.value = false
})

function errorText(e: ImportError): string {
  return t(`blueprintImport.error.${e}`, { limit: ws.list?.folder_limit ?? 0 })
}

function folderChoice(): FolderChoice {
  if (!showFolder.value) return { kind: 'none' }
  if (folderKind.value === 'existing') return { kind: 'existing', key: folderKey.value }
  if (folderKind.value === 'new') return { kind: 'new', name: folderName.value.trim() }
  return { kind: 'none' }
}

// 整群导入删掉现有的全部子蓝图：第一下变成「确认替换」，再点一下才导入
function submit() {
  const f = file.value
  if (!f || !ready.value) return
  if (whole.value && !arming.value) {
    arming.value = true
    return
  }
  failure.value = null
  const r = importBundle(ws, f, {
    folder: folderChoice(),
    ...(whole.value ? {} : { pick: pick.value }),
    imported: before.value,
    ...(askAgain.value && again.value ? { again: again.value } : {}),
    confirmed: whole.value ? arming.value : undefined,
  })
  arming.value = false
  if ('error' in r) {
    failure.value = errorText(r.error)
    return
  }
  result.value = r.result
  if (r.result.needsUpstream.length) {
    step.value = 'upstreams'
    return
  }
  finish()
}

// 跳过 = 全部留空：导入已经写进工作区，只是不写选了的上游
function finish(apply = true) {
  if (apply && step.value === 'upstreams') picker.value?.apply()
  const r = result.value
  show.value = false
  if (r) emit('imported', r)
}

const kindText = computed(() => (file.value ? t(`blueprintImport.kind.${file.value.kind}`, { n: subs.value.length, nodes: fragmentCount.value, folders: file.value.folders?.length ?? 0 }) : ''))
</script>

<template>
  <DialogShell
    v-model:show="show"
    :title="t('blueprintImport.title')"
    :busy="busy"
    :dirty="step === 'options' && !!file"
    width="min(560px, calc(100vw - 30px))"
    testid="import-dialog"
  >
    <template #desc>
      {{ t('blueprintImport.desc') }}
    </template>

    <div class="im">
      <template v-if="step === 'pick'">
        <label
          class="im-drop"
          :class="{ busy }"
        >
          <input
            type="file"
            accept=".json,application/json"
            class="sr-only"
            :disabled="busy"
            data-testid="import-file"
            @change="onFile"
          >
          <AppIcon
            name="upload"
            :size="22"
          />
          <strong>{{ t('blueprintImport.pick') }}</strong>
          <span class="muted">{{ fileName || t('blueprintImport.pickHint') }}</span>
        </label>
        <div
          v-if="refusal"
          class="rg-notice tone-red"
          role="alert"
          data-testid="import-refusal"
        >
          <AppIcon
            name="warn"
            :size="16"
          /><span>{{ refusal }}</span>
        </div>
      </template>

      <template v-else-if="step === 'options' && file">
        <section
          class="im-summary"
          data-testid="import-summary"
        >
          <span class="badge compact">{{ t(`blueprintImport.kindName.${file.kind}`) }}</span>
          <span>{{ kindText }}</span>
          <ul
            v-if="whole && subs.length"
            class="im-names"
          >
            <li
              v-for="b in subs"
              :key="b.key"
              :data-testid="`import-sub-${b.key}`"
            >
              <AppIcon
                name="blueprint"
                :size="12"
              />{{ b.name }}
            </li>
          </ul>
        </section>

        <fieldset
          v-if="file.kind === 'group'"
          class="im-section im-choice"
          data-testid="import-mode"
        >
          <legend class="im-h">
            {{ t('blueprintImport.modeTitle') }}
          </legend>
          <label :class="{ disabled: !!wholeCrowd }">
            <input
              v-model="mode"
              type="radio"
              value="whole"
              :disabled="!!wholeCrowd"
              data-testid="import-mode-whole"
            >
            <span><strong>{{ t('blueprintImport.modeWhole') }}</strong><span class="muted">{{ wholeCrowd ? t(`blueprintImport.crowd.${wholeCrowd}`, { ...limitParams, n: all.length }) : t('blueprintImport.modeWholeHint') }}</span></span>
          </label>
          <label>
            <input
              v-model="mode"
              type="radio"
              value="pick"
              data-testid="import-mode-pick"
            >
            <span><strong>{{ t('blueprintImport.modePick') }}</strong><span class="muted">{{ t('blueprintImport.modePickHint') }}</span></span>
          </label>
        </fieldset>

        <fieldset
          v-if="!whole"
          class="im-section im-choice im-pick"
          data-testid="import-pick"
        >
          <legend class="im-h">
            {{ t('blueprintImport.pickTitle') }}
          </legend>
          <label v-if="file.kind === 'fragment'">
            <input
              v-model="withFragment"
              type="checkbox"
              data-testid="import-pick-fragment"
            >
            <span><span><AppIcon
              name="branch"
              :size="12"
            /> {{ t('blueprintImport.pickFragment', { n: fragmentCount }) }}</span></span>
          </label>
          <label
            v-for="b in all"
            :key="b.key"
            :class="{ locked: pulled.has(b.key) }"
          >
            <input
              type="checkbox"
              :checked="pulled.has(b.key) || picked.includes(b.key)"
              :disabled="pulled.has(b.key)"
              :data-testid="`import-pick-${b.key}`"
              @change="toggle(b.key, $event.target as HTMLInputElement)"
            >
            <span>
              <span><AppIcon
                name="blueprint"
                :size="12"
              /> {{ b.name }}</span>
              <span
                v-if="pulledText(b.key)"
                class="muted"
                :data-testid="`import-pulled-${b.key}`"
              >{{ pulledText(b.key) }}</span>
            </span>
          </label>
          <p
            v-if="nothing"
            class="im-hint warn"
            data-testid="import-pick-nothing"
          >
            {{ t('blueprintImport.pickNothing') }}
          </p>
        </fieldset>

        <div
          v-if="crowdText"
          class="rg-notice tone-red"
          role="alert"
          data-testid="import-crowd"
        >
          <AppIcon
            name="warn"
            :size="16"
          /><span>{{ crowdText }}</span>
        </div>

        <div
          v-if="whole"
          class="rg-notice tone-red"
          role="status"
          data-testid="import-group-warning"
        >
          <AppIcon
            name="warn"
            :size="16"
          /><span>{{ t('blueprintImport.groupWarning', { n: subCount }) }}</span>
        </div>

        <p
          v-if="previewFailed"
          class="im-hint muted"
          data-testid="import-preview-failed"
        >
          {{ t('blueprintImport.previewFailed') }}
        </p>

        <section
          v-if="kvKeys.length"
          class="im-section"
          data-testid="import-kv"
        >
          <h3 class="im-h">
            {{ t('blueprintImport.kvTitle') }}
          </h3>
          <p
            v-if="collisions.size"
            class="im-hint warn"
          >
            {{ t('blueprintImport.kvCollide', { n: collisions.size }) }}
          </p>
          <ul class="im-kv">
            <li
              v-for="k in kvKeys"
              :key="k"
              class="mono"
              :class="{ collide: collisions.has(k) }"
              :data-testid="collisions.has(k) ? `import-kv-collide-${k}` : `import-kv-${k}`"
              :title="collisions.has(k) ? t('blueprintImport.kvCollideOne') : undefined"
            >
              {{ k }}
            </li>
          </ul>
        </section>

        <fieldset
          v-if="askAgain"
          class="im-section im-choice"
          data-testid="import-again"
        >
          <legend class="im-h">
            {{ t('blueprintImport.againTitle', { names: before.map((b) => b.name).join(t('blueprintTerms.listSep')) }) }}
          </legend>
          <label>
            <input
              v-model="again"
              type="radio"
              value="replace"
              data-testid="import-again-replace"
            >
            <span><strong>{{ t('blueprintImport.replace') }}</strong><span class="muted">{{ t('blueprintImport.replaceHint') }}</span></span>
          </label>
          <label>
            <input
              v-model="again"
              type="radio"
              value="copy"
              data-testid="import-again-copy"
            >
            <span><strong>{{ t('blueprintImport.copy') }}</strong><span class="muted">{{ t('blueprintImport.copyHint') }}</span></span>
          </label>
        </fieldset>

        <fieldset
          v-if="showFolder"
          class="im-section im-choice"
          data-testid="import-folder"
        >
          <legend class="im-h">
            {{ t('blueprintImport.folderTitle') }}
          </legend>
          <label>
            <input
              v-model="folderKind"
              type="radio"
              value="none"
              data-testid="import-folder-none"
            >
            <span>{{ t('blueprintTree.unfiled') }}</span>
          </label>
          <label v-if="Object.keys(ws.folders).length">
            <input
              v-model="folderKind"
              type="radio"
              value="existing"
              data-testid="import-folder-existing"
            >
            <span>{{ t('blueprintImport.folderExisting') }}</span>
            <select
              v-model="folderKey"
              class="rg-input im-inline"
              :disabled="folderKind !== 'existing'"
              :aria-label="t('blueprintImport.folderExisting')"
              data-testid="import-folder-key"
            >
              <option
                v-for="(name, key) in ws.folders"
                :key="key"
                :value="key"
              >{{ name }}</option>
            </select>
          </label>
          <label :class="{ disabled: folderFull }">
            <input
              v-model="folderKind"
              type="radio"
              value="new"
              :disabled="folderFull"
              data-testid="import-folder-new"
            >
            <span>{{ folderFull ? t('blueprintTree.foldersFull', { n: ws.list?.folder_limit ?? 0 }) : t('blueprintImport.folderNew') }}</span>
            <input
              v-model="folderName"
              class="rg-input im-inline"
              :disabled="folderKind !== 'new'"
              :maxlength="ws.options?.limits.folder_name"
              :placeholder="t('blueprintTree.renameFolderLabel')"
              :aria-label="t('blueprintTree.renameFolderLabel')"
              data-testid="import-folder-name"
            >
          </label>
        </fieldset>

        <p
          v-if="chosen?.kind === 'fragment'"
          class="im-hint"
          data-testid="import-fragment-hint"
        >
          <AppIcon
            name="branch"
            :size="12"
          />{{ replacing ? t('blueprintImport.fragmentKept') : t('blueprintImport.fragmentPlace', { n: fragmentCount }) }}
        </p>

        <div
          v-if="failure"
          class="rg-notice tone-red"
          role="alert"
          data-testid="import-error"
        >
          <AppIcon
            name="warn"
            :size="16"
          /><span>{{ failure }}</span>
        </div>
      </template>

      <UpstreamPicker
        v-else-if="step === 'upstreams' && result"
        ref="picker"
        :needs="result.needsUpstream"
      />
    </div>

    <template #footer>
      <NButton
        class="rg-subtle"
        :disabled="busy"
        data-testid="import-cancel"
        @click="step === 'upstreams' ? finish(false) : (show = false)"
      >
        {{ step === 'upstreams' ? t('blueprintImport.upstream.skip') : t('common.cancel') }}
      </NButton>
      <NButton
        v-if="step === 'options'"
        :type="whole ? 'error' : 'primary'"
        :disabled="!ready"
        data-testid="import-submit"
        @click="submit"
        @blur="arming = false"
      >
        {{ whole ? (arming ? t('blueprintImport.confirmReplace') : t('blueprintImport.replaceAll')) : t('blueprintImport.submit') }}
      </NButton>
      <NButton
        v-if="step === 'upstreams'"
        type="primary"
        data-testid="import-upstreams-done"
        @click="finish()"
      >
        {{ t('blueprintImport.upstream.done') }}
      </NButton>
    </template>
  </DialogShell>
</template>

<style scoped>
.im {
  display: grid;
  gap: 12px;
}
/* 选文件是一块虚线框：整块都能点，读文件时变淡 */
.im-drop {
  display: grid;
  justify-items: center;
  gap: 4px;
  padding: 22px 16px;
  border: 1.5px dashed color-mix(in srgb, var(--accent) 45%, var(--edge));
  border-radius: var(--radius);
  background: color-mix(in srgb, var(--accent) 5%, var(--surface));
  color: var(--accent);
  text-align: center;
  cursor: pointer;
  transition: border-color 0.15s, background-color 0.15s;
}
.im-drop:hover,
.im-drop:focus-within {
  border-color: var(--accent);
  background: color-mix(in srgb, var(--accent) 9%, var(--surface));
}
.im-drop strong {
  color: var(--ink);
}
.im-drop.busy {
  opacity: 0.6;
  cursor: progress;
}
.im-summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  font-size: 13px;
}
.im-names {
  display: flex;
  flex-basis: 100%;
  flex-wrap: wrap;
  gap: 4px 12px;
  margin: 0;
  padding: 0;
  color: var(--soft);
  font-size: 12px;
  list-style: none;
}
.im-names li {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.im-section {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  border: 0;
}
.im-h {
  margin: 0;
  padding: 0;
  color: var(--soft);
  font-size: 12px;
  font-weight: 600;
}
.im-hint {
  display: flex;
  align-items: center;
  gap: 5px;
  margin: 0;
  font-size: 12px;
}
.im-hint.warn {
  color: var(--warning);
}
.im-kv {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.im-kv li {
  padding: 1px 6px;
  border: 1px solid var(--edge);
  border-radius: 3px;
  font-size: 11px;
}
.im-kv li.collide {
  border-color: color-mix(in srgb, var(--warning) 60%, var(--edge));
  background: color-mix(in srgb, var(--warning) 18%, var(--surface));
  color: var(--ink);
}
.im-choice label {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
}
.im-choice label.disabled,
.im-choice label.locked {
  opacity: 0.55;
}
.im-choice label > span {
  display: grid;
}
.im-choice label .muted {
  font-size: 11.5px;
}
.im-inline {
  flex: 1;
  min-width: 0;
  max-width: 16em;
}
</style>
