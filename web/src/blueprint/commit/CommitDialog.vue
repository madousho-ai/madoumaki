<script lang="ts">
import type { BlueprintCommitRef, BlueprintTurnedOff } from '../../api/gen/types.gen'

export interface Committed {
  commit: BlueprintCommitRef | null
  turnedOff: Record<string, BlueprintTurnedOff[]>
}
</script>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, useMessage } from 'naive-ui'
import { commitBlueprints } from '../../api/gen/sdk.gen'
import type { BlueprintIssues, BlueprintProblem, MergeRenamed } from '../../api/gen/types.gen'
import { REASON_HEADER, type FieldError } from '../../api/result'
import AppIcon from '../../components/AppIcon.vue'
import DialogShell from '../../components/DialogShell.vue'
import { useIssueText } from '../text'
import { MAIN_KEY, mergeConflictOf, useWorkspaceStore } from '../workspace'
import { refusalsOf, useRefusalText } from './refusal'
import { useWhereText } from './where'

const props = defineProps<{ errors?: Record<string, BlueprintProblem[]> }>()
// open 的 location 是问题的定位（nodes/<id>/…、edges/<from>/<port>）；不带就是只打开那张蓝图
const emit = defineEmits<{ committed: [result: Committed]; invalid: [issues: Record<string, BlueprintIssues>]; open: [key: string, location?: string] }>()

// 提交说明的上限（200 个 rune）只写在接口说明里，blueprint-options 没给，只好在这里照抄；后端改了要跟着改
const MESSAGE_MAX = 200
const SHOWN_PER_BLUEPRINT = 5

const show = defineModel<boolean>('show', { required: true })
const { t } = useI18n()
const message = useMessage()
const issueText = useIssueText()
const ws = useWorkspaceStore()
const whereText = useWhereText()
const refusalText = useRefusalText()

const text = ref('')
const busy = ref(false)
const failure = ref<string | null>(null)
const rejected = ref<Record<string, BlueprintProblem[]> | null>(null)

const length = computed(() => Array.from(text.value).length)
const tooLong = computed(() => length.value > MESSAGE_MAX)

function nameOf(key: string): string {
  if (key === MAIN_KEY) return t('blueprintEditor.mainName')
  return ws.view[key]?.name ?? ws.committed[key]?.name ?? key
}

const changes = computed(() =>
  ws.changedKeys
    .map((key) => ({ key, name: nameOf(key), deleted: ws.deleted.includes(key) }))
    .sort((a, b) => Number(b.key === MAIN_KEY) - Number(a.key === MAIN_KEY) || a.name.localeCompare(b.name)),
)

// 打开时先给出检查已经报出的结构错误；提交被 422 拒绝后换成服务器这次的结果。
// 提交只检查改过的蓝图和主蓝图（graph.md §4 范围）：没改过的子蓝图的错误不拦提交，这里不列，免得说「改好后才能提交」却提交得了
const checkedKeys = computed(() => new Set([MAIN_KEY, ...ws.changedKeys.filter((k) => !ws.deleted.includes(k))]))
const problems = computed(() => {
  const by = rejected.value ?? props.errors ?? {}
  return Object.entries(by)
    .filter(([key, list]) => list.length > 0 && (rejected.value !== null || checkedKeys.value.has(key)))
    .map(([key, list]) => ({
      key,
      name: nameOf(key),
      list: list.map((i) => ({ problem: i, where: whereText.where(ws.view[key]?.graph, i.location), text: issueText.error(i) })),
    }))
    .sort((a, b) => Number(b.key === MAIN_KEY) - Number(a.key === MAIN_KEY) || a.name.localeCompare(b.name))
})
const problemCount = computed(() => problems.value.reduce((n, p) => n + p.list.length, 0))

// 合到一半：冲突没处理完、合并结果检查没过都不让提交，说清还差什么
const merging = computed(() => ws.merge !== null)
const blocked = computed(() => {
  if (ws.canCommit) return null
  const left = ws.pendingConflicts.length
  return left ? t('blueprintConflict.blockedLeft', { n: left }) : t('blueprintConflict.blockedErrors')
})
const renamed = computed(() => ws.merge?.renamed ?? [])

