<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDrawer, NDrawerContent, useMessage } from 'naive-ui'
import { setMainBlueprintDisabled } from '../api/gen/sdk.gen'
import { statusOf, unwrap } from '../api/result'
import AppIcon from '../components/AppIcon.vue'
import { applySwitch } from '../composables/switchRevert'
import { useConfirm } from '../composables/useConfirm'
import { useWorkspaceStore } from './workspace'

// 蓝图设置：都不进工作区、不生成提交，改了立即生效。简介、调试模式（US4）作为默认插槽里的节放进来
const props = defineProps<{ canManage: boolean; isMain: boolean }>()
const show = defineModel<boolean>('show', { required: true })

const { t } = useI18n()
const message = useMessage()
const { confirm } = useConfirm()
const ws = useWorkspaceStore()

const busy = ref(false)
const error = ref<string | null>(null)
const mainSwitch = ref<HTMLInputElement | null>(null)

const mainDisabled = computed(() => !!ws.list?.main_disabled)

watch(show, (open) => {
  if (open) error.value = null
})

async function send(disabled: boolean) {
  const groupId = ws.groupId
  if (groupId === null) return
  busy.value = true
  try {
    const r = unwrap(await setMainBlueprintDisabled({ path: { group_id: groupId }, body: { disabled } }))
    ws.setMainDisabled(r.disabled)
  } finally {
    busy.value = false
  }
}

async function setMain(next: boolean) {
  if (!props.canManage || busy.value) return
  error.value = null
  try {
    if (next) {
      const ok = await confirm({
        tone: 'danger',
        title: t('blueprintSettings.disableTitle'),
        content: t('blueprintSettings.disableConfirm'),
        positiveText: t('blueprintSettings.disable'),
        action: () => send(true),
      })
      if (!ok) return
    } else await send(false)
    message.success(next ? t('blueprintSettings.disabledDone') : t('blueprintSettings.enabledDone'))
  } catch (err) {
    error.value = statusOf(err) === 503 ? t('common.unavailable') : t('blueprintSettings.mainDisabledFailed')
  }
}

async function focusMainDisabled() {
  await nextTick()
  await nextTick()
  mainSwitch.value?.focus({ preventScroll: true })
  mainSwitch.value?.scrollIntoView?.({ block: 'center' })
}

defineExpose({ focusMainDisabled })
</script>

<template>
  <NDrawer
    v-model:show="show"
    width="min(360px, 100vw)"
    placement="right"
    :auto-focus="false"
  >
    <NDrawerContent
      :title="t('blueprintEditor.settings')"
      closable
    >
      <div
        class="bp-config"
        data-testid="settings"
      >
        <p class="bp-config-desc">
          {{ t('blueprintEditor.settingsDesc') }}
        </p>
        <slot />
        <section
          v-if="isMain"
          class="bp-config-section"
          data-testid="settings-main"
        >
          <h3>{{ t('blueprintSettings.mainSection') }}</h3>
          <div class="bp-config-row">
            <label class="rg-toggle bp-config-switch">
              <input
                ref="mainSwitch"
                type="checkbox"
                role="switch"
                class="rg-switch"
                :checked="mainDisabled"
                :disabled="!canManage || busy"
                :aria-busy="busy"
                aria-describedby="bp-main-disabled-hint"
                data-testid="toggle-main-disabled"
                @change="applySwitch($event, () => mainDisabled, setMain)"
              >
              <span>
                {{ t('blueprintSettings.mainDisabled') }}
                <span
                  v-if="mainDisabled"
                  class="badge compact tone-red"
                  data-testid="main-disabled-state"
                >{{ t('blueprintSettings.mainDisabledOn') }}</span>
              </span>
            </label>
            <p
              id="bp-main-disabled-hint"
              class="hint"
            >
              {{ t('blueprintSettings.mainDisabledHint') }}
            </p>
          </div>
          <div
            v-if="error"
            class="rg-notice tone-red"
            role="alert"
            data-testid="main-disabled-error"
          >
            <AppIcon
              name="warn"
              :size="16"
            /><span>{{ error }}</span>
          </div>
        </section>
      </div>
    </NDrawerContent>
  </NDrawer>
</template>