function renamedText(r: MergeRenamed): string {
  const params = { from: r.from, to: r.to, blueprint: nameOf(r.blueprint), node: r.node ? whereText.nodeName(ws.view[r.blueprint]?.graph, r.node) : '' }
  if (r.kind === 'name') return t('blueprintConflict.renamedName', params)
  if (r.kind === 'id') return t('blueprintConflict.renamedId', params)
  return t('blueprintConflict.renamedRef', params)
}

watch(show, (open) => {
  if (!open) return
  failure.value = null
  rejected.value = null
})

function failureText(status: number, reason: string | null, errors: FieldError[]): string {
  if (status === 429) return t('blueprintCommit.rateLimited')
  if (status === 409 && reason === 'head_moved') return t('blueprintCommit.headMoved')
  if (status === 409) return t('blueprintCommit.conflict')
  if (status === 410 || reason === 'base_gone') return t('blueprintCommit.baseGone')
  if (status === 413) return t('blueprintCommit.tooLarge')
  if (status === 422 && reason === 'invalid_input') return refusalsOf(errors).map(refusalText).join(' ')
  if (status === 403) return t('blueprintCommit.forbidden')
  if (status === 503) return t('common.unavailable')
  return t('blueprintCommit.failed')
}

async function submit() {
  const groupId = ws.groupId
  if (busy.value || groupId === null || tooLong.value || !ws.canCommit) return
  busy.value = true
  failure.value = null
  try {
    const res = await commitBlueprints({ path: { group_id: groupId }, body: { ...ws.toBody(), message: text.value.trim() } })
    const status = res.response?.status ?? 0
    const reason = res.response?.headers.get(REASON_HEADER) ?? null
    if (res.data && (status === 200 || status === 201)) {
      const turnedOff = Object.fromEntries(Object.entries(res.data.turned_off ?? {}).map(([k, v]) => [k, v ?? []]))
      const commit = status === 201 ? (res.data.commit ?? null) : null
      await ws.adoptCommit(commit ?? undefined)
      if (commit) message.success(t('blueprintCommit.done'))
      else message.info(t('blueprintCommit.nothing'))
      text.value = ''
      show.value = false
      emit('committed', { commit, turnedOff })
      return
    }
    const body = res.error && 'issues' in res.error ? res.error : undefined
    if (status === 422 && reason === 'graph_invalid' && body?.issues) {
      rejected.value = Object.fromEntries(Object.entries(body.issues).map(([k, v]) => [k, v.errors ?? []]))
      failure.value = t('blueprintCommit.invalid', { n: problemCount.value })
      emit('invalid', body.issues)
      return
    }
    const merged = mergeConflictOf(status, reason ?? detailOf(res.error), res.error)
    if (merged) {
      try {
        await ws.adoptMerge(merged)
      } catch {
        failure.value = t('blueprintConflict.adoptFailed')
        return
      }
      show.value = false
      message.warning(
        ws.pendingConflicts.length
          ? t('blueprintConflict.mergedLeft', { name: merged.head.by.name, n: ws.pendingConflicts.length })
          : t('blueprintConflict.mergedErrors', { name: merged.head.by.name }),
      )
      return
    }
    if (status === 410 || reason === 'base_gone') {
      show.value = false
      ws.markBaseGone()
      return
    }
    failure.value = failureText(status, reason, fieldErrors(res.error))
  } catch {
    failure.value = t('blueprintCommit.failed')
  } finally {
    busy.value = false
  }
}

function detailOf(body: unknown): string | null {
  const d = (body as { detail?: unknown } | undefined)?.detail
  return typeof d === 'string' ? d : null
}

function fieldErrors(body: unknown): FieldError[] {
  const list = (body as { errors?: unknown } | undefined)?.errors
  if (!Array.isArray(list)) return []
  return list.map((e: { location?: unknown; message?: unknown }) => ({
    location: typeof e.location === 'string' ? e.location : '',
    message: typeof e.message === 'string' ? e.message : '',
  }))
}

function openBlueprint(key: string, location?: string) {
  show.value = false
  if (location === undefined) emit('open', key)
  else emit('open', key, location)
}
</script>

<template>
  <DialogShell
    v-model:show="show"
    :title="t('blueprintCommit.title')"
    :busy="busy"
    :dirty="!!text.trim()"
    width="min(520px, calc(100vw - 30px))"
    testid="commit-dialog"
  >
    <template #desc>
      {{ t('blueprintCommit.desc') }}
    </template>
    <form
      id="commit-form"
      class="cd"
      data-testid="commit-form"
      @submit.prevent="submit"
    >
      <div
        v-if="failure"
        class="rg-notice tone-red"
        role="alert"
        data-testid="commit-error"
      >
        <AppIcon
          name="warn"
          :size="16"
        /><span>{{ failure }}</span>
      </div>

      <div
        v-if="blocked"
        class="rg-notice tone-warning"
        role="status"
        data-testid="commit-blocked"
      >
        <AppIcon
          name="branch"
          :size="16"
        /><span>{{ blocked }}</span>
      </div>

      <section class="cd-section">
        <h3 class="cd-h">
          {{ t('blueprintCommit.changed') }}
        </h3>
        <ul
          v-if="changes.length || ws.foldersChanged"
          class="cd-list"
          data-testid="commit-changes"
        >
          <li
            v-for="c in changes"
            :key="c.key"
            :data-testid="`commit-change-${c.key}`"
          >
            <AppIcon
              :name="c.deleted ? 'trash' : 'blueprint'"
              :size="13"
            />
            <span class="cd-name">{{ c.name }}</span>
            <span
              v-if="c.deleted"
              class="badge compact tone-red"
            >{{ t('blueprintCommit.deletedTag') }}</span>
          </li>
          <li
            v-if="ws.foldersChanged"
            data-testid="commit-change-folders"
          >
            <AppIcon
              name="folder"
              :size="13"
            />
            <span class="cd-name">{{ t('blueprintCommit.foldersChanged') }}</span>
          </li>
        </ul>
        <p
          v-else
          class="muted cd-none"
          data-testid="commit-none"
        >
          {{ t('blueprintCommit.none') }}
        </p>
      </section>

      <section
        v-if="problems.length"
        class="cd-section cd-problems"
        role="status"
        data-testid="commit-problems"
      >
        <p
          v-if="!rejected"
          class="cd-warn"
        >
          <AppIcon
            name="warn"
            :size="13"
          />{{ t('blueprintCommit.checkErrors', { n: problemCount }) }}
        </p>
        <ul class="cd-list">
          <li
            v-for="p in problems"
            :key="p.key"
            class="cd-problem"
            :data-testid="`commit-problem-${p.key}`"
          >
            <div class="cd-problem-head">
              <AppIcon
                name="cross"
                :size="12"
              />
              <span class="cd-name">{{ t('blueprintCommit.invalidIn', { name: p.name, n: p.list.length }) }}</span>
              <NButton
                size="tiny"
                class="rg-subtle"
                :data-testid="`commit-open-${p.key}`"
                @click="openBlueprint(p.key)"
              >
                {{ t('blueprintCommit.show') }}
              </NButton>
            </div>
            <ul class="cd-lines">
              <li
                v-for="(i, n) in p.list.slice(0, SHOWN_PER_BLUEPRINT)"
                :key="n"
                :data-testid="`commit-issue-${p.key}-${n}`"
              >
                <button
                  v-if="i.where"
                  type="button"
                  class="cd-where"
                  :data-testid="`commit-issue-${p.key}-${n}-open`"
                  @click="openBlueprint(p.key, i.problem.location)"
                >
                  {{ i.where }}
                </button><span v-if="i.where">{{ t('blueprintCommit.whereSep') }}</span><span>{{ i.text }}</span>
              </li>
              <li
                v-if="p.list.length > SHOWN_PER_BLUEPRINT"
                class="muted"
              >
                {{ t('blueprintCommit.more', { n: p.list.length - SHOWN_PER_BLUEPRINT }) }}
              </li>
            </ul>
          </li>
        </ul>
      </section>

      <section
        v-if="merging && renamed.length"
        class="cd-section"
        data-testid="commit-renamed"
      >
        <h3 class="cd-h">
          {{ t('blueprintConflict.renamed', { n: renamed.length }) }}
        </h3>
        <ul class="cd-lines cd-renamed">
          <li
            v-for="(r, i) in renamed"
            :key="i"
            :data-testid="`commit-renamed-${i}`"
          >
            {{ renamedText(r) }}
          </li>
        </ul>
      </section>

      <div class="rg-field">
        <span class="cd-label">
          <label
            for="commit-message"
            class="label"
          >{{ t('blueprintCommit.message') }}</label>
          <span
            class="mono cd-count"
            :class="{ full: length >= MESSAGE_MAX }"
            data-testid="commit-message-count"
          >{{ t('blueprintEditor.descriptionCount', { n: length, limit: MESSAGE_MAX }) }}</span>
        </span>
        <textarea
          id="commit-message"
          v-model="text"
          class="rg-input cd-message"
          rows="2"
          autocomplete="off"
          data-autofocus
          :placeholder="t('blueprintCommit.messagePlaceholder')"
          :aria-invalid="tooLong || undefined"
          aria-describedby="commit-message-help"
          data-testid="commit-message"
          @keydown.enter.ctrl.prevent="submit"
          @keydown.enter.meta.prevent="submit"
        />
        <span
          v-if="tooLong"
          id="commit-message-help"
          class="error"
          role="alert"
        >{{ t('blueprintCommit.messageTooLong', { n: MESSAGE_MAX }) }}</span>
        <span
          v-else
          id="commit-message-help"
          class="hint"
        >{{ t('blueprintCommit.messageHint') }}</span>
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
        form="commit-form"
        type="primary"
        :loading="busy"
        :disabled="busy || tooLong || !!blocked || (!changes.length && !ws.foldersChanged)"
        data-testid="commit-submit"
      >
        {{ t('blueprintCommit.submit') }}
      </NButton>
    </template>
  </DialogShell>
</template>

<style scoped>
.cd {
  display: grid;
  gap: 14px;
}
.cd-section {
  display: grid;
  gap: 6px;
}
.cd-h {
  margin: 0;
  color: var(--soft);
  font-size: 12px;
  font-weight: 600;
}
.cd-list {
  display: grid;
  gap: 4px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.cd-list > li {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
  font-size: 13px;
}
.cd-list > li > .icon {
  flex: none;
  color: var(--muted);
}
.cd-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cd-none {
  margin: 0;
  font-size: 13px;
}
.cd-problems {
  padding: 10px 12px;
  border-radius: 6px;
  background: color-mix(in srgb, var(--red) 7%, var(--surface));
  box-shadow: inset 3px 0 var(--red);
}
.cd-warn {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0;
  color: var(--red);
  font-size: 12px;
}
.cd-list > li.cd-problem {
  display: grid;
  gap: 3px;
}
.cd-problem-head {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}
.cd-problem-head > .icon {
  flex: none;
  color: var(--red);
}
.cd-problem-head > .n-button {
  margin-left: auto;
}
.cd-lines {
  margin: 0;
  padding-left: 26px;
  color: var(--soft);
  font-size: 12px;
  line-height: 1.5;
}
.cd-lines > li {
  overflow-wrap: anywhere;
}
.cd-where {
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
.cd-where:hover {
  text-decoration-color: currentColor;
}
.cd-renamed {
  padding-left: 18px;
}
.cd-label {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.cd-count {
  color: var(--muted);
  font-size: 11px;
}
.cd-count.full {
  color: var(--warning);
}
.cd-message {
  resize: vertical;
  min-height: 56px;
}
</style>
